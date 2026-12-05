package chatgptplan

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

const callbackReceivedPath = "/auth/received"

// SignInError describes which OAuth step failed. Stage is set by this package,
// independently of the authorization URL, callback parameters, or tokens.
type SignInError struct {
	Stage string
	err   error
}

func (e *SignInError) Error() string { return e.err.Error() }
func (e *SignInError) Unwrap() error { return e.err }

// SignIn opens the system browser and waits for the loopback callback. It is
// called only after the user explicitly chooses Continue with ChatGPT. The
// caller owns profile persistence and must keep an issued registration.
func SignIn(ctx context.Context, reg Registration, openBrowser func(string) error, verify VerifyIdentity) (Profile, error) {
	return SignInWithHints(ctx, reg, "", "", openBrowser, verify)
}

// SignInWithHints is SignIn with the optional hints used for a returning
// account. idTokenHint must never be logged or placed anywhere but the
// authorization URL.
func SignInWithHints(ctx context.Context, reg Registration, idTokenHint, loginHint string, openBrowser func(string) error, verify VerifyIdentity) (Profile, error) {
	return signInWithHints(ctx, reg, idTokenHint, loginHint, openBrowser, verify, (*Attempt).Exchange)
}

func signInWithHints(ctx context.Context, reg Registration, idTokenHint, loginHint string, openBrowser func(string) error, verify VerifyIdentity, exchange func(*Attempt, context.Context, url.Values, VerifyIdentity) (Profile, error)) (Profile, error) {
	if openBrowser == nil || verify == nil {
		return Profile{}, errors.New("system browser opener and OIDC verifier required")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	profile, err := signInOnce(ctx, reg, idTokenHint, loginHint, "", openBrowser, verify, exchange)
	var failure *TokenExchangeError
	if ctx.Err() == nil && errors.As(err, &failure) && failure.retryClientID != "" {
		// Start fresh once with the same registration, as required for
		// invalid_grant. The failed code, state, nonce and verifier are spent.
		if reg.ClientID == "" {
			idTokenHint, loginHint = "", ""
		}
		return signInOnce(ctx, reg, idTokenHint, loginHint, failure.retryClientID, openBrowser, verify, exchange)
	}
	return profile, err
}

func signInOnce(ctx context.Context, reg Registration, idTokenHint, loginHint, retryClientID string, openBrowser func(string) error, verify VerifyIdentity, exchange func(*Attempt, context.Context, url.Values, VerifyIdentity) (Profile, error)) (Profile, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return Profile{}, &SignInError{"callback_bind", errors.New("cannot bind OAuth loopback callback")}
	}
	defer ln.Close()
	host := ln.Addr().String()
	attempt, authURL, err := beginWithHints(reg, "http://"+host+"/auth/callback", idTokenHint, loginHint, retryClientID)
	if err != nil {
		return Profile{}, &SignInError{"authorization_request", err}
	}
	result := make(chan url.Values, 1)
	landing := make(chan struct{}, 1)
	server := &http.Server{
		Handler:           callbackHandler(host, attempt.state, result, landing),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		MaxHeaderBytes:    16384,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(ln) }()
	defer func() {
		// Finish writing the callback page even when the token exchange finishes
		// immediately (for example, when the user declines consent).
		shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
	}()
	if err := openBrowser(authURL); err != nil {
		return Profile{}, &SignInError{"browser_launch", errors.New("could not open authorization in the system browser")}
	}
	select {
	case <-ctx.Done():
		return Profile{}, &SignInError{"callback_wait", ctx.Err()}
	case <-errCh:
		return Profile{}, &SignInError{"callback_listener", errors.New("OAuth callback listener stopped")}
	case q := <-result:
		profile, err := exchange(attempt, ctx, q, verify)
		// A fast failure can finish while the browser is still following the
		// redirect from the callback URL to the page without OAuth parameters.
		grace := time.NewTimer(2 * time.Second)
		defer grace.Stop()
		select {
		case <-landing:
		case <-grace.C:
		case <-ctx.Done():
		}
		var stage *SignInError
		if err != nil && !errors.As(err, &stage) {
			return Profile{}, &SignInError{"callback_exchange", err}
		}
		return profile, err
	}
}

func callbackHandler(host, state string, result chan<- url.Values, landing chan<- struct{}) http.Handler {
	var received atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Host != host || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Path == callbackReceivedPath && r.URL.RawQuery == "" && received.Load() {
			_, _ = w.Write([]byte("OpenAI returned to the application. Check your sign-in status in the application."))
			select {
			case landing <- struct{}{}:
			default:
			}
			return
		}
		if r.URL.Path != "/auth/callback" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// This GET can be a cross-site navigation from the authorization server.
		// It is authenticated by the attempt's state, independently of cookies
		// or browser Origin headers. Exchange separately enforces PKCE and OIDC.
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("Invalid authorization state."))
			return
		}
		if !received.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte("Callback already received."))
			return
		}
		http.Redirect(w, r, callbackReceivedPath, http.StatusSeeOther)
		result <- q
	})
}

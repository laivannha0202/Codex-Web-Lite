package chatgptplan

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"time"
)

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
	if openBrowser == nil || verify == nil {
		return Profile{}, errors.New("system browser opener and OIDC verifier required")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return Profile{}, errors.New("cannot bind OAuth loopback callback")
	}
	defer ln.Close()
	host := ln.Addr().String()
	attempt, authURL, err := BeginWithHints(reg, "http://"+host+"/auth/callback", idTokenHint, loginHint)
	if err != nil {
		return Profile{}, err
	}
	result := make(chan url.Values, 1)
	server := &http.Server{
		Handler:           callbackHandler(host, attempt.state, result),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		MaxHeaderBytes:    16384,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(ln) }()
	defer server.Close()
	if err := openBrowser(authURL); err != nil {
		return Profile{}, errors.New("could not open authorization in the system browser")
	}
	select {
	case <-ctx.Done():
		return Profile{}, ctx.Err()
	case <-errCh:
		return Profile{}, errors.New("OAuth callback listener stopped")
	case q := <-result:
		return attempt.Exchange(ctx, q, verify)
	}
}

func callbackHandler(host, state string, result chan<- url.Values) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Host != host || r.Method != http.MethodGet || r.URL.Path != "/auth/callback" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		if len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("Invalid authorization state."))
			return
		}
		select {
		case result <- q:
			_, _ = w.Write([]byte("Authorization callback received. Return to Codex Web Lite to check the result."))
		case <-r.Context().Done():
			return
		default:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte("Callback already received."))
		}
	})
}

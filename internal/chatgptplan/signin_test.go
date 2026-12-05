package chatgptplan

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestSignInRecoversInvalidGrantWithSameIssuedClient(t *testing.T) {
	const issued = "oaiapp_fixture"
	for _, tc := range []struct {
		name, secondError string
		saved             Registration
	}{
		{name: "first registration"},
		{name: "saved registration", saved: Registration{ClientID: issued, Subject: "fixture-subject"}},
		{name: "second grant rejection stops", secondError: "invalid_grant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			forms := make(chan url.Values, 2)
			tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Error("invalid code exchange form")
					w.WriteHeader(400)
					return
				}
				n := requests.Add(1)
				if n <= 2 {
					forms <- r.PostForm
				}
				if n == 1 || tc.secondError != "" {
					w.WriteHeader(400)
					_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"Authorization code already used"}`)
					return
				}
				_, _ = io.WriteString(w, `{"token_type":"Bearer","expires_in":3600,"access_token":"fixture-access","refresh_token":"fixture-refresh","id_token":"fixture-id","scope":"chatgpt.tokens.use.direct"}`)
			}))
			defer tokens.Close()

			var authorizations []url.Values
			browser := &http.Client{Timeout: 3 * time.Second}
			defer browser.CloseIdleConnections()
			openBrowser := func(target string) error {
				u, err := url.Parse(target)
				if err != nil {
					return errors.New("invalid authorization URL")
				}
				q := u.Query()
				authorizations = append(authorizations, q)
				callback, err := url.Parse(q.Get("redirect_uri"))
				if err != nil {
					return errors.New("invalid callback URL")
				}
				values := url.Values{"state": {q.Get("state")}, "code": {"code-" + q.Get("state")}}
				if q.Get("client_id") == InitialClient {
					values.Set("client_id", issued)
				}
				callback.RawQuery = values.Encode()
				res, err := browser.Get(callback.String())
				if err != nil {
					return errors.New("callback request failed")
				}
				defer res.Body.Close()
				if res.StatusCode != 200 || res.Request.URL.Path != callbackReceivedPath || res.Request.URL.RawQuery != "" {
					return errors.New("callback did not reach its clean landing page")
				}
				return nil
			}
			verify := func(_ context.Context, id, client, nonce string) (Identity, error) {
				if id != "fixture-id" || client != issued || nonce != authorizations[1].Get("nonce") {
					return Identity{}, errors.New("unexpected OIDC parameters after recovery")
				}
				return Identity{Subject: "fixture-subject"}, nil
			}
			exchange := func(a *Attempt, ctx context.Context, values url.Values, verify VerifyIdentity) (Profile, error) {
				return a.exchange(ctx, values, verify, tokens.URL, tokens.Client())
			}
			reg := tc.saved
			reg.HostID = "stable-fixture-host"
			profile, err := signInWithHints(t.Context(), reg, "", "", openBrowser, verify, exchange)
			if tc.secondError == "" {
				if err != nil || profile.Registration.ClientID != issued || !profile.PlanEnabled() {
					t.Fatalf("sign-in did not recover: %v", err)
				}
			} else {
				var failure *TokenExchangeError
				if !errors.As(err, &failure) || failure.Kind != tc.secondError || failure.Reason != "used_code" || profile.Grant.AccessToken != "" {
					t.Fatal("a repeated rejection must stop without activating a grant")
				}
			}
			if len(authorizations) != 2 || requests.Load() != 2 {
				t.Fatal("expected two separate authorization and code exchange requests")
			}
			firstClient := reg.ClientID
			if firstClient == "" {
				firstClient = InitialClient
			}
			if authorizations[0].Get("client_id") != firstClient || authorizations[1].Get("client_id") != issued {
				t.Fatal("retry did not retain the issued client ID")
			}
			for _, name := range []string{"state", "nonce", "code_challenge"} {
				if authorizations[0].Get(name) == authorizations[1].Get(name) {
					t.Fatalf("retry reused %s", name)
				}
			}
			for _, q := range authorizations {
				form := <-forms
				digest := sha256.Sum256([]byte(form.Get("code_verifier")))
				if form.Get("client_id") != issued || form.Get("redirect_uri") != q.Get("redirect_uri") ||
					form.Get("code") != "code-"+q.Get("state") || q.Get("ext_agent_host_id") != reg.HostID ||
					q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(digest[:]) {
					t.Fatal("code exchange was not bound to its own authorization attempt")
				}
			}
		})
	}
}

func TestCallbackHandler(t *testing.T) {
	out := make(chan url.Values, 1)
	landing := make(chan struct{}, 1)
	h := callbackHandler("127.0.0.1:1234", "abc", out, landing)
	for _, tc := range []struct {
		u    string
		want int
	}{
		{"http://localhost:1234/auth/callback?state=abc", 404},
		{"http://127.0.0.1:1234/wrong?state=abc", 404},
		{"http://127.0.0.1:1234/auth/received", 404},
		{"http://127.0.0.1:1234/auth/callback?state=bad", 400},
		{"http://127.0.0.1:1234/auth/callback?state=abc&state=bad", 400},
		{"http://127.0.0.1:1234/auth/callback?state=abc&code=canary", 303},
		{"http://127.0.0.1:1234/auth/received", 200},
		{"http://127.0.0.1:1234/auth/callback?state=abc&code=again", 409},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", tc.u, nil))
		if w.Code != tc.want {
			t.Fatalf("got %d want %d", w.Code, tc.want)
		}
		if w.Code == 303 && w.Header().Get("Location") != callbackReceivedPath {
			t.Fatal("callback did not redirect to the URL without OAuth parameters")
		}
	}
	q := <-out
	if q.Get("code") != "canary" {
		t.Fatal("wrong callback")
	}
	if len(landing) != 1 {
		t.Fatal("clean landing was not served")
	}
	// Draining the result during exchange must not allow a replay to queue.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:1234/auth/callback?state=abc&code=again", nil))
	if w.Code != 409 || len(out) != 0 {
		t.Fatal("OAuth callback was accepted twice")
	}
}

func TestCallbackSecurityHeaders(t *testing.T) {
	h := callbackHandler("127.0.0.1:1234", "abc", make(chan url.Values, 1), make(chan struct{}, 1))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:1234/auth/callback?state=abc&code=x", nil))
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing callback security headers")
	}
}

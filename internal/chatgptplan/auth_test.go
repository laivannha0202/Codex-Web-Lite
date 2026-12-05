package chatgptplan

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTokenExchangeDiagnosticsRedactProviderContent(t *testing.T) {
	const privateValue = "private-response-content"
	for _, tc := range []struct {
		name, body, want string
		status           int
		challenge        bool
	}{
		{name: "standard OAuth error", body: `{"error":"invalid_grant","error_description":"` + privateValue + `"}`, status: 400, want: "invalid_grant"},
		{name: "unknown provider value", body: `{"error":"` + privateValue + `"}`, status: 400, want: "http_error"},
		{name: "challenge", body: privateValue, status: 403, challenge: true, want: "http_challenge"},
		{name: "successful status with malformed JSON", body: privateValue, status: 200, want: "invalid_json"},
		{name: "expiry out of bounds", body: `{"access_token":"` + privateValue + `","token_type":"Bearer","expires_in":0}`, status: 200, want: "invalid_expiry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.challenge {
					w.Header().Set("Cf-Mitigated", "challenge")
				}
				w.Header().Set("X-Request-Id", privateValue)
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer s.Close()
			_, err := exchangeToken(t.Context(), s.Client(), s.URL, url.Values{"grant_type": {"authorization_code"}})
			var failure *TokenExchangeError
			if !errors.As(err, &failure) || failure.Status != tc.status || failure.Kind != tc.want || strings.Contains(err.Error(), privateValue) {
				t.Fatal("probe did not receive the expected redacted token error")
			}
		})
	}
}

func TestAuthExchange(t *testing.T) {
	host, err := NewHostID()
	if err != nil {
		t.Fatal(err)
	}
	a, u, err := Begin(Registration{HostID: host}, "http://127.0.0.1:1455/auth/callback")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	h := sha256.Sum256([]byte(a.verifier))
	if q.Get("client_id") != InitialClient || q.Get("agent_name_hint") != "Codex Web Lite" || q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(h[:]) || q.Get("state") == "" || q.Get("nonce") == "" {
		t.Fatal("invalid auth URL")
	}
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = r.ParseForm()
		if r.Form.Get("client_id") != "oaiapp_test" || r.Form.Get("code_verifier") != a.verifier || r.Form.Get("redirect_uri") != a.redirect || r.Form.Get("resource") != API {
			t.Error("invalid exchange form")
		}
		fmt.Fprint(w, `{"access_token":"token","refresh_token":"refresh","id_token":"id","scope":"chatgpt.tokens.use.direct","token_type":"Bearer","expires_in":3600}`)
	}))
	defer s.Close()
	verify := func(_ context.Context, id, c, n string) (Identity, error) {
		if id != "id" || c != "oaiapp_test" || n != a.nonce {
			t.Error("wrong verifier params")
		}
		return Identity{Subject: "sub"}, nil
	}
	bad := url.Values{"state": {"bad"}, "code": {"code"}, "client_id": {"oaiapp_test"}}
	if _, err = a.exchange(context.Background(), bad, verify, s.URL, s.Client()); err == nil || calls != 0 {
		t.Fatal("bad state accepted")
	}
	bad.Set("state", a.state)
	p, err := a.exchange(context.Background(), bad, verify, s.URL, s.Client())
	if err != nil || p.Registration.ClientID != "oaiapp_test" || p.Grant.AccessToken != "token" || p.Identity.Subject != "sub" || calls != 1 {
		t.Fatalf("exchange failed: %v", err)
	}
	if _, err = a.exchange(context.Background(), bad, verify, s.URL, s.Client()); err == nil || calls != 1 {
		t.Fatal("replay accepted")
	}
}

func TestRejectMissingVerifierOrClient(t *testing.T) {
	for _, ret := range []string{"", "dynamic_agent_client", "different"} {
		reg := Registration{HostID: "host"}
		if ret == "different" {
			reg.ClientID = "oaiapp_original"
			reg.Subject = "original"
		}
		a, _, err := Begin(reg, "http://127.0.0.1:1455/auth/callback")
		if err != nil {
			t.Fatal(err)
		}
		v := url.Values{"state": {a.state}, "code": {"x"}, "client_id": {ret}}
		if _, err = a.Exchange(context.Background(), v, nil); err == nil {
			t.Fatal("invalid exchange accepted")
		}
	}
	for _, redirect := range []string{
		"http://localhost:1455/auth/callback",
		"http://0.0.0.0:1455/auth/callback",
		"https://127.0.0.1:1455/auth/callback",
		"http://127.0.0.1:1455/other",
	} {
		if _, _, err := Begin(Registration{HostID: "host"}, redirect); err == nil {
			t.Fatal("invalid redirect accepted")
		}
	}
}

func TestRefresh(t *testing.T) {
	old := Profile{
		Registration: Registration{HostID: "host", ClientID: "oaiapp_test", Subject: "sub"},
		Identity:     Identity{Subject: "sub"},
		Grant:        grant(),
		RefreshToken: "old",
		IDToken:      "id",
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("client_id") != "oaiapp_test" || r.Form.Get("refresh_token") != "old" || r.Form.Get("scope") != "" {
			t.Error("invalid refresh")
		}
		fmt.Fprint(w, `{"access_token":"new","refresh_token":"replacement","scope":"chatgpt.tokens.use.direct","token_type":"Bearer","expires_in":3600}`)
	}))
	defer s.Close()
	p, err := refresh(context.Background(), old, s.URL, s.Client())
	if err != nil || p.Grant.AccessToken != "new" || p.RefreshToken != "replacement" || p.Identity.Subject != "sub" || old.RefreshToken != "old" {
		t.Fatalf("refresh failed: %v", err)
	}
}

func TestRefreshKeepsScopeAndTokenWhenOmitted(t *testing.T) {
	old := Profile{
		Registration: Registration{HostID: "host", ClientID: "oaiapp_test", Subject: "sub"},
		Identity:     Identity{Subject: "sub"},
		Grant:        Grant{AccessToken: "old", Scope: DirectScope, ExpiresAt: time.Now().Add(time.Hour)},
		RefreshToken: "old-refresh",
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"new","token_type":"Bearer","expires_in":3600}`)
	}))
	defer s.Close()
	p, err := refresh(context.Background(), old, s.URL, s.Client())
	if err != nil {
		t.Fatal(err)
	}
	if p.Grant.Scope != DirectScope || !p.PlanEnabled() {
		t.Fatalf("refresh dropped the authorized scope: %+v", p.Grant)
	}
	if p.RefreshToken != "old-refresh" {
		t.Fatalf("refresh dropped the still-valid refresh token: %q", p.RefreshToken)
	}
	if p.Grant.AccessToken != "new" {
		t.Fatalf("refresh did not replace the access token")
	}
}

func TestClientBindingAndIdentity(t *testing.T) {
	for _, tc := range []struct {
		callbackID, subject string
		wantCalls           int
	}{{"different", "original", 0}, {"oaiapp_original", "changed", 1}} {
		a, _, err := Begin(Registration{HostID: "host", ClientID: "oaiapp_original", Subject: "original"}, "http://127.0.0.1:1455/auth/callback")
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			fmt.Fprint(w, `{"access_token":"token","refresh_token":"refresh","id_token":"id","scope":"chatgpt.tokens.use.direct","token_type":"Bearer","expires_in":3600}`)
		}))
		_, err = a.exchange(context.Background(), url.Values{"state": {a.state}, "code": {"code"}, "client_id": {tc.callbackID}}, func(context.Context, string, string, string) (Identity, error) {
			return Identity{Subject: tc.subject}, nil
		}, s.URL, s.Client())
		s.Close()
		if err == nil || calls != tc.wantCalls {
			t.Fatalf("binding not enforced: %v calls=%d", err, calls)
		}
	}
}

func TestExchangeKeepsIdentityWithoutPlanScope(t *testing.T) {
	a, _, err := Begin(Registration{HostID: "host"}, "http://127.0.0.1:1455/auth/callback")
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"token","refresh_token":"refresh","id_token":"id","scope":"openid email","token_type":"Bearer","expires_in":3600}`)
	}))
	defer s.Close()
	p, err := a.exchange(context.Background(), url.Values{"state": {a.state}, "code": {"code"}, "client_id": {"oaiapp_x"}}, func(context.Context, string, string, string) (Identity, error) {
		return Identity{Subject: "sub"}, nil
	}, s.URL, s.Client())
	if err != nil || p.PlanEnabled() || p.Grant.Check() == nil {
		t.Fatalf("identity-only sign-in should be retained but disabled: %v", err)
	}
}

func TestBeginHintsOnlyOnReauth(t *testing.T) {
	a, raw, err := BeginWithHints(Registration{HostID: "host", ClientID: "oaiapp_x", Subject: "sub"}, "http://127.0.0.1:1455/auth/callback", "id-token-hint", "user@example.com")
	if err != nil || a == nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	if q.Get("id_token_hint") != "id-token-hint" || q.Get("login_hint") != "user@example.com" || q.Get("agent_name_hint") != "" {
		t.Fatalf("reauth hints missing: %v", q)
	}
	_, raw, err = Begin(Registration{HostID: "host"}, "http://127.0.0.1:1455/auth/callback")
	if err != nil {
		t.Fatal(err)
	}
	u, _ = url.Parse(raw)
	if u.Query().Get("id_token_hint") != "" || u.Query().Get("agent_name_hint") != "Codex Web Lite" {
		t.Fatal("initial registration must not carry a hint")
	}
}

package auth_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/auth"
	"github.com/laivannha0202/codex-web-lite/internal/config"
)

const testKID = "test-key-1"

var (
	keyOnce sync.Once
	testKey *rsa.PrivateKey
	jwksSrv *httptest.Server
)

// jwks serves one RSA public key and points verification at it.
func jwks(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	keyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		testKey = k
		jwksSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]string{{
					"kid": testKID,
					"kty": "RSA",
					"n":   base64.RawURLEncoding.EncodeToString(testKey.PublicKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1}),
				}},
			})
		}))
		auth.JWKSURLOverride = jwksSrv.URL
	})
	return testKey
}

type idClaims struct {
	sub, aud, nonce, iss string
	exp                  int64
}

func signIDToken(t *testing.T, key *rsa.PrivateKey, c idClaims) string {
	t.Helper()
	if c.iss == "" {
		c.iss = auth.Issuer
	}
	hdr := map[string]string{"alg": "RS256", "kid": testKID, "typ": "JWT"}
	claims := map[string]any{
		"iss":   c.iss,
		"sub":   c.sub,
		"aud":   c.aud,
		"exp":   c.exp,
		"iat":   time.Now().Add(-time.Minute).Unix(),
		"email": "person@example.com",
		"https://api.openai.com/auth": map[string]string{
			"chatgpt_account_id": "acct-123",
			"chatgpt_plan_type":  "plus",
		},
	}
	if c.nonce != "" {
		claims["nonce"] = c.nonce
	}
	enc := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signing := enc(hdr) + "." + enc(claims)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestVerifyIDTokenAcceptsValidToken(t *testing.T) {
	key := jwks(t)
	tok := signIDToken(t, key, idClaims{sub: "sub-1", aud: "oaiapp_client", nonce: "n-1", exp: time.Now().Add(time.Hour).Unix()})
	claims, err := auth.VerifyIDToken(context.Background(), nil, tok, "oaiapp_client", "n-1")
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if claims.Subject != "sub-1" || claims.AccountID != "acct-123" || claims.PlanType != "plus" {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestVerifyIDTokenRejectsBadClaims(t *testing.T) {
	key := jwks(t)
	valid := time.Now().Add(time.Hour).Unix()
	cases := map[string]struct {
		tok      string
		audience string
		nonce    string
	}{
		"expired":        {signIDToken(t, key, idClaims{sub: "s", aud: "c", exp: time.Now().Add(-10 * time.Minute).Unix()}), "c", ""},
		"wrong aud":      {signIDToken(t, key, idClaims{sub: "s", aud: "other", exp: valid}), "c", ""},
		"nonce mismatch": {signIDToken(t, key, idClaims{sub: "s", aud: "c", nonce: "n-a", exp: valid}), "c", "n-b"},
		"wrong issuer":   {signIDToken(t, key, idClaims{sub: "s", aud: "c", iss: "https://evil", exp: valid}), "c", ""},
		"not a jws":      {"not.a.jwt.really", "c", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := auth.VerifyIDToken(context.Background(), nil, c.tok, c.audience, c.nonce); err == nil {
				t.Fatal("token accepted")
			}
		})
	}
}

func TestVerifyIDTokenRejectsForgedSignature(t *testing.T) {
	key := jwks(t)
	tok := signIDToken(t, key, idClaims{sub: "s", aud: "c", exp: time.Now().Add(time.Hour).Unix()})
	parts := strings.Split(tok, ".")
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"x","sub":"attacker","aud":"c","exp":9999999999}`))
	if _, err := auth.VerifyIDToken(context.Background(), nil, strings.Join(parts, "."), "c", ""); err == nil {
		t.Fatal("forged payload accepted")
	}
}

func TestVerifyIDTokenRejectsUnsupportedAlg(t *testing.T) {
	none := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"x"}`)) + "."
	if _, err := auth.VerifyIDToken(context.Background(), nil, none, "c", ""); err == nil {
		t.Fatal("alg=none accepted")
	}
}

// tokenServer stands in for the token endpoint and records the last form.
func tokenServer(t *testing.T, resp func(form url.Values) (int, string)) (*url.Values, func()) {
	t.Helper()
	var mu sync.Mutex
	var last url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		mu.Lock()
		last = form
		mu.Unlock()
		code, payload := resp(form)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		io.WriteString(w, payload)
	}))
	prev := auth.TokenEndpoint
	auth.TokenEndpoint = srv.URL
	return &last, func() { auth.TokenEndpoint = prev; srv.Close() }
}

func TestRefreshRotatesBothTokens(t *testing.T) {
	key := jwks(t)
	newID := signIDToken(t, key, idClaims{sub: "sub-1", aud: "oaiapp_client", exp: time.Now().Add(time.Hour).Unix()})
	form, done := tokenServer(t, func(form url.Values) (int, string) {
		return 200, `{"access_token":"new-access","refresh_token":"new-refresh","id_token":"` + newID + `","token_type":"Bearer","expires_in":3600,"scope":"openid resource.invoke chatgpt.tokens.use.direct"}`
	})
	defer done()

	prof := &config.Profile{ID: "work", Subject: "sub-1", ClientID: "oaiapp_client", RefreshToken: "old-refresh"}
	if err := auth.Refresh(context.Background(), prof); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "old-refresh" ||
		form.Get("client_id") != "oaiapp_client" || form.Get("resource") != auth.Resource {
		t.Fatalf("refresh form = %v", *form)
	}
	if form.Get("scope") != "" {
		t.Fatal("refresh must not narrow the granted scope")
	}
	if prof.AccessToken != "new-access" || prof.RefreshToken != "new-refresh" {
		t.Fatalf("tokens not rotated: %+v", prof)
	}
	if prof.PlanUsageGrant != "granted" || !prof.HasPlanScope() {
		t.Fatalf("plan grant = %q scopes=%v", prof.PlanUsageGrant, prof.Scopes)
	}
	if prof.AccessExpiry <= time.Now().Unix() {
		t.Fatalf("expiry not set: %d", prof.AccessExpiry)
	}
}

func TestRefreshReportsRevokedGrant(t *testing.T) {
	_, done := tokenServer(t, func(url.Values) (int, string) {
		return 400, `{"error":"invalid_grant","description":"refresh token has been revoked"}`
	})
	defer done()
	prof := &config.Profile{ID: "work", ClientID: "oaiapp_client", RefreshToken: "dead"}
	err := auth.Refresh(context.Background(), prof)
	if err == nil {
		t.Fatal("revoked refresh token accepted")
	}
	if !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("error lost the OAuth code: %v", err)
	}
}

func TestRefreshRefusesIdentitySwap(t *testing.T) {
	key := jwks(t)
	otherID := signIDToken(t, key, idClaims{sub: "someone-else", aud: "oaiapp_client", exp: time.Now().Add(time.Hour).Unix()})
	_, done := tokenServer(t, func(url.Values) (int, string) {
		return 200, `{"access_token":"a","refresh_token":"r","id_token":"` + otherID + `","expires_in":3600}`
	})
	defer done()
	prof := &config.Profile{ID: "work", Subject: "sub-1", ClientID: "oaiapp_client", RefreshToken: "r"}
	if err := auth.Refresh(context.Background(), prof); err == nil {
		t.Fatal("refresh adopted a different account")
	}
	if prof.AccessToken == "a" {
		t.Fatal("credentials overwritten before identity check")
	}
}

func TestRefreshRequiresRefreshToken(t *testing.T) {
	if err := auth.Refresh(context.Background(), &config.Profile{ClientID: "c"}); err == nil {
		t.Fatal("refresh without a refresh token succeeded")
	}
}
func TestAuthorizeURLShape(t *testing.T) {
	f, err := auth.NewFlow()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(f.AuthorizeURL("urn:uuid:11111111-2222-4333-8444-555555555555", nil))
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme+"://"+u.Host+u.Path != auth.AuthorizeURL {
		t.Fatalf("authorize endpoint = %s", u)
	}
	q := u.Query()
	want := map[string]string{
		"client_id":             auth.DynamicClientID,
		"agent_name_hint":       auth.AppName,
		"ext_agent_host_id":     "urn:uuid:11111111-2222-4333-8444-555555555555",
		"response_type":         "code",
		"redirect_uri":          f.RedirectURI(),
		"resource":              auth.Resource,
		"code_challenge_method": "S256",
		"state":                 q.Get("state"),
		"nonce":                 q.Get("nonce"),
		"code_challenge":        f.Challenge(),
	}
	for k, v := range want {
		if q.Get(k) != v {
			t.Fatalf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
	for _, scope := range []string{"openid", "profile", "email", "offline_access", "resource.invoke", auth.PlanScope} {
		if !strings.Contains(q.Get("scope"), scope) {
			t.Fatalf("scope missing %q: %q", scope, q.Get("scope"))
		}
	}
	if q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("nonce") == "" {
		t.Fatal("PKCE/state/nonce not generated")
	}
	if strings.Contains(f.RedirectURI(), "0.0.0.0") || !strings.HasPrefix(f.RedirectURI(), "http://127.0.0.1:") {
		t.Fatalf("redirect is not loopback-only: %s", f.RedirectURI())
	}
}

func TestAuthorizeURLForExistingRegistration(t *testing.T) {
	f, err := auth.NewFlow()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(f.AuthorizeURL("urn:uuid:x", &config.Profile{ClientID: "oaiapp_saved", IDToken: "saved-id-token"}))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != "oaiapp_saved" || q.Get("id_token_hint") != "saved-id-token" {
		t.Fatalf("reauthorization params = %v", q)
	}
	if q.Get("agent_name_hint") != "" {
		t.Fatal("existing registration must not re-hint the agent name")
	}
}

func TestHostIDIsStableAndOpaque(t *testing.T) {
	path := t.TempDir() + "/host.json"
	first, err := auth.HostID(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := auth.HostID(path)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("host id changed: %s -> %s", first, second)
	}
	if !strings.HasPrefix(first, "urn:uuid:") || len(first) != len("urn:uuid:")+36 {
		t.Fatalf("host id format = %s", first)
	}
}

func TestLoginRejectsStateMismatch(t *testing.T) {
	// Drive the flow against the real loopback listener: the callback carries a
	// different state than the attempt, so Login must abort before any exchange.
	_, done := tokenServer(t, func(url.Values) (int, string) {
		t.Error("token endpoint called after a state mismatch")
		return 500, `{}`
	})
	defer done()

	f, err := auth.NewFlow()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var gotErr error
	hooks := auth.Hooks{
		Waiting: func(redirect string) {
			go func() {
				resp, err := http.Get(redirect + "?state=wrong&code=abc")
				if err == nil {
					resp.Body.Close()
				}
			}()
		},
		BrowserURL: func(string) error { return nil },
	}
	_, gotErr = f.Login(ctx, "urn:uuid:x", nil, hooks)
	if gotErr == nil || !strings.Contains(gotErr.Error(), "state") {
		t.Fatalf("state mismatch not reported: %v", gotErr)
	}
}

func TestLoginRejectsAccessDenied(t *testing.T) {
	_, done := tokenServer(t, func(url.Values) (int, string) {
		t.Error("token endpoint called on denial")
		return 500, `{}`
	})
	defer done()
	f, err := auth.NewFlow()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hooks := auth.Hooks{
		Waiting: func(redirect string) {
			go func() {
				resp, err := http.Get(redirect + "?error=access_denied&state=" + stateOf(f))
				if err == nil {
					resp.Body.Close()
				}
			}()
		},
		BrowserURL: func(string) error { return nil },
	}
	_, gotErr := f.Login(ctx, "urn:uuid:x", nil, hooks)
	if gotErr != auth.ErrAccessDenied {
		t.Fatalf("denial error = %v", gotErr)
	}
}

// stateOf recovers the attempt state from the authorization URL, which is the
// only place the flow exposes it.
func stateOf(f *auth.Flow) string {
	u, err := url.Parse(f.AuthorizeURL("urn:uuid:x", nil))
	if err != nil {
		return ""
	}
	return u.Query().Get("state")
}

func TestLoginExchangeAndProfile(t *testing.T) {
	key := jwks(t)
	f, err := auth.NewFlow()
	if err != nil {
		t.Fatal(err)
	}
	nonce := nonceOf(f)
	idToken := signIDToken(t, key, idClaims{sub: "sub-9", aud: "oaiapp_issued", nonce: nonce, exp: time.Now().Add(time.Hour).Unix()})
	form, done := tokenServer(t, func(form url.Values) (int, string) {
		return 200, `{"access_token":"access-9","refresh_token":"refresh-9","id_token":"` + idToken + `","token_type":"Bearer","expires_in":3600,"scope":"openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"}`
	})
	defer done()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hooks := auth.Hooks{
		Waiting: func(redirect string) {
			go func() {
				resp, err := http.Get(redirect + "?code=auth-code&state=" + stateOf(f) + "&client_id=oaiapp_issued")
				if err == nil {
					resp.Body.Close()
				}
			}()
		},
		BrowserURL: func(string) error { return nil },
	}
	res, err := f.Login(ctx, "urn:uuid:x", nil, hooks)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if form.Get("grant_type") != "authorization_code" || form.Get("code") != "auth-code" ||
		form.Get("client_id") != "oaiapp_issued" || form.Get("code_verifier") == "" ||
		form.Get("resource") != auth.Resource || form.Get("redirect_uri") != f.RedirectURI() {
		t.Fatalf("exchange form = %v", *form)
	}
	p := res.Profile
	if p.ClientID != "oaiapp_issued" || p.Subject != "sub-9" || p.AccountID != "acct-123" {
		t.Fatalf("profile = %+v", p)
	}
	if p.HostID != "urn:uuid:x" || p.PlanUsageGrant != "granted" {
		t.Fatalf("profile = %+v", p)
	}
	if !p.HasPlanScope() || p.RefreshToken != "refresh-9" || p.AccessToken != "access-9" {
		t.Fatalf("credentials not stored: %+v", p)
	}
}

// nonceOf recovers the attempt nonce from the authorization URL.
func nonceOf(f *auth.Flow) string {
	u, err := url.Parse(f.AuthorizeURL("urn:uuid:x", nil))
	if err != nil {
		return ""
	}
	return u.Query().Get("nonce")
}

func TestLoginWithoutIssuedClientIDIsRejected(t *testing.T) {
	_, done := tokenServer(t, func(url.Values) (int, string) {
		t.Error("exchange attempted without an issued client id")
		return 500, `{}`
	})
	defer done()
	f, err := auth.NewFlow()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hooks := auth.Hooks{
		Waiting: func(redirect string) {
			go func() {
				resp, err := http.Get(redirect + "?code=c&state=" + stateOf(f))
				if err == nil {
					resp.Body.Close()
				}
			}()
		},
		BrowserURL: func(string) error { return nil },
	}
	if _, err := f.Login(ctx, "urn:uuid:x", nil, hooks); err == nil {
		t.Fatal("login accepted a callback with no issued client_id")
	}
}

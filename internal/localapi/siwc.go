package localapi

// SIWC — Sign in with ChatGPT, plan usage. This is the one reasoning source
// this provider forwards to: the operator's own ChatGPT account, through the
// public OAuth + Responses interface OpenAI documents
// (developers.openai.com/siwc). No API key, no token extraction, no browser
// automation, no second model behind the user's back.
//
// The credential lives in the OS keystore as one JSON record. It is never
// logged, never written to settings, and never leaves this machine except as a
// Bearer header to the documented endpoints.

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// Endpoints are variables so a test can stand them up on httptest.
var (
	AuthBase = "https://auth.openai.com"
	APIBase  = "https://api.openai.com/v1"
)

const (
	clientIDNew = "dynamic_agent_client"
	// AgentName is what the consent screen shows; it is display metadata.
	AgentName = "Codex Web Lite"
	// Resource and Scope are the plan-usage grant this tool asks for.
	Resource = "https://api.openai.com/v1"
	Scope    = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	// LoginTimeout bounds one interactive sign-in.
	LoginTimeout = 5 * time.Minute
)

// ActivationScope is the scope that actually permits plan inference; without
// it a token is identity-only and every request must fail.
const ActivationScope = "chatgpt.tokens.use.direct"

const (
	credName = "siwc-account"
	hostName = "siwc-host-id"
)

// creds is the stored record: the documented credential file, kept encrypted.
type creds struct {
	Email      string    `json:"email,omitempty"`
	Subject    string    `json:"subject,omitempty"`
	ClientID   string    `json:"client_id"`
	HostID     string    `json:"ext_agent_host_id,omitempty"`
	IDToken    string    `json:"id_token,omitempty"`
	Access     string    `json:"access_token"`
	Refresh    string    `json:"refresh_token,omitempty"`
	Expiry     time.Time `json:"expiry"`
	Scopes     []string  `json:"scopes,omitempty"`
	Plan       string    `json:"plan,omitempty"`
	Authorized bool      `json:"authorized"` // ActivationScope was granted
}

// Account is the public, secret-free view of the signed-in account.
type Account struct {
	Email  string    `json:"email,omitempty"`
	Plan   string    `json:"plan,omitempty"`
	Expiry time.Time `json:"expiry"`
	Scopes []string  `json:"scopes,omitempty"`
}

// View hides every token.
func (c creds) View() Account {
	return Account{Email: c.Email, Plan: c.Plan, Expiry: c.Expiry, Scopes: c.Scopes}
}

func loadCreds(store *secret.Store) (*creds, error) {
	raw, err := store.Get(credName)
	if err != nil {
		return nil, err
	}
	var c creds
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return nil, fmt.Errorf("localapi: the saved ChatGPT credential is unreadable: %w", err)
	}
	return &c, nil
}

func saveCreds(store *secret.Store, c *creds) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return store.Set(credName, string(b))
}

// AccountOf returns the signed-in account without contacting the network.
func AccountOf(store *secret.Store) (*Account, error) {
	c, err := loadCreds(store)
	if err != nil {
		return nil, err
	}
	a := c.View()
	return &a, nil
}

// SignOut forgets the credential, registration included, so the next sign-in
// presents itself as a new agent. The consent screen asks again.
func SignOut(store *secret.Store) error { return store.Delete(credName) }

// hostID returns this installation's stable agent-host identifier, creating it
// once. The docs require the same value for every sign-in from this host.
func hostID(store *secret.Store) (string, error) {
	if v, err := store.Get(hostName); err == nil && len(v) == 36 {
		return v, nil
	} else if err != nil && !errors.Is(err, secret.ErrNotFound) {
		return "", err
	}
	v := uuid()
	if err := store.Set(hostName, v); err != nil {
		return "", err
	}
	return v, nil
}

func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func randomStr(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b64(b)
}

// Login runs the documented interactive sign-in: loopback callback, PKCE,
// state and nonce, then a code exchange whose ID token is verified against the
// published JWKS before anything is stored. open is the browser opener; the
// operator sees and approves the consent screen themselves.
func Login(ctx context.Context, store *secret.Store, open func(string) error) (*Account, error) {
	host, err := hostID(store)
	if err != nil {
		return nil, err
	}
	verifier := randomStr(48)
	sum := sha256.Sum256([]byte(verifier))
	challenge := b64(sum[:])
	state, nonce := randomStr(24), randomStr(24)

	ln, err := net.Listen("tcp", "127.0.0.1:1455")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return nil, fmt.Errorf("localapi: open the loopback callback listener: %w", err)
	}
	defer ln.Close()
	redirect := "http://" + ln.Addr().String() + "/auth/callback"

	// A registration already stored for this host is reused: the docs make
	// `dynamic_agent_client` a first-time entrypoint only, and re-registering
	// would bind a second client for the same host.
	var saved *creds
	if c, err := loadCreds(store); err == nil && c.ClientID != "" && c.ClientID != clientIDNew {
		saved = c
	}
	q := url.Values{
		"client_id":         {clientIDNew},
		"ext_agent_host_id": {host}, "response_type": {"code"},
		"redirect_uri": {redirect}, "scope": {Scope}, "resource": {Resource},
		"state": {state}, "nonce": {nonce},
		"code_challenge_method": {"S256"}, "code_challenge": {challenge},
	}
	if saved != nil {
		q.Set("client_id", saved.ClientID)
		if saved.IDToken != "" {
			q.Set("id_token_hint", saved.IDToken)
		}
		if saved.Email != "" {
			q.Set("login_hint", saved.Email)
		}
	} else {
		q.Set("agent_name_hint", AgentName)
	}
	authURL := AuthBase + "/api/accounts/authorize?" + q.Encode()

	type result struct {
		code, clientID, errText string
	}
	got := make(chan result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		v := r.URL.Query()
		res := result{code: v.Get("code"), clientID: v.Get("client_id"), errText: v.Get("error")}
		switch {
		case v.Get("state") != state:
			res = result{errText: "the callback state did not match this sign-in attempt"}
		case res.errText != "":
			res.errText = "authorization was not granted: " + res.errText
		case res.code == "":
			res.errText = "the callback carried no authorization code"
		}
		select {
		case got <- res:
		default:
		}
		fmt.Fprint(w, "<!doctype html><meta charset=utf-8><title>Codex Web Lite</title><p>Sign-in received. You can close this tab.</p>")
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
	}()

	if err := open(authURL); err != nil {
		return nil, fmt.Errorf("localapi: open the browser: %w", err)
	}
	lctx, cancel := context.WithTimeout(ctx, LoginTimeout)
	defer cancel()
	var res result
	select {
	case res = <-got:
	case <-lctx.Done():
		return nil, errors.New("localapi: sign-in did not finish; nothing was saved")
	}
	if res.errText != "" {
		return nil, errors.New(res.errText)
	}
	// A new registration issues its own client ID; a reauthorization may omit
	// it and then keeps the stored one. `dynamic_agent_client` is never saved,
	// and a callback naming a different client is refused.
	clientID := res.clientID
	switch {
	case saved != nil && res.clientID == "":
		clientID = saved.ClientID
	case clientID == "" || clientID == clientIDNew:
		return nil, errors.New("localapi: the callback carried no issued client ID, so this registration did not complete; nothing was saved")
	case saved != nil && clientID != saved.ClientID:
		return nil, errors.New("localapi: the callback named a different client than the stored registration; nothing was saved")
	}
	tok, err := exchange(lctx, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {clientID},
		"code": {res.code}, "code_verifier": {verifier},
		"redirect_uri": {redirect}, "resource": {Resource},
	})
	if err != nil {
		return nil, err
	}
	claims, err := verifyIDToken(lctx, tok.IDToken, clientID, nonce)
	if err != nil {
		return nil, err
	}
	c := tok.creds(claims)
	c.ClientID, c.HostID = clientID, host
	if !c.Authorized {
		return nil, fmt.Errorf("localapi: this account did not grant %s, so plan inference is not permitted for it; nothing was saved", ActivationScope)
	}
	if err := saveCreds(store, c); err != nil {
		return nil, err
	}
	a := c.View()
	return &a, nil
}

// tokenResponse is the documented token endpoint answer.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

func (t *tokenResponse) creds(claims map[string]any) *creds {
	scopes := strings.Fields(t.Scope)
	c := &creds{
		Access: t.AccessToken, Refresh: t.RefreshToken, IDToken: t.IDToken,
		Expiry: time.Now().Add(time.Duration(t.ExpiresIn) * time.Second),
		Scopes: scopes,
	}
	for _, s := range scopes {
		if s == ActivationScope {
			c.Authorized = true
		}
	}
	mergeClaims(c, claims)
	return c
}

// mergeClaims fills identity from verified ID-token claims.
func mergeClaims(c *creds, claims map[string]any) {
	if claims == nil {
		return
	}
	if e, _ := claims["email"].(string); e != "" {
		c.Email = e
	}
	if s, _ := claims["sub"].(string); s != "" {
		c.Subject = s
	}
	if auth, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
		if p, _ := auth["chatgpt_plan_type"].(string); p != "" {
			c.Plan = p
		}
	}
	if p, _ := claims["chatgpt_plan_type"].(string); p != "" && c.Plan == "" {
		c.Plan = p
	}
}

// exchange posts one OAuth grant to the token endpoint. No client secret: this
// is a public client, as the docs state.
func exchange(ctx context.Context, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, AuthBase+"/api/accounts/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("localapi: token exchange: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("localapi: token endpoint answered HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return nil, fmt.Errorf("localapi: unreadable token response: %w", err)
	}
	if tok.AccessToken == "" {
		return nil, errors.New("localapi: the token endpoint returned no access token")
	}
	return &tok, nil
}

// fresh returns a credential whose access token is valid now, refreshing it in
// place when it is about to expire. Refresh replaces the whole rotating record.
func fresh(ctx context.Context, store *secret.Store) (*creds, error) {
	c, err := loadCreds(store)
	if err != nil {
		if errors.Is(err, secret.ErrNotFound) {
			return nil, errors.New("no ChatGPT account is signed in: run `cwl provider login`")
		}
		return nil, err
	}
	if c.Authorized && time.Until(c.Expiry) > 60*time.Second {
		return c, nil
	}
	if !c.Authorized {
		return nil, errors.New("the saved ChatGPT account did not grant plan inference: sign in again with `cwl provider login`")
	}
	if c.Refresh == "" {
		return nil, errors.New("the ChatGPT session expired and cannot be refreshed: sign in again with `cwl provider login`")
	}
	tok, err := exchange(ctx, url.Values{
		"grant_type": {"refresh_token"}, "client_id": {c.ClientID},
		"refresh_token": {c.Refresh}, "resource": {Resource},
	})
	if err != nil {
		return nil, fmt.Errorf("%w (sign in again with `cwl provider login`)", err)
	}
	upd := tok.creds(nil)
	upd.ClientID, upd.HostID = c.ClientID, c.HostID
	upd.Email, upd.Subject, upd.Plan = c.Email, c.Subject, c.Plan
	if claims, err := verifyIDToken(ctx, tok.IDToken, c.ClientID, ""); err == nil {
		mergeClaims(upd, claims)
	}
	if err := saveCreds(store, upd); err != nil {
		return nil, err
	}
	return upd, nil
}

var jwksCache struct {
	mu   sync.Mutex
	keys map[string]*rsa.PublicKey
	at   time.Time
}

// verifyIDToken checks the ID token's RSA signature against the published
// JWKS, then its issuer, audience and (when given) nonce. It returns the
// claims. A token that fails any check is refused, never trusted.
func verifyIDToken(ctx context.Context, raw, clientID, nonce string) (map[string]any, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, errors.New("localapi: the ID token is not a signed JWT")
	}
	var head struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodeSeg(parts[0], &head); err != nil {
		return nil, err
	}
	if head.Alg != "RS256" {
		return nil, fmt.Errorf("localapi: unexpected ID token algorithm %q", head.Alg)
	}
	key, err := jwks(ctx, head.Kid)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
		return nil, fmt.Errorf("localapi: the ID token signature is not valid: %w", err)
	}
	var claims map[string]any
	if err := decodeSeg(parts[1], &claims); err != nil {
		return nil, err
	}
	if iss, _ := claims["iss"].(string); !strings.HasPrefix(iss, AuthBase) {
		return nil, fmt.Errorf("localapi: the ID token was issued by %q, not %s", iss, AuthBase)
	}
	if !audienceHas(claims["aud"], clientID) {
		return nil, errors.New("localapi: the ID token audience is not this client")
	}
	if exp, ok := claims["exp"].(float64); !ok || time.Now().After(time.Unix(int64(exp), 0)) {
		return nil, errors.New("localapi: the ID token has expired")
	}
	if nonce != "" {
		if n, _ := claims["nonce"].(string); n != nonce {
			return nil, errors.New("localapi: the ID token nonce does not match this sign-in attempt")
		}
	}
	return claims, nil
}

func decodeSeg(seg string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return fmt.Errorf("localapi: malformed token segment: %w", err)
	}
	return json.Unmarshal(b, v)
}

func audienceHas(aud any, want string) bool {
	switch a := aud.(type) {
	case string:
		return a == want
	case []any:
		for _, v := range a {
			if s, _ := v.(string); s == want {
				return true
			}
		}
	}
	return false
}

// jwks returns the signing key for kid, caching the set for an hour.
func jwks(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	jwksCache.mu.Lock()
	if k := jwksCache.keys[kid]; k != nil && time.Since(jwksCache.at) < time.Hour {
		jwksCache.mu.Unlock()
		return k, nil
	}
	jwksCache.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, AuthBase+"/.well-known/jwks.json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("localapi: fetch the signing keys: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("localapi: the signing-key endpoint answered HTTP %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&set); err != nil {
		return nil, err
	}
	// A rotated set may reuse a kid, so the cached entries are replaced rather
	// than merged: a stale key must never verify a new token.
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		nb, err1 := base64.RawURLEncoding.DecodeString(k.N)
		eb, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil {
			continue
		}
		e := new(big.Int).SetBytes(eb)
		if !e.IsInt64() || e.Int64() > 1<<31 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(e.Int64())}
	}
	// The set changes between tests, so the cache entry is refreshed for the
	// requested kid and the previous set is dropped.
	jwksCache.mu.Lock()
	jwksCache.keys, jwksCache.at = keys, time.Now()
	jwksCache.mu.Unlock()
	if k := keys[kid]; k != nil {
		return k, nil
	}
	return nil, fmt.Errorf("localapi: the signing keys carry no key %q", kid)
}

// Models lists the account's own model catalog, keeping only the entries the
// server marks for display and preserving its order. Nothing is invented and
// nothing unavailable is advertised.
func Models(ctx context.Context, token string) ([]Entry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, APIBase+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("localapi: list models: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("localapi: the model list was refused (HTTP %d); sign in again with `cwl provider login`", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("localapi: the model list answered HTTP %d: %s", resp.StatusCode, truncate(string(body), 300))
	}
	var out struct {
		Models []struct {
			Slug       string `json:"slug"`
			ID         string `json:"id"`
			Display    string `json:"display_name"`
			Visibility string `json:"visibility"`
			Context    int    `json:"context_window"`
		} `json:"models"`
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("localapi: unreadable model list: %w", err)
	}
	var entries []Entry
	seen := map[string]bool{}
	add := func(slug, display string, ctx int) {
		if slug == "" || seen[slug] || slug == AutoSlug {
			return
		}
		seen[slug] = true
		entries = append(entries, Entry{Slug: slug, Model: slug, Display: firstNonEmpty(display, slug), Backend: BackendName, Context: ctx, Vision: true})
	}
	for _, m := range out.Models {
		if m.Visibility != "" && m.Visibility != "list" {
			continue
		}
		add(firstNonEmpty(m.Slug, m.ID), m.Display, m.Context)
	}
	for _, m := range out.Data {
		add(m.ID, "", 0)
	}
	if len(entries) == 0 {
		return nil, errors.New("localapi: the account's model list carried no displayable model")
	}
	return entries, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

package chatgptplan

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const issuer = "https://auth.openai.com"
const authEndpoint = issuer + "/api/accounts/authorize"
const tokenEndpoint = issuer + "/api/accounts/oauth/token"
const initialClient = "dynamic_agent_client"
const requestedScopes = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"

// Identity must be returned by a maintained OIDC library only after validating
// signature, issuer, audience, expiry and nonce. Do not decode an unverified JWT.
type Identity struct{ Subject, Email string }
type VerifyIdentity func(ctx context.Context, idToken, issuedClientID, nonce string) (Identity, error)

// Registration belongs to one verified account/workspace and to one host.
// Keep the issued client ID after logout. The host ID is generated once per host.
type Registration struct{ HostID, ClientID, Subject string }

// Profile must be stored atomically as one record in CWL's existing protected
// vault. Never send this type to the dashboard, log or marshal into telemetry.
type Profile struct {
	Registration          Registration
	Identity              Identity
	Grant                 Grant
	IDToken, RefreshToken string
}

func randomString() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func NewHostID() (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	const hex = "0123456789abcdef"
	out := make([]byte, 0, 45)
	out = append(out, "urn:uuid:"...)
	for i, v := range b {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out = append(out, '-')
		}
		out = append(out, hex[v>>4], hex[v&15])
	}
	return string(out), nil
}

// Attempt is single-use and short-lived. Start the loopback listener before
// Begin. Keep this object in memory, never persist or log the URL or verifier.
type Attempt struct {
	reg                              Registration
	redirect, state, nonce, verifier string
	expires                          time.Time
	mu                               sync.Mutex
	consumed                         bool
}

func Begin(reg Registration, redirect string) (*Attempt, string, error) {
	u, e := url.Parse(redirect)
	if e != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Path != "/auth/callback" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, "", errors.New("callback must be http://127.0.0.1:PORT/auth/callback")
	}
	port, e := strconv.Atoi(u.Port())
	if e != nil || port < 1 || port > 65535 {
		return nil, "", errors.New("valid callback port required")
	}
	if strings.TrimSpace(reg.HostID) == "" || reg.ClientID == initialClient || (reg.ClientID != "" && reg.Subject == "") {
		return nil, "", errors.New("persisted host ID and valid registration required")
	}
	st, e := randomString()
	if e != nil {
		return nil, "", e
	}
	nonce, e := randomString()
	if e != nil {
		return nil, "", e
	}
	v, e := randomString()
	if e != nil {
		return nil, "", e
	}
	hash := sha256.Sum256([]byte(v))
	a := &Attempt{reg: reg, redirect: redirect, state: st, nonce: nonce, verifier: v, expires: time.Now().Add(10 * time.Minute)}
	q := url.Values{"client_id": {reg.ClientID}, "ext_agent_host_id": {reg.HostID}, "response_type": {"code"}, "redirect_uri": {redirect}, "scope": {requestedScopes}, "resource": {API}, "state": {st}, "nonce": {nonce}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}}
	if reg.ClientID == "" {
		q.Set("client_id", initialClient)
		q.Set("agent_name_hint", "Codex Web Lite")
	}
	return a, authEndpoint + "?" + q.Encode(), nil
}

// Exchange consumes a callback only after validating state. The adapter must
// implement VerifyIdentity with a maintained OIDC library, not trust a JWT's
// claims without verification. On any error no profile should be activated.
func (a *Attempt) Exchange(ctx context.Context, callback url.Values, verify VerifyIdentity) (Profile, error) {
	return a.exchange(ctx, callback, verify, tokenEndpoint, authHTTP())
}
func (a *Attempt) exchange(ctx context.Context, callback url.Values, verify VerifyIdentity, endpoint string, hc *http.Client) (Profile, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.consumed || !time.Now().Before(a.expires) {
		return Profile{}, errors.New("authorization attempt expired or already consumed")
	}
	if len(callback["state"]) != 1 || subtle.ConstantTimeCompare([]byte(callback.Get("state")), []byte(a.state)) != 1 {
		return Profile{}, errors.New("OAuth state mismatch")
	}
	a.consumed = true
	if callback.Get("error") != "" {
		return Profile{}, errors.New("authorization declined or failed")
	}
	if verify == nil {
		return Profile{}, errors.New("OIDC verifier required")
	}
	code := callback.Get("code")
	if len(callback["code"]) != 1 || code == "" || len(callback["client_id"]) > 1 {
		return Profile{}, errors.New("invalid OAuth callback")
	}
	issued := a.reg.ClientID
	returned := callback.Get("client_id")
	if issued == "" {
		issued = returned
		if issued == "" || issued == initialClient {
			return Profile{}, errors.New("issued client ID missing")
		}
	} else if returned != "" && returned != issued {
		return Profile{}, errors.New("OAuth client ID mismatch")
	}
	tok, err := exchangeToken(ctx, hc, endpoint, url.Values{"grant_type": {"authorization_code"}, "client_id": {issued}, "code": {code}, "code_verifier": {a.verifier}, "redirect_uri": {a.redirect}, "resource": {API}})
	if err != nil {
		return Profile{}, err
	}
	if tok.IDToken == "" {
		return Profile{}, errors.New("ID token missing")
	}
	id, err := verify(ctx, tok.IDToken, issued, a.nonce)
	if err != nil || id.Subject == "" {
		return Profile{}, errors.New("ID token verification failed")
	}
	if a.reg.Subject != "" && id.Subject != a.reg.Subject {
		return Profile{}, errors.New("OAuth account identity changed")
	}
	return Profile{Registration: Registration{a.reg.HostID, issued, id.Subject}, Identity: id, Grant: tok.grant(), IDToken: tok.IDToken, RefreshToken: tok.RefreshToken}, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}

func (t tokenResponse) grant() Grant {
	return Grant{AccessToken: t.AccessToken, Scope: t.Scope, ExpiresAt: time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)}
}
func authHTTP() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func exchangeToken(ctx context.Context, hc *http.Client, endpoint string, fields url.Values) (tokenResponse, error) {
	r, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(fields.Encode()))
	if e != nil {
		return tokenResponse{}, errors.New("could not construct OAuth request")
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, e := hc.Do(r)
	if e != nil {
		return tokenResponse{}, errors.New("OAuth transport failed")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var b struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&b)
		return tokenResponse{}, &APIError{Status: res.StatusCode, Code: safe(b.Error), RequestID: safe(res.Header.Get("x-request-id"))}
	}
	var t tokenResponse
	if e = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&t); e != nil {
		return tokenResponse{}, errors.New("invalid token response")
	}
	if !strings.EqualFold(t.TokenType, "Bearer") || t.ExpiresIn < 1 || t.ExpiresIn > 86400 || t.RefreshToken == "" {
		return tokenResponse{}, errors.New("invalid or incomplete token response")
	}
	if e = t.grant().Check(); e != nil {
		return tokenResponse{}, e
	}
	return t, nil
}

// Refresh returns a replacement record. Caller MUST serialize this operation
// across all processes for the same account and atomically save the entire new
// record before using it. Call close to expiry, not on every request. A failed
// refresh does not modify the old record. The existing verified identity is kept.
func Refresh(ctx context.Context, old Profile) (Profile, error) {
	return refresh(ctx, old, tokenEndpoint, authHTTP())
}
func refresh(ctx context.Context, old Profile, endpoint string, hc *http.Client) (Profile, error) {
	if old.Registration.ClientID == "" || old.Registration.ClientID == initialClient || old.RefreshToken == "" || old.Registration.Subject == "" || old.Identity.Subject != old.Registration.Subject {
		return Profile{}, errors.New("valid existing registration required")
	}
	t, e := exchangeToken(ctx, hc, endpoint, url.Values{"grant_type": {"refresh_token"}, "client_id": {old.Registration.ClientID}, "refresh_token": {old.RefreshToken}, "resource": {API}})
	if e != nil {
		return Profile{}, e
	}
	old.Grant = t.grant()
	old.RefreshToken = t.RefreshToken
	return old, nil
}

// Package chatgptplan implements the documented Sign in with ChatGPT
// (SIWC) plan route: OAuth with PKCE, an account-scoped model catalog, and the
// Responses endpoint reached with the user's own plan grant.
//
// It never uses a consumer ChatGPT Web session, a cookie, an API key, account
// rotation or a billing fallback. When the granted scopes do not include
// chatgpt.tokens.use.direct the sign-in is retained, but plan inference is
// reported as disabled until the user explicitly authorizes it again.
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

const (
	// Issuer is OpenAI's OAuth/OIDC issuer.
	Issuer = "https://auth.openai.com"
	// AuthorizeEndpoint and TokenEndpoint are the documented SIWC endpoints.
	AuthorizeEndpoint = Issuer + "/api/accounts/authorize"
	TokenEndpoint     = Issuer + "/api/accounts/oauth/token"
	// InitialClient is the first-time dynamic registration entrypoint. It is
	// never saved as an account's issued client ID.
	InitialClient = "dynamic_agent_client"
	// RequestedScopes is the complete documented scope set. A returned grant
	// that lacks DirectScope still produces a usable identity, but inference is
	// refused until the user authorizes plan usage.
	RequestedScopes = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
)

// ErrConsentDeclined reports an authorization the user declined in the browser.
var ErrConsentDeclined = errors.New("ChatGPT authorization was declined")

// Identity is produced only by a verifier that checked the ID token's
// signature, issuer, audience, expiry and nonce. It is not decoded directly.
type Identity struct {
	Subject string `json:"subject"`
	Email   string `json:"email,omitempty"`
}

// VerifyIdentity validates an ID token. Implementations must use a maintained
// OIDC library; a raw JWT decode is never sufficient.
type VerifyIdentity func(ctx context.Context, idToken, issuedClientID, nonce string) (Identity, error)

// Registration is the stable part of one account registration: the issued
// client ID, the verified subject and this host's opaque ID. Keep it after
// logout so a later sign-in can reuse the same client without registering a
// second time.
type Registration struct {
	HostID   string `json:"ext_agent_host_id"`
	ClientID string `json:"client_id"`
	Subject  string `json:"subject"`
}

// Profile is the complete protected credential record. It must be stored as one
// atomic record in the operating system keystore, never logged, and never sent
// to a dashboard or diagnostic endpoint.
type Profile struct {
	Registration Registration `json:"registration"`
	Identity     Identity     `json:"identity"`
	Grant        Grant        `json:"grant"`
	IDToken      string       `json:"id_token,omitempty"`
	RefreshToken string       `json:"refresh_token,omitempty"`
}

// PlanEnabled reports whether the current grant carries the scope that permits
// ChatGPT plan inference. A sign-in with identity only is still valid.
func (p Profile) PlanEnabled() bool {
	return hasDirectScope(p.Grant.Scope)
}

func hasDirectScope(scope string) bool {
	for _, s := range strings.Fields(scope) {
		if s == DirectScope {
			return true
		}
	}
	return false
}

func randomString() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// NewHostID returns this host's stable opaque identifier as a UUID URN.
func NewHostID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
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

// Attempt is one single-use, short-lived authorization attempt. Keep it in
// memory: never persist or log its URL, state, nonce or verifier.
type Attempt struct {
	reg                              Registration
	redirect, state, nonce, verifier string
	expires                          time.Time
	mu                               sync.Mutex
	consumed                         bool
}

// Begin starts a fresh authorization attempt. A registration with an issued
// client ID and subject is a reauthorization; an empty client ID is first-time
// dynamic registration.
func Begin(reg Registration, redirect string) (*Attempt, string, error) {
	return BeginWithHints(reg, redirect, "", "")
}

// BeginWithHints is Begin with the optional id_token_hint and login_hint a
// returning sign-in may send. Both are only ever placed in the authorization
// URL, which is opened in the system browser and never logged by this package.
func BeginWithHints(reg Registration, redirect, idTokenHint, loginHint string) (*Attempt, string, error) {
	return beginWithHints(reg, redirect, idTokenHint, loginHint, "")
}

func beginWithHints(reg Registration, redirect, idTokenHint, loginHint, retryClientID string) (*Attempt, string, error) {
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Path != "/auth/callback" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, "", errors.New("callback must be http://127.0.0.1:PORT/auth/callback")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, "", errors.New("valid callback port required")
	}
	if strings.TrimSpace(reg.HostID) == "" || reg.ClientID == InitialClient || (reg.ClientID != "" && reg.Subject == "") {
		return nil, "", errors.New("persisted host ID and valid registration required")
	}
	if retryClientID != "" {
		if retryClientID == InitialClient || (reg.ClientID != "" && reg.ClientID != retryClientID) {
			return nil, "", errors.New("OAuth retry client ID mismatch")
		}
		// The issued ID belongs to this sign-in until its identity is verified.
		reg.ClientID = retryClientID
	}
	st, err := randomString()
	if err != nil {
		return nil, "", err
	}
	nonce, err := randomString()
	if err != nil {
		return nil, "", err
	}
	verifier, err := randomString()
	if err != nil {
		return nil, "", err
	}
	hash := sha256.Sum256([]byte(verifier))
	a := &Attempt{reg: reg, redirect: redirect, state: st, nonce: nonce, verifier: verifier, expires: time.Now().Add(10 * time.Minute)}
	q := url.Values{
		"client_id":             {reg.ClientID},
		"ext_agent_host_id":     {reg.HostID},
		"response_type":         {"code"},
		"redirect_uri":          {redirect},
		"scope":                 {RequestedScopes},
		"resource":              {API},
		"state":                 {st},
		"nonce":                 {nonce},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(hash[:])},
	}
	if reg.ClientID == "" {
		q.Set("client_id", InitialClient)
		q.Set("agent_name_hint", "Codex Web Lite")
	} else {
		if idTokenHint != "" {
			q.Set("id_token_hint", idTokenHint)
		}
		if loginHint != "" {
			q.Set("login_hint", loginHint)
		}
	}
	return a, AuthorizeEndpoint + "?" + q.Encode(), nil
}

// Exchange consumes a callback only after validating state. On any error no
// profile may be activated.
func (a *Attempt) Exchange(ctx context.Context, callback url.Values, verify VerifyIdentity) (Profile, error) {
	return a.exchange(ctx, callback, verify, TokenEndpoint, authHTTP())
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
	if e := callback.Get("error"); e != "" {
		if e == "access_denied" {
			return Profile{}, ErrConsentDeclined
		}
		return Profile{}, errors.New("authorization failed")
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
		if issued == "" || issued == InitialClient {
			return Profile{}, errors.New("issued client ID missing")
		}
	} else if returned != "" && returned != issued {
		return Profile{}, errors.New("OAuth client ID mismatch")
	}
	tok, err := exchangeToken(ctx, hc, endpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {issued},
		"code":          {code},
		"code_verifier": {a.verifier},
		"redirect_uri":  {a.redirect},
		"resource":      {API},
	})
	if err != nil {
		var failure *TokenExchangeError
		if errors.As(err, &failure) && failure.Status == http.StatusBadRequest && failure.Kind == "invalid_grant" {
			failure.retryClientID = issued
		}
		return Profile{}, &SignInError{"token_exchange", err}
	}
	if tok.IDToken == "" {
		return Profile{}, &SignInError{"token_response", errors.New("ID token missing")}
	}
	if tok.RefreshToken == "" {
		return Profile{}, &SignInError{"token_response", errors.New("refresh token missing")}
	}
	id, err := verify(ctx, tok.IDToken, issued, a.nonce)
	if err != nil || id.Subject == "" {
		return Profile{}, &SignInError{"identity_verification", errors.New("ID token verification failed")}
	}
	if a.reg.Subject != "" && id.Subject != a.reg.Subject {
		return Profile{}, &SignInError{"identity_verification", errors.New("OAuth account identity changed")}
	}
	return Profile{
		Registration: Registration{HostID: a.reg.HostID, ClientID: issued, Subject: id.Subject},
		Identity:     id,
		Grant:        tok.grant(),
		IDToken:      tok.IDToken,
		RefreshToken: tok.RefreshToken,
	}, nil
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

// TokenExchangeError reports a safe classification for a failed token request.
// Kind is a local identifier and Status is the provider's HTTP status, if any.
type TokenExchangeError struct {
	Kind          string
	Status        int
	Reason        string
	cause         error
	retryClientID string
}

func (e *TokenExchangeError) Error() string { return "OAuth token exchange failed: " + e.Kind }
func (e *TokenExchangeError) Unwrap() error { return e.cause }

func exchangeToken(ctx context.Context, hc *http.Client, endpoint string, fields url.Values) (tokenResponse, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(fields.Encode()))
	if err != nil {
		return tokenResponse{}, errors.New("could not construct OAuth request")
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := hc.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return tokenResponse{}, ctx.Err()
		}
		return tokenResponse{}, &TokenExchangeError{Kind: "transport_failed"}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var b struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&b)
		kind := "http_error"
		switch b.Error {
		case "invalid_request", "invalid_grant", "invalid_client", "invalid_scope", "invalid_token",
			"unsupported_grant_type", "unauthorized_client", "access_denied", "server_error", "temporarily_unavailable":
			kind = b.Error
		}
		if res.Header.Get("Cf-Mitigated") == "challenge" {
			kind = "http_challenge"
		}
		cause := &APIError{Status: res.StatusCode, Code: safe(b.Error), RequestID: safe(res.Header.Get("x-request-id"))}
		return tokenResponse{}, &TokenExchangeError{Kind: kind, Status: res.StatusCode, Reason: grantRejectionReason(kind, b.Description), cause: cause}
	}
	var t tokenResponse
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&t); err != nil {
		return tokenResponse{}, &TokenExchangeError{Kind: "invalid_json", Status: res.StatusCode}
	}
	switch {
	case !strings.EqualFold(t.TokenType, "Bearer"):
		return tokenResponse{}, &TokenExchangeError{Kind: "invalid_token_type", Status: res.StatusCode}
	case t.ExpiresIn < 1 || t.ExpiresIn > 86400:
		return tokenResponse{}, &TokenExchangeError{Kind: "invalid_expiry", Status: res.StatusCode}
	case strings.TrimSpace(t.AccessToken) == "":
		return tokenResponse{}, &TokenExchangeError{Kind: "missing_access_token", Status: res.StatusCode}
	}
	return t, nil
}

// Use only fixed labels in diagnostics. The description itself can contain
// information from the authorization request and must stay out of logs.
func grantRejectionReason(kind, description string) string {
	if kind != "invalid_grant" {
		return ""
	}
	desc := strings.ToLower(description)
	switch {
	case strings.Contains(desc, "code_verifier"), strings.Contains(desc, "code verifier"), strings.Contains(desc, "pkce"):
		return "pkce"
	case strings.Contains(desc, "redirect_uri"), strings.Contains(desc, "redirect uri"):
		return "redirect_uri"
	case strings.Contains(desc, "client_id"), strings.Contains(desc, "client id"), strings.Contains(desc, "another client"), strings.Contains(desc, "different client"):
		return "client_binding"
	case strings.Contains(desc, "expired"):
		return "expired_code"
	case strings.Contains(desc, "already used"), strings.Contains(desc, "already redeemed"), strings.Contains(desc, "already consumed"):
		return "used_code"
	default:
		return ""
	}
}

// Refresh returns a replacement record. The caller MUST serialize this
// operation across processes for the same account and atomically save the
// complete new record before using it. A failed refresh does not modify the old
// record. The verified identity is kept.
func Refresh(ctx context.Context, old Profile) (Profile, error) {
	return refresh(ctx, old, TokenEndpoint, authHTTP())
}

func refresh(ctx context.Context, old Profile, endpoint string, hc *http.Client) (Profile, error) {
	if old.Registration.ClientID == "" || old.Registration.ClientID == InitialClient ||
		old.RefreshToken == "" || old.Registration.Subject == "" ||
		old.Identity.Subject != old.Registration.Subject {
		return Profile{}, errors.New("valid existing registration required")
	}
	t, err := exchangeToken(ctx, hc, endpoint, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {old.Registration.ClientID},
		"refresh_token": {old.RefreshToken},
		"resource":      {API},
	})
	if err != nil {
		return Profile{}, err
	}
	grant := t.grant()
	// A refresh response may omit scope and the refresh token when neither
	// changed. Keep the authorized scope and the still-valid old token instead
	// of silently disabling plan usage or losing the ability to refresh.
	if strings.TrimSpace(grant.Scope) == "" {
		grant.Scope = old.Grant.Scope
	}
	if t.RefreshToken != "" {
		old.RefreshToken = t.RefreshToken
	}
	old.Grant = grant
	if t.IDToken != "" {
		// The token endpoint may rotate the ID token; keep the newest one for a
		// later id_token_hint. Its identity is not re-trusted here: the verified
		// registration stays authoritative.
		old.IDToken = t.IDToken
	}
	return old, nil
}

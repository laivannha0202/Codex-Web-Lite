// Package auth implements the documented Sign in with ChatGPT OAuth flow for
// open-source local clients: dynamic registration, PKCE, loopback callback,
// ID-token validation, refresh and revocation.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// Endpoints and scope constants come from the published OIDC discovery document
// (https://auth.openai.com/.well-known/openid-configuration) and SIWC docs.
const (
	Issuer           = "https://auth.openai.com"
	AuthorizeURL     = Issuer + "/api/accounts/authorize"
	TokenURL         = Issuer + "/api/accounts/oauth/token"
	DefaultRevokeURL = Issuer + "/api/accounts/oauth/revoke"
	JWKSURL          = Issuer + "/.well-known/jwks.json"
	Resource         = "https://api.openai.com/v1"
	DynamicClientID  = "dynamic_agent_client"
	AppName          = "cwl"
	AppTitle         = "Codex Web Lite"

	ScopeIdentity = "openid profile email"
	ScopePlan     = "offline_access resource.invoke chatgpt.tokens.use.direct"
)

// PlanScope is the scope that must be granted before plan-funded inference.
const PlanScope = "chatgpt.tokens.use.direct"

// TokenEndpoint is the token URL. Tests point it at a local server; production
// always uses the discovered value.
var TokenEndpoint = TokenURL

// Errors returned to callers; all are terminal for the current attempt.
var (
	ErrStateMismatch  = errors.New("auth: callback state does not match this attempt")
	ErrAccessDenied   = errors.New("auth: consent was denied in the browser")
	ErrNoPlanScope    = errors.New("auth: grant is missing chatgpt.tokens.use.direct")
	ErrRefreshInvalid = errors.New("auth: refresh token is no longer usable; sign in again")
)

// Hooks lets the CLI print progress without auth owning the terminal.
type Hooks struct {
	// BrowserURL is called with the authorization URL. Returned error aborts.
	BrowserURL func(u string) error
	// Waiting is called once the listener is ready, with the redirect URI.
	Waiting func(redirectURI string)
}

// Flow holds one authorization attempt. Values are fresh per attempt and must
// not be reused.
type Flow struct {
	state    string
	nonce    string
	verifier string
	port     int
	client   *http.Client
}

// NewFlow creates an attempt with fresh state, nonce and PKCE verifier.
func NewFlow() (*Flow, error) {
	state, err := randToken(32)
	if err != nil {
		return nil, err
	}
	nonce, err := randToken(32)
	if err != nil {
		return nil, err
	}
	verifier, err := randToken(64)
	if err != nil {
		return nil, err
	}
	return &Flow{
		state:    state,
		nonce:    nonce,
		verifier: verifier,
		client:   &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func randToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: entropy: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Challenge returns the S256 PKCE challenge for this attempt.
func (f *Flow) Challenge() string {
	sum := sha256.Sum256([]byte(f.verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// RedirectURI is the loopback callback for this attempt. The port varies; the
// scheme, host and path must stay identical between request and exchange.
func (f *Flow) RedirectURI() string {
	return fmt.Sprintf("http://127.0.0.1:%d/auth/callback", f.port)
}

// AuthorizeURL builds the authorization URL for a new registration
// (profile == nil) or a reauthorization of an existing registration.
func (f *Flow) AuthorizeURL(hostID string, existing *config.Profile) string {
	q := url.Values{}
	if existing == nil {
		q.Set("client_id", DynamicClientID)
		q.Set("agent_name_hint", AppName)
	} else {
		q.Set("client_id", existing.ClientID)
		if existing.IDToken != "" {
			q.Set("id_token_hint", existing.IDToken)
		} else if existing.Email != "" {
			q.Set("login_hint", existing.Email)
		}
	}
	q.Set("ext_agent_host_id", hostID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", f.RedirectURI())
	q.Set("scope", ScopeIdentity+" "+ScopePlan)
	q.Set("resource", Resource)
	q.Set("state", f.state)
	q.Set("nonce", f.nonce)
	q.Set("code_challenge_method", "S256")
	q.Set("code_challenge", f.Challenge())
	return AuthorizeURL + "?" + q.Encode()
}

// LoginResult is the validated outcome of a completed browser authorization.
type LoginResult struct {
	Profile *config.Profile
	// Existing is set when this attempt reauthorized a saved registration.
	Existing *config.Profile
}

// callbackQuery is what the loopback handler observed.
type callbackQuery struct {
	values url.Values
	err    error
}

// Login runs the full loopback authorization. It blocks until the browser
// returns, the context is cancelled, or the callback deadline passes.
func (f *Flow) Login(ctx context.Context, hostID string, existing *config.Profile, hooks Hooks) (*LoginResult, error) {
	ln, err := listenLoopback()
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	f.port = ln.Addr().(*net.TCPAddr).Port

	resultCh := make(chan callbackQuery, 1)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/auth/callback" {
				http.NotFound(w, r)
				return
			}
			q := r.URL.Query()
			if q.Get("state") != f.state {
				http.Error(w, "state mismatch; close this tab and retry the command", http.StatusBadRequest)
				select {
				case resultCh <- callbackQuery{err: ErrStateMismatch}:
				default:
				}
				return
			}
			http.Error(w, "Authorization received. You can close this tab and return to the terminal.", http.StatusOK)
			select {
			case resultCh <- callbackQuery{values: q}:
			default:
			}
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go srv.Serve(ln)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	if hooks.Waiting != nil {
		hooks.Waiting(f.RedirectURI())
	}
	if hooks.BrowserURL != nil {
		if err := hooks.BrowserURL(f.AuthorizeURL(hostID, existing)); err != nil {
			return nil, err
		}
	}

	var q callbackQuery
	select {
	case q = <-resultCh:
	case <-ctx.Done():
		return nil, fmt.Errorf("auth: sign-in cancelled: %w", ctx.Err())
	case <-time.After(10 * time.Minute):
		return nil, errors.New("auth: timed out waiting for the browser callback")
	}
	if q.err != nil {
		return nil, q.err
	}
	if e := q.values.Get("error"); e != "" {
		if e == "access_denied" {
			return nil, ErrAccessDenied
		}
		return nil, fmt.Errorf("auth: authorization error %q", e)
	}
	code := q.values.Get("code")
	if code == "" {
		return nil, errors.New("auth: callback has no authorization code")
	}

	issued := q.values.Get("client_id")
	clientID := ""
	if existing != nil {
		clientID = existing.ClientID
		if issued != "" && issued != clientID {
			return nil, fmt.Errorf("auth: callback client_id mismatch for saved registration")
		}
	} else {
		if issued == "" {
			return nil, errors.New("auth: new registration returned no issued client_id")
		}
		clientID = issued
	}
	if clientID == DynamicClientID {
		return nil, errors.New("auth: registration did not issue a client_id")
	}

	tok, err := f.exchange(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {f.RedirectURI()},
		"client_id":     {clientID},
		"code_verifier": {f.verifier},
		"resource":      {Resource},
	})
	if err != nil {
		return nil, err
	}
	prof, err := f.profile(clientID, hostID, tok)
	if err != nil {
		return nil, err
	}
	if existing != nil && prof.Subject != "" && existing.Subject != "" && prof.Subject != existing.Subject {
		return nil, errors.New("auth: returned account identity does not match the saved registration")
	}
	return &LoginResult{Profile: prof, Existing: existing}, nil
}

// listenLoopback prefers the documented default port 1455 and falls back to any
// free loopback port. No other interface is bound.
func listenLoopback() (net.Listener, error) {
	if ln, err := net.Listen("tcp", "127.0.0.1:1455"); err == nil {
		return ln, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("auth: start loopback listener: %w", err)
	}
	return ln, nil
}

// tokenResponse is the documented token-endpoint payload.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

func (f *Flow) exchange(ctx context.Context, form url.Values) (*tokenResponse, error) {
	body, status, err := f.postForm(ctx, TokenEndpoint, form)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, tokenError("token exchange", status, body)
	}
	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return nil, fmt.Errorf("auth: parse token response: %w", err)
	}
	if tok.AccessToken == "" {
		return nil, errors.New("auth: token response has no access_token")
	}
	return &tok, nil
}

// tokenError keeps the machine-readable OAuth error code, which is what the
// recovery docs key on (invalid_grant and friends).
func tokenError(what string, status int, body []byte) error {
	var e struct {
		Error       string `json:"error"`
		Description string `json:"description"`
		Code        string `json:"code"`
		Message     string `json:"message"`
	}
	_ = json.Unmarshal(body, &e)
	detail := e.Error
	if detail == "" {
		detail = e.Code
	}
	if detail == "" {
		detail = http.StatusText(status)
	}
	if e.Description != "" {
		detail += ": " + e.Description
	} else if e.Message != "" {
		detail += ": " + e.Message
	}
	return fmt.Errorf("auth: %s failed (HTTP %d): %s", what, status, detail)
}

func (f *Flow) postForm(ctx context.Context, endpoint string, form url.Values) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, 0, fmt.Errorf("auth: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", AppName+"/"+AppTitle)
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("auth: %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("auth: read response: %w", err)
	}
	return body, resp.StatusCode, nil
}

// profile validates the ID token and granted scopes, then assembles the stored
// credential record. Validation failures are hard errors: storing unvalidated
// identity would allow account substitution.
func (f *Flow) profile(clientID, hostID string, tok *tokenResponse) (*config.Profile, error) {
	if tok.IDToken == "" {
		return nil, errors.New("auth: token response has no id_token; cannot verify identity")
	}
	claims, err := VerifyIDToken(context.Background(), f.client, tok.IDToken, clientID, f.nonce)
	if err != nil {
		return nil, err
	}
	prof := &config.Profile{
		Email:        claims.Email,
		Subject:      claims.Subject,
		Issuer:       claims.Issuer,
		ClientID:     clientID,
		HostID:       hostID,
		IDToken:      tok.IDToken,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenType:    tok.TokenType,
		ExpiresIn:    tok.ExpiresIn,
		Scopes:       strings.Fields(tok.Scope),
		PlanType:     claims.PlanType,
		AccountID:    claims.AccountID,
		SavedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	prof.AccessExpiry = AccessExpiry(tok.AccessToken, tok.ExpiresIn)
	prof.PlanUsageGrant = "missing"
	if prof.HasPlanScope() {
		prof.PlanUsageGrant = "granted"
	}
	if prof.Email == "" {
		prof.Email = claims.Subject
	}
	return prof, nil
}

// AccessExpiry reads the access token's exp claim; it falls back to expires_in.
func AccessExpiry(accessToken string, expiresIn int) int64 {
	if c := decodeClaims(accessToken); c != nil {
		if c.Exp > 0 {
			return c.Exp
		}
	}
	if expiresIn > 0 {
		return time.Now().Add(time.Duration(expiresIn) * time.Second).Unix()
	}
	return 0
}

// Refresh exchanges the profile's refresh token for a new token set. It is the
// documented grant_type=refresh_token call with the saved issued client_id and
// the same resource, omitting scope so the grant is retained.
func Refresh(ctx context.Context, prof *config.Profile) error {
	if prof.RefreshToken == "" {
		return errors.New("auth: profile has no refresh token")
	}
	f := &Flow{client: &http.Client{Timeout: 60 * time.Second}}
	tok, err := f.exchange(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {prof.RefreshToken},
		"client_id":     {prof.ClientID},
		"resource":      {Resource},
	})
	if err != nil {
		var msg string
		if err != nil {
			msg = err.Error()
		}
		for _, code := range []string{"invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused"} {
			if strings.Contains(msg, code) {
				return fmt.Errorf("%w (%s)", ErrRefreshInvalid, code)
			}
		}
		return err
	}
	if tok.IDToken != "" {
		claims, err := VerifyIDToken(ctx, f.client, tok.IDToken, prof.ClientID, "")
		if err != nil {
			return err
		}
		if prof.Subject != "" && claims.Subject != "" && claims.Subject != prof.Subject {
			return errors.New("auth: refreshed identity does not match the saved account")
		}
		if claims.Email != "" {
			prof.Email = claims.Email
		}
		prof.IDToken = tok.IDToken
	}
	prof.AccessToken = tok.AccessToken
	prof.TokenType = tok.TokenType
	prof.ExpiresIn = tok.ExpiresIn
	prof.AccessExpiry = AccessExpiry(tok.AccessToken, tok.ExpiresIn)
	if tok.RefreshToken != "" {
		prof.RefreshToken = tok.RefreshToken // rotation: replace both together
	}
	if tok.Scope != "" {
		prof.Scopes = strings.Fields(tok.Scope)
		prof.PlanUsageGrant = "missing"
		if prof.HasPlanScope() {
			prof.PlanUsageGrant = "granted"
		}
	}
	prof.LastRefreshed = time.Now().UTC().Format(time.RFC3339)
	return nil
}

// Revoke ends the renewable session. Remote failure is reported but local
// credentials are still cleared by the caller.
func Revoke(ctx context.Context, revokeURL string, prof *config.Profile) error {
	if prof.RefreshToken == "" {
		return nil
	}
	if revokeURL == "" {
		revokeURL = DefaultRevokeURL
	}
	f := &Flow{client: &http.Client{Timeout: 30 * time.Second}}
	body, status, err := f.postForm(ctx, revokeURL, url.Values{
		"token":           {prof.RefreshToken},
		"token_type_hint": {"refresh_token"},
		"client_id":       {prof.ClientID},
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return tokenError("revocation", status, body)
	}
	return nil
}

// HostID loads or creates this host's stable opaque identifier. Format
// urn:uuid:<v4>, generated once before the first sign-in.
func HostID(path string) (string, error) {
	var rec struct {
		HostID string `json:"ext_agent_host_id"`
	}
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &rec) == nil && strings.HasPrefix(rec.HostID, "urn:uuid:") {
			return rec.HostID, nil
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: host id entropy: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	id := fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	if err := config.WriteAtomic(path, map[string]string{"ext_agent_host_id": id}); err != nil {
		return "", err
	}
	return id, nil
}

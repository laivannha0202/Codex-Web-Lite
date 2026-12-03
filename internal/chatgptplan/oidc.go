package chatgptplan

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// OIDC verifies OpenAI ID tokens with a maintained library: signature against
// the published JWKS, issuer, audience (the issued client ID), expiry, and the
// per-attempt nonce. A raw JWT decode is never used.
type OIDC struct {
	issuer   string
	provider *oidc.Provider
	hc       *http.Client
}

// NewOIDC discovers the issuer metadata and prepares verification.
func NewOIDC(ctx context.Context, issuer string) (*OIDC, error) {
	return newOIDC(ctx, issuer, &http.Client{Timeout: 30 * time.Second})
}

func newOIDC(ctx context.Context, issuer string, hc *http.Client) (*OIDC, error) {
	if strings.TrimSpace(issuer) == "" {
		return nil, errors.New("OIDC issuer required")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	o := &OIDC{issuer: strings.TrimRight(issuer, "/"), hc: hc}
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, hc), o.issuer)
	if err != nil {
		return nil, errors.New("could not load OIDC discovery metadata")
	}
	o.provider = p
	return o, nil
}

// Verify checks one ID token and returns its validated identity.
func (o *OIDC) Verify(ctx context.Context, raw, audience, nonce string) (Identity, error) {
	if o == nil || o.provider == nil {
		return Identity{}, errors.New("OIDC verifier not initialized")
	}
	if raw == "" || audience == "" || nonce == "" {
		return Identity{}, errors.New("ID token, audience and nonce required")
	}
	tok, err := o.provider.Verifier(&oidc.Config{ClientID: audience}).Verify(oidc.ClientContext(ctx, o.hc), raw)
	if err != nil {
		return Identity{}, errors.New("ID token verification failed")
	}
	if tok.Issuer != o.issuer {
		return Identity{}, errors.New("ID token issuer mismatch")
	}
	if tok.Subject == "" {
		return Identity{}, errors.New("ID token subject missing")
	}
	if subtle.ConstantTimeCompare([]byte(tok.Nonce), []byte(nonce)) != 1 {
		return Identity{}, errors.New("ID token nonce mismatch")
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified *bool  `json:"email_verified"`
	}
	if err := tok.Claims(&claims); err != nil {
		return Identity{}, errors.New("ID token claims unreadable")
	}
	return Identity{Subject: tok.Subject, Email: claims.Email}, nil
}

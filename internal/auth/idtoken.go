package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Claims are the ID-token fields this client relies on.
type Claims struct {
	Subject       string
	Issuer        string
	Audience      string
	Email         string
	Nonce         string
	IssuedAt      int64
	ExpiresAt     int64
	AccountID     string
	PlanType      string
	authNamespace map[string]json.RawMessage
}

// rawClaims decodes a JWT payload without verifying it.
type rawClaims struct {
	Iss   string `json:"iss"`
	Sub   string `json:"sub"`
	Aud   any    `json:"aud"`
	Email string `json:"email"`
	Nonce string `json:"nonce"`
	Iat   int64  `json:"iat"`
	Exp   int64  `json:"exp"`

	OpenAIAuth struct {
		AccountID string `json:"chatgpt_account_id"`
		PlanType  string `json:"chatgpt_plan_type"`
	} `json:"https://api.openai.com/auth"`
}

func decodeClaims(token string) *rawClaims {
	parts := splitJWT(token)
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var c rawClaims
	if json.Unmarshal(payload, &c) != nil {
		return nil
	}
	return &c
}

func splitJWT(token string) []string {
	return strings.Split(token, ".")
}

// VerifyIDToken checks signature (RS256 against the published JWKS), issuer,
// audience, expiry and — when nonce is non-empty — the nonce.
func VerifyIDToken(ctx context.Context, client *http.Client, token, audience, nonce string) (*Claims, error) {
	parts := splitJWT(token)
	if len(parts) != 3 {
		return nil, errors.New("auth: id_token is not a compact JWS")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	hb, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("auth: id_token header is not base64url")
	}
	if err := json.Unmarshal(hb, &hdr); err != nil {
		return nil, errors.New("auth: id_token header is not JSON")
	}
	if hdr.Alg != "RS256" {
		return nil, fmt.Errorf("auth: id_token alg %q is not supported", hdr.Alg)
	}
	key, err := globalJWKS.key(ctx, client, hdr.Kid)
	if err != nil {
		return nil, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("auth: id_token signature is not base64url")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig); err != nil {
		return nil, errors.New("auth: id_token signature does not verify")
	}
	raw := decodeClaims(token)
	if raw == nil {
		return nil, errors.New("auth: id_token payload is not JSON")
	}
	now := time.Now()
	if raw.Iss != Issuer {
		return nil, fmt.Errorf("auth: id_token issuer %q is not %q", raw.Iss, Issuer)
	}
	if !audienceMatches(raw.Aud, audience) {
		return nil, fmt.Errorf("auth: id_token audience does not contain %q", audience)
	}
	if raw.Exp == 0 || now.After(time.Unix(raw.Exp, 0).Add(60*time.Second)) {
		return nil, errors.New("auth: id_token is expired")
	}
	if nonce != "" && raw.Nonce != nonce {
		return nil, errors.New("auth: id_token nonce does not match this attempt")
	}
	if raw.Sub == "" {
		return nil, errors.New("auth: id_token has no subject")
	}
	return &Claims{
		Subject:   raw.Sub,
		Issuer:    raw.Iss,
		Audience:  audience,
		Email:     raw.Email,
		Nonce:     raw.Nonce,
		IssuedAt:  raw.Iat,
		ExpiresAt: raw.Exp,
		AccountID: raw.OpenAIAuth.AccountID,
		PlanType:  raw.OpenAIAuth.PlanType,
	}, nil
}

func audienceMatches(aud any, want string) bool {
	switch v := aud.(type) {
	case string:
		return v == want
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == want {
				return true
			}
		}
	}
	return false
}

// jwksCache holds OpenAI's published RSA signing keys.
type jwksCache struct {
	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

var globalJWKS = &jwksCache{}

// JWKSURLOverride lets tests point verification at a local key set.
var JWKSURLOverride string

// key fetches and caches the JWKS. The cache is refreshed when a kid is unknown
// or when it is older than an hour, which covers key rotation.
func (c *jwksCache) key(ctx context.Context, client *http.Client, kid string) (*rsa.PublicKey, error) {
	c.mu.Lock()
	if k, ok := c.keys[kid]; ok && time.Since(c.fetched) < time.Hour {
		c.mu.Unlock()
		return k, nil
	}
	c.mu.Unlock()

	url := JWKSURLOverride
	if url == "" {
		url = JWKSURL
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("auth: build JWKS request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("auth: fetch JWKS: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("auth: fetch JWKS: HTTP %d", resp.StatusCode)
	}
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return nil, fmt.Errorf("auth: parse JWKS: %w", err)
	}
	keys := make(map[string]*rsa.PublicKey, len(set.Keys))
	for _, k := range set.Keys {
		if k.Kty != "RSA" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil {
			continue
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		keys[k.Kid] = pub
	}
	if len(keys) == 0 {
		return nil, errors.New("auth: JWKS has no RSA keys")
	}
	c.mu.Lock()
	c.keys, c.fetched = keys, time.Now()
	c.mu.Unlock()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("auth: JWKS has no key with kid %q", kid)
}

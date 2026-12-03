package chatgptplan

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func signJWT(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "test-key", "typ": "JWT"})
	body, _ := json.Marshal(claims)
	signing := b64(header) + "." + b64(body)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + b64(sig)
}

func testIDP(t *testing.T) (*httptest.Server, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                srv.URL,
			"authorization_endpoint":                srv.URL + "/auth",
			"token_endpoint":                        srv.URL + "/token",
			"jwks_uri":                              srv.URL + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": "test-key", "use": "sig", "alg": "RS256",
			"n": b64(key.PublicKey.N.Bytes()),
			"e": b64(big.NewInt(int64(key.PublicKey.E)).Bytes()),
		}}})
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, key
}

func TestOIDCVerify(t *testing.T) {
	srv, key := testIDP(t)
	ctx := context.Background()
	o, err := newOIDC(ctx, srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	claims := map[string]any{
		"iss": srv.URL, "aud": "oaiapp_test", "sub": "subject-1",
		"exp": time.Now().Add(5 * time.Minute).Unix(), "iat": time.Now().Unix(),
		"nonce": "nonce-1", "email": "user@example.com", "email_verified": true,
	}
	id, err := o.Verify(ctx, signJWT(t, key, claims), "oaiapp_test", "nonce-1")
	if err != nil || id.Subject != "subject-1" || id.Email != "user@example.com" {
		t.Fatalf("valid token rejected: %v %+v", err, id)
	}
	if _, err := o.Verify(ctx, signJWT(t, key, claims), "oaiapp_test", "other"); err == nil {
		t.Fatal("wrong nonce accepted")
	}
	if _, err := o.Verify(ctx, signJWT(t, key, claims), "other-client", "nonce-1"); err == nil {
		t.Fatal("wrong audience accepted")
	}
	expired := cloneClaims(claims)
	expired["exp"] = time.Now().Add(-time.Minute).Unix()
	if _, err := o.Verify(ctx, signJWT(t, key, expired), "oaiapp_test", "nonce-1"); err == nil {
		t.Fatal("expired token accepted")
	}
	badIssuer := cloneClaims(claims)
	badIssuer["iss"] = "https://evil.example"
	if _, err := o.Verify(ctx, signJWT(t, key, badIssuer), "oaiapp_test", "nonce-1"); err == nil {
		t.Fatal("wrong issuer accepted")
	}
	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	if _, err := o.Verify(ctx, signJWT(t, otherKey, claims), "oaiapp_test", "nonce-1"); err == nil {
		t.Fatal("bad signature accepted")
	}
}

func TestOIDCVerifyNeedsAllInputs(t *testing.T) {
	srv, key := testIDP(t)
	o, err := newOIDC(context.Background(), srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	tok := signJWT(t, key, map[string]any{"iss": srv.URL, "aud": "x", "sub": "s", "exp": time.Now().Add(time.Minute).Unix(), "nonce": "n"})
	if _, err := o.Verify(context.Background(), tok, "", "n"); err == nil {
		t.Fatal("empty audience accepted")
	}
	if _, err := o.Verify(context.Background(), tok, "x", ""); err == nil {
		t.Fatal("empty nonce accepted")
	}
}

func cloneClaims(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

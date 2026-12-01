package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
)

// PrincipalID names the authenticated principal for authorization. The token
// itself is never stored or forwarded; only a stable non-reversible id derived
// from it, so subscription ownership can be checked without leaking the secret.
func PrincipalID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "mcp_" + hex.EncodeToString(sum[:])[:16]
}

type principalKey struct{}

// WithPrincipal stores the authenticated principal in the request context.
func WithPrincipal(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, principalKey{}, id)
}

// PrincipalFromContext returns the authenticated principal, or "" if none.
func PrincipalFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(principalKey{}).(string)
	return s
}

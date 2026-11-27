package security_test

import (
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/security"
)

func TestRedactHidesCredentials(t *testing.T) {
	jwt := "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.c2lnbmF0dXJlLXZhbHVl"
	cases := []string{
		"Authorization: Bearer abcdefghijklmnop",
		"id_token=" + jwt,
		"access_token=oaiapp_abcd1234efgh",
		"key sk-abcdefghijklmnopqrstuvwxyz",
		"client=oaiapp_9f8e7d6c5b4a",
		"refresh_token: 1234abcd5678",
		"https://x/cb?code=SplxlOBeZQQYbYS6WxSbIA",
	}
	for _, in := range cases {
		out := security.Redact(in)
		if !strings.Contains(out, "[REDACTED]") {
			t.Fatalf("not redacted: %q -> %q", in, out)
		}
		for _, leak := range []string{"abcdefghijklmnop", jwt, "oaiapp_", "sk-abc", "SplxlOBeZQQ"} {
			if strings.Contains(out, leak) {
				t.Fatalf("leaked %q in %q", leak, out)
			}
		}
	}
}

func TestRedactKeepsDiagnosableText(t *testing.T) {
	in := "auth: token exchange failed (HTTP 400): invalid_grant: refresh token expired"
	if out := security.Redact(in); out != in {
		t.Fatalf("harmless text changed: %q", out)
	}
}

func TestRedactURLDropsQuery(t *testing.T) {
	got := security.RedactURL("http://127.0.0.1:1455/auth/callback?code=secret123&state=abc")
	want := "http://127.0.0.1:1455/auth/callback?[REDACTED]"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

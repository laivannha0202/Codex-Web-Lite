package security_test

import (
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/security"
)

// TestSanitizeStripsTerminalEscapes is the regression for server-supplied text
// carrying escape sequences into the operator's terminal.
func TestSanitizeStripsTerminalEscapes(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain", "plain"},
		{"\x1b]0;pwned\x07title", "title"},
		{"a\x1b[31mred\x1b[0mb", "aredb"},
		{"bell\x07x", "bellx"},
		{"keep\nnewline\tand tab", "keep\nnewline\tand tab"},
		{"\x1b[2K\rclear", "clear"},
		{"\x00nul\x1f\x7f", "nul"},
		{"", ""},
	}
	for _, c := range cases {
		if got := security.Sanitize(c.in); got != c.want {
			t.Errorf("Sanitize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestSanitizeKeepsUnicode covers non-ASCII text survival.
func TestSanitizeKeepsUnicode(t *testing.T) {
	const s = "Tiếng Việt ✓ 日本語"
	if got := security.Sanitize(s); got != s {
		t.Fatalf("Sanitize(%q) = %q", s, got)
	}
}

// TestRedactURLDropsSecrets covers URL hygiene in operator-facing output.
func TestRedactURLDropsSecrets(t *testing.T) {
	in := "https://auth.example.com/authorize?client_id=x&id_token_hint=eyJhbGciOi&state=abc&code_challenge=ch"
	got := security.RedactURL(in)
	for _, leak := range []string{"eyJhbGciOi", "code_challenge=ch"} {
		if contains(got, leak) {
			t.Fatalf("RedactURL leaked %q: %s", leak, got)
		}
	}
	if !contains(got, "auth.example.com") {
		t.Fatalf("RedactURL lost the host: %s", got)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

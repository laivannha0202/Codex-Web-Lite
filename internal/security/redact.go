// Package security holds redaction and credential-hygiene helpers.
package security

import (
	"regexp"
	"strings"
)

// secretPatterns matches credential-looking substrings that must never reach
// logs, diagnostics or terminal output.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._\-~+/=]{8,}`),
	regexp.MustCompile(`\bey[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}\b`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{16,}\b`),
	regexp.MustCompile(`\boaiapp_[A-Za-z0-9_\-]{8,}\b`),
	regexp.MustCompile(`(?i)((?:access_token|refresh_token|id_token|code_verifier|client_secret)\s*[=:"']+\s*)[^\s,"'&}]{4,}`),
	regexp.MustCompile(`(?i)((?:code=))[A-Za-z0-9._\-]{8,}`),
}

// Redact replaces credential-looking substrings with a fixed marker. It never
// returns less text than the input minus the secret itself, so error messages
// stay diagnosable.
func Redact(s string) string {
	for _, re := range secretPatterns {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			sub := re.FindStringSubmatch(m)
			if len(sub) > 1 {
				return sub[1] + "[REDACTED]"
			}
			return "[REDACTED]"
		})
	}
	return s
}

// RedactURL drops the query and fragment, which is where OAuth codes and
// id_token_hint values travel.
func RedactURL(raw string) string {
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		return raw[:i] + "?[REDACTED]"
	}
	return Redact(raw)
}

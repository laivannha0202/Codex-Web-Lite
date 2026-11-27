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

// control matches C0/C1 control sequences that a terminal would act on: CSI,
// OSC (which can set the window title or clipboard), and single-char escapes.
var control = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-_]|[\x00-\x08\x0b-\x1f\x7f]`)

// hasControl reports any byte Sanitize would remove: CR and the C0/DEL range,
// excluding newline and tab. CR is included because a bare carriage return lets
// server text overwrite the prompt line.
func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		switch b := s[i]; {
		case b == '\n' || b == '\t':
		case b < 0x20, b == 0x7f:
			return true
		}
	}
	return false
}

// Sanitize strips terminal control sequences from untrusted text (model output,
// command output, server messages) so it cannot drive the operator's terminal.
// Newlines and tabs survive.
func Sanitize(s string) string {
	if !hasControl(s) {
		return s
	}
	return control.ReplaceAllString(s, "")
}

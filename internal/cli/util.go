package cli

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
)

// randHex returns n random bytes hex-encoded.
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "000000000000"
	}
	return hex.EncodeToString(b)
}

// isTTY reports whether stdin is an interactive terminal. Non-TTY runs fail
// closed on approvals instead of blocking.
func isTTY(env Env) bool {
	if env.NonInteractive {
		return false
	}
	f, ok := env.Stdin.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// discard keeps io imported for the zero-Env default in tests.
var _ = io.Discard

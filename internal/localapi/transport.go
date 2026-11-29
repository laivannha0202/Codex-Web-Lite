package localapi

import (
	"crypto/rand"
	"encoding/hex"
)

// randomID is 12 hex characters; it identifies tokens and log lines only.
func randomID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "000000000000"
	}
	return hex.EncodeToString(b[:])
}

package approval

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// idLen is the request-id length: 12 hex characters, short enough to type
// and copyable.
const idLen = 12

// idAlphabet is the hex alphabet request ids are drawn from.
const idAlphabet = "0123456789abcdef"

// NewID returns an unpredictable request id.
func NewID() string {
	b := make([]byte, idLen/2)
	if _, err := rand.Read(b); err != nil {
		panic("approval: no entropy: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// Digest binds an approval to the exact operation it was granted for. The
// arguments are canonicalized once, so a caller that reused an id with changed
// arguments is caught instead of running the new operation.
func Digest(args ...any) string {
	h := sha256.New()
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			panic("approval: unmarshalable argument: " + err.Error())
		}
		h.Write(b)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

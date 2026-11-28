//go:build !windows

package secret

import (
	"errors"
	"fmt"
)

// backendName on non-Windows is honest about the weaker guarantee: the value is
// only protected by the private directory's permissions.
//
// ponytail: add a Secret Service / Keychain binding when a non-Windows build
// must survive another process running as the same user.
const backendName = "file"

func seal(name string, plain []byte) ([]byte, error) { return plain, nil }

func unseal(name string, blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, errors.New("secret: empty blob")
	}
	return blob, nil
}

// wipe is a no-op where no plaintext buffer is held beyond the read.
func wipe([]byte) {}

var _ = fmt.Sprintf

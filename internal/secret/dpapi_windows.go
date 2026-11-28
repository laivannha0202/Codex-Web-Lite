//go:build windows

package secret

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// backendName is what diagnostics report: the key is protected by the user's
// DPAPI master key, not by file permissions alone.
const backendName = "dpapi"

// entropy is the per-application salt. It is not a secret; it binds a protected
// blob to this program so a stolen file cannot be decrypted by another app
// running as the same user without knowing it.
var entropy = []byte("cwl/tunnel-runtime-key/v1")

func seal(name string, plain []byte) ([]byte, error) {
	return dpapi(name, plain, false)
}

func unseal(name string, blob []byte) ([]byte, error) {
	plain, err := dpapi(name, blob, true)
	if err != nil {
		return nil, fmt.Errorf("secret: decrypt %s: %w (was it saved by another Windows account?)", name, err)
	}
	return plain, nil
}

// dpapi runs CryptProtectData or CryptUnprotectData with the UI forbidden: a
// non-interactive service must fail rather than show a prompt nobody sees.
func dpapi(name string, in []byte, decrypt bool) ([]byte, error) {
	if len(in) == 0 {
		return nil, errors.New("secret: empty blob")
	}
	blob := windows.DataBlob{Size: uint32(len(in)), Data: &in[0]}
	salt := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	label, err := windows.UTF16PtrFromString("cwl " + name)
	if err != nil {
		return nil, err
	}
	if decrypt {
		err = windows.CryptUnprotectData(&blob, nil, &salt, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptProtectData(&blob, label, &salt, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

// wipe zeroes a plaintext buffer once it is no longer needed.
func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
	runtime.KeepAlive(b)
}

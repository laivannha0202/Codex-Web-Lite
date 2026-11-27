//go:build windows

package cli

import (
	"errors"
	"syscall"
	"unsafe"
)

// shellOpen opens a URL with the shell's registered handler from this process.
// Using ShellExecuteW instead of a helper process keeps a token-bearing
// authorization URL out of every argv on the machine.
func shellOpen(url string) error {
	p, err := syscall.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	shell32 := syscall.NewLazyDLL("shell32.dll")
	shellExecute := shell32.NewProc("ShellExecuteW")
	const swShowNormal = 1
	r, _, callErr := shellExecute.Call(0, uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(p)), 0, 0, swShowNormal)
	if r <= 32 {
		return errors.Join(errors.New("open browser: shell refused the URL"), callErr)
	}
	return nil
}

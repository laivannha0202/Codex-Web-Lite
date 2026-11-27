//go:build windows

package proc

import "syscall"

// stillActive is STILL_ACTIVE: GetExitCodeProcess reports it for a running
// process.
const stillActive = 259

// Alive reports whether pid names a running process. ERROR_ACCESS_DENIED means
// it exists but belongs to another principal, which still counts as alive.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	const queryLimitedInformation = 0x1000
	h, err := syscall.OpenProcess(queryLimitedInformation, false, uint32(pid))
	if err != nil {
		return err == syscall.ERROR_ACCESS_DENIED
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

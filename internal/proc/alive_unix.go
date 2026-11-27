//go:build unix

package proc

import "syscall"

// Alive reports whether pid names a live process this user can signal.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

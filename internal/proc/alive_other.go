//go:build !unix && !windows

package proc

// Alive cannot be answered without an OS process handle on this platform.
func Alive(int) bool { return false }

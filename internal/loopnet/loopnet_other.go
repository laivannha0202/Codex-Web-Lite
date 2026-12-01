//go:build !windows

package loopnet

import "syscall"

// exclusiveControl is nil elsewhere: bind already fails on a held loopback
// address, so no socket option is needed.
func exclusiveControl() func(_, _ string, c syscall.RawConn) error { return nil }

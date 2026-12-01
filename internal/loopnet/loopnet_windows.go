package loopnet

import "syscall"

// exclusiveControl sets SO_EXCLUSIVEADDRUSE on the socket before bind.
func exclusiveControl() func(_, _ string, c syscall.RawConn) error {
	return func(_, _ string, c syscall.RawConn) error {
		var serr error
		if err := c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, soExclusiveAddrUse, 1)
		}); err != nil {
			return err
		}
		return serr
	}
}

// soExclusiveAddrUse is winsock's ~SO_REUSEADDR (-5), not exported by syscall.
const soExclusiveAddrUse = ^0x4

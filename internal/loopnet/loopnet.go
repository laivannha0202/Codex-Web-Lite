// Package loopnet binds loopback listeners that refuse to share a port.
//
// On Windows net.Listen sets SO_REUSEADDR, so a second process can bind an
// address that is already in use: the first keeps its established connections,
// the second receives every new one. Two cwl processes then disagree about the
// dashboard's one-time sign-in token and about who owns the provider, which is
// exactly the "the link I was just given is refused" symptom. SO_EXCLUSIVEADDRUSE
// makes the second bind fail loudly instead of splitting traffic.
package loopnet

import (
	"context"
	"net"
	"runtime"
	"syscall"
)

// Listen is net.Listen for a loopback service, exclusive where the platform can
// express it.
func Listen(addr string) (net.Listener, error) {
	var lc net.ListenConfig
	if runtime.GOOS == "windows" {
		lc.Control = func(_, _ string, c syscall.RawConn) error {
			var serr error
			if err := c.Control(func(fd uintptr) {
				serr = syscall.SetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, soExclusiveAddrUse, 1)
			}); err != nil {
				return err
			}
			return serr
		}
	}
	return lc.Listen(context.Background(), "tcp", addr)
}

// soExclusiveAddrUse is winsock's ~SO_REUSEADDR (-5), not exported by syscall.
const soExclusiveAddrUse = ^0x4

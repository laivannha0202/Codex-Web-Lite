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
)

// Listen is net.Listen for a loopback service, exclusive where the platform can
// express it.
func Listen(addr string) (net.Listener, error) {
	var lc net.ListenConfig
	if control := exclusiveControl(); control != nil {
		lc.Control = control
	}
	return lc.Listen(context.Background(), "tcp", addr)
}

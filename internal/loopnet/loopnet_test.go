package loopnet

import "testing"

// TestSecondBindIsRefused: one address, one process. Sharing the port silently
// is what let two dashboards answer the same sign-in link.
func TestSecondBindIsRefused(t *testing.T) {
	first, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("first bind: %v", err)
	}
	defer first.Close()
	if second, err := Listen(first.Addr().String()); err == nil {
		second.Close()
		t.Fatalf("second bind of %s was accepted; the port is shared", first.Addr())
	}
}

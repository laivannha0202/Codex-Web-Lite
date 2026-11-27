//go:build !windows

package cli

// shellOpen is never reached on this platform: openBrowser launches the
// platform helper directly.
func shellOpen(string) error { return nil }

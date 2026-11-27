//go:build !windows && !unix

package config

// hardLinkCount is unavailable on this platform. The symlink and regular-file
// checks still apply; see docs/SECURITY.md.
func hardLinkCount(string) (uint64, bool) { return 0, false }

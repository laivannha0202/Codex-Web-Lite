//go:build !windows

package integration

// appPackageNames has no portable equivalent; other platforms install Codex
// either on PATH or through the npm runner Discover already checks.
func appPackageNames() []string { return nil }

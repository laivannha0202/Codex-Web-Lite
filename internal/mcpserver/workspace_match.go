package mcpserver

import (
	"path/filepath"
	"runtime"
	"strings"
)

// sameWorkspace compares two workspace roots after canonicalization, tolerating
// Windows short names (8.3), symlink resolution, case and trailing separators,
// so a capability bound to one root matches the turn's own root.
func sameWorkspace(a, b string) bool {
	ca, cb := canonicalDir(a), canonicalDir(b)
	if ca == "" || cb == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func canonicalDir(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return filepath.Clean(abs)
}

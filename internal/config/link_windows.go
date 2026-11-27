//go:build windows

package config

import "os"

// hardLinkCount is not exposed by the Windows file attributes cwl reads. The
// symlink and regular-file checks still apply; see docs/SECURITY.md for the
// residual limitation.
func hardLinkCount(os.FileInfo) (uint64, bool) { return 0, false }

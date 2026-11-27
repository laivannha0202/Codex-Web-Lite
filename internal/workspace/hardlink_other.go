//go:build !windows && !unix

package workspace

import "os"

// hardLinks is unavailable here; the root handle still refuses escapes.
func hardLinks(*os.File) (uint64, bool) { return 0, false }

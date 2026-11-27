//go:build !windows

package config

import (
	"os"
	"syscall"
)

// hardLinkCount reports the link count. A second hard link to a credential file
// lets another path read it after the private tree is deleted.
func hardLinkCount(fi os.FileInfo) (uint64, bool) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink), true
	}
	return 0, false
}

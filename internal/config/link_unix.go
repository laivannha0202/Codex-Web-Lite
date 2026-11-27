//go:build unix

package config

import (
	"os"
	"syscall"
)

// hardLinkCount reports the link count. A second hard link to a credential file
// lets another path read it after the private tree is deleted.
func hardLinkCount(path string) (uint64, bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, false
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink), true
	}
	return 0, false
}

//go:build unix

package workspace

import (
	"os"
	"syscall"
)

// hardLinks reports the link count of the open file.
func hardLinks(f *os.File) (uint64, bool) {
	fi, err := f.Stat()
	if err != nil {
		return 0, false
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink), true
	}
	return 0, false
}

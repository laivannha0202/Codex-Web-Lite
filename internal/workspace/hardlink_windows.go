//go:build windows

package workspace

import (
	"os"
	"syscall"
)

// hardLinks reports the link count through the open handle, the only Windows
// API that exposes it: a second hard link can read the same bytes from outside
// the workspace.
func hardLinks(f *os.File) (uint64, bool) {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return 0, false
	}
	return uint64(info.NumberOfLinks), true
}

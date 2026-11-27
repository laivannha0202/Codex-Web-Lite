//go:build windows

package workspace

import (
	"os/exec"
	"syscall"
)

// setHideWindow keeps a console window from flashing for each helper process
// and detaches it from the MCP server's console.
func setHideWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

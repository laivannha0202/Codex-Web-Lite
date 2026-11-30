//go:build windows

package workspace

import (
	"os/exec"
	"syscall"
)

// ShellCommand is the shell a command string runs in. It is exported so a
// caller that wraps the command (an OS sandbox) keeps the operator's shell
// quoting.
func ShellCommand(command string) (string, []string) { return shellCommand(command) }

// setHideWindow keeps a console window from flashing for each helper process
// and detaches it from the MCP server's console.
func setHideWindow(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

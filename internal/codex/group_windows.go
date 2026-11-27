//go:build windows

package codex

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the child in its own console process group, so a
// targeted CTRL_BREAK reaches only the native tree and not this client.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200} // CREATE_NEW_PROCESS_GROUP
}

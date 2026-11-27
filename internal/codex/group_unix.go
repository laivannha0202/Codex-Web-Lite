//go:build !windows

package codex

import (
	"os/exec"
	"syscall"
)

// setProcessGroup makes the child its own process-group leader, so retiring the
// group reaches every descendant that stayed in it.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

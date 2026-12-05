//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
)

// setProcessGroup makes the child its own process-group leader, so retiring the
// group reaches every descendant that stayed in it.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func startGuarded(cmd *exec.Cmd) (*treeGuard, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	tree, _ := attachTree(cmd.Process)
	return tree, nil
}

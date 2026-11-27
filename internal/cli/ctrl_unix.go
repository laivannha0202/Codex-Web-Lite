//go:build !windows

package cli

import (
	"os"
	"os/exec"
	"syscall"
)

func newProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// signalInterrupt sends SIGINT to the child's process group only.
func signalInterrupt(p *os.Process) error { return syscall.Kill(-p.Pid, syscall.SIGINT) }

// supportsSigterm reports a real SIGTERM path.
const supportsSigterm = true

// signalTerm sends SIGTERM to the child's process group only.
func signalTerm(p *os.Process) error { return syscall.Kill(-p.Pid, syscall.SIGTERM) }

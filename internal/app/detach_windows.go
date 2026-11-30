//go:build windows

package app

import (
	"os/exec"
	"syscall"
)

// detach starts a child that survives this process and shows no console window:
// the provider a launcher starts must outlive the Codex session it enabled.
func detach(cmd *exec.Cmd) {
	const (
		createNewProcessGroup = 0x00000200
		detachedProcess       = 0x00000008
		createNoWindow        = 0x08000000
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup | detachedProcess | createNoWindow,
		HideWindow:    true,
	}
}

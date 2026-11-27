//go:build windows

package cli

import (
	"os"
	"os/exec"
	"syscall"
)

// newProcessGroup starts the child in its own console process group so a
// targeted CTRL_BREAK reaches only that child, exactly as Ctrl+C would.
func newProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200} // CREATE_NEW_PROCESS_GROUP
}

// signalInterrupt delivers CTRL_BREAK, which Go maps to os.Interrupt. Windows
// has no signal for another process, so the console event is the real path.
func signalInterrupt(p *os.Process) error { return consoleCtrlEvent(1, p.Pid) }

// supportsSigterm is false: Windows console apps have no deliverable SIGTERM,
// and CTRL_C_EVENT cannot be limited to one process group.
const supportsSigterm = false

// signalTerm falls back to CTRL_BREAK, the only targeted console control event.
func signalTerm(p *os.Process) error { return consoleCtrlEvent(1, p.Pid) }

func consoleCtrlEvent(event uintptr, pid int) error {
	dll := syscall.NewLazyDLL("kernel32.dll")
	proc := dll.NewProc("GenerateConsoleCtrlEvent")
	if r, _, err := proc.Call(event, uintptr(pid)); r == 0 {
		return err
	}
	return nil
}

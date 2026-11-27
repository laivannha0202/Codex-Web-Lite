//go:build !windows

package proc

import (
	"os"
	"syscall"
)

// treeGuard ends the child's whole process group. The child is its own group
// leader (setProcessGroup), so one signal reaches every descendant that stayed
// in it.
type treeGuard struct{ pid int }

func attachTree(proc *os.Process) (*treeGuard, error) { return &treeGuard{pid: proc.Pid}, nil }

func (t *treeGuard) kill() error {
	if t == nil || t.pid <= 0 {
		return nil
	}
	if err := syscall.Kill(-t.pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		return err
	}
	return nil
}

func (t *treeGuard) close() {}

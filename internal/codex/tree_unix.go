//go:build !windows

package codex

import (
	"os"
	"syscall"
	"time"
)

// treeGuard ends the child's whole process group. The child is started as its
// own group leader, so one signal reaches every descendant that stayed in it.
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

// raceFree is a no-op placeholder documenting that no job object exists here.
var _ = time.Second

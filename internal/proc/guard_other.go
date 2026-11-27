//go:build !windows && !unix

package proc

import "os"

// treeGuard is a no-op where neither job objects nor process groups exist;
// Kill still terminates the direct child.
type treeGuard struct{}

func attachTree(*os.Process) (*treeGuard, error) { return nil, nil }

func (t *treeGuard) kill() error { return nil }
func (t *treeGuard) close()      {}

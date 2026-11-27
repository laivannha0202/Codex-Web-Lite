//go:build !windows

package workspace

import "os/exec"

func setHideWindow(*exec.Cmd) {}

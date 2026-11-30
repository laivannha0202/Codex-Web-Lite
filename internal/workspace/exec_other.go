//go:build !windows

package workspace

import "os/exec"

func setHideWindow(*exec.Cmd) {}

// ShellCommand is the shell a command string runs in, exported for callers that
// wrap the command in containment and must keep the shell's quoting.
func ShellCommand(command string) (string, []string) { return shellCommand(command) }

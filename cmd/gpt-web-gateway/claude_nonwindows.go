//go:build !windows

package main

import (
	"context"
	"errors"
	"os/exec"
)

func trustedClaudeSignature(string) bool { return false }
func hideClaudeCommand(*exec.Cmd)        {}
func runClaudeConsole(context.Context, string, string, []string, []string) error {
	return errors.New("Claude Code console requires Windows x64")
}

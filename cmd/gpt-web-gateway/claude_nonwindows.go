//go:build !windows

package main

import (
	"context"
	"errors"
	"io"
	"os/exec"
)

func trustedClaudeSignature(string) bool { return false }
func hideClaudeCommand(*exec.Cmd)        {}
func runClaudeConsole(context.Context, string, string, []string, []string) error {
	return errors.New("Claude Code console requires Windows x64")
}

func configureClaudeLauncher(context.Context, string, string, string, string, io.Writer) error {
	return errors.New("Claude Code launcher requires Windows x64")
}

func checkClaudeManagedPolicy() error {
	return errors.New("Claude Code launcher requires Windows x64")
}

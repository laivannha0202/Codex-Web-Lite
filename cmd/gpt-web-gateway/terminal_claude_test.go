package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/folderpicker"
)

func TestTerminalClaudeArgumentsKeepManagedPolicy(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		action string
		extra  []string
	}{
		{nil, "session", nil},
		{[]string{"--version"}, "version", nil},
		{[]string{"--help"}, "help", nil},
		{[]string{"-p", "--dangerously-skip-permissions"}, "session", []string{"--print", "--", "--dangerously-skip-permissions"}},
		{[]string{"--model", "other"}, "", nil},
		{[]string{"--mcp-config", "other.json"}, "", nil},
		{[]string{"auth", "login"}, "", nil},
	} {
		action, extra, err := terminalClaudeArgs(tc.args)
		if action != tc.action || !slices.Equal(extra, tc.extra) || (err == nil) != (tc.action != "") {
			t.Errorf("arguments %q: action %q, extra %q, error %v", tc.args, action, extra, err)
		}
	}
}

func TestTerminalProjectPathKeepsSubfolderAndUsesPickerForHome(t *testing.T) {
	base := t.TempDir()
	t.Setenv("USERPROFILE", base)
	t.Setenv("HOME", base)
	data := filepath.Join(base, "Gateway")
	child := filepath.Join(base, "Project Without Git", "subfolder")
	for _, path := range []string{data, child} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	expected, err := filepath.EvalSymlinks(child)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	root, err := terminalProjectPath(ctx, child, data, func(context.Context) (string, error) {
		t.Fatal("a project subfolder should not open the picker")
		return "", nil
	})
	if err != nil || root != expected {
		t.Fatalf("workspace = %q, %v", root, err)
	}
	calls := 0
	root, err = terminalProjectPath(ctx, base, data, func(context.Context) (string, error) {
		calls++
		if calls == 1 {
			return data, nil
		}
		return child, nil
	})
	if err != nil || root != expected || calls != 2 {
		t.Fatalf("picked workspace = %q, calls = %d, error = %v", root, calls, err)
	}
	_, err = terminalProjectPath(ctx, base, data, func(context.Context) (string, error) {
		return "", folderpicker.ErrCancelled
	})
	if !errors.Is(err, folderpicker.ErrCancelled) {
		t.Fatalf("cancelled picker = %v", err)
	}
}

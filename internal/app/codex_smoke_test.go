package app

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestCodexConsumesWebHandoff uses real Codex and the installed profile. The
// test supplies the conversation's reply as a fixture over MCP or the CLI.
func TestCodexConsumesWebHandoff(t *testing.T) {
	if os.Getenv("CWL_PROVIDER_SMOKE") != "1" {
		t.Skip("set CWL_PROVIDER_SMOKE=1, CWL_SMOKE_BIN and CWL_CODEX_BIN")
	}
	cwl, codex := os.Getenv("CWL_SMOKE_BIN"), os.Getenv("CWL_CODEX_BIN")
	if cwl == "" || codex == "" {
		t.Fatal("CWL_SMOKE_BIN and CWL_CODEX_BIN are required")
	}
	t.Setenv("CWL_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	root := t.TempDir()
	m, err := New(Options{Version: "smoke"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	cfg := m.SettingsQuiet().Provider
	cfg.Addr, cfg.Harness, cfg.Policy, cfg.Roots = freePair(t), true, "read-only", []string{root}
	if err := m.SaveProvider(cfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, cwl, args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cwl %s: %v", args[0], err)
		}
		return string(out)
	}
	run("install", "--profile-only")
	if err := m.StartProvider(ctx); err != nil {
		t.Fatal(err)
	}
	defer m.StopProvider()
	token, err := m.ProviderToken()
	if err != nil {
		t.Fatal(err)
	}
	mcpToken, err := m.MCPToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, viaMCP := range []bool{true, false} {
		marker := "FIXTURE_CLI_HANDOFF"
		request := "Check the manual CLI handoff."
		if viaMCP {
			marker = "FIXTURE_MCP_HANDOFF"
			request = "Check the MCP handoff."
		}
		turn, stop := context.WithCancel(ctx)
		defer stop()
		cmd := exec.CommandContext(turn, codex, "-p", "cwl", "exec", "--skip-git-repo-check", "--sandbox", "read-only", request)
		cmd.Dir = root
		cmd.Env = append(envWithout(envWithout(os.Environ(), "OPENAI_API_KEY"), "CWL_LOCAL_TOKEN"), "CWL_LOCAL_TOKEN="+token)
		var output []byte
		var codexErr error
		ended := make(chan struct{})
		go func() {
			output, codexErr = cmd.CombinedOutput()
			close(ended)
		}()
		defer func() {
			stop()
			<-ended
		}()
		var id, prompt string
		wait := time.NewTicker(25 * time.Millisecond)
		defer wait.Stop()
		for id == "" {
			select {
			case <-ctx.Done():
				t.Fatal("Codex never queued a handoff")
			case <-ended:
				t.Fatalf("Codex exited before handoff: %v\n%s", codexErr, output)
			case <-wait.C:
			}
			for _, task := range m.prov.Board().Tasks() {
				if task.State == "new" && (!viaMCP || task.TurnHandle != "") {
					id = task.ID
					if viaMCP {
						prompt, err = m.prov.TaskPrompt(id)
						if err != nil {
							t.Fatal(err)
						}
					}
					break
				}
			}
		}
		if viaMCP {
			_, rest, found := strings.Cut(prompt, "Handle: ")
			handle, _, _ := strings.Cut(rest, "\n")
			if !found || strings.TrimSpace(handle) == "" {
				t.Fatal("handoff missing a turn handle")
			}
			callWith(t, m.MCPURL(), mcpToken, "task_deliver", map[string]any{"turn": strings.TrimSpace(handle), "text": marker})
		} else {
			run("web", "claim", id)
			run("web", "push", id, "--text", marker)
			run("web", "finish", id)
		}
		<-ended
		if codexErr != nil || !strings.Contains(string(output), marker) {
			t.Fatalf("Codex did not complete via %s: %v\n%s", marker, codexErr, output)
		}
	}
}

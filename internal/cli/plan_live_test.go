package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPlanLiveCoding uses an operator-authorized saved account and consumes its
// plan usage. The fixture workspace and Codex home are private to this run.
func TestPlanLiveCoding(t *testing.T) {
	if os.Getenv("CWL_LIVE_PLAN") != "1" {
		t.Skip("requires explicit CWL_LIVE_PLAN=1 and a saved, plan-authorized account")
	}
	bin, model := os.Getenv("CWL_SMOKE_BIN"), os.Getenv("CWL_LIVE_MODEL")
	if !filepath.IsAbs(bin) || model == "" {
		t.Fatal("set CWL_SMOKE_BIN to the absolute RC path and CWL_LIVE_MODEL to an authorized model slug")
	}
	root := t.TempDir()
	t.Setenv("CODEX_HOME", t.TempDir())
	files := map[string]string{
		"go.mod":        "module example.com/cwlfixture\n\ngo 1.25.0\n",
		"total.go":      "package fixture\n\nfunc Total(a, b int) int { return a - b }\n",
		"total_test.go": "package fixture\n\nimport \"testing\"\n\nfunc TestTotal(t *testing.T) { if got := Total(5, 3); got != 8 { t.Errorf(\"got %d, want 8\", got) } }\n",
		"README.md":     "Total must return the sum of its arguments. Run go build ./... and go test ./... to verify. Do not edit the test.\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	goCmd := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir = root
		return cmd.CombinedOutput()
	}
	if out, err := goCmd("test", "./..."); err == nil || !bytes.Contains(out, []byte("got 2, want 8")) {
		t.Fatalf("initial fixture did not fail as expected: %v %s", err, out)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	args := []string{"plan", "codex", "--addr", addr, "--model", model, "--no-subagents"}
	if account := os.Getenv("CWL_LIVE_ACCOUNT"); account != "" {
		args = append(args, "--account", account)
	}
	args = append(args, "--", "exec", "--json", "--ephemeral", "--skip-git-repo-check",
		"Read the fixture README and run go test ./... first. Fix the failing implementation, run go build ./... and go test ./..., then summarize the result.")
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = root
	started := time.Now()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("authorized Codex turn did not complete: %v", err)
	}
	var built, tested, completed bool
	for line := range strings.SplitSeq(string(out), "\n") {
		var event struct {
			Type string
			Item struct {
				Type, Command string
				ExitCode      *int `json:"exit_code"`
			}
		}
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		completed = completed || event.Type == "turn.completed"
		if event.Type == "item.completed" && event.Item.Type == "command_execution" && event.Item.ExitCode != nil && *event.Item.ExitCode == 0 {
			built = built || strings.Contains(event.Item.Command, "go build")
			tested = tested || strings.Contains(event.Item.Command, "go test")
		}
	}
	if !built || !tested || !completed {
		t.Fatalf("native event evidence missing: built=%t tested=%t completed=%t", built, tested, completed)
	}
	for name, before := range files {
		after, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || (string(after) != before) != (name == "total.go") {
			t.Fatalf("unexpected fixture result for %s: %v", name, err)
		}
	}
	if output, err := goCmd("test", "./..."); err != nil {
		t.Fatalf("independent test: %v %s", err, output)
	}
	t.Logf("provider=chatgpt-plan requested_model=%s started=%s wall=%v changed=total.go build_exit=0 test_exit=0 turn=completed manual_handoffs=0",
		model, started.UTC().Format(time.RFC3339), time.Since(started))
}

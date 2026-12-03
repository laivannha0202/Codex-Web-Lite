package mcpserver

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

// TestMCPPathHasNoInferenceOrCredentials guards the MCP tool path: no package
// reachable from the tool server may reach an inference endpoint, a ChatGPT
// plan credential, or the retired Codex app-server code. cmd/cwl is the
// composition root and intentionally reaches both providers; the tool packages
// must not.
func TestMCPPathHasNoInferenceOrCredentials(t *testing.T) {
	bannedImports := []string{
		"internal/auth",
		"internal/session",
		"internal/rpc",
		"internal/codex",
		"internal/cli/chat",
		"internal/localapi",
		"internal/chatgptplan",
	}
	bannedText := []string{
		"chatgpt.com/backend-api",
		"chat/completions",
		"responses.create",
		"originator=codex_cli",
	}

	root := filepath.Join("..", "..")
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	cmd := exec.Command(goBin, "list", "-deps", "./internal/mcpserver", "./internal/workspace", "./internal/tunnel", "./internal/proc")
	cmd.Dir = root
	cmd.Env = proc.ChildEnv()
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if !strings.HasPrefix(dep, "github.com/laivannha0202/codex-web-lite/") {
			continue
		}
		for _, b := range bannedImports {
			if strings.HasSuffix(dep, b) {
				t.Errorf("MCP tool path depends on %s: the tool server must not hold inference or token code", dep)
			}
		}
	}

	for _, dir := range []string{"internal/mcpserver", "internal/workspace", "internal/tunnel", "internal/proc", "cmd/cwl"} {
		entries, err := os.ReadDir(filepath.Join(root, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || e.Name() == "boundary_test.go" {
				continue // this file carries the needles themselves
			}
			body, err := os.ReadFile(filepath.Join(root, dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			for _, needle := range bannedText {
				if strings.Contains(string(body), needle) {
					t.Errorf("%s/%s mentions %q: no inference endpoint belongs in the MCP path", dir, e.Name(), needle)
				}
			}
		}
	}
}

// TestToolServerCannotReachTheModelProvider keeps the two halves apart: the
// package that answers ChatGPT's tool calls has no import path to the provider,
// so no tunneled call can turn into an inference request.
func TestToolServerCannotReachTheModelProvider(t *testing.T) {
	root := filepath.Join("..", "..")
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	for _, pkg := range []string{"./internal/mcpserver", "./internal/workspace", "./internal/tunnel", "./internal/proc"} {
		cmd := exec.Command(goBin, "list", "-deps", pkg)
		cmd.Dir = root
		cmd.Env = proc.ChildEnv()
		out, err := cmd.Output()
		if err != nil {
			t.Skipf("go list unavailable: %v", err)
		}
		if strings.Contains(string(out), "codex-web-lite/internal/localapi") || strings.Contains(string(out), "codex-web-lite/internal/chatgptplan") {
			t.Errorf("%s reaches a model provider: the tool server must not hold the inference path", pkg)
		}
	}
}

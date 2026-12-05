//go:build windows

package proc_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// sandboxForTest is the operator's real containment, or a skip: this test proves
// OS isolation, so a host without a usable sandbox cannot prove anything.
func sandboxForTest(t *testing.T, root string) *proc.Sandbox {
	t.Helper()
	bin := integration.Discover(integration.Home()).Bin
	if bin == "" {
		t.Skip("no native Codex binary: no sandbox to test")
	}
	sb := &proc.Sandbox{Codex: bin, Workdir: root,
		Roots: []string{filepath.Join(root, ".cwl-cache")},
		Deny:  []string{t.TempDir(), t.TempDir()},
		Shell: workspace.ShellCommand}
	if !sb.Detect() {
		t.Skipf("this host's Codex sandbox could not be verified: %s", sb.DetectionReason())
	}
	return sb
}

func runIn(t *testing.T, sb *proc.Sandbox, command string) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	exe, args, extra, cleanup, err := sb.Command(command)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	defer cleanup()
	p, err := proc.Start(ctx, exe, sb.Workdir, args, append(proc.ChildEnv(), extra...))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var out strings.Builder
	buf := make([]byte, 8192)
	for {
		n, err := p.Reader().Read(buf)
		out.Write(buf[:n])
		if err != nil {
			break
		}
	}
	<-p.Done()
	_ = p.Stop(time.Second)
	if b, err := os.ReadFile(filepath.Join(sb.Workdir, "err.txt")); err == nil {
		out.WriteString(string(b))
	}
	return out.String(), p.Cmd.ProcessState != nil && p.Cmd.ProcessState.Success()
}

// TestSandboxConfinesACommand is the containment contract: a command writes in
// its workspace, cannot write outside it, cannot read this install's state or
// the operator's Codex home, and has no network. A job object still bounds its
// tree.
func TestSandboxConfinesACommand(t *testing.T) {
	root := t.TempDir()
	sb := sandboxForTest(t, root)

	if out, ok := runIn(t, sb, `echo inside>in.txt`); !ok {
		t.Fatalf("write inside failed: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "in.txt")); err != nil {
		t.Fatalf("the sandboxed write did not land in the workspace: %v", err)
	}

	outside := filepath.Join(t.TempDir(), "out.txt")
	runIn(t, sb, `echo out> `+outside)
	if _, err := os.Stat(outside); err == nil {
		t.Errorf("a contained command wrote outside its workspace: %s", outside)
	}

	if !sb.ReadIsolated() {
		t.Errorf("the probe measured no read confinement, so this contract is unproven")
	}
	for _, secret := range []string{filepath.Join(integration.StateDir(), "mcp-token"), filepath.Join(integration.Home(), "config.toml")} {
		if _, err := os.Stat(secret); err != nil {
			continue
		}
		out, _ := runIn(t, sb, `powershell -NoProfile -Command "try{(Get-Content '`+secret+`' -Raw).Length}catch{'CWL_READ_BLOCKED'}"`)
		if !strings.Contains(out, "CWL_READ_BLOCKED") {
			t.Errorf("a contained command read %s: %q", secret, out)
		}
	}

	out, _ := runIn(t, sb, `powershell -NoProfile -Command "try{(Invoke-WebRequest -UseBasicParsing -TimeoutSec 6 https://example.com).StatusCode}catch{'CWL_NET_BLOCKED'}"`)
	if !strings.Contains(out, "CWL_NET_BLOCKED") {
		t.Errorf("a contained command reached the network: %q", out)
	}
}

// TestSandboxBuildsAndTests proves the point of containment: the work that made
// every command ask a human — build and test — runs unattended inside it.
func TestSandboxBuildsAndTests(t *testing.T) {
	// The command runs through the operator's own shell, so the toolchain must be
	// reachable by name: a quoted absolute path is the shell's problem, not the
	// sandbox's.
	if _, err := exec.LookPath("go"); err != nil {
		dir := filepath.Join("D:", string(filepath.Separator), "tools", "go", "bin")
		if _, statErr := os.Stat(filepath.Join(dir, "go.exe")); statErr != nil {
			t.Skip("no Go toolchain on PATH: nothing to build")
		}
		t.Setenv("PATH", dir+";"+os.Getenv("PATH"))
	}
	root := t.TempDir()
	sb := sandboxForTest(t, root)
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module sbxproj\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { println(\"ok\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main_test.go"), []byte("package main\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { if 1 != 1 { t.Fatal(\"x\") } }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, ok := runIn(t, sb, `go version >err.txt 2>&1`); !ok {
		t.Fatalf("go version did not run inside the sandbox: %q", out)
	}
	if out, ok := runIn(t, sb, `go build -o app.exe . >err.txt 2>&1`); !ok {
		t.Fatalf("go build did not run inside the sandbox: exit ok=%v out=%q", ok, out)
	}
	if _, err := os.Stat(filepath.Join(root, "app.exe")); err != nil {
		t.Fatalf("the sandboxed build wrote no binary: %v", err)
	}
	if out, ok := runIn(t, sb, `go test ./... >err.txt 2>&1`); !ok {
		t.Fatalf("go test did not run inside the sandbox: %q", out)
	} else if b, err := os.ReadFile(filepath.Join(root, "err.txt")); err == nil && strings.Contains(string(b), "no test files") {
		t.Logf("tests: %s", strings.TrimSpace(string(b)))
	}
}

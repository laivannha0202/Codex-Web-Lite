package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	// Every dispatch test runs against throwaway state: CWL_HOME, the install
	// directory and CODEX_HOME all point inside one temp dir, and the user PATH
	// writes are swapped out. Nothing here may touch the operator's install,
	// credentials, launchers or PATH.
	isolate(t)
	var out, errb bytes.Buffer
	code := Run(context.Background(), Env{Stdout: &out, Stderr: &errb}, args)
	return out.String(), errb.String(), code
}

// TestHelpVersionAndUsage checks the dispatch. Bare cwl is the everyday entry —
// the dashboard — so it is run with a cancelled context: nothing is served and
// no port is bound, but the dispatch itself is proven.
func TestHelpVersionAndUsage(t *testing.T) {
	out, _, code := run(t, "version")
	if code != 0 || strings.TrimSpace(out) != Version {
		t.Fatalf("version: %q %d", out, code)
	}
	out, _, code = run(t, "help")
	if code != 0 || !strings.Contains(out, "MCP") || !strings.Contains(out, "tunnel") {
		t.Fatalf("help: %q", out)
	}
	_, errb, code := run(t, "nonsense")
	if code != 2 || !strings.Contains(errb, "unknown command") {
		t.Fatalf("unknown command: %q %d", errb, code)
	}
	isolate(t)
	ctx, stop := context.WithCancel(context.Background())
	stop()
	code = Run(ctx, Env{Stdout: os.Stdout, Stderr: os.Stderr}, nil)
	if code != 0 {
		t.Fatalf("bare cwl exit = %d, want 0", code)
	}
}

// TestProbeProvesTheEngine is the end-to-end check: a real MCP client lists the
// tools and invokes one over in-memory frames, with no network and no account.
func TestProbeProvesTheEngine(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errb, code := run(t, "mcp-probe", "--root", dir, "--invoke", "workspace_status")
	if code != 0 {
		t.Fatalf("probe exit %d: %s", code, errb)
	}
	if !strings.Contains(out, "read_file") || !strings.Contains(out, "ok: ") {
		t.Fatalf("probe output: %s", out)
	}
	if !strings.Contains(out, "19 tools") {
		t.Fatalf("tool count missing: %s", out)
	}
	_, errb, code = run(t, "mcp-probe", "--root", dir, "--invoke", "nope")
	if code == 0 || !strings.Contains(errb, "tool not advertised") {
		t.Fatalf("unknown tool: exit %d, %s", code, errb)
	}
}

func TestMCPHTTPRefusesPublicAddress(t *testing.T) {
	_, errb, code := run(t, "mcp", "--transport", "http", "--addr", "0.0.0.0:8765")
	if code != 2 || !strings.Contains(errb, "loopback") {
		t.Fatalf("public bind: exit %d, %s", code, errb)
	}
}

func TestDoctorRunsOffline(t *testing.T) {
	t.Setenv("CWL_HOME", t.TempDir())
	out, _, code := run(t, "doctor", "--root", t.TempDir())
	if code != 0 {
		t.Fatalf("doctor exit %d: %s", code, out)
	}
	if !strings.Contains(out, "build") || !strings.Contains(out, "workspace") {
		t.Fatalf("doctor output: %s", out)
	}
}

// TestDoctorReportsUnsetTunnelIdentity guards the pass/warn split: an unset
// variable must never be reported as configured.
func TestDoctorReportsUnsetTunnelIdentity(t *testing.T) {
	t.Setenv("CWL_HOME", t.TempDir())
	t.Setenv("CONTROL_PLANE_API_KEY", "")
	t.Setenv("CWL_TUNNEL_ID", "")
	out, _, code := run(t, "doctor", "--root", t.TempDir())
	if code != 0 {
		t.Fatalf("doctor exit %d: %s", code, out)
	}
	if !strings.Contains(out, "warn tunnel id") || !strings.Contains(out, "warn runtime api key") {
		t.Fatalf("unset identity reported as configured: %s", out)
	}
}

func TestTunnelNeedsIdentity(t *testing.T) {
	t.Setenv("CONTROL_PLANE_API_KEY", "")
	t.Setenv("CWL_TUNNEL_ID", "")
	t.Setenv("CWL_HOME", t.TempDir())
	_, errb, code := run(t, "tunnel", "--root", t.TempDir())
	if code == 0 || !strings.Contains(errb, "tunnel id") {
		t.Fatalf("tunnel without identity: exit %d, %s", code, errb)
	}
}

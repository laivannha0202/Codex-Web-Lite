package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

func newWS(t *testing.T, p Policy) *Workspace {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := Open(dir, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return w
}

func TestGitDoesNotDiscoverParentRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is required")
	}
	parent := t.TempDir()
	if output, err := exec.CommandContext(t.Context(), "git", "init", "-q", parent).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	child := filepath.Join(parent, "approved")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	ws, err := Open(child, Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if _, err := ws.Status(t.Context()); err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("Git must refuse parent repo discovery, got %v", err)
	}
}

func TestResolveRefusesEscape(t *testing.T) {
	w := newWS(t, Policy{})
	escapes := []string{"../outside", "../../etc/passwd", `..\x`}
	if root := os.Getenv("SystemDrive"); root != "" {
		escapes = append(escapes, root+`\Windows\win.ini`)
	} else {
		escapes = append(escapes, "/etc/passwd")
	}
	for _, p := range escapes {
		if _, err := w.Relative(p); !errors.Is(err, ErrDenied) {
			t.Fatalf("Relative(%q) err = %v, want ErrDenied", p, err)
		}
	}
	if _, err := w.Relative("a.txt"); err != nil {
		t.Fatalf("Relative(a.txt): %v", err)
	}
}

func TestRefusesSymlinkEscape(t *testing.T) {
	w := newWS(t, Policy{})
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(w.Root, "link")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	// The name is lexically inside the root; the root handle must still refuse
	// to follow it out.
	if res, err := w.ReadFile("link/secret.txt", 1, 0); err == nil {
		t.Fatalf("read through an escaping link succeeded: %q", res.Text)
	}
	if _, err := w.WriteFile(context.Background(), "link/planted.txt", "x", false, false); err == nil {
		t.Fatal("write through an escaping link succeeded")
	}
	if _, err := os.Stat(filepath.Join(outside, "planted.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a file appeared outside the workspace")
	}
}

func TestRefusesCredentialLikePaths(t *testing.T) {
	w := newWS(t, Policy{Write: true})
	for _, p := range []string{".env", "deploy.pem", ".ssh/id_rsa", "conf/app.key", "secrets/token.p12",
		"legacy/edge-web-profile/Local State", "legacy/tunnel-secrets/vault.key", "legacy/gateway-state.json"} {
		full := filepath.Join(w.Root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("SECRET"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := w.ReadFile(p, 1, 0); !errors.Is(err, ErrDenied) {
			t.Fatalf("ReadFile(%q) err = %v, want ErrDenied", p, err)
		}
		if _, err := w.WriteFile(context.Background(), p, "x", false, false); !errors.Is(err, ErrDenied) {
			t.Fatalf("WriteFile(%q) err = %v, want ErrDenied", p, err)
		}
		if includeCommandFile(p) {
			t.Fatalf("AppContainer snapshot included %q", p)
		}
	}
	entries, err := w.List("legacy", 3)
	if err != nil || len(entries) != 0 {
		t.Fatalf("workspace listing exposed Gateway data: %v, %v", entries, err)
	}
	if _, err := w.ApplyPatch(context.Background(), "--- a/.env\n+++ b/.env\n@@ -1 +1 @@\n-x\n+y\n", false); !errors.Is(err, ErrDenied) {
		t.Fatalf("patch touching .env: err = %v, want ErrDenied", err)
	}
}

func TestRefusesHardLinkedFile(t *testing.T) {
	w := newWS(t, Policy{})
	src := filepath.Join(w.Root, "a.txt")
	outside := filepath.Join(t.TempDir(), "other.txt")
	if err := os.Link(src, outside); err != nil {
		t.Skipf("hard link unsupported: %v", err)
	}
	if _, err := w.ReadFile("a.txt", 1, 0); !errors.Is(err, ErrDenied) {
		t.Fatalf("read of a hard-linked file: err = %v, want ErrDenied", err)
	}
}

func TestReadFileWindow(t *testing.T) {
	w := newWS(t, Policy{})
	res, err := w.ReadFile("a.txt", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "two\n" || res.Total != 3 || !res.Truncated {
		t.Fatalf("got %+v", res)
	}
}

func TestWriteDeniedWithoutPolicy(t *testing.T) {
	w := newWS(t, Policy{})
	if _, err := w.WriteFile(context.Background(), "b.txt", "x", false, false); !errors.Is(err, ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
	if _, err := os.Stat(filepath.Join(w.Root, "b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file was created despite read-only policy")
	}
}

func TestWriteCreateOnlyAndApproval(t *testing.T) {
	w := newWS(t, Policy{Write: true})
	if _, err := w.WriteFile(context.Background(), "a.txt", "x", true, false); err == nil {
		t.Fatal("create_only overwrote an existing file")
	}
	asked := 0
	w.Policy.Approve = func(_ context.Context, action, _ string) (bool, error) {
		asked++
		if action != "write file" {
			t.Fatalf("action = %q", action)
		}
		return false, nil
	}
	if _, err := w.WriteFile(context.Background(), "a.txt", "changed", false, false); !errors.Is(err, ErrDenied) {
		t.Fatalf("declined write: err = %v, want ErrDenied", err)
	}
	if asked != 1 {
		t.Fatalf("approver asked %d times", asked)
	}
	b, err := os.ReadFile(filepath.Join(w.Root, "a.txt"))
	if err != nil || string(b) != "one\ntwo\nthree\n" {
		t.Fatalf("declined write changed the file: %q %v", b, err)
	}
	w.Policy.Approve = func(context.Context, string, string) (bool, error) { return true, nil }
	if _, err := w.WriteFile(context.Background(), "sub/dir/new.txt", "hello", false, true); err != nil {
		t.Fatalf("write with parent dirs: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(w.Root, "sub", "dir", "new.txt")); err != nil || string(b) != "hello" {
		t.Fatalf("written file: %q %v", b, err)
	}
	// The temp file used for the atomic rename must not survive.
	entries, err := os.ReadDir(filepath.Join(w.Root, "sub", "dir"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("leftover temp files: %v", entries)
	}
}

func TestApplyPatchFailsClosed(t *testing.T) {
	w := newWS(t, Policy{Write: true})
	if _, err := w.ApplyPatch(context.Background(), "this is not a diff", true); err == nil {
		t.Fatal("bad patch was accepted")
	}
	if b, err := os.ReadFile(filepath.Join(w.Root, "a.txt")); err != nil || string(b) != "one\ntwo\nthree\n" {
		t.Fatalf("bad patch changed the tree: %q %v", b, err)
	}
}

func TestRunDeniedWithoutPolicy(t *testing.T) {
	w := newWS(t, Policy{})
	if _, err := w.Run(context.Background(), "echo hi", time.Second); !errors.Is(err, ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
}

func TestRunBoundsOutputAndExits(t *testing.T) {
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(os.Getenv("COMSPEC")); err != nil {
			t.Skip("no shell")
		}
	}
	w := newWS(t, Policy{Exec: true})
	w.MaxOut = 2048
	res, err := w.Run(context.Background(), "echo hi", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "hi") || res.ExitCode != 0 {
		t.Fatalf("run: %+v", res)
	}
}

func TestRunKillsTreeOnTimeout(t *testing.T) {
	// A command that really blocks on every platform this builds for: the shell
	// must still be running when the deadline fires, or the test proves nothing.
	blocking := "sleep 30"
	if runtime.GOOS == "windows" {
		blocking = "ping -n 60 127.0.0.1 > nul"
	}
	w := newWS(t, Policy{Exec: true})
	start := time.Now()
	res, err := w.Run(context.Background(), blocking, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut {
		t.Fatalf("timed_out = false, output %q", res.Output)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("timeout took %s", d)
	}
	// The tree is gone: the same blocking command re-run must finish by its own
	// deadline, not be stuck behind a survivor holding the directory.
	res, err = w.Run(context.Background(), "echo alive", 5*time.Second)
	if err != nil || res.TimedOut || !strings.Contains(res.Output, "alive") {
		t.Fatalf("the workspace did not survive the kill: %v %q", err, res.Output)
	}
}

func TestSearchAndGlob(t *testing.T) {
	w := newWS(t, Policy{})
	if err := os.WriteFile(filepath.Join(w.Root, "b.go"), []byte("package b\n\nfunc F() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hits, err := w.Search(regexp.MustCompile("func F"), "", "", 0)
	if err != nil || len(hits) != 1 || hits[0].Path != "b.go" {
		t.Fatalf("search: %+v %v", hits, err)
	}
	files, err := w.Glob("**/*.go", 0)
	if err != nil || len(files) != 1 || files[0] != "b.go" {
		t.Fatalf("glob: %v %v", files, err)
	}
	if _, err := w.Glob("", 0); err == nil {
		t.Fatal("empty glob accepted")
	}
}

func TestSearchSkipsCredentialFiles(t *testing.T) {
	w := newWS(t, Policy{})
	if err := os.WriteFile(filepath.Join(w.Root, ".env"), []byte("TOKEN=needle\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hits, err := w.Search(regexp.MustCompile("needle"), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("search returned a credential file: %+v", hits)
	}
}

func TestChildEnvDropsStateAndTokens(t *testing.T) {
	t.Setenv("CWL_MCP_TOKEN", "secret-token")
	t.Setenv("CONTROL_PLANE_API_KEY", "sk-secret")
	t.Setenv("OPENAI_API_KEY", "sk-secret2")
	t.Setenv("HTTPS_PROXY", "http://user:pass@proxy")
	for _, kv := range ChildEnvForTest() {
		for _, bad := range []string{"secret-token", "sk-secret", "user:pass"} {
			if strings.Contains(kv, bad) {
				t.Fatalf("child env leaked %q", kv)
			}
		}
	}
}

func TestPatchPathsParsesDiffHeaders(t *testing.T) {
	patch := "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n+b\n--- /dev/null\n+++ b/.env\n"
	got := strings.Join(PatchPaths(patch), ",")
	if !strings.Contains(got, "x.go") || !strings.Contains(got, ".env") {
		t.Fatalf("PatchPaths = %q", got)
	}
}

// TestRunAsksWhenNothingContainsIt is the fail-closed half of the command
// policy: without OS containment a command still needs a human, and a refusal
// means it did not run.
func TestRunAsksWhenNothingContainsIt(t *testing.T) {
	asked := 0
	w := newWS(t, Policy{Exec: true, Approve: func(context.Context, string, string) (bool, error) {
		asked++
		return false, nil
	}})
	if _, err := w.Run(context.Background(), "echo hi", 10*time.Second); !errors.Is(err, ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
	if asked != 1 {
		t.Fatalf("asked = %d, want 1", asked)
	}

	// A sandbox this host cannot run is not containment either.
	w = newWS(t, Policy{Exec: true, Sandbox: &proc.Sandbox{Codex: filepath.Join(t.TempDir(), "absent.exe"), Workdir: t.TempDir()},
		Approve: func(context.Context, string, string) (bool, error) { asked++; return false, nil }})
	if _, err := w.Run(context.Background(), "echo hi", 10*time.Second); !errors.Is(err, ErrDenied) {
		t.Fatalf("undetected sandbox: err = %v, want ErrDenied", err)
	}
	if asked != 2 {
		t.Fatalf("asked = %d, want 2", asked)
	}
}

// TestUnattendedExecNeedsReadIsolation is the fail-closed half of requirement
// 7: a session with no human never runs a command on a host whose sandbox only
// bounds writes, because nobody answers for what it could read.
func TestUnattendedExecNeedsReadIsolation(t *testing.T) {
	w := newWS(t, Policy{Exec: true, ExecRequiresIsolation: true,
		Sandbox: &proc.Sandbox{Codex: filepath.Join(t.TempDir(), "absent.exe"), Workdir: t.TempDir()}})
	_, err := w.Run(context.Background(), "echo SHOULD_NOT_RUN", 5*time.Second)
	if !errors.Is(err, ErrDenied) || !strings.Contains(err.Error(), "read isolation") {
		t.Fatalf("err = %v, want a read-isolation refusal", err)
	}
}

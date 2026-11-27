package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	return w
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
		if _, err := w.Resolve(p); !errors.Is(err, ErrDenied) {
			t.Fatalf("Resolve(%q) err = %v, want ErrDenied", p, err)
		}
	}
	if _, err := w.Resolve("a.txt"); err != nil {
		t.Fatalf("Resolve(a.txt): %v", err)
	}
}

func TestResolveRefusesSymlinkEscape(t *testing.T) {
	w := newWS(t, Policy{})
	outside := t.TempDir()
	link := filepath.Join(w.Root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := w.Resolve("link"); !errors.Is(err, ErrDenied) {
		t.Fatalf("Resolve(link) err = %v, want ErrDenied", err)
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
	if _, err := w.WriteFile("b.txt", "x", false, false); !errors.Is(err, ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
	if _, err := os.Stat(filepath.Join(w.Root, "b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file was created despite read-only policy")
	}
}

func TestWriteCreateOnly(t *testing.T) {
	w := newWS(t, Policy{Write: true})
	if _, err := w.WriteFile("a.txt", "x", true, false); err == nil {
		t.Fatal("create_only overwrote an existing file")
	}
	res, err := w.WriteFile("sub/new.txt", "hi", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.Bytes != 2 {
		t.Fatalf("got %+v", res)
	}
}

func TestApplyPatchFailsClosed(t *testing.T) {
	w := newWS(t, Policy{Write: true})
	bad := "--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-not there\n+x\n"
	if _, err := w.ApplyPatch(context.Background(), bad, false); err == nil {
		t.Fatal("check accepted a patch that cannot apply")
	}
	good := "--- a/a.txt\n+++ b/a.txt\n@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three\n"
	if _, err := w.ApplyPatch(context.Background(), good, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(w.Root, "a.txt"))
	if !strings.HasPrefix(strings.ReplaceAll(string(got), "\r\n", "\n"), "one\nTWO\n") {
		t.Fatalf("patch not applied: %q", got)
	}
}

func TestRunDeniedWithoutPolicy(t *testing.T) {
	w := newWS(t, Policy{})
	if _, err := w.Run(context.Background(), "echo hi", time.Second); !errors.Is(err, ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
}

func TestRunBoundsOutputAndExits(t *testing.T) {
	w := newWS(t, Policy{Exec: true})
	w.MaxOut = 200
	res, err := w.Run(context.Background(), "echo hi", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "hi") || res.ExitCode != 0 {
		t.Fatalf("got %+v", res)
	}
}

func TestSearchFindsLine(t *testing.T) {
	w := newWS(t, Policy{})
	m, err := w.Search("two", ".", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(m) != 1 || m[0].Line != 2 {
		t.Fatalf("got %+v", m)
	}
}

func TestCleanEnvDropsStateAndTokens(t *testing.T) {
	t.Setenv("CWL_MCP_TOKEN", "secret")
	t.Setenv("OPENAI_API_KEY", "sk-x")
	for _, kv := range cleanEnv() {
		switch {
		case strings.HasPrefix(kv, "CWL_"):
			t.Fatalf("CWL_* leaked: %s", kv)
		case strings.HasPrefix(kv, "OPENAI_API_KEY="):
			t.Fatalf("api key leaked")
		}
	}
}

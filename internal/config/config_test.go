package config_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

func paths(t *testing.T) config.Paths {
	t.Helper()
	root := t.TempDir()
	t.Setenv(config.EnvDir, root)
	p, err := config.Resolve()
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return p
}

func TestResolveUsesEnvRoot(t *testing.T) {
	p := paths(t)
	if p.Root == "" || p.State != filepath.Join(p.Root, "state.json") {
		t.Fatalf("paths = %+v", p)
	}
	if fi, err := os.Stat(p.Profiles); err != nil || !fi.IsDir() {
		t.Fatalf("profiles dir missing: %v", err)
	}
}

func TestAtomicWriteIsPrivate(t *testing.T) {
	p := paths(t)
	if err := config.WriteAtomic(p.State, map[string]string{"a": "b"}); err != nil {
		t.Fatalf("write: %v", err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(p.State)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %o", perm)
		}
	}
	// A rewrite must not leave the temp file behind.
	if err := config.WriteAtomic(p.State, map[string]string{"a": "c"}); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	entries, err := os.ReadDir(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "state.json" && e.Name() != "profiles" {
			t.Fatalf("stray file %q", e.Name())
		}
	}
}

func TestStateRoundTrip(t *testing.T) {
	p := paths(t)
	in := config.State{ActiveProfile: "work", Mode: config.ModeChatGPTPlan, Sessions: []config.Session{{LocalID: "a", Status: "completed"}}}
	if err := config.SaveState(p, in); err != nil {
		t.Fatalf("save: %v", err)
	}
	out, err := config.LoadState(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if out.ActiveProfile != "work" || len(out.Sessions) != 1 || out.Sessions[0].LocalID != "a" {
		t.Fatalf("round trip = %+v", out)
	}
}

func TestMissingStateIsZero(t *testing.T) {
	p := paths(t)
	st, err := config.LoadState(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if st.ActiveProfile != "" || len(st.Sessions) != 0 {
		t.Fatalf("state = %+v", st)
	}
}

func TestProfilesAreIsolated(t *testing.T) {
	p := paths(t)
	a := config.Profile{ID: "a", ClientID: "oaiapp_a", AccessToken: "tok-a", RefreshToken: "ref-a", AccountID: "acct-a"}
	b := config.Profile{ID: "b", ClientID: "oaiapp_b", AccessToken: "tok-b", RefreshToken: "ref-b", AccountID: "acct-b"}
	if err := config.SaveProfile(p, a); err != nil {
		t.Fatalf("save a: %v", err)
	}
	if err := config.SaveProfile(p, b); err != nil {
		t.Fatalf("save b: %v", err)
	}
	got, err := config.LoadProfile(p, "b")
	if err != nil {
		t.Fatalf("load b: %v", err)
	}
	if got.AccessToken != "tok-b" || got.RefreshToken != "ref-b" {
		t.Fatalf("profile b borrowed another account's credentials: %+v", got)
	}
	all, err := config.ListProfiles(p)
	if err != nil || len(all) != 2 {
		t.Fatalf("list = %d, %v", len(all), err)
	}
	if err := config.DeleteProfile(p, "a"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	left, err := config.ListProfiles(p)
	if err != nil || len(left) != 1 || left[0].ID != "b" {
		t.Fatalf("after delete = %+v, %v", left, err)
	}
}

func TestLockIsExclusiveAndReleasable(t *testing.T) {
	p := paths(t)
	unlock, err := config.Lock(p)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	fi, err := os.Stat(p.Lock)
	if err != nil {
		t.Fatalf("lock file: %v", err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("lock mode = %o", fi.Mode().Perm())
	}
	unlock()
	if _, err := os.Stat(p.Lock); !os.IsNotExist(err) {
		t.Fatalf("lock not removed: %v", err)
	}
	unlock2, err := config.Lock(p)
	if err != nil {
		t.Fatalf("relock: %v", err)
	}
	unlock2()
}

func TestPlanScopeDetection(t *testing.T) {
	ok := config.Profile{Scopes: []string{"openid", "resource.invoke", "chatgpt.tokens.use.direct"}}
	if !ok.HasPlanScope() {
		t.Fatal("grant not detected")
	}
	missing := config.Profile{Scopes: []string{"openid", "resource.invoke"}}
	if missing.HasPlanScope() {
		t.Fatal("plan scope claimed without the grant")
	}
}

// TestValidProfileIDRejectsTraversal covers stored or typed ids escaping the
// private profiles directory.
func TestValidProfileIDRejectsTraversal(t *testing.T) {
	bad := []string{
		"", "..", "../x", "../../etc/passwd", "a/b", `a\b`, "a.b", "-lead", "_lead",
		"with space", "with\nnewline", "con:", strings.Repeat("a", 65),
	}
	for _, id := range bad {
		if config.ValidProfileID(id) {
			t.Errorf("config.ValidProfileID(%q) = true, want false", id)
		}
	}
	for _, id := range []string{"work", "a", "person-2", "A_b-9"} {
		if !config.ValidProfileID(id) {
			t.Errorf("config.ValidProfileID(%q) = false, want true", id)
		}
	}
}

// TestProfilePathRejectsInvalidID covers a path escaping on an empty id.
func TestProfilePathRejectsInvalidID(t *testing.T) {
	p := config.Paths{Profiles: filepath.Join(t.TempDir(), "profiles")}
	if got := p.ProfilePath("../../evil"); got != "" {
		t.Fatalf("ProfilePath = %q, want empty", got)
	}
	if got := p.ProfilePath(""); got != "" {
		t.Fatalf("empty id produced %q", got)
	}
}

// TestLoadProfileRefusesSymlink covers a link planted in the private tree
// redirecting credential reads.
func TestLoadProfileRefusesSymlink(t *testing.T) {
	root := t.TempDir()
	p := config.Paths{Root: root, Profiles: filepath.Join(root, "profiles")}
	if err := os.MkdirAll(p.Profiles, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"id":"work"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := p.ProfilePath("work")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := config.LoadProfile(p, "work"); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked profile was accepted: %v", err)
	}
	if err := config.SaveProfile(p, config.Profile{ID: "work"}); err == nil {
		t.Fatal("SaveProfile wrote through a symlink")
	}
}

// TestSaveProfileRefusesDirectory covers a directory squatting on the credential
// path, which would otherwise surface as a confusing write error later.
func TestSaveProfileRefusesDirectory(t *testing.T) {
	root := t.TempDir()
	p := config.Paths{Root: root, Profiles: filepath.Join(root, "profiles")}
	if err := os.MkdirAll(filepath.Join(p.Profiles, "work.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveProfile(p, config.Profile{ID: "work"}); err == nil {
		t.Fatal("SaveProfile accepted a directory at the credential path")
	}
}

// TestResolveRestrictsRoot is the regression for a credential directory that
// simply inherited read access from its parent: resolving the paths must make
// the root private, not merely report that it is not.
func TestResolveRestrictsRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cwl")
	if err := os.MkdirAll(root, 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvDir, root)
	p, err := config.Resolve()
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if err := config.CheckPrivateDir(p.Root); err != nil {
		t.Fatalf("root is still not private after resolve: %v", err)
	}
	if err := config.CheckPrivateDir(p.Profiles); err != nil {
		t.Fatalf("profiles directory is not private: %v", err)
	}
}

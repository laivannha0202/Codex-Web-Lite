package config_test

import (
	"os"
	"path/filepath"
	"runtime"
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

package config_test

import (
	"fmt"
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
		if e.Name() != "state.json" {
			t.Fatalf("stray file %q", e.Name())
		}
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	p := paths(t)
	st := config.DefaultSettings()
	st.Upsert(config.Connection{Name: "home", TunnelID: tid("1"), Workspace: "proj", Write: true})
	st.UpsertWorkspace(config.Workspace{Name: "proj", Path: filepath.Join(t.TempDir(), "proj")})
	st.Active = "home"
	if err := config.SaveSettings(p, st); err != nil {
		t.Fatalf("save: %v", err)
	}
	out, err := config.LoadSettings(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if out.Version != config.SettingsVersion || out.Active != "home" || len(out.Connections) != 1 {
		t.Fatalf("round trip = %+v", out)
	}
	if c, ok := out.Connection("home"); !ok || c.TunnelID != tid("1") || !c.Write {
		t.Fatalf("connection = %+v %v", c, ok)
	}
	if out.Dashboard.Addr != "127.0.0.1:8788" {
		t.Fatalf("dashboard addr = %q", out.Dashboard.Addr)
	}
}

func TestMissingSettingsIsDefault(t *testing.T) {
	p := paths(t)
	st, err := config.LoadSettings(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if st.Version != config.SettingsVersion || st.Dashboard.Addr != "127.0.0.1:8788" || len(st.Connections) != 0 {
		t.Fatalf("defaults = %+v", st)
	}
	// Loading a fresh install writes the file, so the next start reads it.
	if _, err := os.Stat(p.SettingsPath()); err != nil {
		t.Fatalf("settings not created: %v", err)
	}
}

func TestLegacyStateIsArchivedNotRead(t *testing.T) {
	p := paths(t)
	legacy := `{"active_profile":"work","mode":"chatgpt-plan","sessions":[{"local_id":"a"}],
	"access_token":"must-never-be-read-again"}`
	if err := os.WriteFile(p.State, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadSettings(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(st.Connections) != 0 || st.Active != "" {
		t.Fatalf("legacy state leaked into settings: %+v", st)
	}
	if _, err := os.Stat(p.State + ".v1.bak"); err != nil {
		t.Fatalf("legacy file not archived: %v", err)
	}
	if _, err := os.Stat(p.State); !os.IsNotExist(err) {
		t.Fatalf("legacy file still in place: %v", err)
	}
	b, err := os.ReadFile(p.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "must-never-be-read-again") {
		t.Fatal("legacy token copied into settings")
	}
}

func TestNewerSettingsIsRefused(t *testing.T) {
	p := paths(t)
	if err := os.WriteFile(p.SettingsPath(), []byte(`{"version":9999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadSettings(p); err == nil {
		t.Fatal("a newer schema was accepted")
	}
}

func TestOlderSettingsIsMigrated(t *testing.T) {
	p := paths(t)
	if err := os.WriteFile(p.SettingsPath(), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadSettings(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if st.Version != config.SettingsVersion {
		t.Fatalf("version not migrated: %d", st.Version)
	}
	b, err := os.ReadFile(p.SettingsPath())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), fmt.Sprintf(`"version": %d`, config.SettingsVersion)) {
		t.Fatalf("migration not persisted: %s", b)
	}
	if st.Provider.ProviderAddr() != config.DefaultProvider || st.Provider.TimeoutS != 900 {
		t.Fatalf("provider defaults not applied: %+v", st.Provider)
	}
	// An upgraded install must keep asking for every side effect: the new policy
	// field defaults to manual, never to autonomous.
	if st.Provider.Policy != config.PolicyManual {
		t.Fatalf("upgrade chose policy %q, want %q", st.Provider.Policy, config.PolicyManual)
	}
}

// TestSettingsRefuseUnsafeEntries covers entries that cannot mean what they say:
// a name that is not a label, a relative workspace path, duplicates, and a
// dangling active connection.
func TestSettingsRefuseUnsafeEntries(t *testing.T) {
	p := paths(t)
	st := config.DefaultSettings()
	st.Connections = []config.Connection{
		{Name: "../escape", TunnelID: tid("1")},
		{Name: "no-id"},
		{Name: "dup", TunnelID: tid("2")},
		{Name: "dup", TunnelID: tid("3")},
	}
	st.Workspaces = []config.Workspace{
		{Name: "rel", Path: "relative/path"},
		{Name: "ok", Path: filepath.Join(t.TempDir(), "w")},
	}
	st.Active = "missing"
	if err := config.SaveSettings(p, st); err != nil {
		t.Fatalf("save: %v", err)
	}
	out, err := config.LoadSettings(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(out.Connections) != 1 || out.Connections[0].Name != "dup" || out.Connections[0].TunnelID != tid("2") {
		t.Fatalf("connections = %+v", out.Connections)
	}
	if len(out.Workspaces) != 1 || out.Workspaces[0].Name != "ok" {
		t.Fatalf("workspaces = %+v", out.Workspaces)
	}
	if out.Active != "" {
		t.Fatalf("active still points at a removed connection: %q", out.Active)
	}
}

func TestRemoveConnectionClearsActive(t *testing.T) {
	st := config.DefaultSettings()
	st.Upsert(config.Connection{Name: "a", TunnelID: tid("a")})
	st.Upsert(config.Connection{Name: "b", TunnelID: tid("b")})
	st.Active = "a"
	st.Remove("a")
	if len(st.Connections) != 1 || st.Active != "" {
		t.Fatalf("remove = %+v active=%q", st.Connections, st.Active)
	}
}

func TestRemoveWorkspaceUnlinksConnections(t *testing.T) {
	st := config.DefaultSettings()
	st.UpsertWorkspace(config.Workspace{Name: "p", Path: filepath.Join(t.TempDir(), "p")})
	st.Upsert(config.Connection{Name: "a", TunnelID: "t1", Workspace: "p"})
	st.RemoveWorkspace("p")
	if len(st.Workspaces) != 0 || st.Connections[0].Workspace != "" {
		t.Fatalf("workspace removal left a reference: %+v", st)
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

// TestValidNameRejectsTraversal covers stored or typed labels escaping the
// private state directory.
func TestValidNameRejectsTraversal(t *testing.T) {
	bad := []string{
		"", "..", "../x", "../../etc/passwd", "a/b", `a\b`, "a.b", "-lead", "_lead",
		"with space", "with\nnewline", "con:", strings.Repeat("a", 65),
	}
	for _, id := range bad {
		if config.ValidName(id) {
			t.Errorf("config.ValidName(%q) = true, want false", id)
		}
	}
	for _, id := range []string{"work", "a", "person-2", "A_b-9"} {
		if !config.ValidName(id) {
			t.Errorf("config.ValidName(%q) = false, want true", id)
		}
	}
}

// TestSettingsRefuseSymlink covers a link planted in the private tree
// redirecting configuration writes elsewhere.
func TestSettingsRefuseSymlink(t *testing.T) {
	p := paths(t)
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p.SettingsPath()); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := config.LoadSettings(p); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked settings accepted: %v", err)
	}
	if err := config.SaveSettings(p, config.DefaultSettings()); err == nil {
		t.Fatal("SaveSettings wrote through a symlink")
	}
}

// TestResolveRestrictsRoot is the regression for a state directory that simply
// inherited read access from its parent: resolving the paths must make the root
// private, not merely report that it is not.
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
}

// tid builds a tunnel id that satisfies the official grammar.
func tid(hexChar string) string {
	return "tunnel_" + strings.Repeat(hexChar, 32)
}

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstallWritesOnlyTheProfile: the integration owns one file. Nothing else
// in CODEX_HOME may change, config.toml and auth.json included.
func TestInstallWritesOnlyTheProfile(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config.toml")
	authPath := filepath.Join(home, "auth.json")
	userConfig := "[mcp_servers.x]\ncommand = \"y\"\n"
	os.WriteFile(configPath, []byte(userConfig), 0o600)
	os.WriteFile(authPath, []byte(`{"token":"secret"}`), 0o600)

	catalog := filepath.Join(t.TempDir(), "catalog.json")
	os.WriteFile(catalog, []byte(`{"models":[]}`), 0o600)

	if _, err := Install(home, "http://127.0.0.1:8766/v1", catalog); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(ProfilePath(home))
	if err != nil {
		t.Fatalf("profile not written: %v", err)
	}
	for _, want := range []string{`model_provider = "cwl"`, `base_url = "http://127.0.0.1:8766/v1"`, `env_key = "CWL_LOCAL_TOKEN"`, `wire_api = "responses"`, `requires_openai_auth = false`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("profile lacks %q:\n%s", want, b)
		}
	}
	if got, _ := os.ReadFile(configPath); string(got) != userConfig {
		t.Errorf("config.toml was modified: %s", got)
	}
	if got, _ := os.ReadFile(authPath); !strings.Contains(string(got), "secret") {
		t.Errorf("auth.json was touched: %s", got)
	}
	if !Discover(home).Installed {
		t.Error("installed profile not detected")
	}
}

// TestRemoveIsReversible: removal deletes the profile cwl wrote and nothing else.
func TestRemoveIsReversible(t *testing.T) {
	home := t.TempDir()
	catalog := filepath.Join(t.TempDir(), "catalog.json")
	os.WriteFile(catalog, []byte(`{"models":[]}`), 0o600)
	if _, err := Install(home, "http://127.0.0.1:8766/v1", catalog); err != nil {
		t.Fatal(err)
	}
	if _, err := Remove(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ProfilePath(home)); !os.IsNotExist(err) {
		t.Fatalf("profile survived removal: %v", err)
	}
	if Discover(home).Installed {
		t.Error("removal not reflected")
	}
}

// TestRemoveRefusesForeignProfile: a file we did not write is not ours to delete.
func TestRemoveRefusesForeignProfile(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(ProfilePath(home), []byte("model = \"mine\"\n"), 0o600)
	if _, err := Remove(home); err == nil {
		t.Fatal("remove deleted a profile cwl did not write")
	}
	if _, err := os.Stat(ProfilePath(home)); err != nil {
		t.Fatalf("foreign profile was deleted: %v", err)
	}
}

// TestInstallNeedsACatalog keeps the order honest: a profile that points at a
// missing catalog would make Codex fail at startup instead of at install.
func TestInstallNeedsACatalog(t *testing.T) {
	home := t.TempDir()
	if _, err := Install(home, "http://127.0.0.1:8766/v1", filepath.Join(home, "absent.json")); err == nil {
		t.Fatal("install accepted a missing catalog")
	}
	if _, err := os.Stat(ProfilePath(home)); !os.IsNotExist(err) {
		t.Fatal("a failed install left a profile behind")
	}
}

// TestSemver pulls the version out of whatever banner the CLI prints.
func TestSemver(t *testing.T) {
	cases := map[string]string{
		"codex-cli 0.171.0":            "0.171.0",
		"codex-cli 0.171.0-alpha.13.2": "0.171.0-alpha.13.2",
		"something else":               "",
		"codex 1.2.3\n":                "1.2.3",
	}
	for in, want := range cases {
		if got := Semver(in); got != want {
			t.Errorf("Semver(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestConfigMarkerIsReversible: a global install adds a marked block to the
// operator's config.toml, keeps their original as the restore point, and
// removal puts the file back byte for byte. A file cwl never touched is left
// alone, and a second install does not stack a second block.
func TestConfigMarkerIsReversible(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	original := "model = \"gpt-5\"\n\n[mcp_servers.x]\ncommand = \"x\""
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := addConfigMarker(path); err != nil {
			t.Fatalf("add: %v", err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), markBegin) != 1 {
		t.Fatalf("marker block written %d times:\n%s", strings.Count(string(b), markBegin), b)
	}
	if !strings.HasPrefix(string(b), original) {
		t.Fatal("the operator's own content was rewritten, not appended to")
	}
	if bak, err := os.ReadFile(path + ".cwl-backup"); err != nil || string(bak) != original {
		t.Fatalf("backup = %q, %v", bak, err)
	}
	if err := removeConfigMarker(path); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != original+"\n" {
		t.Fatalf("after removal = %q, %v", after, err)
	}
	if err := removeConfigMarker(path); err != nil {
		t.Fatalf("second removal: %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != original+"\n" {
		t.Fatalf("removal touched a file without a marker: %q", after)
	}
}

// TestRestoreConfigPutsTheOriginalBack: the documented undo returns the exact
// pre-install file, so an operator can always get their Codex back.
func TestRestoreConfigPutsTheOriginalBack(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("model = \"v1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := addConfigMarker(path); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreConfig(dir); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "model = \"v1\"\n" {
		t.Fatalf("restored file = %q, %v", b, err)
	}
}

// TestLauncherRunsTheOperatorsCodex: the script names an absolute cwl, forwards
// every argument, carries no bearer, and says how to remove itself.
func TestLauncherRunsTheOperatorsCodex(t *testing.T) {
	s := launcherScript(`C:\tools\cwl.exe`)
	for _, want := range []string{`"C:\tools\cwl.exe" codex launch %*`, launcherMark, "cwl uninstall"} {
		if !strings.Contains(s, want) {
			t.Errorf("launcher lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "CWL_LOCAL_TOKEN") {
		t.Error("the launcher script would carry the bearer; it must only pass the command")
	}
	if strings.Contains(s, `-p cwl`) {
		t.Error("the launcher pins a profile instead of letting cwl codex launch choose")
	}
}

// TestNativeLauncherNeverReentersTheShim: `codex-native` runs the recorded
// absolute Codex path, so a PATH that also holds the cwl bin cannot loop.
func TestNativeLauncherNeverReentersTheShim(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvInstallDir, dir)
	if err := RecordNative(`C:\Program Files\OpenAI\Codex\bin\codex.exe`); err != nil {
		t.Fatal(err)
	}
	if got := RecordedNative(); got != `C:\Program Files\OpenAI\Codex\bin\codex.exe` {
		t.Fatalf("recorded native = %q", got)
	}
	s := nativeLauncherScript()
	if !strings.Contains(s, NativeExe()) || !strings.Contains(s, `"%%~p" %*`) || !strings.Contains(s, launcherMark) {
		t.Errorf("native launcher does not read the recorded path with its mark:\n%s", s)
	}
	if strings.Contains(s, "codex launch") {
		t.Error("codex-native would call cwl; it must run the original binary")
	}
}

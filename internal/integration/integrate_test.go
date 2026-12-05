package integration

import (
	"errors"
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

func TestLauncherRequiresCWLRoute(t *testing.T) {
	s := launcherScript()
	for _, want := range []string{`"%~dp0..\cwl.exe" launch-codex %*`, launcherMark, "cwl uninstall", "exit /b %errorlevel%"} {
		if !strings.Contains(s, want) {
			t.Errorf("launcher lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "CWL_LOCAL_TOKEN") {
		t.Error("the launcher script would carry the bearer; it must only pass the command")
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
	if !strings.Contains(s, `"%~dp0..\cwl.exe" launch-native %*`) || !strings.Contains(s, launcherMark) {
		t.Errorf("native launcher did not select the explicit native route:\n%s", s)
	}
	if strings.Contains(s, "codex launch") {
		t.Error("codex-native would call cwl; it must run the original binary")
	}
}

// TestGlobalInstallHasACWLCommand is the defect this covers: PATH holds only
// the bin directory, cwl.exe lives in the install root, so `cwl` needs its own
// launcher or the command does not exist for anyone but this explorer.
func TestGlobalInstallHasACWLCommand(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "codex-home")
	dir := filepath.Join(root, "install")
	for _, d := range []string{home, dir, filepath.Join(dir, "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	catalog := filepath.Join(root, "catalog.json")
	if err := os.WriteFile(catalog, []byte(`{"models":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvInstallDir, dir)
	exe := filepath.Join(dir, "cwl.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o700); err != nil {
		t.Fatal(err)
	}
	asked := 0
	installPATH = func(string) (bool, error) { asked++; return true, nil }
	uninstallPATH = func(string) error { return nil }
	t.Cleanup(func() { installPATH, uninstallPATH = ensureUserPATH, removeUserPATH })

	g, err := InstallGlobal(home, "http://127.0.0.1:8766/v1", catalog)
	if err != nil {
		t.Fatal(err)
	}
	if asked != 1 {
		t.Fatalf("PATH install asked %d times, want 1", asked)
	}
	body, err := os.ReadFile(g.CWL)
	if err != nil {
		t.Fatalf("cwl launcher missing: %v", err)
	}
	if want := `"%~dp0..\cwl.exe" %*`; !strings.Contains(string(body), want) || !strings.Contains(string(body), launcherMark) {
		t.Fatalf("cwl launcher does not forward arguments to the installed exe:\n%s", body)
	}
	if !strings.Contains(string(body), "cwl.cmd") && !strings.HasSuffix(g.CWL, "cwl.cmd") {
		t.Fatalf("launcher is not cwl.cmd: %s", g.CWL)
	}
	if !Status().CWL {
		t.Fatal("status does not report the cwl launcher it just wrote")
	}

	// Repair: a broken launcher is rewritten, and the operator's own files are
	// not what a repair touches.
	if err := os.WriteFile(g.CWL, []byte("rem "+launcherMark+"\r\nrem broken\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallGlobal(home, "http://127.0.0.1:8766/v1", catalog); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(g.CWL); err != nil || !strings.Contains(string(b), `"%~dp0..\cwl.exe" %*`) {
		t.Fatalf("repair left the cwl launcher broken: %q %v", b, err)
	}
	if err := os.WriteFile(g.Launcher, []byte("rem owned by the operator\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallGlobal(home, "http://127.0.0.1:8766/v1", catalog); err == nil {
		t.Fatal("repair accepted an unrelated launcher")
	}
	if b, err := os.ReadFile(g.Launcher); err != nil || string(b) != "rem owned by the operator\r\n" {
		t.Fatalf("repair changed the unrelated launcher: %q %v", b, err)
	}

	if _, err := UninstallGlobal(home); err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(dir, "bin")
	if _, err := os.Stat(filepath.Join(binDir, "cwl.cmd")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("uninstall left cwl.cmd behind")
	}
	if Status().CWL {
		t.Fatal("status still claims a cwl launcher after uninstall")
	}
}

// TestUninstallKeepsAForeignCWLCmd: removal only deletes a script carrying the
// mark, so an operator's own cwl.cmd is never destroyed.
func TestUninstallKeepsAForeignCWLCmd(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "codex-home")
	dir := filepath.Join(root, "install")
	for _, d := range []string{home, filepath.Join(dir, "bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(EnvInstallDir, dir)
	uninstallPATH = func(string) error { return nil }
	t.Cleanup(func() { uninstallPATH = removeUserPATH })
	mine := filepath.Join(dir, "bin", "cwl.cmd")
	if err := os.WriteFile(mine, []byte("@echo off\r\nrem the operator's own\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := UninstallGlobal(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatalf("uninstall deleted a cwl.cmd it did not write: %v", err)
	}
}

//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeUserPATHPrependAndRemove(t *testing.T) {
	dir := `C:\Users\Example Name\AppData\Local\Programs\GPTWebGatewayLauncher`
	original := ` %USERPROFILE%\.local\bin ;C:\Other;;`
	withOldLauncher := original + `;"` + strings.ToUpper(dir) + `\"`
	want := dir + ";" + original
	got := claudeUserPATH(withOldLauncher, dir, true)
	if got != want || claudeUserPATH(got, dir, true) != got {
		t.Fatalf("enable PATH = %q, want %q and idempotence", got, want)
	}
	if restored := claudeUserPATH(got, dir, false); restored != original {
		t.Fatalf("disable PATH = %q, want original %q", restored, original)
	}
	if got := claudeUserPATH("", dir, true); got != dir || claudeUserPATH(got, dir, false) != "" {
		t.Fatalf("empty PATH did not survive enable/disable, got %q", got)
	}
}

func TestClaudeLauncherInstallsAndPersistsCustomPaths(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Launcher Directory")
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	settings := claudeLauncherConfig{
		Owner: claudeLauncherOwner, GatewayBin: source,
		DataDir: filepath.Join(root, "Gateway Data"), ClaudeBin: filepath.Join(root, "Native", "claude.exe"),
		TunnelGoRoot: filepath.Join(root, "Go Root"),
	}
	registerErr := errors.New("registry unavailable fixture")
	if err := installClaudeLauncher(dir, settings, func() error { return registerErr }); !errors.Is(err, registerErr) {
		t.Fatalf("failed PATH registration was lost: %v", err)
	}
	failedUpdate := settings
	failedUpdate.DataDir = filepath.Join(root, "Unused Data")
	failedUpdate.GatewayBin = filepath.Join(root, "Not Installed.exe")
	if err := installClaudeLauncher(dir, failedUpdate, func() error { return nil }); err == nil {
		t.Fatal("launcher update accepted a missing source package")
	}
	if got, err := loadClaudeLauncherConfig(dir); err != nil || got != settings {
		t.Fatalf("failed update changed launcher settings to %#v: %v", got, err)
	}
	var registered bool
	settings.DataDir = filepath.Join(root, "New Data")
	if err := installClaudeLauncher(dir, settings, func() error { registered = true; return nil }); err != nil || !registered {
		t.Fatalf("launcher retry failed: registered = %t, err = %v", registered, err)
	}
	if got, err := loadClaudeLauncherConfig(dir); err != nil || got != settings {
		t.Fatalf("settings = %#v, want %#v; error %v", got, settings, err)
	}
	want, err := packageDigest(source, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := packageDigest(filepath.Join(dir, "claude.exe"), nil); err != nil || got != want {
		t.Fatalf("installed EXE digest = %s, want %s; error %v", got, want, err)
	}
}

func TestClaudeLauncherPreservesUnownedExecutable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "claude.exe")
	if err := os.WriteFile(path, []byte("native fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installClaudeLauncher(dir, claudeLauncherConfig{}, func() error {
		t.Fatal("unowned directory must never be registered")
		return nil
	}); err == nil {
		t.Fatal("accepted an unowned launcher directory")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "native fixture" {
		t.Fatalf("unowned file changed, bytes = %q, error %v", got, err)
	}
}

func TestClaudeLauncherDiscoversOfficialCandidatesWithoutItsShim(t *testing.T) {
	dir, err := claudeLauncherDir()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	native := filepath.Join(root, "Claude Installation")
	// Both install and launch must skip the shim even when it is first on PATH.
	t.Setenv("PATH", dir+string(os.PathListSeparator)+native)
	pinned := filepath.Join(root, "Pinned Claude", "claude.exe")
	settings := claudeLauncherConfig{ClaudeBin: pinned, DiscoverClaude: true}
	c := claudeInstallation{dir: root, override: settings.claudeOverride()}
	if got := c.candidates(); len(got) == 0 || got[0] != filepath.Join(native, "claude.exe") {
		t.Fatalf("first native candidate = %v", got)
	}
	settings.DiscoverClaude = false
	c.override = settings.claudeOverride()
	if got := c.candidates(); len(got) != 1 || got[0] != pinned {
		t.Fatalf("explicit or legacy pin no longer honored: %v", got)
	}
}

func TestClaudeLauncherRejectsNativeExecutableInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	neighbor := filepath.Join(root, "project-neighbor")
	for _, dir := range []string{project, neighbor} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "claude.exe"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkClaudeExecutableOutsideWorkspace(filepath.Join(project, "claude.exe"), project); err == nil {
		t.Fatal("native executable inside workspace was accepted")
	}
	if err := checkClaudeExecutableOutsideWorkspace(filepath.Join(neighbor, "claude.exe"), project); err != nil {
		t.Fatalf("native executable in sibling directory was rejected: %v", err)
	}
}

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstallSelfRefusesATestBinary is the regression for the production
// incident: `go test ./...` used to copy the test executable over the installed
// cwl.exe. RunSelf must now refuse, from the real entry point, with no write.
func TestInstallSelfRefusesATestBinary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvInstallDir, dir)
	target := InstalledExe()

	if _, err := InstallSelf("test"); err == nil {
		t.Fatalf("InstallSelf accepted the test binary %s", os.Args[0])
	} else if !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("refusal is not explained: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("a test binary reached the install root: %v", err)
	}
	if _, err := os.Stat(InstallBin()); !os.IsNotExist(err) {
		t.Fatalf("the launcher directory was created by a test: %v", err)
	}
}

// TestInstallSelfLeavesAnIdenticalCopyAlone: installing twice must not rewrite a
// working binary, so a second run cannot corrupt a good install.
func TestInstallSelfLeavesAnIdenticalCopyAlone(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvInstallDir, dir)
	src := filepath.Join(t.TempDir(), "release.exe")
	if err := os.WriteFile(src, []byte("this release"), 0o700); err != nil {
		t.Fatal(err)
	}
	same := func() (string, error) { return src, nil }
	first, err := installSelfFrom("test", same)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Copied {
		t.Fatalf("first install copied nothing: %+v", first)
	}
	second, err := installSelfFrom("test", same)
	if err != nil {
		t.Fatal(err)
	}
	if second.Copied {
		t.Fatal("a second install rewrote an identical binary")
	}
	if got, err := os.ReadFile(InstalledExe()); err != nil || string(got) != "this release" {
		t.Fatalf("installed copy = %q (%v)", got, err)
	}
}

// TestSelfHashIsTheRunningBinary: the identity `install --check` compares against
// is this process's own file, and the test binary is recognised as one.
func TestSelfHashIsTheRunningBinary(t *testing.T) {
	if got := SelfHash(); len(got) != 64 {
		t.Fatalf("SelfHash = %q", got)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := notTestBinary(exe); err == nil {
		t.Fatalf("the test binary %s was not recognised as one", exe)
	}
}

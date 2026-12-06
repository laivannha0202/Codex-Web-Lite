//go:build windows

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageInstallUpdateRollbackUninstall(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "installed")
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	first, err := packageDigest(source, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := runPackage("install", dir, source, first, io.Discard); err != nil {
		t.Fatal(err)
	}
	newer := filepath.Join(root, "second.exe")
	image, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, append(image, []byte("fixture package overlay")...), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := packageDigest(newer, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, packageName)
	assertPackage := func(path, want string) {
		t.Helper()
		if got, err := packageDigest(path, nil); err != nil || got != want {
			t.Fatalf("package verification failed for %s: %v", filepath.Base(path), err)
		}
	}
	if err := runPackage("update", dir, newer, first, io.Discard); err == nil {
		t.Fatal("update accepted a mismatched checksum")
	}
	assertPackage(target, first)
	if err := runPackage("update", dir, newer, second, io.Discard); err != nil {
		t.Fatal(err)
	}
	assertPackage(target, second)
	assertPackage(backupPath(dir, first), first)
	var status bytes.Buffer
	if err := runPackage("status", dir, "", "", &status); err != nil || !strings.Contains(status.String(), first) || !strings.Contains(status.String(), second) {
		t.Fatalf("status did not list the active and saved packages: %v", err)
	}
	backup := backupPath(dir, first)
	if err := os.WriteFile(backup, append(image, []byte("tampered backup")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runPackage("rollback", dir, "", first, io.Discard); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("rollback did not reject a tampered PE backup: %v", err)
	}
	assertPackage(target, second)
	if staged, err := filepath.Glob(filepath.Join(dir, ".gateway-package-*.exe")); err != nil || len(staged) != 0 {
		t.Fatalf("rollback left staged executables: %v, %v", staged, err)
	}
	if err := os.WriteFile(backup, image, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runPackage("rollback", dir, "", first, io.Discard); err != nil {
		t.Fatal(err)
	}
	assertPackage(target, first)
	if err := runPackage("uninstall", dir, "", "", io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("uninstall did not remove the active executable")
	}
	assertPackage(backupPath(dir, first), first)
	assertPackage(backupPath(dir, second), second)
}

func TestPackageRefusesUnrelatedDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := openPackageDir(dir, true); err == nil {
		t.Fatal("install accepted a nonempty unrelated directory")
	}
}

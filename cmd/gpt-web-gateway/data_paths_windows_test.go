//go:build windows

package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

func TestGatewayDataPathsPreserveLegacyUntilLocalIsInitialized(t *testing.T) {
	temp := t.TempDir()
	local, legacy := filepath.Join(temp, "local"), filepath.Join(temp, "roaming")
	check := func(want string) {
		t.Helper()
		got, err := chooseGatewayDataDir(local, legacy)
		if err != nil || got != want {
			t.Fatalf("Gateway data = %q, error %v, want %q", got, err, want)
		}
	}
	check(local)
	if err := config.EnsurePrivateDir(filepath.Join(legacy, "plan")); err != nil {
		t.Fatal(err)
	}
	if err := config.EnsurePrivateDir(legacy); err != nil {
		t.Fatal(err)
	}
	if err := config.EnsurePrivateDir(local); err != nil {
		t.Fatal(err)
	}
	check(legacy)
	if err := os.WriteFile(filepath.Join(local, "gateway-state.json"), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	check(local)
	if got, err := gatewayDir(legacy); err != nil || got != legacy {
		t.Fatalf("explicit Gateway data = %q, error %v", got, err)
	}
}

func TestMigrateGatewayDataRefusesLockedEdgeProfile(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(parent, "legacy")
	if err := config.EnsurePrivateDir(source); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "gateway-state.json"), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(source, "edge-web-profile"), 0o700); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockGatewayEdgeProfile(source)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	destination := filepath.Join(parent, "local")
	if err := migrateGatewayData(t.Context(), source, destination, io.Discard); err == nil {
		t.Fatal("migration copied an in-use Edge profile")
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("destination was published: %v", err)
	}
}

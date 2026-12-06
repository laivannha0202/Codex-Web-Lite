package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

func TestMigrateGatewayDataRetainsVerifiedBackup(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(parent, "legacy")
	destination := filepath.Join(parent, "Gateway data")
	if err := config.EnsurePrivateDir(source); err != nil {
		t.Fatal(err)
	}
	vault, err := secret.OpenAt(filepath.Join(source, "tunnel-secrets"))
	if err != nil {
		t.Fatal(err)
	}
	const value = "fixture-migration-credential-0123456789"
	if err := vault.Set("fixture", value); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join("edge-web-profile", "Default")
	files := map[string]string{
		"gateway-state.json":                       `{"version":1,"settings":{"recent_projects":[]}}`,
		filepath.Join(profile, "fixture database"): "opaque browser state",
		"instance.json":                            "discard stale instance proof",
		filepath.Join("command-scratch", "probe"):  "discard temporary commands",
	}
	for name, content := range files {
		path := filepath.Join(source, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateGatewayData(t.Context(), source, destination, io.Discard); err != nil {
		t.Fatal(err)
	}
	backups, err := filepath.Glob(destination + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("verified backups = %d, error = %v", len(backups), err)
	}
	for _, root := range append(backups, destination) {
		if err := config.CheckPrivateDir(root); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"gateway-state.json", filepath.Join(profile, "fixture database")} {
			got, err := os.ReadFile(filepath.Join(root, name))
			if err != nil || string(got) != files[name] {
				t.Fatalf("missing or changed fixture %s: %v", name, err)
			}
		}
		for _, name := range []string{"gateway.lock", "instance.json", "command-scratch"} {
			if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("ephemeral data should be recreated, %s: %v", name, err)
			}
		}
		migratedVault, err := secret.OpenAt(filepath.Join(root, "tunnel-secrets"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := migratedVault.Get("fixture")
		if err != nil || got != value {
			t.Fatal("original fixture credential could not be read from the data copy")
		}
	}
	if _, err := os.Stat(filepath.Join(source, "instance.json")); err != nil {
		t.Fatal("original data should remain available for rollback")
	}
}

func TestMigrateGatewayDataRejectsUnsafeCutover(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(parent, "legacy")
	if err := config.EnsurePrivateDir(source); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "gateway-state.json"), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(parent, "Gateway data")
	lock, err := lease(filepath.Join(source, "gateway.lock"))
	if err != nil {
		t.Fatal(err)
	}
	err = migrateGatewayData(t.Context(), source, destination, io.Discard)
	lock.Close()
	if err == nil {
		t.Fatal("migration accepted a running Gateway")
	}
	if err := migrateGatewayData(t.Context(), source, filepath.Join(source, "nested"), io.Discard); err == nil {
		t.Fatal("migration accepted a nested destination")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := migrateGatewayData(ctx, source, destination, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("migration did not honor cancellation: %v", err)
	}
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatalf("a failed migration published a directory: %v", err)
	}
	if err := migrateGatewayData(t.Context(), source, destination, io.Discard); err == nil {
		t.Fatal("migration accepted an existing destination")
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 2 {
		t.Fatalf("migration left temporary data: entries = %d, error = %v", len(entries), err)
	}
}

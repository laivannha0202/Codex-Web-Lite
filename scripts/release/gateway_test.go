package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublishGatewayRestoresPreviousPair(t *testing.T) {
	out, stage := t.TempDir(), t.TempDir()
	names := []string{"GPT-Web-Gateway.exe", "SHA256SUMS"}
	write := func(dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(expected string) {
		t.Helper()
		for _, name := range names {
			data, err := os.ReadFile(filepath.Join(out, name))
			if err != nil || string(data) != expected+name {
				t.Fatalf("unexpected release output for %s: %q, %v", name, data, err)
			}
		}
	}
	for _, name := range names {
		write(out, name, "old "+name)
	}
	write(stage, names[0], "new "+names[0])
	if restored, err := publishGateway(out, stage, names); !restored || err == nil {
		t.Fatalf("partial publish did not restore the previous pair: %v, %v", restored, err)
	}
	check("old ")
	write(stage, names[1], "new "+names[1])
	if _, err := publishGateway(out, stage, names); err != nil {
		t.Fatal(err)
	}
	check("new ")
}

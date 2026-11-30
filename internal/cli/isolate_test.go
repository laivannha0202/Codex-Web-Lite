package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
)

// isolate points every path a dispatch can write at one temp directory: the
// private state, the install root, the Codex home and the operator's home.
func isolate(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	t.Setenv(config.EnvDir, filepath.Join(root, "state"))
	t.Setenv(integration.EnvInstallDir, filepath.Join(root, "programs"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	t.Setenv("HOME", filepath.Join(root, "home"))
	if err := os.MkdirAll(filepath.Join(root, "codex"), 0o700); err != nil {
		t.Fatal(err)
	}
}

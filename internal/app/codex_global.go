package app

import (
	"context"
	"fmt"
	"os"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// baseURL is the endpoint Codex calls for this install.
func (m *Manager) baseURL() string {
	cfg := m.SettingsQuiet()
	return "http://" + cfg.Provider.ProviderAddr() + "/v1"
}

// InstallCodexGlobal is the per-user install: profile, launcher, PATH, marker.
// It works from any directory and any drive because nothing is relative to cwd.
func (m *Manager) InstallCodexGlobal(ctx context.Context) (integration.Global, error) {
	info, err := integration.Install(integration.Home(), m.baseURL(), localapi.CatalogPath(m.paths))
	if err != nil {
		return integration.Global{}, err
	}
	m.logf("codex profile installed: %s (codex %s)", info.Profile, info.Version)
	g, err := integration.InstallGlobal(integration.Home(), m.baseURL(), localapi.CatalogPath(m.paths))
	if err != nil {
		return g, err
	}
	m.SetProviderFlag(true)
	m.logf("codex global install: launcher %s, PATH %v", g.Launcher, g.PATH)
	return g, nil
}

// UninstallCodexGlobal removes the launcher, PATH entry and marker, and the
// profile cwl wrote. Nothing else in CODEX_HOME is touched.
func (m *Manager) UninstallCodexGlobal() (integration.Global, error) {
	g, err := integration.UninstallGlobal(integration.Home())
	if _, rerr := integration.Remove(integration.Home()); rerr != nil && err == nil {
		err = rerr
	}
	m.SetProviderFlag(false)
	return g, err
}

// RestoreCodexConfig puts back the pre-install config.toml.
func (m *Manager) RestoreCodexConfig() (string, error) {
	return integration.RestoreConfig(integration.Home())
}

// DiagnoseCodex answers with Codex's own commands whether the cwl profile loads
// and which models its picker would list.
func (m *Manager) DiagnoseCodex(ctx context.Context) (integration.Diag, error) {
	return integration.Diagnose(ctx, integration.Home(), localapi.CatalogPath(m.paths))
}

// RunCodex runs the operator's own Codex with the cwl profile, in the terminal
// they are standing in. It waits: the TUI is the session. The model bearer
// travels in the child environment only.
func (m *Manager) RunCodex(ctx context.Context, dir string) (string, error) {
	info := integration.Discover(integration.Home())
	if info.Bin == "" || info.Err != "" {
		return "", fmt.Errorf("codex: %s", info.Err)
	}
	if !info.Installed {
		return "", fmt.Errorf("codex: the cwl profile is not installed; run: cwl codex install --global")
	}
	if dir == "" {
		dir = "."
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("codex: %s is not a directory", dir)
	}
	tok, err := m.ProviderToken()
	if err != nil {
		return "", err
	}
	if _, err := m.ControlToken(); err != nil {
		return "", err
	}
	cmd, err := codexCommand(info.Bin, dir, tok)
	if err != nil {
		return "", err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("codex ended: %w", err)
	}
	return info.Bin + " -p cwl", nil
}

// SetProviderFlag records that the Codex integration exists, so the dashboard
// shows the same fact the files show.
func (m *Manager) SetProviderFlag(on bool) {
	st := m.SettingsQuiet()
	st.Provider.CodexGlobal = on
	if err := config.SaveSettings(m.paths, st); err != nil {
		m.logf("settings: %s", err)
	}
}

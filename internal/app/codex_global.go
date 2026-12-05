package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"time"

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

// RunCodex runs the operator's own Codex with the cwl profile, in the directory
// the shell is standing in, with every argument forwarded. It waits: the TUI is
// the session. Only the model bearer is injected (child environment), and the
// exit code is Codex's own.
func (m *Manager) RunCodex(ctx context.Context, dir string, args []string) (int, error) {
	info := integration.Discover(integration.Home())
	if info.Bin == "" || info.Err != "" {
		return 1, fmt.Errorf("codex: %s", info.Err)
	}
	if !info.Installed {
		return 1, fmt.Errorf("codex: the cwl profile is not installed; run: cwl install")
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return 1, fmt.Errorf("codex: %s is not a directory", dir)
	}
	// Only a session needs the runtime; `codex --version` must not start one.
	if !metaCommand(args) {
		if err := m.EnsureRuntime(ctx); err != nil {
			return 1, err
		}
	}
	tok, err := m.ProviderToken()
	if err != nil {
		return 1, err
	}
	if !metaCommand(args) {
		if err := m.verifyWebProvider(ctx, tok); err != nil {
			return 1, err
		}
	}
	cmd := codexCommand(info.Bin, dir, args, tok)
	if !metaCommand(args) {
		cmd.Args = append([]string{info.Bin, "--no-daemon",
			"-c", `model_provider="cwl"`,
			"-c", "model_providers.cwl.base_url=" + fmt.Sprintf("%q", m.baseURL()),
			"-c", `model_providers.cwl.env_key="CWL_LOCAL_TOKEN"`,
			"-c", `model_providers.cwl.requires_openai_auth=false`,
			"-c", `model_providers.cwl.supports_websockets=false`,
			"-c", `shell_environment_policy.exclude=["CWL_LOCAL_TOKEN"]`,
		}, cmd.Args[1:]...)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode(), nil
		}
		return 1, fmt.Errorf("codex: %w", err)
	}
	return 0, nil
}

func (m *Manager) verifyWebProvider(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.baseURL()+"/models", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Web Handoff provider refused its loopback credential (HTTP %d)", res.StatusCode)
	}
	return nil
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

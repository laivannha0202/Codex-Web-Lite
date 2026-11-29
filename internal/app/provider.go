package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// providerRun is the live model-provider listener.
type providerRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	addr   string
	token  string
	err    error
}

// ProviderAddr is the loopback endpoint Codex calls.
func (m *Manager) ProviderAddr() string { return m.SettingsQuiet().Provider.ProviderAddr() }

// SettingsQuiet is Settings for display: a load failure yields defaults.
func (m *Manager) SettingsQuiet() config.Settings {
	st, err := config.LoadSettings(m.paths)
	if err != nil {
		return config.DefaultSettings()
	}
	return st
}

// ProviderState is what the dashboard's provider page shows.
type ProviderState struct {
	Running     bool              `json:"running"`
	Addr        string            `json:"addr"`
	BaseURL     string            `json:"base_url"`
	TokenSet    bool              `json:"token_set"`
	State       State             `json:"state"`
	Error       string            `json:"error,omitempty"`
	Catalog     localapi.Catalog  `json:"catalog"`
	Account     *localapi.Account `json:"account,omitempty"`
	Codex       integration.Info  `json:"codex"`
	CatalogFile string            `json:"catalog_file"`
}

// Provider reports the provider's live state and discovers the catalog now.
func (m *Manager) Provider(ctx context.Context) ProviderState {
	cfg := m.SettingsQuiet().Provider
	st := ProviderState{Addr: cfg.ProviderAddr(), State: Stopped, Codex: integration.Discover(integration.Home()), CatalogFile: localapi.CatalogPath(m.paths)}
	st.BaseURL = "http://" + st.Addr + "/v1"
	st.TokenSet = m.secrets.Has("provider-token")
	p, _ := m.ProviderToken()
	m.mu.Lock()
	r := m.provider
	m.mu.Unlock()
	if r != nil {
		st.Running, st.State, st.Error = true, Running, r.errString()
		st.BaseURL = "http://" + r.addr + "/v1"
	}
	st.Catalog = m.Catalog(ctx)
	if st.Catalog.Err != "" && st.Running {
		st.State = Failed
		st.Error = st.Catalog.Err
	}
	_ = p
	return st
}

func (r *providerRun) errString() string {
	if r == nil || r.err == nil {
		return ""
	}
	return r.err.Error()
}

// ProviderToken returns the provider bearer, creating it on first use.
func (m *Manager) ProviderToken() (string, error) { return localapi.LoadOrCreateToken(m.secrets) }

// RotateProviderToken replaces the bearer; every printed launch command and
// running Codex session must then be restarted.
func (m *Manager) RotateProviderToken() (string, error) {
	tok, err := localapi.RotateToken(m.secrets)
	if err != nil {
		return "", err
	}
	m.logf("provider: token rotated (%d hex chars); restart Codex to pick it up", len(tok))
	return tok, nil
}

// Catalog discovers the local backend's models and refreshes the Codex catalog
// file when one is installed.
func (m *Manager) Catalog(ctx context.Context) localapi.Catalog {
	if m.prov != nil {
		return m.prov.Catalog(ctx)
	}
	return localapi.Discover(ctx, m.secrets)
}

// RefreshCatalog invalidates the provider cache and rewrites the catalog file.
func (m *Manager) RefreshCatalog(ctx context.Context) (localapi.Catalog, error) {
	if m.prov != nil {
		m.prov.Invalidate()
	}
	cat := m.Catalog(ctx)
	if len(cat.Entries) == 0 {
		return cat, errors.New(cat.Err)
	}
	tpl := m.instructionsTemplate()
	if err := localapi.WriteCatalog(m.paths, tpl, cat); err != nil {
		return cat, err
	}
	m.logf("provider: catalog refreshed: %d model(s) from %s", len(cat.Entries), cat.Backend)
	return cat, nil
}

// instructionsTemplate is Codex's own harness prompt, read from the installed
// binary so the model sees what Codex intends. Absence is reported, not hidden:
// the provider falls back to its own short template.
func (m *Manager) instructionsTemplate() string {
	info := integration.Discover(integration.Home())
	if info.Bin == "" {
		m.logf("provider: the installed Codex was not found; using the cwl fallback instruction template")
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := runCodex(ctx, info.Bin, "debug", "models", "--bundled")
	if err != nil {
		m.logf("provider: could not read Codex's bundled catalog (%v); using the cwl fallback instruction template", err)
		return ""
	}
	var cat struct {
		Models []struct {
			ModelMessages struct {
				Template string `json:"instructions_template"`
			} `json:"model_messages"`
		} `json:"models"`
	}
	if err := json.Unmarshal(out, &cat); err != nil || len(cat.Models) == 0 || cat.Models[0].ModelMessages.Template == "" {
		m.logf("provider: Codex's catalog carried no instruction template; using the cwl fallback")
		return ""
	}
	return cat.Models[0].ModelMessages.Template
}

// StartProvider launches the loopback provider with its own bearer.
func (m *Manager) StartProvider(ctx context.Context) error {
	m.mu.Lock()
	if m.provider != nil {
		m.mu.Unlock()
		return errors.New("app: the model provider is already running")
	}
	m.mu.Unlock()
	cfg := m.SettingsQuiet()
	tok, err := m.ProviderToken()
	if err != nil {
		return err
	}
	addr := cfg.Provider.ProviderAddr()
	ln, err := localapi.Listen(addr)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	r := &providerRun{cancel: cancel, done: make(chan struct{}), addr: addr, token: tok}
	m.mu.Lock()
	m.provider = r
	if m.prov == nil {
		m.prov = &localapi.Provider{
			Token: tok, Secrets: m.secrets, Settings: func() config.Provider { return m.SettingsQuiet().Provider },
			Log: func(s string) { m.logf("provider: %s", localapi.Redact(s)) },
		}
	}
	m.prov.Token = tok
	prov := m.prov
	m.mu.Unlock()

	srv := &http.Server{Handler: prov.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-runCtx.Done()
		sctx, c := context.WithTimeout(context.Background(), 3*time.Second)
		defer c()
		_ = srv.Shutdown(sctx)
	}()
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		m.mu.Lock()
		if m.provider == r {
			m.provider = nil
		}
		m.mu.Unlock()
		r.err = err
		close(r.done)
		m.logf("provider stopped on %s", addr)
	}()
	m.logf("provider listening on http://%s/v1 (loopback, bearer required)", addr)
	return nil
}

// StopProvider ends the provider listener and waits for its port.
func (m *Manager) StopProvider() error {
	m.mu.Lock()
	r := m.provider
	m.mu.Unlock()
	if r == nil {
		return nil
	}
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(10 * time.Second):
		return errors.New("app: the provider did not stop within 10s")
	}
	return nil
}

// InstallCodex writes the profile and catalog, then verifies the result.
func (m *Manager) InstallCodex(ctx context.Context) (integration.Info, error) {
	cat, err := m.RefreshCatalog(ctx)
	if err != nil && len(cat.Entries) == 0 {
		return integration.Info{}, err
	}
	cfg := m.SettingsQuiet()
	base := "http://" + cfg.Provider.ProviderAddr() + "/v1"
	info, err := integration.Install(integration.Home(), base, localapi.CatalogPath(m.paths))
	if err != nil {
		return info, err
	}
	m.logf("codex integration installed: %s (codex %s)", info.Profile, info.Version)
	return info, nil
}

// RemoveCodex deletes only the profile cwl wrote.
func (m *Manager) RemoveCodex() (integration.Info, error) {
	info, err := integration.Remove(integration.Home())
	m.logf("codex integration removed: %s", info.Profile)
	return info, err
}

// LaunchCodex starts an interactive Codex session against this provider in the
// given workspace. The token is passed in the child's environment, never in
// argv.
func (m *Manager) LaunchCodex(dir string) (string, error) {
	info := integration.Discover(integration.Home())
	if info.Bin == "" || info.Err != "" {
		return "", fmt.Errorf("codex: %s", info.Err)
	}
	if !info.Installed {
		return "", errors.New("codex: the cwl profile is not installed; use Install Codex Integration first")
	}
	if dir == "" {
		dir = "."
	}
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("codex: workspace %s: %w", dir, err)
	}
	tok, err := m.ProviderToken()
	if err != nil {
		return "", err
	}
	cmd, err := codexCommand(info.Bin, dir, tok)
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("codex: launch: %w", err)
	}
	m.logf("codex launched in %s (pid %d)", dir, cmd.Process.Pid)
	go func() { _ = cmd.Wait() }()
	return strings.TrimSpace(info.Bin + " -p cwl"), nil
}

// ProfileText is the exact file cwl writes, for the dashboard to show.
func (m *Manager) ProfileText() string {
	cfg := m.SettingsQuiet()
	return localapi.ProviderTOML("http://"+cfg.Provider.ProviderAddr()+"/v1", localapi.CatalogPath(m.paths))
}

// SaveProvider stores provider settings and restarts the listener when the
// address changed, so the dashboard edit takes effect immediately.
func (m *Manager) SaveProvider(p config.Provider) error {
	st, err := config.LoadSettings(m.paths)
	if err != nil {
		return err
	}
	if strings.TrimSpace(p.Addr) != "" && !config.ValidLoopbackAddr(p.Addr) {
		return errors.New("app: the provider address must be loopback, e.g. 127.0.0.1:8766")
	}
	st.Provider = p
	if err := config.SaveSettings(m.paths, st); err != nil {
		return err
	}
	m.mu.Lock()
	running := m.provider
	m.mu.Unlock()
	if running != nil && running.addr != st.Provider.ProviderAddr() {
		if err := m.StopProvider(); err != nil {
			return err
		}
		return m.StartProvider(context.Background())
	}
	return nil
}

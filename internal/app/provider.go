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
	"github.com/laivannha0202/codex-web-lite/internal/harness"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// providerRun is the live model-provider listener.
type providerRun struct {
	cancel  context.CancelFunc
	done    chan struct{}
	addr    string
	token   string
	harness *harness.Broker
	err     error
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

// ProviderTool is one native tool the broker can reach, for the dashboard.
type ProviderTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ReadOnly    bool   `json:"read_only"`
}

// ProviderState is what the dashboard's provider page shows.
type ProviderState struct {
	Running     bool             `json:"running"`
	Addr        string           `json:"addr"`
	BaseURL     string           `json:"base_url"`
	TokenSet    bool             `json:"token_set"`
	State       State            `json:"state"`
	Error       string           `json:"error,omitempty"`
	Catalog     localapi.Catalog `json:"catalog"`
	Codex       integration.Info `json:"codex"`
	CatalogFile string           `json:"catalog_file"`
	Tasks       []localapi.Task  `json:"tasks"`
	Harness     bool             `json:"harness"`
	HarnessUp   bool             `json:"harness_running"`
	Workspace   string           `json:"workspace,omitempty"`
}

// Provider reports the provider's live state.
func (m *Manager) Provider(ctx context.Context) ProviderState {
	cfg := m.SettingsQuiet().Provider
	st := ProviderState{
		Addr: cfg.ProviderAddr(), State: Stopped, Codex: integration.Discover(integration.Home()),
		CatalogFile: localapi.CatalogPath(m.paths), Harness: cfg.Harness,
	}
	st.BaseURL = "http://" + st.Addr + "/v1"
	st.TokenSet = m.secrets.Has("provider-token")
	m.mu.Lock()
	r := m.provider
	prov := m.prov
	m.mu.Unlock()
	if r == nil && probeProvider(ctx, st.Addr) {
		// Another cwl process owns this endpoint (the CLI asking about a
		// dashboard-run provider). Say so instead of claiming it is stopped.
		st.Running, st.State = true, Running
	}
	if r != nil {
		st.Running, st.State, st.Error = true, Running, r.errString()
		st.HarnessUp = r.harness != nil
		st.Workspace = m.harnessRoot()
	}
	st.Catalog = prov.Catalog(ctx)
	if prov != nil {
		st.Tasks = prov.Board().Tasks()
	}
	return st
}

// probeProvider reports whether some process answers the provider port with a
// 401, which is what a live but bearer-gated listener does.
func probeProvider(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return false
	}
	res, err := (&http.Client{Timeout: 500 * time.Millisecond}).Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusOK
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

// Catalog is the fixed Web catalog; nothing is discovered over the network.
func (m *Manager) Catalog(ctx context.Context) localapi.Catalog {
	m.mu.Lock()
	prov := m.prov
	m.mu.Unlock()
	if prov != nil {
		return prov.Catalog(ctx)
	}
	return localapi.WebCatalog()
}

// RefreshCatalog rewrites the Codex catalog file when one is installed.
func (m *Manager) RefreshCatalog(ctx context.Context) (localapi.Catalog, error) {
	cat := m.Catalog(ctx)
	if err := localapi.WriteCatalog(m.paths, m.instructionsTemplate(), cat); err != nil {
		return cat, err
	}
	m.logf("provider: catalog written: %d model(s)", len(cat.Entries))
	return cat, nil
}

// instructionsTemplate is Codex's own harness prompt, read from the installed
// binary so the model sees what Codex intends. Absence is reported, not hidden:
// the catalog then carries cwl's short truthful fallback.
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

// harnessRoot is the workspace the broker is bound to: the first saved
// workspace, which is what the operator picked for Codex.
func (m *Manager) harnessRoot() string {
	st := m.SettingsQuiet()
	if len(st.Workspaces) > 0 {
		return st.Workspaces[0].Path
	}
	return ""
}

// StartProvider launches the loopback provider with its own bearer.
func (m *Manager) StartProvider(ctx context.Context) error {
	m.mu.Lock()
	if m.provider != nil {
		m.mu.Unlock()
		return errors.New("app: the model provider is already running")
	}
	m.mu.Unlock()
	cfg := m.SettingsQuiet().Provider
	tok, err := m.ProviderToken()
	if err != nil {
		return err
	}
	addr := cfg.ProviderAddr()
	ln, err := localapi.Listen(addr)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	r := &providerRun{cancel: cancel, done: make(chan struct{}), addr: addr, token: tok}
	if cfg.Harness {
		root := m.harnessRoot()
		if root == "" {
			m.logf("harness: no workspace is saved; the broker stays off")
		} else if broker, err := harness.New(harness.Options{
			Root: root, AllowWrite: cfg.HarnessWrite, AllowExec: cfg.HarnessExec,
			Version: m.opt.Version, Log: func(s string) { m.logf("%s", localapi.Redact(s)) },
		}); err != nil {
			cancel()
			return err
		} else {
			r.harness = broker
		}
	}
	m.mu.Lock()
	m.provider = r
	prov := &localapi.Provider{Token: tok}
	prov.Log = func(s string) { m.logf("provider: %s", localapi.Redact(s)) }
	prov.Settings = func() localapi.Settings {
		return localapi.Settings{Timeout: time.Duration(m.SettingsQuiet().Provider.TimeoutS) * time.Second}
	}
	if r.harness != nil {
		prov.Harness = r.harness
	}
	m.prov = prov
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
		if r.harness != nil {
			r.harness.Close()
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
	m.logf("provider listening on http://%s/v1 (loopback, bearer required; harness %v)", addr, r.harness != nil)
	return nil
}

// StopProvider ends the provider listener, its broker and its task board.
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

// CancelTask ends one Web handoff turn from the dashboard (emergency stop).
func (m *Manager) CancelTask(id, reason string) bool {
	m.mu.Lock()
	prov := m.prov
	m.mu.Unlock()
	if prov == nil {
		return false
	}
	if !prov.Board().Cancel(id, reason) {
		return false
	}
	m.logf("task %s cancelled from the dashboard: %s", id, reason)
	return true
}

// InstallCodex writes the profile and catalog, then verifies the result.
func (m *Manager) InstallCodex(ctx context.Context) (integration.Info, error) {
	if _, err := m.RefreshCatalog(ctx); err != nil {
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
// given workspace. The bearer travels in the child's environment, never argv.
func (m *Manager) LaunchCodex(dir string) (string, error) {
	info := integration.Discover(integration.Home())
	if info.Bin == "" || info.Err != "" {
		return "", errors.New("codex: " + info.Err)
	}
	if !info.Installed {
		return "", errors.New("codex: the cwl profile is not installed; install the Codex integration first")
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

// ProfileText is the profile file Codex layers as `-p cwl`.
func (m *Manager) ProfileText() string {
	cfg := m.SettingsQuiet()
	return localapi.ProviderTOML("http://"+cfg.Provider.ProviderAddr()+"/v1", localapi.CatalogPath(m.paths))
}

// SaveProvider stores provider settings and restarts the listener when the
// address or the harness switch changed, so the dashboard edit takes effect.
func (m *Manager) SaveProvider(p config.Provider) error {
	if strings.TrimSpace(p.Addr) != "" && !config.ValidLoopbackAddr(p.Addr) {
		return errors.New("app: the provider address must be loopback, e.g. 127.0.0.1:8766")
	}
	st, err := config.LoadSettings(m.paths)
	if err != nil {
		return err
	}
	st.Provider = p
	if err := config.SaveSettings(m.paths, st); err != nil {
		return err
	}
	m.mu.Lock()
	running := m.provider
	m.mu.Unlock()
	if running != nil {
		if err := m.StopProvider(); err != nil {
			return err
		}
		return m.StartProvider(context.Background())
	}
	return nil
}

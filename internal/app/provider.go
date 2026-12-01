package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/events"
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
	// tunnel is the Secure MCP Tunnel forwarding the tool endpoint, when the
	// operator has one saved.
	tunnel       string
	tunnelDetail string
	// tunnelState reads those two under the manager lock, for the provider's own
	// status report.
	tunnelState func() (state, detail string)
	// events is the MCP Events subscription store and outbox this run owns.
	events *events.Server
	// eventsOff records that the operator has the MCP Events path off, so a
	// subscription stored by an earlier build is reported dormant, not active.
	eventsOff bool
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
	Policy      string           `json:"policy"`
	Roots       []string         `json:"roots,omitempty"`
	Control     bool             `json:"control_token_set"`
	// Tools is the loopback endpoint each turn's capability is served on, and
	// Tunnel is the Secure MCP Tunnel forwarding it (`stopped` when none runs).
	Tools        string            `json:"tools_url,omitempty"`
	Tunnel       string            `json:"tunnel,omitempty"`
	TunnelDetail string            `json:"tunnel_detail,omitempty"`
	Launcher     integration.State `json:"launcher"`
	// Events is the stored MCP Events subscriptions: non-empty means a ChatGPT
	// Work chat is told `task.ready` automatically, so the page must not label
	// this route "manual".
	Events EventsInfo `json:"events"`
	// Live echoes the running process's own report. When it is present the page
	// shows that, because a local struct cannot know what another process does.
	Live *localapi.StatusReport `json:"live,omitempty"`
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
	st.Control = m.secrets.Has("control-token")
	st.Policy = cfg.Policy
	st.Roots = m.harnessRoots()
	st.Events = m.EventsState()
	st.Launcher = integration.Status()
	m.mu.Lock()
	r := m.provider
	prov := m.prov
	m.mu.Unlock()
	if r == nil && probeProvider(ctx, st.Addr) {
		// Another cwl process owns this endpoint (the CLI asking about a
		// dashboard-run provider). Say so instead of claiming it is stopped,
		// then read that process's own report so both agree.
		st.Running, st.State = true, Running
		if live := m.liveStatus(ctx, st.Addr); live != nil {
			st.Live = live
			st.HarnessUp = live.Harness
			st.Workspace = strings.Join(live.Roots, "; ")
			st.Policy = live.Policy
			st.Roots = live.Roots
			if len(live.Tasks) > 0 {
				st.Tasks = live.Tasks
			}
		}
	}
	if r != nil {
		st.Running, st.State, st.Error = true, Running, r.errString()
		st.HarnessUp = r.harness != nil
		st.Workspace = strings.Join(m.harnessRoots(), "; ")
		if r.harness != nil {
			st.Tools, st.Tunnel, st.TunnelDetail = m.MCPURL(), r.tunnel, r.tunnelDetail
		}
	}
	st.Catalog = prov.Catalog(ctx)
	if prov != nil {
		st.Tasks = prov.Board().Tasks()
		// This process owns the provider: its session table is live here, and
		// the page reads it from `live.sessions`. Leaving it empty made the
		// overview count sessions while the table below stayed blank.
		if r != nil {
			st.Live = &localapi.StatusReport{Sessions: prov.Dirs().All(), Tasks: st.Tasks}
		}
	}
	return st
}

// liveStatus asks a running provider for its own report with the control
// bearer. A nil result means the process did not answer, and the caller keeps
// its local view.
func (m *Manager) liveStatus(ctx context.Context, addr string) *localapi.StatusReport {
	tok, err := m.ControlToken()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/status", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	var out localapi.StatusReport
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out) != nil {
		return nil
	}
	return &out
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

// ProviderToken returns the model bearer Codex holds, creating it on first use.
func (m *Manager) ProviderToken() (string, error) { return localapi.LoadOrCreateToken(m.secrets) }

// ControlToken returns the operator bearer, which never reaches Codex.
func (m *Manager) ControlToken() (string, error) {
	return localapi.LoadOrCreateControlToken(m.secrets)
}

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

// RefreshCatalog rewrites the Codex catalog file, keeping the native model rows
// Codex already fetched so its picker lists both.
func (m *Manager) RefreshCatalog(ctx context.Context) (localapi.Catalog, error) {
	cat := m.Catalog(ctx)
	cache := localapi.NativeCache(integration.Home())
	if err := localapi.WriteCatalog(m.paths, m.instructionsTemplate(), cat, cache); err != nil {
		return cat, err
	}
	m.logf("provider: catalog written: %d model(s) (%s)", len(cat.Entries), cache)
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
	out, err := exec.CommandContext(ctx, info.Bin, "debug", "models", "--bundled").Output()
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

// harnessRoots is every directory the operator trusts, normalized. There is no
// implicit fallback: a saved test workspace must never become a production
// default, so no root means the broker serves no tools.
func (m *Manager) harnessRoots() []string {
	return m.SettingsQuiet().Provider.Roots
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
	control, err := m.ControlToken()
	if err != nil {
		cancel()
		return err
	}
	r := &providerRun{cancel: cancel, done: make(chan struct{}), addr: addr, token: tok}
	// The tunnel is supervised by this run; the provider reports its state so a
	// dashboard in another process shows the real tunnel and not "unused".
	r.tunnelState = func() (string, string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return r.tunnel, r.tunnelDetail
	}
	// The turn bridge is the provider object the broker calls back into: one
	// string out (the turn), one string back (the answer).
	src := &turnSource{}
	if cfg.Harness {
		roots := m.harnessRoots()
		if len(roots) == 0 {
			m.logf("harness: no trusted root is configured; the broker serves no tools")
		} else if broker, err := harness.New(harness.Options{
			Roots: roots, AllowWrite: cfg.AllowWrite(), AllowExec: cfg.AllowExec(),
			Trusted: cfg.Policy == config.PolicyAutonomous,
			Version: m.opt.Version, Log: func(s string) { m.logf("%s", localapi.Redact(s)) }, Turns: src,
			CodexBin: integration.Discover(integration.Home()).Bin,
			Home:     homeDir(),
		}); err != nil {
			cancel()
			return err
		} else {
			r.harness = broker
		}
	}
	m.mu.Lock()
	m.provider = r
	prov := &localapi.Provider{Token: tok, ControlToken: control, CreatedAt: time.Now()}
	prov.Log = func(s string) { m.logf("provider: %s", localapi.Redact(s)) }
	prov.Settings = func() localapi.Settings {
		st := m.SettingsQuiet().Provider
		return localapi.Settings{
			Timeout: time.Duration(st.TimeoutS) * time.Second,
			Policy:  st.Policy, Roots: m.harnessRoots(),
			Write: st.AllowWrite(), Exec: st.AllowExec(),
			Harness: st.Harness, Tunnel: r.tunnelState,
		}
	}
	if r.harness != nil {
		// Both halves exist in this process: the broker can read the turn and
		// take its answer, and the tool endpoint the tunnel reaches serves them.
		src.prov = prov
		prov.Harness, prov.Turns = r.harness, r.harness
		prov.ToolsURL = m.MCPURL()
	}
	m.prov = prov
	m.mu.Unlock()
	if m.SettingsQuiet().Provider.Events {
		m.startEvents(runCtx, r, prov)
	} else {
		// Default path: no subscription store, no event outbox. The provider
		// still renders the turn and the labelled Web handoff or `cwl web`
		// delivers the answer; nothing announces turns to a Work chat.
		m.logf("events: off by default; enable on the provider page for the ChatGPT Work subscription path")
		// The report must match what actually runs: with the store off, a stored
		// subscription from an earlier build is dormant, not "automatic".
		r.eventsOff = true
	}
	if r.harness != nil {
		if err := m.serveTurnTools(runCtx, r); err != nil {
			// The endpoint is what makes the task tools reachable; without it the
			// turn still works, only the paste path remains.
			src.prov, prov.Turns = nil, nil
			m.logf("harness: turn tools off: %s", localapi.Redact(err.Error()))
		}
	}

	if r.harness != nil && prov.Turns != nil {
		go m.serveTunnel(runCtx, r)
	}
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
// given directory, which defaults to the process working directory, so no
// workspace is ever picked in advance. The bearer travels in the child's
// environment, never argv.
func (m *Manager) LaunchCodex(ctx context.Context, dir string) (string, error) {
	info := integration.Discover(integration.Home())
	if info.Bin == "" || info.Err != "" {
		return "", errors.New("codex: " + info.Err)
	}
	if !info.Installed {
		return "", errors.New("codex: the cwl profile is not installed; run: cwl install")
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("codex: workspace %s is not a directory", dir)
	}
	if err := m.EnsureProvider(ctx); err != nil {
		return "", err
	}
	tok, err := m.ProviderToken()
	if err != nil {
		return "", err
	}
	cmd := codexCommand(info.Bin, dir, nil, tok)
	// The connector address the prompt names, for an MCP client the operator
	// already runs. The turn's own capability arrives inside the prompt.
	cmd.Env = append(cmd.Env, "CWL_MCP_URL="+m.MCPURL())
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

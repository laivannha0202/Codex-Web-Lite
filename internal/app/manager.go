// Package app is the single owner of the running product: it loads settings,
// starts the MCP listener and the tunnel client, records what happened, and
// stops everything again. The dashboard only calls into this.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// State is the lifecycle position the dashboard shows.
type State string

const (
	Stopped  State = "stopped"
	Starting State = "starting"
	Running  State = "running"
	Failed   State = "failed"
)

// Options is what a Manager needs that a test replaces.
type Options struct {
	Version string
	// Console opens the terminal approval channel. Nil means dashboard-only,
	// which is the normal double-click case.
	Console func() (*approval.Engine, error)
	// TunnelBin overrides discovery of the official tunnel client.
	TunnelBin string
	// NoSeed keeps New side-effect free; tests set it so no sample workspace
	// is ever written outside their own temp directory.
	NoSeed bool
}

// Manager runs at most one connection at a time and one model provider.
type Manager struct {
	mu       sync.Mutex
	opt      Options
	paths    config.Paths
	secrets  *secret.Store
	logbuf   *LogBuffer
	run      *run
	last     error
	provider *providerRun
	prov     *localapi.Provider
}

// run is one live connection.
type run struct {
	name      string
	cancel    context.CancelFunc
	done      chan struct{}
	ws        *workspace.Workspace
	gate      *approval.Engine
	health    *mcpserver.Health
	token     string
	mcpURL    string
	startedAt time.Time
	status    string
	detail    string
	restarts  int
	err       error
}

// New resolves the private state once and, on a fresh install, seeds one
// sample workspace so a first run has something safe to point at.
func New(opt Options) (*Manager, error) {
	paths, err := config.Resolve()
	if err != nil {
		return nil, err
	}
	store, err := secret.Open()
	if err != nil {
		return nil, err
	}
	m := &Manager{opt: opt, paths: paths, secrets: store, logbuf: NewLogBuffer(2000)}
	if !opt.NoSeed {
		m.seedSampleWorkspace()
	}
	return m, nil
}

// seedSampleWorkspace creates <state>/workspace with two harmless files and
// saves it once. Existing files are never rewritten, so a second start (or an
// operator's own edits) survive.
func (m *Manager) seedSampleWorkspace() {
	st, err := config.LoadSettings(m.paths)
	if err != nil || len(st.Workspaces) > 0 {
		return
	}
	dir := filepath.Join(m.paths.Root, "workspace")
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o700); err != nil {
		return
	}
	writeNew := func(name, body string) {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		_, _ = f.WriteString(body)
	}
	writeNew("README.txt", "Sample workspace for cwl.\nChatGPT may read and, when you allow it, write files here.\n")
	writeNew(filepath.Join("notes", "todo.md"), "# Todo\n\n- Replace this sample workspace with your own project.\n")
	st.UpsertWorkspace(config.Workspace{Name: "sample", Path: dir})
	_ = config.SaveSettings(m.paths, st)
}

// Paths is the private state layout, for the diagnostics page.
func (m *Manager) Paths() config.Paths { return m.paths }

// Secrets is the keystore backend name.
func (m *Manager) Secrets() string { return m.secrets.Backend() }

// Settings returns a copy of the current configuration.
func (m *Manager) Settings() (config.Settings, error) { return config.LoadSettings(m.paths) }

// SettingsPath is where the configuration lives.
func (m *Manager) SettingsPath() string { return m.paths.SettingsPath() }

// Logs returns the newest lines, oldest first.
func (m *Manager) Logs() []string { return m.logbuf.Lines() }

// Status is the snapshot the dashboard shows.
type Status struct {
	State      State  `json:"state"`
	Connection string `json:"connection,omitempty"`
	Workspace  string `json:"workspace,omitempty"`
	Write      bool   `json:"allow_write"`
	Exec       bool   `json:"allow_exec"`
	MCPURL     string `json:"mcp_url,omitempty"`
	Tunnel     string `json:"tunnel,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Restarts   int    `json:"restarts"`
	UptimeS    int64  `json:"uptime_s"`
	Error      string `json:"error,omitempty"`
	Secrets    string `json:"secrets"`
}

// Status reports the live state without touching anything.
//
// The dashboard and the runtime are usually the same process, but not always:
// `cwl` in one console and a provider in another. When this process owns no
// connection, Status asks the running provider for its own report instead of
// answering "stopped" from an empty struct. That is what made the page say
// "runtime stopped" beside "tunnel unused" while the tunnel was actually
// polling — the one contradiction the operator saw.
func (m *Manager) Status() Status {
	m.mu.Lock()
	r, last := m.run, m.last
	m.mu.Unlock()
	st := Status{State: Stopped, Secrets: m.secrets.Backend()}
	if last != nil {
		st.State, st.Error = Failed, last.Error()
	}
	if r == nil {
		st = m.foreignStatus(st)
		// A provider running in this process supervises the tunnel itself; the
		// connection manager knows nothing about it, so its own report is what
		// the page must show. Without this the overview said "tunnel unused"
		// beside a live provider.
		if m.providerTunnel() != "" {
			m.mu.Lock()
			prov := m.provider
			m.mu.Unlock()
			if prov != nil {
				st.Tunnel, st.Detail = prov.tunnel, prov.tunnelDetail
			}
		}
		return st
	}
	st.Connection, st.Workspace = r.name, r.ws.Root
	st.Write, st.Exec = r.ws.Policy.Write, r.ws.Policy.Exec
	st.MCPURL, st.UptimeS = r.mcpURL, int64(time.Since(r.startedAt).Seconds())
	st.Tunnel, st.Detail = r.status, r.detail
	switch {
	case r.status == "ready":
		st.State = Running
	case r.err != nil:
		st.State, st.Error = Failed, r.err.Error()
	default:
		st.State = Starting
	}
	return st
}

// foreignStatus folds a provider running in another process into the local
// snapshot: its own report is authoritative for the provider, the tool endpoint
// and the tunnel it supervises. Two seconds at most, and only when nothing runs
// here, so the page never waits on a missing listener.
func (m *Manager) foreignStatus(st Status) Status {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cfg := m.SettingsQuiet()
	if !probeProvider(ctx, cfg.Provider.ProviderAddr()) {
		return st
	}
	live := m.liveStatus(ctx, cfg.Provider.ProviderAddr())
	if live == nil {
		// The listener answers but will not report: name the provider as the
		// missing piece rather than claiming the whole runtime is down.
		st.State = Running
		st.MCPURL = "http://" + mcpAddr(cfg.Provider.ProviderAddr()) + "/mcp"
		st.Detail = "provider runs in another process"
		return st
	}
	st.State, st.UptimeS = Running, live.UptimeS
	st.Workspace, st.MCPURL = strings.Join(live.Roots, "; "), m.MCPURL()
	st.Write, st.Exec = live.Write, live.Exec
	st.Connection = cfg.Active
	st.Detail = "provider runs in another process"
	if live.Tunnel != "" {
		st.Tunnel, st.Detail = live.Tunnel, live.TunnelWhy
	}
	return st
}

// providerTunnel is the tunnel state the running provider reported, if the
// dashboard is reading it from the same process.
func (m *Manager) providerTunnel() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.provider != nil {
		return m.provider.tunnel
	}
	return ""
}

// Start launches a saved connection with the workspace it was saved with.
func (m *Manager) Start(ctx context.Context, name string) error {
	return m.StartWith(ctx, name, "")
}

// StartWith launches a saved connection, optionally against another saved
// workspace. The override is written into the connection for this run only:
// switching workspace invalidates every pending approval, because they belong
// to the workspace the previous run opened.
func (m *Manager) StartWith(ctx context.Context, name, wsName string) error {
	m.mu.Lock()
	if m.run != nil {
		m.mu.Unlock()
		return errors.New("app: a connection is already running; stop it first")
	}
	settings, err := config.LoadSettings(m.paths)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	conn, ok := settings.Connection(name)
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("app: no saved connection %q", name)
	}
	if wsName != "" {
		conn.Workspace = wsName
	}
	ws, ok := settings.WorkspaceByName(conn.Workspace)
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("app: connection %q has no workspace; pick one first", name)
	}
	key, err := m.secrets.Get(name)
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("app: connection %q: %w", name, err)
	}
	r := &run{name: name, startedAt: time.Now(), done: make(chan struct{})}
	// The run outlives the HTTP request that asked for it.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	r.cancel = cancel
	m.run, m.last = r, nil
	m.mu.Unlock()

	if err := m.prepare(r, conn, ws.Path); err != nil {
		m.finish(r, err)
		return err
	}
	go m.serve(runCtx, r, conn, ws.Path, key)
	return nil
}

// prepare opens the workspace, the approval gate and the bearer token before
// anything is announced as running.
func (m *Manager) prepare(r *run, conn config.Connection, root string) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("app: create workspace: %w", err)
	}
	w, err := workspace.Open(root, workspace.Policy{Write: conn.Write, Exec: conn.Exec})
	if err != nil {
		return err
	}
	gate := m.gate(conn)
	tok, err := mcpserver.LoadOrCreateToken()
	if err != nil {
		gate.Close()
		w.Close()
		return err
	}
	m.mu.Lock()
	r.ws, r.gate, r.health, r.token = w, gate, mcpserver.NewHealth(), tok
	r.mcpURL = "http://" + conn.Addr + "/mcp"
	r.detail = "workspace " + w.Root
	m.mu.Unlock()
	return nil
}

// gate opens the console channel when one exists. The dashboard channel is
// always live, so a missing console is not fatal: an operator with a browser
// can still approve.
func (m *Manager) gate(conn config.Connection) *approval.Engine {
	if !conn.Write && !conn.Exec {
		return approval.NewSilent()
	}
	if m.opt.Console != nil {
		if e, err := m.opt.Console(); err == nil {
			return e
		}
	}
	m.logf("approval: no console attached; approve side effects on the dashboard")
	return approval.NewSilent()
}

// serve runs the MCP listener and the tunnel client until the run is cancelled
// or one of them fails.
func (m *Manager) serve(ctx context.Context, r *run, conn config.Connection, root, key string) {
	sup, err := tunnel.NewSupervisor(tunnel.Config{
		TunnelID: conn.TunnelID,
		APIKey:   key,
		LocalURL: r.mcpURL,
		Token:    r.token,
		Bin:      m.opt.TunnelBin,
		Health:   "http://" + conn.Health,
		Log:      func(s string) { m.logf("%s", s) },
	})
	if err != nil {
		m.finish(r, err)
		return
	}
	m.logf("starting connection %q (workspace %s, write %v, exec %v)", conn.Name, root, conn.Write, conn.Exec)

	mcpErr := make(chan error, 1)
	go func() {
		mcpErr <- mcpserver.ServeHTTP(ctx, r.ws, m.opt.Version, mcpserver.HTTPOptions{
			Addr: conn.Addr, Token: r.token, Ready: r.health, Approvals: r.gate,
		})
	}()
	tunnelErr := make(chan error, 1)
	go func() {
		tunnelErr <- sup.Run(ctx, func(st tunnel.Status) {
			m.mu.Lock()
			r.status, r.detail, r.restarts = st.State, st.Detail, st.Restarts
			m.mu.Unlock()
			r.health.SetTunnel(st.State, st.Detail)
			m.logf("tunnel %s%s", st.State, detailSuffix(st.Detail))
		})
	}()

	var failure error
	select {
	case <-ctx.Done():
	case failure = <-mcpErr:
	case failure = <-tunnelErr:
	}
	m.finish(r, failure)
}

func detailSuffix(d string) string {
	if d == "" {
		return ""
	}
	return ": " + d
}

// finish tears the run down exactly once and records the outcome.
func (m *Manager) finish(r *run, err error) {
	m.mu.Lock()
	if m.run != r {
		m.mu.Unlock()
		return
	}
	m.run, m.last, r.err = nil, err, err
	m.mu.Unlock()
	defer close(r.done)
	r.cancel()
	if r.gate != nil {
		r.gate.Close()
	}
	if r.ws != nil {
		r.ws.Close()
	}
	if err != nil {
		m.logf("connection %q stopped: %v", r.name, err)
		return
	}
	m.logf("connection %q stopped", r.name)
}

// Stop ends the current run and waits for it to release its ports.
func (m *Manager) Stop() error {
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r == nil {
		return nil
	}
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(30 * time.Second):
		return errors.New("app: connection did not stop within 30s")
	}
	return nil
}

// Restart stops the current connection and starts it again by name.
func (m *Manager) Restart(ctx context.Context) error {
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r == nil {
		return errors.New("app: nothing is running")
	}
	name := r.name
	if err := m.Stop(); err != nil {
		return err
	}
	return m.Start(ctx, name)
}

// Pending is the dashboard's approval queue.
func (m *Manager) Pending() []approval.Request {
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r == nil || r.gate == nil {
		return nil
	}
	return r.gate.List()
}

// Decide answers a pending request. It reports false when the request is no
// longer pending, which makes a stale dashboard button harmless.
func (m *Manager) Decide(id string, approve bool) bool {
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r == nil || r.gate == nil {
		return false
	}
	d := approval.Denied
	if approve {
		d = approval.Approved
	}
	return r.gate.Decide(id, d)
}

// Watch forwards approval decisions so the dashboard can stream them.
func (m *Manager) Watch(id string) (<-chan approval.Decision, func()) {
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r == nil || r.gate == nil {
		ch := make(chan approval.Decision, 1)
		return ch, func() {}
	}
	return r.gate.Hub().Watch(id)
}

// Close stops any run, for process exit.
func (m *Manager) Close() { _ = m.StopProvider(); _ = m.Stop() }

// logf records one redacted line.
func (m *Manager) logf(format string, args ...any) {
	m.logbuf.Add(fmt.Sprintf(format, args...))
}

// Log adds an app-level line the dashboard shows.
func (m *Manager) Log(line string) { m.logbuf.Add(line) }

// Reconnect tears the current run down and starts it again, then reports what
// it observed. Unlike Restart it is the "fix it for me" button: it waits long
// enough to say whether the tunnel actually polled, and never claims success
// from a local health answer alone.
func (m *Manager) Reconnect(ctx context.Context) (Status, error) {
	if err := m.Restart(ctx); err != nil {
		return m.Status(), err
	}
	// Bounded below the tunnel client's own 30 s startup wait, so a bad key or
	// network fault answers "still starting" instead of hanging the request.
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		st := m.Status()
		if st.State == Running || st.State == Failed {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return m.Status(), nil
}

// NameFromPath suggests a name for a directory.
func NameFromPath(path string) string {
	base := filepath.Base(strings.TrimRight(path, `/\`))
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ' || r == '.':
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" || len(name) > 48 {
		if len(name) > 48 {
			return name[:48]
		}
		return ""
	}
	return name
}

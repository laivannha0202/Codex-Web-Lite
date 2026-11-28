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
}

// Manager runs at most one connection at a time.
type Manager struct {
	mu      sync.Mutex
	opt     Options
	paths   config.Paths
	secrets *secret.Store
	logbuf  *LogBuffer
	run     *run
	last    error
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

// New resolves the private state once.
func New(opt Options) (*Manager, error) {
	paths, err := config.Resolve()
	if err != nil {
		return nil, err
	}
	store, err := secret.Open()
	if err != nil {
		return nil, err
	}
	return &Manager{opt: opt, paths: paths, secrets: store, logbuf: NewLogBuffer(2000)}, nil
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
func (m *Manager) Status() Status {
	m.mu.Lock()
	r, last := m.run, m.last
	m.mu.Unlock()
	st := Status{State: Stopped, Secrets: m.secrets.Backend()}
	if last != nil {
		st.State, st.Error = Failed, last.Error()
	}
	if r == nil {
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

// Start launches a saved connection. It refuses a second one rather than
// sharing a port or a workspace behind the operator's back.
func (m *Manager) Start(ctx context.Context, name string) error {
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
	tokenFile, err := tunnel.WriteTokenFile(r.token)
	if err != nil {
		m.finish(r, err)
		return
	}
	sup, err := tunnel.NewSupervisor(tunnel.Config{
		TunnelID:  conn.TunnelID,
		APIKey:    key,
		LocalURL:  r.mcpURL,
		TokenFile: tokenFile,
		Bin:       m.opt.TunnelBin,
		Health:    "http://" + conn.Health,
		Log:       func(s string) { m.logf("%s", s) },
	})
	if err != nil {
		os.Remove(tokenFile)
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
func (m *Manager) Close() { _ = m.Stop() }

// logf records one redacted line.
func (m *Manager) logf(format string, args ...any) {
	m.logbuf.Add(fmt.Sprintf(format, args...))
}

// Log adds an app-level line the dashboard shows.
func (m *Manager) Log(line string) { m.logbuf.Add(line) }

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

package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// mcpAddr is the loopback endpoint the Secure MCP Tunnel forwards to when the
// provider runs the tools beside itself: the provider's port plus one, so one
// install never needs a second number in a config file.
func mcpAddr(providerAddr string) string {
	_, port, err := net.SplitHostPort(providerAddr)
	if err != nil {
		return "127.0.0.1:8767"
	}
	var n int
	if _, err := fmt.Sscanf(port, "%d", &n); err != nil || n <= 0 || n >= 65535 {
		return "127.0.0.1:8767"
	}
	return net.JoinHostPort("127.0.0.1", fmt.Sprint(n+1))
}

// MCPAddr is where the tool endpoint listens, for the tunnel page.
func (m *Manager) MCPAddr() string { return mcpAddr(m.SettingsQuiet().Provider.ProviderAddr()) }

// MCPToken is the bearer the shared connector presents. A turn's own capability
// is a different token and reaches only that turn.
func (m *Manager) MCPToken() (string, error) { return mcpserver.LoadOrCreateToken() }

// MCPURL is the endpoint a turn's capability is served on, written into that
// turn's prompt so the conversation can reach its own tools.
func (m *Manager) MCPURL() string { return "http://" + m.MCPAddr() + "/mcp" }

// serveTurnTools starts the tool endpoint the conversation reaches. Its session
// and its workspace are resolved per request from the bearer: a capability minted
// for one waiting turn gets that turn's tools in that turn's own project, and the
// shared bearer gets the read-only tool server. No request can act on another
// turn's workspace.
func (m *Manager) serveTurnTools(ctx context.Context, r *providerRun) error {
	if r.harness == nil {
		return nil
	}
	cfg := m.SettingsQuiet().Provider
	tok, err := m.MCPToken()
	if err != nil {
		return err
	}
	var (
		smu  sync.Mutex
		once *workspace.Workspace
	)
	shared := func() *workspace.Workspace {
		smu.Lock()
		defer smu.Unlock()
		if once == nil {
			once = m.sharedWorkspace(cfg)
		}
		return once
	}
	ep := mcpserver.NewEndpoint(shared, r.harness)
	handler, err := mcpserver.Handler(nil, m.opt.Version, mcpserver.HTTPOptions{Token: tok, Endpoint: ep})
	if err != nil {
		return err
	}
	bind, err := mcpserver.LoopbackListenAddr(mcpAddr(cfg.ProviderAddr()))
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", bind)
	if err != nil {
		return fmt.Errorf("app: tool endpoint %s: %w", mcpAddr(cfg.ProviderAddr()), err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
		// The endpoint owns one workspace handle per live turn; the shared one is
		// this function's, and both close with the provider.
		ep.Close()
		smu.Lock()
		if once != nil {
			_ = once.Close()
			once = nil
		}
		smu.Unlock()
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.logf("tool endpoint: %s", localapi.Redact(err.Error()))
		}
	}()
	m.logf("tool endpoint on http://%s/mcp: one capability per Codex turn (task_context, task_deliver); the shared bearer is read-only",
		ln.Addr())
	return nil
}

// serveTunnel forwards the tool endpoint to the operator's own tunnel, so the
// ChatGPT Web connector reaches the same capabilities without a local port. It is
// best effort: a tunnel that cannot find the saved connection only means the
// operator keeps using the local endpoint.
func (m *Manager) serveTunnel(ctx context.Context, r *providerRun) {
	cfg := m.SettingsQuiet()
	var conn config.Connection
	ok := false
	if len(cfg.Connections) > 0 {
		conn, ok = cfg.Connection(cfg.Active)
		if !ok {
			conn, ok = cfg.Connection(cfg.Connections[0].Name)
		}
	}
	if !ok {
		m.logf("tunnel: no saved connection, so the tool endpoint stays loopback only")
		return
	}
	if bin, err := tunnel.Discover(m.opt.TunnelBin); err != nil {
		m.logf("tunnel: %s", localapi.Redact(err.Error()))
		return
	} else if m.opt.TunnelBin == "" {
		m.opt.TunnelBin = bin
	}
	key, err := m.secrets.Get(conn.Name)
	if err != nil {
		m.logf("tunnel: connection %q has no saved key: %s", conn.Name, localapi.Redact(err.Error()))
		return
	}
	tok, err := m.MCPToken()
	if err != nil {
		return
	}
	health := conn.Health // empty means the client's own default
	sup, err := tunnel.NewSupervisor(tunnel.Config{
		TunnelID: conn.TunnelID,
		APIKey:   key,
		LocalURL: "http://" + m.MCPAddr() + "/mcp",
		Token:    tok,
		Bin:      m.opt.TunnelBin,
		Health:   health,
		Log:      func(s string) { m.logf("%s", localapi.Redact(s)) },
	})
	if err != nil {
		m.logf("tunnel: %s", localapi.Redact(err.Error()))
		return
	}
	m.logf("tunnel: forwarding the tool endpoint as connection %q (id %s)", conn.Name, conn.TunnelID)
	_ = sup.Run(ctx, func(st tunnel.Status) {
		m.mu.Lock()
		if m.provider == r {
			r.tunnel = st.State
			r.tunnelDetail = st.Detail
		}
		m.mu.Unlock()
		m.logf("tunnel %s%s", st.State, detailSuffix(st.Detail))
	})
}

// sharedWorkspace is what a caller without a capability gets: the first trusted
// root, read-only. It is never a turn's workspace, so it cannot be used to write
// into a project a turn is working in.
func (m *Manager) sharedWorkspace(cfg config.Provider) *workspace.Workspace {
	for _, root := range cfg.Roots {
		w, err := workspace.Open(root, workspace.Policy{})
		if err == nil {
			return w
		}
		m.logf("tool endpoint: shared root %s: %s", root, localapi.Redact(err.Error()))
	}
	return nil
}

// turnSource is the broker's view of the provider: one string out, one back, and
// whether that turn still waits.
type turnSource struct{ prov *localapi.Provider }

func (t turnSource) TaskPrompt(task string) (string, error) { return t.prov.TaskPrompt(task) }

func (t turnSource) Deliver(task, text string) error { return t.prov.Deliver(task, text) }

func (t turnSource) Live(task string) bool { return t.prov.Ready(task) }

package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/events"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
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
	// Port 0 asks the OS for a free port; there is no +1 to derive, so the tool
	// endpoint must not fall back to the default one either (a test, or a second
	// install, would then probe this machine's real provider).
	if _, err := fmt.Sscanf(port, "%d", &n); err != nil || n < 0 || n >= 65535 {
		return "127.0.0.1:8767"
	}
	if n == 0 {
		return "127.0.0.1:0"
	}
	return net.JoinHostPort("127.0.0.1", fmt.Sprint(n+1))
}

// MCPAddr is where the tool endpoint listens, for the tunnel page.
func (m *Manager) MCPAddr() string { return mcpAddr(m.SettingsQuiet().Provider.ProviderAddr()) }

// MCPToken is the bearer the operator's ChatGPT connector holds. It authenticates
// this machine and is the same for every turn, because that is all a connector's
// settings can carry; the secret `turn` argument names the turn.
func (m *Manager) MCPToken() (string, error) { return mcpserver.LoadOrCreateToken() }

// MCPURL is the endpoint the connector reaches. It is fixed for the life of the
// install, so the operator's connector never needs reconfiguring per turn.
func (m *Manager) MCPURL() string { return "http://" + m.MCPAddr() + "/mcp" }

// serveTurnTools starts the endpoint the ChatGPT connector reaches.
//
// The catalog and the bearer are fixed for the whole process: the connector is
// installed once. Everything that differs per turn — task, workspace, consent —
// is resolved from the secret `turn` argument each call carries, and a finished
// turn's handle stops resolving. A task id on its own authorizes nothing.
func (m *Manager) serveTurnTools(ctx context.Context, r *providerRun) error {
	if r.harness == nil {
		return nil
	}
	cfg := m.SettingsQuiet().Provider
	tok, err := m.MCPToken()
	if err != nil {
		return err
	}
	// One server, one catalog, one bearer for the whole process. A manual-policy
	// turn asks the same approval queue the dashboard shows; a trusted one runs
	// its saved policy.
	srv := mcpserver.NewConnServer(r.harness, r.harness.Approvals(), m.opt.Version,
		mcpserver.Trust{Remembered: r.harness.RememberedTool, Remember: r.harness.Remember}, eventCaps{srv: r.events})
	tools := mcpserver.Streamable(nil, m.opt.Version, func() *mcp.Server { return srv })
	// MCP Events lives on this same endpoint and behind the same bearer:
	// `events/list`, `events/subscribe`, `events/unsubscribe` plus
	// `capabilities.events` in discovery. The wrapper runs *inside* the bearer,
	// so an unauthenticated caller can neither discover nor subscribe; tools are
	// the same server it forwards to.
	handler := mcpserver.Authenticated(tok, events.Wrap(tools, r.events))
	bind, err := mcpserver.LoopbackListenAddr(mcpAddr(cfg.ProviderAddr()))
	if err != nil {
		return err
	}
	ln, err := loopnet.Listen(bind)
	if err != nil {
		return fmt.Errorf("app: tool endpoint %s: %w", mcpAddr(cfg.ProviderAddr()), err)
	}
	httpSrv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(sctx)
	}()
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.logf("tool endpoint: %s", localapi.Redact(err.Error()))
		}
	}()
	m.logf("tool endpoint on http://%s/mcp: catalog %s, one bearer, one handle per Codex turn (task_context, task_deliver)",
		ln.Addr(), mcpserver.ToolCatalogVersion)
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
	report := func(st tunnel.Status) {
		m.mu.Lock()
		if m.provider == r {
			r.tunnel = st.State
			r.tunnelDetail = st.Detail
		}
		m.mu.Unlock()
		m.logf("tunnel %s%s", st.State, detailSuffix(st.Detail))
	}
	// FIX 5: maintain the tunnel while needed. The supervisor restarts a dead
	// client with backoff; if it gives up after a burst, restart it again here
	// rather than leaving the connector silently disconnected.
	backoff := time.Second
	for ctx.Err() == nil {
		err := sup.Run(ctx, report)
		if ctx.Err() != nil {
			return
		}
		m.logf("tunnel: supervisor stopped (%s); restarting in %s", localapi.Redact(errString(err)), backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func errString(err error) string {
	if err == nil {
		return "stopped"
	}
	return err.Error()
}

// turnSource is the broker's view of the provider: one string out, one back, and
// whether that turn still waits.
type turnSource struct{ prov *localapi.Provider }

func (t turnSource) TaskPrompt(task string) (string, error) { return t.prov.TaskPrompt(task) }

func (t turnSource) Deliver(task, text string) error { return t.prov.Deliver(task, text) }

func (t turnSource) Live(task string) bool { return t.prov.Ready(task) }

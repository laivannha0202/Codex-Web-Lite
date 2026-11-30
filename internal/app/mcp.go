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
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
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

// MCPToken is the bearer the tunnel presents on that endpoint. It is the same
// private file `cwl mcp` uses, so one connector works with either.
func (m *Manager) MCPToken() (string, error) { return mcpserver.LoadOrCreateToken() }

// serveTurnTools starts the tool endpoint the conversation reaches. Its server
// factory asks the broker for the live turn on every request, so the two task
// tools appear exactly while a turn waits and the workspace is that turn's.
func (m *Manager) serveTurnTools(ctx context.Context, r *providerRun) error {
	if r.harness == nil {
		return nil
	}
	cfg := m.SettingsQuiet().Provider
	root := ""
	for _, candidate := range cfg.Roots {
		root = candidate
		break
	}
	if root == "" {
		return errors.New("app: enable the harness with at least one trusted root, otherwise the conversation has no tools to call")
	}
	w, err := workspace.Open(root, workspace.Policy{Write: cfg.AllowWrite(), Exec: cfg.AllowExec()})
	if err != nil {
		return err
	}
	tok, err := m.MCPToken()
	if err != nil {
		_ = w.Close()
		return err
	}
	// The provider policy is the standing consent the dashboard already asked
	// for; a turn opened under it may write and run inside the trusted root.
	trust := cfg.Policy == config.PolicyAutonomous
	handler, err := mcpserver.Handler(w, m.opt.Version, mcpserver.HTTPOptions{
		Token: tok,
		Server: func(*workspace.Workspace) *mcp.Server {
			return mcpserver.NewTaskServer(w, m.opt.Version, nil, mcpserver.Trust{Trusted: trust}, r.harness.Bridge())
		},
	})
	if err != nil {
		_ = w.Close()
		return err
	}
	bind, err := mcpserver.LoopbackListenAddr(mcpAddr(cfg.ProviderAddr()))
	if err != nil {
		_ = w.Close()
		return err
	}
	ln, err := net.Listen("tcp", bind)
	if err != nil {
		_ = w.Close()
		return fmt.Errorf("app: tool endpoint %s: %w", mcpAddr(cfg.ProviderAddr()), err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.logf("tool endpoint: %s", localapi.Redact(err.Error()))
		}
	}()
	m.logf("tool endpoint listening on http://%s/mcp (turn tools %s)", ln.Addr(), "task_context/task_deliver")
	_ = w
	return nil
}

// turnSource is the broker's view of the provider: one string out, one back.
type turnSource struct{ prov *localapi.Provider }

func (t turnSource) TaskPrompt(task string) (string, error) { return t.prov.TaskPrompt(task) }

// Deliver ends the turn once the provider has taken the text, so the armed
// surface disappears with it.
func (t turnSource) Deliver(task, text string) error { return t.prov.Deliver(task, text) }

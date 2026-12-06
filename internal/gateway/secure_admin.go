package gateway

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
)

type secureTunnelView struct {
	Settings                                            secureTunnelSettings
	Credential, Installing, Running, Closing, Verifying bool
	Connected, MCPReady, PluginDiscovery, FullHarness   bool
	Live, PluginMatch, HasFixture, FixtureActive        bool
	FixtureGit, FixtureExec, FixtureGo, ManualTurns     bool
	Endpoint, Notice, Prompt, FixtureID                 string
	FixtureMode                                         string
	DiscoveredAt                                        time.Time
	Health                                              tunnel.Status
	ReadCode                                            int
	ReadChecked                                         bool
	Inventory                                           []MCPTool
	Logs                                                []string
	Tools                                               []secureToolStatus
}

type secureToolStatus struct {
	Name, State         string
	Observed, Confirmed bool
}

func (c *secureTunnel) view() *secureTunnelView {
	c.mu.Lock()
	defer c.mu.Unlock()
	view := &secureTunnelView{Notice: c.fault, Logs: slices.Clone(c.logs), Installing: c.installing,
		Settings: secureTunnelSettings{Plugin: defaultPluginName}}
	c.server.mu.Lock()
	if settings := c.server.settings.SecureTunnel; settings != nil {
		view.Settings = *settings
		view.Credential = c.vault.Has(settings.vaultName())
	}
	c.server.mu.Unlock()
	run := c.run
	if run == nil {
		return view
	}
	view.Running, view.Closing, view.Verifying, view.Health = true, run.ctx.Err() != nil, run.probeBusy, run.health
	view.Connected = !view.Closing && run.health.HealthOK && run.health.ReadyOK && run.health.Polled
	view.ReadCode, view.ReadChecked = run.readCode, run.readChecked
	if run.inspection != nil {
		view.Endpoint = run.inspection.endpoint
	}
	view.Inventory = slices.Clone(run.inventory)
	view.MCPReady = !view.Closing && len(run.inventory) != 0
	view.PluginDiscovery, view.DiscoveredAt = !run.discovery.IsZero(), run.discovery
	view.FullHarness = view.Connected && view.MCPReady && run.fixtureRead
	view.PluginMatch = run.pluginMatch
	view.ManualTurns = c.server.manual != nil && c.server.manual.Capabilities().GatewayHarness
	if f := run.fixture; f != nil {
		view.FixtureMode = f.root.mode
		view.HasFixture, view.FixtureActive = true, f.active()
		view.Live = !f.confirmed["read_file"].IsZero()
		view.FixtureGit = f.git
		if f.root.runner != nil {
			view.FixtureExec, view.FixtureGo = true, f.root.runner.SupportsGo()
		}
		if view.FixtureActive {
			view.FixtureID = f.turn.ID()
			view.Prompt = f.prompt(view.Settings.Plugin)
		}
		for _, name := range liveTools {
			row := secureToolStatus{Name: name, State: "Chưa ghi nhận"}
			row.Observed, row.Confirmed = !f.hits[name].IsZero(), !f.confirmed[name].IsZero()
			if row.Observed {
				row.State = "Gateway đã trả kết quả qua tunnel · chờ đối chiếu ChatGPT"
			}
			if row.Confirmed {
				row.State = "PASS-LIVE"
			}
			view.Tools = append(view.Tools, row)
		}
	}
	return view
}

func (c *secureTunnel) verify(mode string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	run := c.run
	if run == nil || run.worker == nil || run.inspection == nil || run.ctx.Err() != nil {
		return errors.New("Kết nối Gateway MCP trước khi chạy Verify Runtime.")
	}
	if run.probeBusy {
		return nil
	}
	if mode == "" {
		mode = config.PolicyManual
	}
	if !validMode(mode) {
		return errors.New("Execution Mode không hợp lệ.")
	}
	epoch := run.fixtureEpoch
	run.probeBusy = true
	run.probeDone = make(chan struct{})
	done := run.probeDone
	c.fault = ""
	worker, manager, runner := run.worker, run.inspection, run.runner
	go func() {
		defer close(done)
		defer func() {
			c.mu.Lock()
			run.probeBusy = false
			c.mu.Unlock()
		}()
		inventory, err := manager.List(run.ctx)
		c.mu.Lock()
		run.inventory = inventory
		if err != nil || len(inventory) == 0 {
			c.fault = "Verify Runtime không nhận được tool inventory qua loopback."
			c.mu.Unlock()
			return
		}
		c.addLogLocked("Verify Runtime · Gateway đã trả catalog MCP qua loopback.")
		current := run.fixture
		needsFixture := current == nil || !current.active() || current.root.mode != mode
		connected := run.health.HealthOK && run.health.ReadyOK && run.health.Polled
		if needsFixture && !connected {
			c.fault = "Chờ tunnel đạt liveness, readiness và active polling để tạo lượt kiểm thử."
		}
		c.mu.Unlock()
		if needsFixture && connected {
			fixture, err := c.newFixture(run, runner, mode)
			c.mu.Lock()
			if err == nil && run.ctx.Err() == nil && epoch == run.fixtureEpoch {
				run.fixture = fixture
				if current != nil {
					current.cancel()
				}
				c.addLogLocked("Đã tạo workspace riêng và thử thách đọc file cho ChatGPT.")
				fixture = current // the retired fixture is unreachable before cleanup
			} else if err != nil && run.ctx.Err() == nil {
				c.fault = "Không tạo được workspace fixture tách biệt."
			}
			c.mu.Unlock()
			if fixture != nil {
				fixture.close()
			}
		}
		c.checkRead(run, worker)
	}()
	return nil
}

func (c *secureTunnel) confirm(fixtureID, marker string, reviewed, pluginMatch bool, called []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	run := c.run
	if !reviewed || run == nil || run.fixture == nil || run.ctx.Err() != nil {
		return errors.New("Cần đối chiếu lượt gọi trong ChatGPT Web trước khi xác nhận.")
	}
	f := run.fixture
	if !f.active() || f.turn.ID() != fixtureID {
		return errors.New("Lượt kiểm thử đã hết hiệu lực hoặc đã được thay thế. Dùng Verify Runtime và mở lại Dashboard.")
	}
	if f.confirmed["read_file"].IsZero() {
		if f.hits["read_file"].IsZero() || !equalSecret(f.challenge, marker) {
			return errors.New("Chưa có kết quả đọc file khớp với lượt gọi thực tế qua tunnel.")
		}
		f.confirmed["read_file"] = time.Now()
	}
	run.pluginMatch = run.pluginMatch || pluginMatch
	for _, tool := range called {
		if slices.Contains(liveTools, tool) && !f.hits[tool].IsZero() {
			f.confirmed[tool] = time.Now()
		}
	}
	c.addLogLocked("Đã đối chiếu kết quả của plugin trong ChatGPT Web.")
	return nil
}

func (s *Server) adminSecureTunnel(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 8192) {
		return
	}
	c := s.secure
	if c == nil {
		http.NotFound(w, r)
		return
	}
	var err error
	switch r.PostForm.Get("action") {
	case "connect":
		err = c.connect(secureTunnelSettings{
			ID: strings.TrimSpace(r.PostForm.Get("tunnel_id")), Plugin: strings.TrimSpace(r.PostForm.Get("plugin")),
			Organization: strings.TrimSpace(r.PostForm.Get("organization")), Workspace: strings.TrimSpace(r.PostForm.Get("workspace")),
			Restore: r.PostForm.Has("restore"),
		}, strings.TrimSpace(r.PostForm.Get("runtime_key")))
	case "install":
		err = c.install()
	case "disconnect":
		err = c.disconnect()
	case "verify":
		err = c.verify(r.PostForm.Get("fixture_mode"))
	case "confirm":
		err = c.confirm(r.PostForm.Get("fixture_id"), strings.TrimSpace(r.PostForm.Get("marker")), r.PostForm.Has("reviewed"),
			r.PostForm.Has("plugin_match"), r.PostForm["called"])
	default:
		http.Error(w, "unknown Secure MCP Tunnel action", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.renderAdminView(w, r, http.StatusConflict, adminPage{SecureError: err.Error()})
		return
	}
	http.Redirect(w, r, "/#secure-tunnel", http.StatusSeeOther)
}

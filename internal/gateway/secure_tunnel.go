package gateway

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
)

const defaultPluginName = "Codex Web Lite"

type secureTunnelSettings struct {
	ID           string `json:"id"`
	Organization string `json:"organization,omitempty"`
	Workspace    string `json:"chatgpt_workspace,omitempty"`
	Plugin       string `json:"plugin"`
	Restore      bool   `json:"restore,omitempty"`
}

var tunnelOrgPattern = regexp.MustCompile(`^org[-_][A-Za-z0-9]{1,96}$`)

func (c secureTunnelSettings) valid() bool {
	return tunnel.ValidID(c.ID) && c.Plugin != "" && len(c.Plugin) <= 100 && len(c.Workspace) <= 100 &&
		(c.Organization == "" || tunnelOrgPattern.MatchString(c.Organization)) &&
		!strings.ContainsAny(c.Plugin+c.Workspace, "\r\n\x00")
}

func (c secureTunnelSettings) vaultName() string {
	digest := sha256.Sum256([]byte(c.ID + "\x00" + c.Organization))
	return fmt.Sprintf("gateway-tunnel-%x", digest[:12])
}

type secureTunnel struct {
	ctx       context.Context
	dir       string
	server    *Server
	vault     *secret.Store
	approvals *approval.Engine

	mu          sync.Mutex
	run         *secureTunnelRun
	logs        []string
	fault       string
	installing  bool
	installDone chan struct{}
}

type secureTunnelRun struct {
	ctx          context.Context
	stop         context.CancelFunc
	done         chan struct{}
	worker       *tunnel.Supervisor
	inspection   *MCPManager
	runner       *proc.AppContainer
	inventory    []MCPTool
	health       tunnel.Status
	readCode     int
	readChecked  bool
	discovery    time.Time
	fixtureRead  bool
	pluginMatch  bool
	fixture      *tunnelFixture
	probeBusy    bool
	probeDone    chan struct{}
	fixtureEpoch uint64
}

// connected is called with secureTunnel.mu held.
func (r *secureTunnelRun) connected() bool {
	return r.ctx.Err() == nil && r.health.HealthOK && r.health.ReadyOK && r.health.Polled
}

// ConfigureSecureTunnel installs the Dashboard-managed tunnel lifecycle. Call
// after admitting any manual harness workspaces and before serving Web Admin.
func (s *Server) ConfigureSecureTunnel(ctx context.Context, dir, goRoot string) (func(), error) {
	vault, err := secret.OpenAt(filepath.Join(dir, "tunnel-secrets"))
	if err != nil {
		return nil, err
	}
	approvals := s.harnessApprovals
	ownsApprovals := approvals == nil
	if ownsApprovals {
		approvals = approval.NewSilent()
		s.harnessApprovals = approvals
	}
	ctx, cancel := context.WithCancel(ctx)
	c := &secureTunnel{ctx: ctx, dir: dir, server: s, vault: vault, approvals: approvals}
	s.secure = c
	scratch := filepath.Join(dir, "command-scratch")
	s.workspaceRunner, _ = proc.NewAppContainer(scratch, goRoot)
	if s.workspaceRunner == nil && goRoot != "" {
		c.addLogLocked("Không dùng được Go root đã cấu hình. AppContainer sẽ kiểm tra lại khả năng chạy shell.")
		s.workspaceRunner, _ = proc.NewAppContainer(scratch, "")
	}
	s.restoreExecution()
	if saved := s.settings.SecureTunnel; saved != nil && saved.Restore {
		c.mu.Lock()
		if err := c.launchLocked(*saved); runtime.GOOS == "windows" && errors.Is(err, errSecureTunnelClient) {
			c.installLocked(true)
		} else if err != nil {
			c.fault = err.Error()
		}
		c.mu.Unlock()
	}
	return func() {
		cancel()
		c.mu.Lock()
		installDone := c.installDone
		c.mu.Unlock()
		if installDone != nil {
			<-installDone
		}
		c.stopAndWait()
		s.mu.Lock()
		if grant := s.settings.Execution[defaultHarnessWorkspace]; grant.Path != "" && s.manual != nil && s.manual.workspaceRequired {
			s.setExecutionLocked(defaultHarnessWorkspace, harnessWorkspace{}, executionGrant{})
		}
		s.mu.Unlock()
		if ownsApprovals {
			approvals.Close()
		}
	}, nil
}

var errSecureTunnelClient = errors.New("tunnel-client chưa sẵn sàng")

// An explicit terminal launch can start the saved tunnel without changing the
// Dashboard's preference for restoring it on ordinary Gateway starts.
func (c *secureTunnel) startForTerminal(ctx context.Context) error {
	c.mu.Lock()
	if c.run != nil {
		c.mu.Unlock()
		return nil
	}
	if !c.installing {
		err := c.launchSavedForTerminalLocked()
		if runtime.GOOS != "windows" || !errors.Is(err, errSecureTunnelClient) {
			c.mu.Unlock()
			return err
		}
		c.installLocked(false)
	}
	installed := c.installDone
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-installed:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run != nil {
		return nil
	}
	if c.fault != "" {
		return fmt.Errorf("Không thể khôi phục Secure Tunnel: %s", c.fault)
	}
	return c.launchSavedForTerminalLocked()
}

func (c *secureTunnel) launchSavedForTerminalLocked() error {
	if c.ctx.Err() != nil {
		return c.ctx.Err()
	}
	c.server.mu.Lock()
	saved := c.server.settings.SecureTunnel
	c.server.mu.Unlock()
	if saved == nil {
		return errors.New("Chưa có Secure MCP Tunnel đã lưu. Cấu hình tunnel trong Gateway Diagnostics rồi chạy lại claude.")
	}
	return c.launchLocked(*saved)
}

// Probe the authenticated loopback catalog in the current run before giving
// a project a client key. OpenAI polling and ChatGPT tool invocation are
// independent signals.
func (c *secureTunnel) checkProjectMCP(ctx context.Context) bool {
	c.mu.Lock()
	run := c.run
	if run == nil || !run.connected() || run.inspection == nil {
		c.mu.Unlock()
		return false
	}
	inspection := run.inspection
	c.mu.Unlock()
	tools, err := inspection.List(ctx)
	if err != nil {
		return false
	}
	var taskContext, taskDeliver bool
	for _, tool := range tools {
		taskContext = taskContext || tool.Name == "task_context"
		taskDeliver = taskDeliver || tool.Name == "task_deliver"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return taskContext && taskDeliver && c.run == run && run.connected()
}

func (c *secureTunnel) saveLocked(settings secureTunnelSettings) error {
	s := c.server
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.settings
	next.SecureTunnel = &settings
	return s.changeSettings(next)
}

func (c *secureTunnel) connect(settings secureTunnelSettings, key string) error {
	if !settings.valid() {
		return errors.New("Kiểm tra Tunnel ID, Platform Organization ID và tên plugin.")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run != nil || c.installing {
		return errors.New("Ngắt kết nối hiện tại hoặc đợi quá trình cài đặt kết thúc.")
	}
	if key != "" {
		if len(key) < 16 || len(key) > 1024 || strings.ContainsAny(key, " \t\r\n\x00") {
			return errors.New("Runtime API Key có định dạng không hợp lệ.")
		}
		if err := c.vault.Set(settings.vaultName(), key); err != nil {
			return errors.New("Không lưu được Runtime API Key trong kho bảo mật.")
		}
	}
	if err := c.saveLocked(settings); err != nil {
		return errors.New("Không lưu được cấu hình Secure MCP Tunnel.")
	}
	return c.launchLocked(settings)
}

func (c *secureTunnel) launchLocked(settings secureTunnelSettings) error {
	key, err := c.vault.Get(settings.vaultName())
	if err != nil || key == "" {
		return errors.New("Nhập Runtime API Key của tunnel này vào Dashboard.")
	}
	bin, err := tunnel.WindowsClient(c.dir)
	if err != nil {
		return fmt.Errorf("%w: %w", errSecureTunnelClient, err)
	}
	ctx, cancel := context.WithCancel(c.ctx)
	run := &secureTunnelRun{ctx: ctx, stop: cancel, done: make(chan struct{}), health: tunnel.Status{State: "starting"}}
	c.run, c.fault = run, ""
	c.addLogLocked("Đang mở Gateway MCP trên loopback.")
	go c.serve(run, settings, key, bin)
	return nil
}

func (c *secureTunnel) serve(run *secureTunnelRun, settings secureTunnelSettings, key, bin string) {
	var fault error
	defer func() {
		run.stop()
		c.mu.Lock()
		probe := run.probeDone
		c.mu.Unlock()
		if probe != nil {
			<-probe
		}
		c.mu.Lock()
		fixture := run.fixture
		c.mu.Unlock()
		if fixture != nil {
			fixture.close()
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if fault != nil && c.ctx.Err() == nil {
			c.fault = fault.Error()
			c.addLogLocked(c.fault)
		}
		c.addLogLocked("Đã dừng Gateway MCP và tunnel-client.")
		c.run = nil
		close(run.done)
	}()
	listener, err := loopnet.Listen("127.0.0.1:0")
	if err != nil {
		fault = errors.New("Không mở được Gateway MCP loopback.")
		return
	}
	defer listener.Close()
	endpoint := "http://" + listener.Addr().String() + "/mcp"
	localAuth, tunnelAuth := token(), token()
	probePath := filepath.Join(c.dir, "tunnel-health-"+token()+".url")
	defer os.Remove(probePath)
	worker, err := tunnel.NewSupervisor(tunnel.Config{
		TunnelID: settings.ID, APIKey: key, Bin: bin, LocalURL: endpoint, Token: tunnelAuth,
		Managed: &tunnel.ManagedConfig{HealthFile: probePath, DiscoveryToken: localAuth, OrganizationID: settings.Organization},
		Log: func(message string) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.addLogLocked(message)
		},
	})
	if err != nil {
		fault = errors.New("Không tạo được cấu hình tunnel-client.")
		return
	}
	if err := worker.CheckHelp(run.ctx); err != nil {
		fault = err
		return
	}
	runner := c.server.workspaceRunner
	if runner == nil {
		c.mu.Lock()
		c.addLogLocked("AppContainer chưa khả dụng với cấu hình hiện tại.")
		c.mu.Unlock()
	}
	handler := c.secureMCPHandler(run, runner, listener.Addr().String(), localAuth, tunnelAuth)
	mcpHTTP := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return run.ctx },
	}
	mcpDone := make(chan struct{})
	go func() {
		defer close(mcpDone)
		_ = mcpHTTP.Serve(listener)
	}()
	defer func() {
		run.stop()
		// MCP and its AppContainer worker must finish before closing their root.
		_ = mcpHTTP.Shutdown(context.Background())
		<-mcpDone
	}()
	inspection, err := NewMCPManager(endpoint)
	if err != nil {
		fault = errors.New("Endpoint Gateway MCP không hợp lệ.")
		return
	}
	inspection.bearer = localAuth
	defer inspection.http.CloseIdleConnections()
	inventory, err := inspection.List(run.ctx)
	if err != nil || len(inventory) == 0 {
		fault = errors.New("Gateway MCP chưa trả về danh sách công cụ qua loopback.")
		return
	}
	c.mu.Lock()
	run.worker, run.inspection, run.runner, run.inventory = worker, inspection, runner, inventory
	c.addLogLocked(fmt.Sprintf("Discovery loopback thành công · %d công cụ.", len(inventory)))
	c.mu.Unlock()
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		c.checkRead(run, worker)
	}()
	fault = worker.Run(run.ctx, func(status tunnel.Status) {
		c.mu.Lock()
		defer c.mu.Unlock()
		run.health = status
	})
	run.stop()
	<-readDone
	if fault != nil {
		fault = errors.New("tunnel-client đã dừng. Kiểm tra quyền, cấu hình và phiên bản binary.")
	}
}

func (c *secureTunnel) checkRead(run *secureTunnelRun, worker *tunnel.Supervisor) {
	code, err := worker.ReadPermission(run.ctx)
	if run.ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	run.readCode, run.readChecked = code, true
	if err == nil {
		c.addLogLocked(fmt.Sprintf("Kiểm tra Tunnels Read · OpenAI HTTP %d.", code))
	} else {
		c.addLogLocked("Không kết nối được endpoint metadata Secure Tunnel của OpenAI.")
	}
}

func (c *secureTunnel) addLogLocked(detail string) {
	if len(c.logs) == 30 {
		c.logs = slices.Delete(c.logs, 0, 1)
	}
	c.logs = append(c.logs, time.Now().Format("15:04:05")+" · "+detail)
}

func (c *secureTunnel) install() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.installing || c.run != nil {
		return errors.New("Ngắt tunnel trước khi tải binary.")
	}
	if _, err := tunnel.WindowsClient(c.dir); err == nil {
		c.addLogLocked("Đã tìm thấy tunnel-client cài sẵn. Connect Harness sẽ kiểm tra CLI help.")
		return nil
	}
	c.installLocked(false)
	return nil
}

func (c *secureTunnel) installLocked(restore bool) {
	c.installing, c.fault = true, ""
	c.installDone = make(chan struct{})
	c.addLogLocked("Đang tải bản tunnel-client Windows x64 chính thức.")
	go func() {
		ctx, cancel := context.WithTimeout(c.ctx, 90*time.Second)
		defer cancel()
		_, err := tunnel.InstallWindowsClient(ctx, c.dir)
		c.mu.Lock()
		defer c.mu.Unlock()
		close(c.installDone)
		c.installDone = nil
		c.installing = false
		if err != nil {
			c.fault = err.Error()
			c.addLogLocked("Tải tunnel-client thất bại.")
			return
		}
		c.addLogLocked("Đã xác minh SHA-256 và cài đặt tunnel-client v0.0.22 Windows x64.")
		if restore && c.ctx.Err() == nil {
			c.server.mu.Lock()
			saved := c.server.settings.SecureTunnel
			c.server.mu.Unlock()
			if saved != nil && saved.Restore {
				if err := c.launchLocked(*saved); err != nil {
					c.fault = err.Error()
				}
			}
		}
	}()
}

func (c *secureTunnel) disconnect() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.server.mu.Lock()
	saved := c.server.settings.SecureTunnel
	c.server.mu.Unlock()
	if saved != nil && saved.Restore {
		next := *saved
		next.Restore = false
		if err := c.saveLocked(next); err != nil {
			return errors.New("Không tắt được khôi phục tunnel trong cấu hình.")
		}
	}
	if c.run != nil {
		c.run.stop()
	}
	c.fault = ""
	return nil
}

func (c *secureTunnel) stopAndWait() {
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run != nil {
		run.stop()
		<-run.done
	}
}

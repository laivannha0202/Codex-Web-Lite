// Command gpt-web-gateway runs the standalone Windows Gateway.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/gateway"
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

var errInstanceRunning = errors.New("another Gateway instance owns the data directory")
var errRestart = errors.New("restart requested")

type runtimeOptions struct {
	address, dataDir, mcpURL, harnessRoot string
	provider, mcpToken                    string
	timeout                               time.Duration
	browser                               func(string) error
	diagnostics                           bool
	workspaceHarness                      string
	harnessRoots                          map[string]gateway.HarnessRoot
	harnessWrite                          bool
	harnessExec                           bool
	harnessGoRoot                         string
	tunnelGoRoot                          string
	project, claudeBin                    string
	fallbackPort                          bool
}

const defaultProvider = "web"

func main() {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		fmt.Fprintln(os.Stderr, "GPT Web Gateway requires Windows 10/11 x64")
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if isClaudeLauncher() {
		if len(os.Args) == 2 && os.Args[1] == terminalDaemonArg {
			exitOnGatewayError(runTerminalDaemon(ctx))
			return
		}
		exitOnGatewayError(runTerminalClaude(ctx, os.Args[1:]))
		return
	}
	addr := flag.String("listen", "127.0.0.1:8787", "numeric loopback address (port 0 selects an available port)")
	timeout := flag.Duration("timeout", 10*time.Minute, "time allowed for a manual handoff")
	data := flag.String("data-dir", "", "private Gateway data directory")
	migrateFrom := flag.String("migrate-data-from", "", "copy and verify stopped Gateway data into a new -data-dir, retaining a private backup")
	noBrowser := flag.Bool("no-browser", false, "serve without opening Web Admin")
	diagnostics := flag.Bool("diagnostics", false, "emit redacted Dashboard request diagnostics to stderr")
	mcpURL := flag.String("mcp-url", "", "save a numeric loopback MCP endpoint for discovery, or 'off' to clear it")
	harnessRoot := flag.String("read-harness", "", "use the Gateway-owned read-only MCP harness rooted at this directory")
	workspaceHarness := flag.String("workspace-harness", "", "manual handoff with the Gateway-owned MCP workspace tools")
	harnessRoots := make(map[string]gateway.HarnessRoot)
	harnessWriteRoots := make(map[string]bool)
	harnessExecRoots := make(map[string]bool)
	flag.Func("harness-root", "additional manual workspace as name=absolute-directory (repeatable)", func(value string) error {
		name, root, ok := strings.Cut(value, "=")
		if !ok || !config.ValidName(name) || name == "default" || !filepath.IsAbs(root) {
			return errors.New("use name=absolute-directory and a name other than default")
		}
		if _, exists := harnessRoots[name]; exists {
			return errors.New("duplicate harness workspace name")
		}
		harnessRoots[name] = gateway.HarnessRoot{Path: root}
		return nil
	})
	harnessWrite := flag.Bool("harness-write", false, "allow Dashboard-approved writes in the default workspace")
	harnessExec := flag.Bool("harness-exec", false, "allow Dashboard-approved AppContainer commands in the default workspace")
	harnessGoRoot := flag.String("harness-go-root", "", "trusted installed Go root for offline AppContainer build and test")
	tunnelGoRoot := flag.String("tunnel-go-root", "", "trusted installed Go root for Secure MCP Tunnel fixture build and test")
	flag.Func("harness-exec-root", "allow Dashboard-approved AppContainer commands in a named workspace (repeatable)", func(name string) error {
		if !config.ValidName(name) || name == "default" {
			return errors.New("use a name supplied by -harness-root")
		}
		harnessExecRoots[name] = true
		return nil
	})
	flag.Func("harness-write-root", "allow Dashboard-approved writes in a named workspace (repeatable)", func(name string) error {
		if !config.ValidName(name) || name == "default" {
			return errors.New("use a name supplied by -harness-root")
		}
		harnessWriteRoots[name] = true
		return nil
	})
	provider := flag.String("provider", defaultProvider, "web, manual or plan (explicit SIWC opt-in)")
	autostart := flag.String("autostart", "", "enable, disable or status for Windows logon")
	claude := flag.Bool("claude", false, "run Claude Code in the current terminal")
	claudeBin := flag.String("claude-bin", "", "absolute path to native claude.exe")
	claudeLauncher := flag.String("claude-launcher", "", "enable, disable or check the per-user Claude terminal launcher (enable|disable|status)")
	installClaude := flag.Bool("install-claude", false, "diagnostics: install or verify native Claude Code for Gateway")
	workspace := flag.String("workspace", "", "absolute workspace path for Claude Code")
	project := flag.String("project", "", "open a folder in Gateway and start Claude Code when the handoff is ready")
	explorer := flag.String("explorer", "", "enable or disable the per-user Explorer menu")
	model := flag.String("model", "", "Gateway model for Claude Code")
	resume := flag.String("resume", "", "Claude Code session ID to resume")
	version := flag.Bool("version", false, "print the Gateway version")
	packageAction := flag.String("package", "", "local package action: install, update, rollback, status or uninstall")
	packageFile := flag.String("package-file", "", "local EXE for install or update (defaults to the current EXE)")
	packageHash := flag.String("package-sha256", "", "expected SHA-256 from a trusted release or previous package")
	installDir := flag.String("install-dir", "", "per-user package directory (default LocalAppData/Programs/GPTWebGateway)")
	flag.Parse()
	if flag.NArg() == 1 && *project == "" {
		*project = flag.Arg(0)
	} else if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "Supply one project folder.")
		os.Exit(2)
	}
	launch, err := selectClaudeLaunch(*claude, *project, *workspace, *model, *resume)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for name := range harnessWriteRoots {
		entry, exists := harnessRoots[name]
		if !exists {
			fmt.Fprintln(os.Stderr, "-harness-write-root requires a matching -harness-root")
			os.Exit(2)
		}
		entry.Write = true
		harnessRoots[name] = entry
	}
	for name := range harnessExecRoots {
		entry, exists := harnessRoots[name]
		if !exists {
			fmt.Fprintln(os.Stderr, "-harness-exec-root requires a matching -harness-root")
			os.Exit(2)
		}
		entry.Exec = true
		harnessRoots[name] = entry
	}
	if *version {
		fmt.Println("GPT Web Gateway V9 preview (windows/amd64)")
		return
	}
	if *migrateFrom != "" {
		err = migrateGatewayData(ctx, *migrateFrom, *data, os.Stdout)
	} else if *packageAction != "" {
		err = runPackage(*packageAction, *installDir, *packageFile, *packageHash, os.Stdout)
	} else if *claudeLauncher != "" {
		err = configureClaudeLauncher(ctx, *claudeLauncher, *data, *claudeBin, *tunnelGoRoot, os.Stdout)
	} else if *installClaude {
		err = provisionClaude(ctx, *data, *claudeBin)
	} else if *explorer != "" {
		err = configureExplorer(*explorer, *addr, *data)
	} else if launch.legacy {
		err = launchClaude(ctx, *data, *claudeBin, *workspace, *model, *resume)
	} else if *claude {
		if *provider != defaultProvider {
			err = errors.New("Claude Code trong terminal chỉ dùng luồng Web handoff của Gateway.")
		} else if bin, pathErr := os.Executable(); pathErr != nil {
			err = pathErr
		} else {
			err = startTerminalClaude(ctx, claudeLauncherConfig{DataDir: *data, ClaudeBin: *claudeBin, GatewayBin: bin, TunnelGoRoot: *tunnelGoRoot},
				launch.project, *addr, "session", nil)
		}
	} else if *autostart != "" {
		err = configureAutostart(*autostart, *addr, *data)
	} else {
		*project = launch.project
		if *project != "" {
			*project, err = filepath.Abs(*project)
			if err != nil || *provider != defaultProvider {
				fmt.Fprintln(os.Stderr, "Open Project requires a local directory and the Web route.")
				os.Exit(2)
			}
		}
		options := runtimeOptions{
			address: *addr, dataDir: *data, mcpURL: *mcpURL, harnessRoot: *harnessRoot,
			provider: *provider, mcpToken: os.Getenv("GATEWAY_MCP_TOKEN"), timeout: *timeout, diagnostics: *diagnostics,
			workspaceHarness: *workspaceHarness, harnessRoots: harnessRoots, harnessWrite: *harnessWrite,
			harnessExec: *harnessExec, harnessGoRoot: *harnessGoRoot, tunnelGoRoot: *tunnelGoRoot,
			project: *project, claudeBin: *claudeBin, fallbackPort: *addr == "127.0.0.1:8787",
		}
		if !*noBrowser {
			options.browser = openAdmin
		}
		_ = os.Unsetenv("GATEWAY_MCP_TOKEN")
		for {
			err = run(ctx, options)
			if !errors.Is(err, errRestart) || ctx.Err() != nil {
				break
			}
		}
	}
	exitOnGatewayError(err)
}

func exitOnGatewayError(err error) {
	if err == nil {
		return
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		os.Exit(exit.ExitCode())
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

type claudeLaunch struct {
	project string
	legacy  bool
}

// The explicit client options select the legacy launcher. An inherited key
// alone must not change where a bare -claude or Open Project sends a turn.
func selectClaudeLaunch(claude bool, project, workspace, model, resume string) (claudeLaunch, error) {
	if !claude {
		return claudeLaunch{project: project}, nil
	}
	if model != "" || resume != "" {
		if project != "" {
			return claudeLaunch{}, errors.New("Use -project for a managed session or -claude with -model for a legacy session.")
		}
		return claudeLaunch{legacy: true}, nil
	}
	if project != "" {
		return claudeLaunch{project: project}, nil
	}
	if workspace == "" {
		workspace = "."
	}
	return claudeLaunch{project: workspace}, nil
}

func validAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	n, portErr := strconv.ParseUint(port, 10, 16)
	return err == nil && portErr == nil && port == strconv.FormatUint(n, 10) && net.ParseIP(host).IsLoopback()
}

func gatewayDir(dir string) (string, error) {
	if dir == "" {
		return defaultGatewayDataDir()
	}
	return filepath.Abs(dir)
}

func run(ctx context.Context, o runtimeOptions) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	addr := o.address
	if !validAddress(addr) {
		return errors.New("gateway requires a numeric loopback host and port")
	}
	if (o.harnessRoot != "" && o.workspaceHarness != "") || (o.workspaceHarness == "" && (o.harnessWrite || o.harnessExec || o.harnessGoRoot != "" || len(o.harnessRoots) != 0)) {
		return errors.New("choose one harness; workspace write, command and named root settings require -workspace-harness")
	}
	if o.provider != "manual" && (o.harnessRoot != "" || o.workspaceHarness != "") {
		return errors.New("the Gateway-owned MCP harness requires -provider manual")
	}
	dir, err := gatewayDir(o.dataDir)
	if err != nil {
		return err
	}
	if err := config.EnsurePrivateDir(dir); err != nil {
		return err
	}
	instanceLock, err := lease(filepath.Join(dir, "gateway.lock"))
	if errors.Is(err, errInstanceRunning) {
		if o.project != "" {
			if err := openRunningProject(ctx, dir, o.project); err != nil {
				return err
			}
			if o.browser == nil {
				return nil
			}
		}
		if o.browser != nil {
			return openRunningDashboard(ctx, dir, o.browser)
		}
	}
	if err != nil {
		return err
	}
	defer instanceLock.Close()
	listener, err := loopnet.Listen(addr)
	if err != nil && o.fallbackPort {
		listener, err = loopnet.Listen("127.0.0.1:0")
	}
	if err != nil {
		return err
	}
	defer listener.Close()
	addr = listener.Addr().String()
	active := instance{Address: addr, Proof: rand.Text() + rand.Text(), Bootstrap: true}
	var gw *gateway.Server
	switch o.provider {
	case defaultProvider:
		gw, err = gateway.NewWeb(addr, active.Proof, o.timeout)
	case "plan":
		plan, err := gateway.OpenPlanProvider(dir, openAdmin)
		if err != nil {
			return err
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			plan.Restore(ctx)
		}()
		defer func() {
			stop()
			<-done
			plan.Close()
		}()
		gw, err = gateway.NewWithProvider(addr, active.Proof, o.timeout, plan)
		if err != nil {
			return err
		}
	case "manual":
		gw, err = gateway.New(addr, active.Proof, o.timeout)
	default:
		return errors.New("-provider must be web, manual or plan")
	}
	if err != nil {
		return err
	}
	gw.SetShutdown(stop)
	gw.SetWebProfile(func() error { return openWebProfile(dir) })
	if o.diagnostics {
		gw.SetDiagnostics(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	}
	restart := make(chan struct{}, 1)
	gw.SetRestart(func() {
		select {
		case restart <- struct{}{}:
		default:
		}
		stop()
	})
	if err := gw.OpenState(dir); err != nil {
		return err
	}
	if mcpURL := o.mcpURL; mcpURL != "" {
		if mcpURL == "off" {
			mcpURL = ""
		}
		if err := gw.ConfigureMCP(mcpURL); err != nil {
			return err
		}
	}
	if o.harnessRoot != "" {
		closeHarness, err := gw.EnableReadHarness(o.harnessRoot, o.mcpToken)
		if err != nil {
			return err
		}
		defer closeHarness()
	}
	if o.workspaceHarness != "" {
		var runner *proc.AppContainer
		anyExec := o.harnessExec
		for _, entry := range o.harnessRoots {
			anyExec = anyExec || entry.Exec
		}
		if o.harnessGoRoot != "" && !anyExec {
			return errors.New("-harness-go-root requires AppContainer execution on an admitted workspace")
		}
		if anyExec {
			runner, err = proc.NewAppContainer(filepath.Join(dir, "command-scratch"), o.harnessGoRoot)
			if err != nil {
				return err
			}
		}
		root := gateway.HarnessRoot{Path: o.workspaceHarness, Write: o.harnessWrite, Exec: o.harnessExec}
		closeHarness, err := gw.EnableWorkspaceHarnessWithCommands(root, o.mcpToken, o.harnessRoots, runner)
		if err != nil {
			return err
		}
		defer closeHarness()
	}
	goRoot := o.tunnelGoRoot
	if goRoot == "" {
		goRoot = o.harnessGoRoot
	}
	if goRoot == "" {
		if programFiles := os.Getenv("ProgramFiles"); programFiles != "" {
			candidate := filepath.Join(programFiles, "Go")
			if info, err := os.Stat(filepath.Join(candidate, "bin", "go.exe")); err == nil && info.Mode().IsRegular() {
				goRoot = candidate
			}
		}
	}
	closeTunnel, err := gw.ConfigureSecureTunnel(ctx, dir, goRoot)
	if err != nil {
		return err
	}
	defer closeTunnel()
	closeProjects := gw.EnableProjects(ctx, newProjectClient(dir, o.claudeBin, o.address, o.dataDir))
	defer closeProjects()
	if o.project != "" {
		if err := gw.OpenProject(o.project); err != nil {
			return err
		}
	}
	if err := config.WriteAtomic(filepath.Join(dir, "instance.json"), active); err != nil {
		return err
	}
	server := &http.Server{
		Handler: active.wrap(gw.Handler()), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
	}()
	fmt.Fprintln(os.Stdout, "GPT Web Gateway · http://"+addr)
	if o.browser != nil {
		// Verify the actual listening handler before handing the URL to the desktop.
		go func() {
			if err := openRunningDashboard(ctx, dir, o.browser); err != nil {
				fmt.Fprintln(os.Stderr, "Web Admin:", err)
			}
		}()
	}
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	select {
	case <-restart:
		return errRestart
	default:
	}
	return nil
}

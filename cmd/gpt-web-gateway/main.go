// Command gpt-web-gateway runs the standalone Windows Gateway.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/gateway"
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

var errInstanceRunning = errors.New("another Gateway instance owns the data directory")
var errRestart = errors.New("restart requested")

type runtimeOptions struct {
	address, dataDir, mcpURL, harnessRoot string
	provider, password, mcpToken          string
	timeout                               time.Duration
	browser                               bool
}

func main() {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		fmt.Fprintln(os.Stderr, "GPT Web Gateway requires Windows 10/11 x64")
		os.Exit(1)
	}
	addr := flag.String("listen", "127.0.0.1:8787", "numeric loopback address")
	timeout := flag.Duration("timeout", 10*time.Minute, "time allowed for a manual handoff")
	data := flag.String("data-dir", "", "private Gateway data directory")
	noBrowser := flag.Bool("no-browser", false, "serve without opening Web Admin")
	mcpURL := flag.String("mcp-url", "", "save a numeric loopback MCP endpoint for discovery, or 'off' to clear it")
	harnessRoot := flag.String("read-harness", "", "use the Gateway-owned read-only MCP harness rooted at this directory")
	provider := flag.String("provider", "plan", "plan or manual")
	autostart := flag.String("autostart", "", "enable, disable or status for Windows logon")
	claude := flag.Bool("claude", false, "run Claude Code in the current terminal")
	claudeBin := flag.String("claude-bin", "", "absolute path to native claude.exe")
	workspace := flag.String("workspace", "", "absolute workspace path for Claude Code")
	model := flag.String("model", "", "Gateway model for Claude Code")
	resume := flag.String("resume", "", "Claude Code session ID to resume")
	version := flag.Bool("version", false, "print the Gateway version")
	flag.Parse()
	if *version {
		fmt.Println("GPT Web Gateway V3 preview (windows/amd64)")
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var err error
	if *claude {
		err = launchClaude(ctx, *data, *claudeBin, *workspace, *model, *resume)
	} else if *autostart != "" {
		err = configureAutostart(*autostart, *addr, *data)
	} else {
		options := runtimeOptions{
			address: *addr, dataDir: *data, mcpURL: *mcpURL, harnessRoot: *harnessRoot,
			provider: *provider, password: os.Getenv("GATEWAY_ADMIN_PASSWORD"), mcpToken: os.Getenv("GATEWAY_MCP_TOKEN"),
			timeout: *timeout, browser: !*noBrowser,
		}
		_ = os.Unsetenv("GATEWAY_ADMIN_PASSWORD")
		_ = os.Unsetenv("GATEWAY_MCP_TOKEN")
		for {
			err = run(ctx, options)
			if !errors.Is(err, errRestart) || ctx.Err() != nil {
				break
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func validAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	n, portErr := strconv.ParseUint(port, 10, 16)
	return err == nil && portErr == nil && n != 0 && port == strconv.FormatUint(n, 10) && net.ParseIP(host).IsLoopback()
}

func gatewayDir(dir string) (string, error) {
	if dir == "" {
		userDir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(userDir, "GPT Web Gateway")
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
	dir, err := gatewayDir(o.dataDir)
	if err != nil {
		return err
	}
	if err := config.EnsurePrivateDir(dir); err != nil {
		return err
	}
	instanceLock, err := lease(filepath.Join(dir, "gateway.lock"))
	if errors.Is(err, errInstanceRunning) && o.browser {
		url, err := runningInstance(ctx, dir)
		if err != nil {
			return err
		}
		return openAdmin(url)
	}
	if err != nil {
		return err
	}
	defer instanceLock.Close()
	password := o.password
	localPassword := password == ""
	if password == "" {
		password, err = adminPassword(dir)
		if err != nil {
			return err
		}
	}
	var gw *gateway.Server
	switch o.provider {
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
		gw, err = gateway.NewWithProvider(addr, password, o.timeout, plan)
		if err != nil {
			return err
		}
	case "manual":
		gw, err = gateway.New(addr, password, o.timeout)
	default:
		return errors.New("-provider must be plan or manual")
	}
	if err != nil {
		return err
	}
	gw.SetShutdown(stop)
	restart := make(chan struct{}, 1)
	gw.SetRestart(func() {
		select {
		case restart <- struct{}{}:
		default:
		}
		stop()
	})
	listener, err := loopnet.Listen(addr)
	if err != nil {
		return err
	}
	defer listener.Close()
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
	active := instance{Address: addr, Proof: rand.Text()}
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
	if o.browser {
		// Verify the actual listening handler before handing the URL to the desktop.
		go func() {
			url, err := runningInstance(ctx, dir)
			if err == nil {
				err = openAdmin(url)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "Web Admin:", err)
			}
			if localPassword && ctx.Err() == nil {
				showAdminPassword(password)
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

func adminPassword(dir string) (string, error) {
	vault, err := secret.OpenAt(filepath.Join(dir, "desktop-secrets"))
	if err != nil {
		return "", err
	}
	const key = "web-admin"
	password, err := vault.Get(key)
	if !errors.Is(err, secret.ErrNotFound) {
		return password, err
	}
	password = rand.Text() + rand.Text()
	return password, vault.Set(key, password)
}

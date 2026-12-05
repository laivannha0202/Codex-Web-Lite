// Command gpt-web-gateway runs the standalone local Web handoff.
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
)

var errInstanceRunning = errors.New("another Gateway instance owns the data directory")

func main() {
	addr := flag.String("listen", "127.0.0.1:8787", "numeric loopback address")
	timeout := flag.Duration("timeout", 10*time.Minute, "time allowed for a manual handoff")
	data := flag.String("data-dir", "", "private Gateway data directory")
	noBrowser := flag.Bool("no-browser", false, "serve without opening Web Admin")
	mcpURL := flag.String("mcp-url", "", "save a numeric loopback MCP endpoint for discovery, or 'off' to clear it")
	harnessRoot := flag.String("read-harness", "", "use the Gateway-owned read-only MCP harness rooted at this directory")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, *addr, *data, *mcpURL, *harnessRoot, *timeout, !*noBrowser); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func validAddress(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	n, portErr := strconv.ParseUint(port, 10, 16)
	return err == nil && portErr == nil && n != 0 && port == strconv.FormatUint(n, 10) && net.ParseIP(host).IsLoopback()
}

func run(ctx context.Context, addr, dir, mcpURL, harnessRoot string, timeout time.Duration, browser bool) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	if !validAddress(addr) {
		return errors.New("gateway requires a numeric loopback host and port")
	}
	if dir == "" {
		userDir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(userDir, "GPT Web Gateway")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := config.EnsurePrivateDir(dir); err != nil {
		return err
	}
	instanceLock, err := lease(filepath.Join(dir, "gateway.lock"))
	if errors.Is(err, errInstanceRunning) && browser {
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
	password := os.Getenv("GATEWAY_ADMIN_PASSWORD")
	_ = os.Unsetenv("GATEWAY_ADMIN_PASSWORD")
	localPassword := password == "" && browser && runtime.GOOS == "windows"
	if localPassword {
		password = rand.Text() + rand.Text()
	}
	gw, err := gateway.New(addr, password, timeout)
	if err != nil {
		return err
	}
	gw.SetShutdown(stop)
	listener, err := loopnet.Listen(addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := gw.OpenState(dir); err != nil {
		return err
	}
	if mcpURL != "" {
		if mcpURL == "off" {
			mcpURL = ""
		}
		if err := gw.ConfigureMCP(mcpURL); err != nil {
			return err
		}
	}
	if harnessRoot != "" {
		credential := os.Getenv("GATEWAY_MCP_TOKEN")
		_ = os.Unsetenv("GATEWAY_MCP_TOKEN")
		closeHarness, err := gw.EnableReadHarness(harnessRoot, credential)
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
	if browser {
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
	return nil
}

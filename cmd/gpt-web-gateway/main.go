// Command gpt-web-gateway runs the standalone local Web handoff.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/gateway"
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8787", "numeric loopback address")
	timeout := flag.Duration("timeout", 10*time.Minute, "time allowed for a manual handoff")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, *addr, *timeout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, addr string, timeout time.Duration) error {
	password := os.Getenv("GATEWAY_ADMIN_PASSWORD")
	_ = os.Unsetenv("GATEWAY_ADMIN_PASSWORD")
	gw, err := gateway.New(addr, password, timeout)
	if err != nil {
		return err
	}
	listener, err := loopnet.Listen(addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	server := &http.Server{
		Handler: gw.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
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
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

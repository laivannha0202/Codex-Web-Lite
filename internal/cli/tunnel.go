package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
)

// runTunnel serves the local MCP endpoint and runs the official tunnel client
// against it. It never prints a credential: the key reaches the child through
// the environment and the MCP token through a private file.
func runTunnel(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("tunnel", flag.ContinueOnError)
	root, write, exec := policyFlags(fs)
	addr := fs.String("addr", "127.0.0.1:8765", "loopback address the client forwards to")
	healthAddr := fs.String("health-addr", "127.0.0.1:8790", "loopback address the client answers health probes on")
	tunnelID := fs.String("tunnel-id", "", "tunnel id (default: $CWL_TUNNEL_ID)")
	bin := fs.String("tunnel-client", "", "path to the official tunnel-client binary (default: discover)")
	doctor := fs.Bool("doctor", false, "run the client's diagnostics once and exit")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	w, err := open(*root, *write, *exec)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl tunnel: %s\n", oneLine(err))
		return 1
	}
	defer w.Close()

	gate, err := approvals(env, w)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl tunnel: %s\n", oneLine(err))
		return 1
	}
	if gate != nil {
		defer gate.Close()
	}
	tok, err := token()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl tunnel: %s\n", oneLine(err))
		return 1
	}
	tokenFile, err := tunnel.WriteTokenFile(tok)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl tunnel: %s\n", oneLine(err))
		return 1
	}
	health := mcpserver.NewHealth()
	healthURL := "http://" + *healthAddr
	sup, err := tunnel.NewSupervisor(tunnel.Config{
		TunnelID:  *tunnelID,
		LocalURL:  "http://" + *addr + "/mcp",
		TokenFile: tokenFile,
		Bin:       *bin,
		Health:    healthURL,
		Log:       func(msg string) { fmt.Fprintln(env.Stderr, "tunnel: "+msg) },
	})
	if err != nil {
		os.Remove(tokenFile)
		fmt.Fprintf(env.Stderr, "cwl tunnel: %s\n", oneLine(err))
		return 2
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *doctor {
		out, err := sup.Doctor(ctx)
		if out != "" {
			fmt.Fprintln(env.Stdout, out)
		}
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl tunnel: doctor: %s\n", oneLine(err))
			os.Remove(tokenFile)
			return 1
		}
		os.Remove(tokenFile)
		return 0
	}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- mcpserver.ServeHTTP(ctx, w, Version, mcpserver.HTTPOptions{Addr: *addr, Token: tok, Ready: health, Approvals: gate})
	}()
	runErr := make(chan error, 1)
	go func() {
		runErr <- sup.Run(ctx, func(st tunnel.Status) {
			health.SetTunnel(st.State, st.Detail)
			b, _ := json.Marshal(st)
			fmt.Fprintf(env.Stderr, "tunnel status: %s\n", b)
		})
	}()
	fmt.Fprintf(env.Stderr, "cwl %s: local %s/mcp, health %s/healthz, writes %v, commands %v\n",
		Version, "http://"+*addr, "http://"+*addr, *write, *exec)
	select {
	case err := <-serveErr:
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl tunnel: listener: %s\n", oneLine(err))
			return 1
		}
	case err := <-runErr:
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl tunnel: %s\n", oneLine(err))
			return 1
		}
	case <-ctx.Done():
	}
	st := sup.Status()
	health.SetTunnel("stopped", "")
	fmt.Fprintf(env.Stdout, "tunnel stopped after %d restarts (last state %s)\n", st.Restarts, st.State)
	return 0
}

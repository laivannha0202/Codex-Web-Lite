package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
)

const tunnelUsage = `cwl tunnel — chạy Secure MCP Tunnel chính thức

  cwl tunnel [--tunnel-id ID] [--tunnel-client PATH] [--doctor]
  cwl tunnel key set      đọc runtime API key từ stdin và lưu vào keystore HĐH
  cwl tunnel key status   cho biết key đang lấy từ đâu (không in giá trị)
  cwl tunnel key forget   xoá key đã lưu

Key không bao giờ nằm trong argv hay log. Khi CONTROL_PLANE_API_KEY không được
đặt, cwl dùng key đã lưu trong keystore của tài khoản đang đăng nhập.
`

// runTunnel serves the local MCP endpoint and runs the official tunnel client
// against it. It never prints a credential: the key reaches the child through
// the environment and the MCP token through a private file.
func runTunnel(ctx context.Context, env Env, args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "key":
			return runTunnelKey(env, args[1:])
		case "help", "-h", "--help":
			fmt.Fprint(env.Stdout, tunnelUsage)
			return 0
		}
	}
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
	apiKey, source, err := tunnelAPIKey()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl tunnel: %s\n", oneLine(err))
		return 1
	}
	health := mcpserver.NewHealth()
	healthURL := "http://" + *healthAddr
	sup, err := tunnel.NewSupervisor(tunnel.Config{
		TunnelID: *tunnelID,
		APIKey:   apiKey,
		LocalURL: "http://" + *addr + "/mcp",
		Token:    tok,
		Bin:      *bin,
		Health:   healthURL,
		Log:      func(msg string) { fmt.Fprintln(env.Stderr, "tunnel: "+msg) },
	})
	if err != nil {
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
			return 1
		}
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
	keySource := source
	if keySource == "" {
		keySource = "not configured"
	}
	fmt.Fprintf(env.Stderr, "cwl %s: local %s/mcp, health %s/healthz, writes %v, commands %v, runtime key %s\n",
		Version, "http://"+*addr, "http://"+*addr, *write, *exec, keySource)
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

// tunnelAPIKey resolves the runtime key without ever printing it. An explicit
// environment variable wins; otherwise the OS keystore of the signed-in user is
// used. The source string is safe to display.
func tunnelAPIKey() (string, string, error) {
	if v := strings.TrimSpace(os.Getenv(tunnel.EnvAPIKey)); v != "" {
		return v, "environment", nil
	}
	st, err := secret.Open()
	if err != nil {
		return "", "", err
	}
	v, err := st.Get(tunnel.VaultKey)
	if errors.Is(err, secret.ErrNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("read saved runtime API key: %w", err)
	}
	if strings.TrimSpace(v) == "" {
		return "", "", nil
	}
	return v, "OS keystore (" + st.Backend() + ")", nil
}

// tunnelKeySaved reports whether a key is in the vault, without decrypting it.
func tunnelKeySaved() (bool, string) {
	st, err := secret.Open()
	if err != nil {
		return false, ""
	}
	return st.Has(tunnel.VaultKey), st.Backend()
}

// runTunnelKey stores or removes the runtime API key. The value is read from
// stdin, never from argv, and is never echoed back.
func runTunnelKey(env Env, args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(env.Stdout, tunnelUsage)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	st, err := secret.Open()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl tunnel key: %s\n", oneLine(err))
		return 1
	}
	switch args[0] {
	case "set":
		key, err := readTunnelKey(env.input())
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl tunnel key set: %s\n", oneLine(err))
			return 2
		}
		if err := st.Set(tunnel.VaultKey, key); err != nil {
			fmt.Fprintf(env.Stderr, "cwl tunnel key set: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "saved runtime API key in the OS keystore (%s)\n", st.Backend())
		return 0
	case "status":
		key, source, err := tunnelAPIKey()
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl tunnel key status: %s\n", oneLine(err))
			return 1
		}
		switch {
		case strings.TrimSpace(key) == "":
			fmt.Fprintln(env.Stdout, "no runtime API key is configured; save one with: cwl tunnel key set")
		default:
			fmt.Fprintf(env.Stdout, "runtime API key source: %s\n", source)
		}
		return 0
	case "forget":
		if err := st.Delete(tunnel.VaultKey); err != nil {
			fmt.Fprintf(env.Stderr, "cwl tunnel key forget: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintln(env.Stdout, "removed the saved runtime API key")
		if strings.TrimSpace(os.Getenv(tunnel.EnvAPIKey)) != "" {
			fmt.Fprintln(env.Stdout, tunnel.EnvAPIKey+" in the environment still applies")
		}
		return 0
	default:
		fmt.Fprintf(env.Stderr, "cwl tunnel key: unknown command %q\n\n"+tunnelUsage, args[0])
		return 2
	}
}

// readTunnelKey accepts one line/pipe value, bounded and whitespace free. A
// shell history or process list never sees it because it is not an argument.
func readTunnelKey(r io.Reader) (string, error) {
	const max = 16 << 10
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	if len(b) > max {
		return "", errors.New("key is larger than 16 KiB")
	}
	key := strings.TrimSpace(string(b))
	if key == "" {
		return "", errors.New("no key on stdin")
	}
	if strings.ContainsAny(key, " \t\r\n") {
		return "", errors.New("key must be a single value with no whitespace")
	}
	return key, nil
}

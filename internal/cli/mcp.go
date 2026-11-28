package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

// runMCP serves the tools. stdio is the zero-configuration local case; http is
// what the tunnel forwards to, and it always requires a bearer token.
func runMCP(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	root, write, exec := policyFlags(fs)
	transport := fs.String("transport", "stdio", "stdio or http")
	addr := fs.String("addr", "127.0.0.1:8765", "http: loopback listen address")
	path := fs.String("path", "/mcp", "http: URL path of the MCP endpoint")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	w, err := open(*root, *write, *exec)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl mcp: %s\n", oneLine(err))
		return 1
	}
	defer w.Close()

	gate, err := approvals(env, w)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl mcp: %s\n", oneLine(err))
		return 1
	}
	if gate != nil {
		defer gate.Close()
	}

	switch *transport {
	case "stdio":
		// stdout carries the protocol; every human message goes to stderr.
		fmt.Fprintf(env.Stderr, "cwl %s: serving %s over stdio (reads only, writes %v, commands %v)\n",
			Version, w.Root, *write, *exec)
		switch err := mcpserver.RunStdio(ctx, w, Version, gate); {
		case err == nil:
			return 0
		default:
			fmt.Fprintf(env.Stderr, "cwl mcp: %s\n", oneLine(err))
			return 1
		}
	case "http":
		if _, err := mcpserver.LoopbackAddr(*addr); err != nil {
			fmt.Fprintf(env.Stderr, "cwl mcp: %s\n", oneLine(err))
			return 2
		}
		token, err := token()
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl mcp: %s\n", oneLine(err))
			return 1
		}
		health := mcpserver.NewHealth()
		fmt.Fprintf(env.Stderr, "cwl %s: serving %s at http://%s%s (bearer token required)\n", Version, w.Root, *addr, *path)
		fmt.Fprintf(env.Stderr, "health: http://%s/healthz  token file: %s\n", *addr, tokenFileHint())
		if err := mcpserver.ServeHTTP(ctx, w, Version, mcpserver.HTTPOptions{Addr: *addr, Token: token, Path: *path, Ready: health, Approvals: gate}); err != nil {
			fmt.Fprintf(env.Stderr, "cwl mcp: %s\n", oneLine(err))
			return 1
		}
		return 0
	default:
		fmt.Fprintf(env.Stderr, "cwl mcp: --transport must be stdio or http, not %q\n", *transport)
		return 2
	}
}

// token is the HTTP bearer token: the environment first, then the private file.
func token() (string, error) {
	if v := strings.TrimSpace(os.Getenv("CWL_MCP_TOKEN")); v != "" {
		if len(v) < 32 {
			return "", fmt.Errorf("CWL_MCP_TOKEN must be at least 32 characters")
		}
		return v, nil
	}
	return mcpserver.LoadOrCreateToken()
}

func tokenFileHint() string {
	if p, err := mcpserver.TokenPath(); err == nil {
		return p
	}
	return "(unresolved)"
}

package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// EnvToken names the bearer token the HTTP transport requires.
const EnvToken = "CWL_MCP_TOKEN"

// cmdMCP serves the coding tools over MCP. It is the primary mode: the model is
// ChatGPT, so nothing here reads a credential or calls an inference endpoint.
func cmdMCP(ctx context.Context, env Env, args []string) error {
	root, args, _ := flagValue(args, "root")
	transport, args, _ := flagValue(args, "transport")
	addr, args, _ := flagValue(args, "addr")
	path, args, _ := flagValue(args, "path")
	allowWrite, args := flagBool(args, "allow-write")
	allowExec, args := flagBool(args, "allow-exec")
	_, args = flagBool(args, "print-token")
	if len(args) != 0 {
		return fmt.Errorf("unexpected argument %q", args[0])
	}
	if transport == "" {
		transport = "stdio"
	}
	if transport != "stdio" && transport != "http" {
		return fmt.Errorf("unknown --transport %q (stdio|http)", transport)
	}
	if root == "" {
		root = "."
	}
	w, err := workspace.Open(root, workspace.Policy{Write: allowWrite, Exec: allowExec})
	if err != nil {
		return err
	}
	switch transport {
	case "stdio":
		if allowExec {
			fmt.Fprintln(env.Stderr, "cwl mcp: command execution enabled for "+w.Root)
		}
		return mcpserver.RunStdio(ctx, w, Version)
	default:
		tok := os.Getenv(EnvToken)
		if tok == "" {
			if tok, err = mcpserver.LoadOrCreateToken(); err != nil {
				return err
			}
		}
		fmt.Fprintf(env.Stderr, "cwl mcp: listening on http://%s%s (bearer token required)\n", addrOr(addr), pathOr(path))
		return mcpserver.ServeHTTP(ctx, w, Version, mcpserver.HTTPOptions{Addr: addr, Token: tok, Path: path})
	}
}

func addrOr(addr string) string {
	if addr == "" {
		return "127.0.0.1:8765"
	}
	return addr
}

func pathOr(path string) string {
	if path == "" {
		return "/mcp"
	}
	if !strings.HasPrefix(path, "/") {
		return "/" + path
	}
	return path
}

// cmdMCPProbe performs a read-only self-check of the stdio transport: it lists
// tools over an in-memory pipe and prints names and read-only hints. No network,
// no credentials.
func cmdMCPProbe(ctx context.Context, env Env, args []string) error {
	root, args, _ := flagValue(args, "root")
	if len(args) != 0 {
		return fmt.Errorf("unexpected argument %q", args[0])
	}
	if root == "" {
		root = "."
	}
	w, err := workspace.Open(root, workspace.Policy{})
	if err != nil {
		return err
	}
	tools, err := mcpserver.Probe(ctx, w, Version)
	if err != nil {
		return err
	}
	readOnly := 0
	for _, t := range tools {
		hint := "write"
		if t.ReadOnly {
			hint = "read-only"
			readOnly++
		}
		fmt.Fprintf(env.Stdout, "%-22s %-9s %s\n", t.Name, hint, t.Description)
	}
	fmt.Fprintf(env.Stdout, "\n%d tools, %d read-only; workspace %s\n", len(tools), readOnly, w.Root)
	return nil
}

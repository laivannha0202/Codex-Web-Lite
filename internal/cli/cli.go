// Package cli is the cwl command line: a local MCP tool server for ChatGPT.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Version is the released build, shared with the MCP handshake.
const Version = mcpserver.Version

// Env is everything the process touches that a test needs to replace.
type Env struct {
	Stdout io.Writer
	Stderr io.Writer
}

// usage is the whole surface: the dashboard, three ways to run the server, two
// diagnostics.
const usage = `cwl — local MCP tool server for ChatGPT (%s)

cwl             no arguments: open the dashboard (the everyday entry)
cwl ui          same, explicitly; serves the dashboard on loopback
cwl mcp         serve tools to a local MCP client (stdio) or to a tunnel (http)
cwl mcp-probe   list the advertised tools and invoke one, proving the engine
cwl tunnel      run the official Secure MCP Tunnel client against this server
cwl doctor      check this machine's prerequisites, offline
cwl provider    serve the ChatGPT Web handoff endpoint Codex selects (loopback only)
cwl web         hand Codex turns to your own ChatGPT Web conversation
cwl codex       install/remove/status/launch the native Codex integration
cwl version     print the version
cwl help        print this text

Start here: double-click cwl.exe (or run cwl), then use the dashboard to pick a
saved connection and start it. Every tool works on one workspace root and
nothing else. Reads are always allowed; writes need the connection's write
switch and commands its exec switch, and each write or command is then approved
by you — in the dashboard, on this console, or in the host's own dialog.
No inference happens here: ChatGPT is the model, this process only acts.
`

// Run dispatches one command and returns the process exit status.
func Run(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 {
		return runUI(ctx, env, nil)
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(env.Stdout, fmt.Sprintf(usage, Version))
		return 0
	case "version", "-v", "--version":
		fmt.Fprintln(env.Stdout, Version)
		return 0
	case "ui":
		return runUI(ctx, env, args[1:])
	case "mcp":
		return runMCP(ctx, env, args[1:])
	case "mcp-probe":
		return runProbe(ctx, env, args[1:])
	case "tunnel":
		return runTunnel(ctx, env, args[1:])
	case "doctor":
		return runDoctor(ctx, env, args[1:])
	case "provider":
		return runProvider(ctx, env, args[1:])
	case "web":
		return runWeb(ctx, env, args[1:])
	case "codex":
		return runCodex(ctx, env, args[1:])
	default:
		fmt.Fprintf(env.Stderr, "cwl: unknown command %q\n\n"+usage, args[0], Version)
		return 2
	}
}

// policyFlags are the two side-effect switches every serving command shares.
func policyFlags(fs *flag.FlagSet) (root *string, write, exec *bool) {
	root = fs.String("root", ".", "workspace root; every path a tool takes is resolved inside it")
	write = fs.Bool("allow-write", false, "allow file writes and patches, each confirmed by the user")
	exec = fs.Bool("allow-exec", false, "allow build and test commands, each confirmed by the user")
	return root, write, exec
}

// open builds the workspace, applying the flags and the confirmation gate.
func open(root string, write, exec bool) (*workspace.Workspace, error) {
	return workspace.Open(root, workspace.Policy{Write: write, Exec: exec})
}

// parse parses flags and reports a clean exit for -h.
func parse(fs *flag.FlagSet, env Env, args []string) (ok bool, code int) {
	fs.SetOutput(env.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(env.Stderr, "usage: cwl %s [flags]\n", fs.Name())
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return false, 0
		}
		return false, 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(env.Stderr, "cwl %s: unexpected argument %q\n", fs.Name(), fs.Arg(0))
		return false, 2
	}
	return true, 0
}

// oneLine trims a message to something a terminal or a log line can hold.
func oneLine(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	return s
}

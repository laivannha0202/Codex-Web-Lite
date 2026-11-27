package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

// runProbe proves the engine over real MCP frames: discovery and one invocation
// are reported apart, because a host can allow the first and refuse the second.
func runProbe(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("mcp-probe", flag.ContinueOnError)
	root := fs.String("root", ".", "workspace root")
	invoke := fs.String("invoke", "", "tool to call once with empty arguments")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	w, err := open(*root, false, false)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl mcp-probe: %s\n", oneLine(err))
		return 1
	}
	defer w.Close()
	tools, err := mcpserver.Probe(ctx, w, Version, *invoke)
	if err != nil && !errors.Is(err, mcpserver.ErrToolNotFound) {
		fmt.Fprintf(env.Stderr, "cwl mcp-probe: %s\n", oneLine(err))
		return 1
	}
	var readOnly int
	for _, t := range tools {
		kind := "write"
		if t.ReadOnly {
			kind = "read"
			readOnly++
		}
		fmt.Fprintf(env.Stdout, "%-22s %-5s %s\n", t.Name, kind, firstSentence(t.Description))
		if t.InvokeErr != "" {
			fmt.Fprintf(env.Stdout, "%-22s INVOKE FAILED: %s\n", "", oneLine(errors.New(t.InvokeErr)))
		} else if t.Output != "" {
			fmt.Fprintf(env.Stdout, "%-22s ok: %s\n", "", strings.Join(strings.Fields(t.Output), " "))
		}
	}
	fmt.Fprintf(env.Stdout, "\n%d tools (%d read-only), root %s\n", len(tools), readOnly, w.Root)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl mcp-probe: %s\n", oneLine(err))
		return 1
	}
	return 0
}

func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i > 0 {
		s = s[:i]
	}
	if len(s) > 96 {
		s = s[:96] + "…"
	}
	return s
}

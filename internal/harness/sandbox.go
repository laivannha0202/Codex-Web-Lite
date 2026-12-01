package harness

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// sandbox is the containment a command runs inside: the operator's own Codex
// sandbox for this workspace, with the build caches writable so `go build` and
// `go test` still work, and this install's state unreadable. Without a Codex
// binary that can contain a command, it is nil and every command asks a human.
func (b *Broker) sandboxAt(root string) *proc.Sandbox {
	bin := b.opt.CodexBin
	if bin == "" {
		bin = integration.Discover(integration.Home()).Bin
	}
	if bin == "" {
		return nil
	}
	// A build needs somewhere to write: the toolchain's own cache when it
	// lives outside the workspace, and this project's cache inside it.
	cache := []string{filepath.Join(root, ".cwl-cache")}
	if v := os.Getenv("GOCACHE"); v != "" && !underRoot(v, root) {
		cache = append(cache, v)
	}
	// What a contained command must not read: the operator's Codex home and
	// this install's own state.
	deny := []string{}
	if home := integration.Home(); home != "" {
		deny = append(deny, home)
	}
	if state := integration.StateDir(); state != "" {
		deny = append(deny, state)
	}
	return &proc.Sandbox{
		Codex: bin, Workdir: root, Roots: cache, Deny: deny,
		Shell: workspace.ShellCommand,
	}
}

// underRoot reports whether p already sits inside root, so a writable entry is
// not listed twice.
func underRoot(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// sandboxFor is the per-root handle, so each turn's workspace carries its own
// working directory into the containment. Read-only sessions run no command and
// pay nothing for it.
func (b *Broker) sandboxFor(root string) *proc.Sandbox {
	if !b.opt.AllowExec {
		return nil
	}
	return b.sandboxAt(root)
}

package proc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Sandbox is where a command runs when containment is available: the
// operator's own Codex binary started as `codex sandbox`, which builds a
// Windows restricted token around every process it spawns. Codex owns that
// machinery (the legacy Windows sandbox provisions its own accounts and network
// rules), so cwl reuses it instead of growing a second, weaker containment.
//
// The job object stays cwl's: it still bounds the tree's lifetime and kills
// every descendant on timeout, cancel, or when the server dies.
type Sandbox struct {
	// Codex is the absolute path of the native Codex binary.
	Codex string
	// Workdir is the workspace the sandboxed command writes into.
	Workdir string
	// Roots are extra writable directories, so a build can write its cache.
	Roots []string
	// DenyRead is unreadable inside the sandbox: this install's state.
	DenyRead []string
	// Shell is the shell the command itself runs in.
	Shell func(command string) (string, []string)
}

// detectCache bounds the one probe that decides whether containment works on
// this host.
var detectCache sync.Map

// Detect proves once per Codex binary and working directory that a sandboxed
// command runs here and that its job object attaches. Anything else is no
// containment: the caller must then ask a human instead of running unattended.
func (s *Sandbox) Detect() bool {
	if s == nil || s.Codex == "" || s.Workdir == "" || s.Shell == nil {
		return false
	}
	key := s.Codex + "\x00" + s.Workdir
	if v, ok := detectCache.Load(key); ok {
		return v.(bool)
	}
	ok := s.probe()
	detectCache.Store(key, ok)
	return ok
}

func (s *Sandbox) probe() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	exe, args, extra := s.Command("echo cwl-sandbox-probe")
	p, err := Start(ctx, exe, s.Workdir, args, append(ChildEnv(), extra...))
	if err != nil {
		return false
	}
	<-p.Done()
	attached := p.tree != nil
	_ = p.Stop(time.Second)
	if p.Cmd.ProcessState == nil {
		return false
	}
	return attached && p.Cmd.ProcessState.Success()
}

// Command returns the argv that runs command under the operator's Codex
// sandbox: write access to the workspace and the build caches, read-only
// everywhere else, no network, and this install's state unreadable. The second
// result is the environment those caches need, so a build writes inside the
// workspace instead of the operator's home.
func (s *Sandbox) Command(command string) (string, []string, []string) {
	args := []string{
		"sandbox",
		"-c", `sandbox_mode="workspace-write"`,
		"-c", `windows.sandbox="unelevated"`,
	}
	if len(s.Roots) > 0 {
		roots := make([]string, len(s.Roots))
		for i, r := range s.Roots {
			roots[i] = tomlQuote(r)
		}
		args = append(args, "-c", "sandbox_workspace_write.writable_roots=["+strings.Join(roots, ",")+"]")
	}
	if len(s.DenyRead) > 0 {
		deny := make([]string, len(s.DenyRead))
		for i, d := range s.DenyRead {
			deny[i] = tomlQuote(d)
		}
		args = append(args, "-c", "permissions.filesystem.deny_read=["+strings.Join(deny, ",")+"]")
	}
	exe, rest := s.Shell(command)
	return s.Codex, append(args, append([]string{exe}, rest...)...), s.Env()
}

// Env is the build cache a contained command writes: the workspace's own
// directory, which is the one writable root a build is given.
func (s *Sandbox) Env() []string {
	if len(s.Roots) == 0 {
		return nil
	}
	cache := s.Roots[0]
	for _, dir := range []string{filepath.Join(cache, "go"), cache} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil
		}
	}
	return []string{"GOCACHE=" + filepath.Join(cache, "go"), "GOTMPDIR=" + cache}
}

// tomlQuote writes a TOML basic string, for Windows paths with backslashes.
func tomlQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

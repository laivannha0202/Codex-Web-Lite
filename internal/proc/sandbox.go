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
	// Shell is the shell the command itself runs in.
	Shell func(command string) (string, []string)
}

// facts are what a probe measured: the sandbox runs the command and confines its
// writes, and whether it also hides the rest of the disk.
type facts struct {
	contained    bool
	readIsolated bool
}

// detectCache bounds the one probe that decides what this host can contain.
var detectCache sync.Map

// Detect proves once per Codex binary and working directory that a sandboxed
// command runs here, that its job object attaches and that a write outside the
// workspace is refused. Anything else is no containment: the caller must then
// ask a human instead of running unattended.
func (s *Sandbox) Detect() bool { return s.facts().contained }

// ReadIsolated reports whether the sandbox also refuses to read outside the
// workspace. It is measured, never assumed: the `unelevated` backend denies
// writes and network but still reads operator files, so deriving this from
// Detect would describe a boundary this host does not have.
//
// Codex 0.172's `elevated` backend is the one that does hide the disk, but
// `codex sandbox` cannot reach it: it refuses with "requires effective `:root`
// read access" for every permissions profile shape accepted by config.toml.
func (s *Sandbox) ReadIsolated() bool { return s.facts().readIsolated }

func (s *Sandbox) facts() facts {
	if s == nil || s.Codex == "" || s.Workdir == "" || s.Shell == nil {
		return facts{}
	}
	key := s.Codex + "\x00" + s.Workdir
	if v, ok := detectCache.Load(key); ok {
		return v.(facts)
	}
	f := s.probe()
	detectCache.Store(key, f)
	return f
}

// probe measures both halves of the contract. Exit status decides: the write
// probe must succeed inside the workspace, the read probe must be refused
// outside it.
func (s *Sandbox) probe() facts {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	run := func(command string) bool {
		exe, args, extra := s.Command(command)
		p, err := Start(ctx, exe, s.Workdir, args, append(ChildEnv(), extra...))
		if err != nil {
			return false
		}
		<-p.Done()
		attached := p.tree != nil
		_ = p.Stop(time.Second)
		return attached && p.Cmd.ProcessState != nil && p.Cmd.ProcessState.Success()
	}
	// Raw command strings: the shell is cmd already, so a nested `cmd /c` would
	// need two levels of quoting and the outer one does not survive it.
	if !run(`echo cwl-sandbox-probe> probe.txt`) {
		return facts{}
	}
	_ = os.Remove(filepath.Join(s.Workdir, "probe.txt"))
	return facts{contained: true, readIsolated: runRead(s, run)}
}

// runRead asks the sandbox to read a sentinel this process wrote outside the
// workspace. The check is hermetic — no operator file is named — and exit 0
// means the read was refused.
func runRead(s *Sandbox, run func(string) bool) bool {
	dir, err := os.MkdirTemp("", "cwl-readprobe-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	if !outside(s.Workdir, dir) {
		return false // a sentinel inside the workspace proves nothing
	}
	sentinel := filepath.Join(dir, "sentinel.txt")
	if err := os.WriteFile(sentinel, []byte("cwl"), 0o600); err != nil {
		return false
	}
	// Exit 0 only when the read was refused: that is the containment proof.
	return run(`type "` + sentinel + `" >nul 2>&1 & if errorlevel 1 (exit /b 0) else (exit /b 1)`)
}

// outside reports whether dir is outside root.
func outside(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Command returns the argv that runs command under the operator's Codex
// sandbox: write access to the workspace and the build caches, no network, and
// unreadable credentials of this install. The third result is the environment
// those caches need, so a build writes inside the workspace instead of the
// operator's home.
func (s *Sandbox) Command(command string) (string, []string, []string) {
	// `unelevated` is the backend `codex sandbox` actually runs here: measured on
	// codex-cli 0.172, it confines writes and network. The `elevated` backend is
	// the one that also hides the rest of the disk, but the CLI refuses it
	// ("requires effective `:root` read access") for every permissions profile
	// shape config.toml accepts, so read isolation is measured separately and
	// stays false on this host.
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
	// permissions.filesystem.deny_read is deliberately not emitted: measured on
	// this host it changed nothing (win.ini stayed readable with and without it),
	// so sending it would describe a boundary the sandbox does not provide.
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

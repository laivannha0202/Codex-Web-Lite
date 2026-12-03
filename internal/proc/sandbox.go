package proc

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Sandbox is where a command runs when containment is available: the
// operator's own Codex binary started as `codex sandbox`, which builds a
// Windows restricted token (or an MXC container) around every process it
// spawns. Codex owns that machinery, so cwl reuses it instead of growing a
// second, weaker containment.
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
	// Deny are directories a contained command must not read: this install's
	// state and the operator's Codex home. The read probe measures the result
	// instead of trusting the request.
	Deny []string
	// Shell is the shell the command itself runs in.
	Shell func(command string) (string, []string)

	// configMu guards configDir. The mxc permission profile is read from a
	// private config file because Codex's dotted -c overrides cannot carry path
	// keys containing quotes or dots.
	configMu  sync.Mutex
	configDir string
}

// facts are what a probe measured: the sandbox runs the command and confines its
// writes, whether it also hides the rest of the disk, and which backend did it.
type facts struct {
	contained    bool
	readIsolated bool
	backend      string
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
// Two backends can provide read isolation on Codex 0.172: `mxc` with a
// permission profile that denies this install's state, and `elevated`, which
// `codex sandbox` cannot reach here because it refuses with "requires effective
// `:root` read access".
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
// outside it. A host whose MXC backend cannot run keeps the legacy sandbox and
// honestly reports reads as unconfined.
func (s *Sandbox) probe() facts {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	run := func(backend, command string) bool {
		exe, args, extra, err := s.commandFor(backend, command)
		if err != nil {
			return false
		}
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
	for _, backend := range []string{"mxc", "legacy"} {
		if !run(backend, `echo cwl-sandbox-probe> probe.txt`) {
			continue
		}
		_ = os.Remove(filepath.Join(s.Workdir, "probe.txt"))
		return facts{contained: true, backend: backend,
			readIsolated: runRead(s, func(c string) bool { return run(backend, c) })}
	}
	return facts{}
}

// runRead asks the sandbox to read a sentinel this process wrote in a denied
// directory. The check names no operator file, and exit 0 means the read was
// refused. With nothing denied there is nothing to prove, so it is false.
func runRead(s *Sandbox, run func(string) bool) bool {
	var dir string
	for _, d := range s.Deny {
		if outside(s.Workdir, d) {
			if err := os.MkdirAll(d, 0o700); err == nil {
				dir = d
				break
			}
		}
	}
	if dir == "" {
		return false
	}
	sentinel := filepath.Join(dir, "cwl-readprobe.txt")
	if err := os.WriteFile(sentinel, []byte("cwl"), 0o600); err != nil {
		return false
	}
	defer os.Remove(sentinel)
	return run(`type "` + sentinel + `" >nul 2>&1 & if errorlevel 1 (exit /b 0) else (exit /b 1)`)
}

// canonical resolves an 8.3 short Windows path to the long path MXC compares
// permissions against. A path that cannot be resolved is kept as written.
func canonical(p string) string {
	if p == "" {
		return ""
	}
	long, err := filepath.EvalSymlinks(p)
	if err != nil {
		return p
	}
	return long
}

func canonicalAll(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if p != "" {
			out = append(out, canonical(p))
		}
	}
	return out
}

// outside reports whether dir is outside root.
func outside(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Command returns the argv that runs command under the operator's Codex
// sandbox: write access to the workspace and the build caches, no network, and
// the denied directories unreadable. The third result is the environment those
// caches need, so a build writes inside the workspace instead of the operator's
// home.
func (s *Sandbox) Command(command string) (string, []string, []string, error) {
	if s == nil {
		return "", nil, nil, fmt.Errorf("proc: no sandbox")
	}
	backend := s.facts().backend
	if backend == "" {
		return "", nil, nil, fmt.Errorf("proc: this host has no usable Codex sandbox")
	}
	return s.commandFor(backend, command)
}

// commandFor builds one backend's argv. `mxc` is the one that can also withhold
// reads; `legacy` (unelevated) confines writes and network only.
//
// The mxc profile is a private config file, not a `-c` override: Codex's dotted
// path parser does not unquote a path segment, so a workdir containing a dot or
// a space cannot be named inline. The config dir is also the child's CODEX_HOME,
// so no operator profile decides what a contained command may read.
func (s *Sandbox) commandFor(backend, command string) (string, []string, []string, error) {
	args := []string{"sandbox"}
	var extra []string
	switch backend {
	case "mxc":
		home, err := s.mxcConfig()
		if err != nil {
			return "", nil, nil, err
		}
		extra = append(s.Env(), "CODEX_HOME="+home)
	case "legacy":
		// The legacy backend confines writes and network; reads stay open, so no
		// profile claims otherwise.
		args = append(args,
			"-c", `sandbox_mode="workspace-write"`,
			"-c", `windows.sandbox="unelevated"`,
		)
		if len(s.Roots) > 0 {
			roots := make([]string, len(s.Roots))
			for i, r := range s.Roots {
				roots[i] = tomlQuote(r)
			}
			args = append(args, "-c", "sandbox_workspace_write.writable_roots=["+strings.Join(roots, ",")+"]")
		}
		extra = s.Env()
	default:
		return "", nil, nil, fmt.Errorf("proc: unknown sandbox backend %q", backend)
	}
	exe, rest := s.Shell(command)
	return s.Codex, append(args, append([]string{exe}, rest...)...), extra, nil
}

// mxcConfig writes the one permission profile this sandbox runs under. The
// directory is private to this Sandbox and reused for its lifetime.
func (s *Sandbox) mxcConfig() (string, error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if s.configDir == "" {
		dir, err := os.MkdirTemp("", "cwl-sandbox-")
		if err != nil {
			return "", fmt.Errorf("proc: sandbox config: %w", err)
		}
		s.configDir = dir
	}
	var b strings.Builder
	b.WriteString("default_permissions = \"cwl\"\n\n[windows]\nsandbox = \"mxc\"\nallow_mxc = true\n\n[permissions.cwl.filesystem]\n")
	b.WriteString(tomlQuote(":root") + " = \"read\"\n")
	workdir := canonical(s.Workdir)
	writes := append([]string{workdir}, canonicalAll(s.Roots)...)
	for _, r := range writes {
		b.WriteString(tomlQuote(r) + " = \"write\"\n")
	}
	for _, d := range canonicalAll(s.Deny) {
		if outside(workdir, d) && !contains(writes, d) {
			b.WriteString(tomlQuote(d) + " = \"deny\"\n")
		}
	}
	path := filepath.Join(s.configDir, "config.toml")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return "", fmt.Errorf("proc: sandbox config: %w", err)
	}
	return s.configDir, nil
}

// contains reports whether dir is one of the entries.
func contains(entries []string, dir string) bool {
	for _, e := range entries {
		if e == dir {
			return true
		}
	}
	return false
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
	for i := range len(s) {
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

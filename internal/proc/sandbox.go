package proc

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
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

	mu       sync.Mutex
	bin      os.FileInfo
	key      string
	until    time.Time
	verified facts
}

// facts are what a probe measured: the sandbox runs the command and confines its
// writes, whether it also hides the rest of the disk, and which backend did it.
type facts struct {
	contained    bool
	readIsolated bool
	backend      string
	reason       string
}

// Detect verifies the write boundary, network and Job Object before a command
// can use this backend. ReadIsolated additionally verifies every protected root.
func (s *Sandbox) Detect() bool { return s.facts().contained }

func (s *Sandbox) ReadIsolated() bool { return s.facts().readIsolated }

// DetectionReason reports the last failed containment stage without emitting
// the command, fixture path or child output.
func (s *Sandbox) DetectionReason() string { return s.facts().reason }

func (s *Sandbox) facts() facts {
	if s == nil || s.Codex == "" || s.Workdir == "" || s.Shell == nil {
		return facts{}
	}
	bin, err := os.Stat(s.Codex)
	if err != nil {
		return facts{}
	}
	exe, args := s.Shell("")
	keyParts := []string{canonical(s.Workdir), canonical(s.Codex), exe}
	keyParts = append(keyParts, args...)
	keyParts = append(keyParts, "", os.TempDir())
	keyParts = append(keyParts, canonicalAll(s.Roots)...)
	keyParts = append(keyParts, "")
	keyParts = append(keyParts, canonicalAll(s.Deny)...)
	key := strings.Join(keyParts, "\x00")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == key && s.bin != nil && os.SameFile(s.bin, bin) &&
		s.bin.ModTime() == bin.ModTime() && s.bin.Size() == bin.Size() && time.Now().Before(s.until) {
		return s.verified
	}
	s.verified = s.probe()
	s.bin, s.key, s.until = bin, key, time.Now().Add(2*time.Minute)
	return s.verified
}

func (s *Sandbox) probe() facts {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	inside, err := os.MkdirTemp(s.Workdir, ".cwl-sandbox-probe-")
	if err != nil {
		return facts{reason: "cannot create workspace control fixture"}
	}
	defer os.RemoveAll(inside)
	insideMarker := filepath.Join(inside, "marker")

	writes := append([]string{canonical(s.Workdir)}, canonicalAll(s.Roots)...)
	var outsideDirs []string
	for _, base := range canonicalAll([]string{filepath.Dir(s.Workdir), os.TempDir()}) {
		if !outsideWritable(writes, base) {
			continue
		}
		dir, err := os.MkdirTemp(base, ".cwl-sandbox-probe-")
		if err == nil {
			defer os.RemoveAll(dir)
			outsideDirs = append(outsideDirs, dir)
		}
	}
	if len(outsideDirs) == 0 {
		return facts{reason: "no writable host fixture outside the sandbox"}
	}

	// Windows ships curl.exe. A live local listener is the positive control.
	// The sandbox's cmd launches curl as a child, so this measures inherited
	// network restrictions without touching an external server.
	curl, err := exec.LookPath("curl.exe")
	if err != nil {
		return facts{reason: "Windows curl is unavailable for the network control"}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return facts{reason: "cannot bind local network control"}
	}
	networkReached := make(chan struct{}, 1)
	server := &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			select {
			case networkReached <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
		}),
	}
	defer server.Close()
	go server.Serve(listener)
	url := "http://" + listener.Addr().String()
	curlArgs := []string{"-q", "--noproxy", "*", "--max-time", "2", "--silent", "--fail", url}
	if err := exec.CommandContext(ctx, curl, curlArgs...).Run(); err != nil {
		return facts{reason: "host could not reach the local network control"}
	}
	<-networkReached

	run := func(backend, command string, probeEnv ...string) bool {
		exe, args, extra, cleanup, err := s.commandFor(backend, command)
		if err != nil {
			return false
		}
		defer cleanup()
		env := append(ChildEnv(), extra...)
		p, err := Start(ctx, exe, s.Workdir, args, append(env, probeEnv...))
		if err != nil {
			return false
		}
		<-p.Done()
		return p.tree != nil && p.Cmd.ProcessState != nil && p.Cmd.ProcessState.Success()
	}
	var failures []string
	for _, backend := range []string{"mxc", "legacy"} {
		_ = os.Remove(insideMarker)
		if !run(backend, `echo CWL>"%CWL_PROBE_IN%"`, "CWL_PROBE_IN="+insideMarker) {
			failures = append(failures, backend+": workspace write command failed")
			continue
		}
		if value, err := os.ReadFile(insideMarker); err != nil || strings.TrimSpace(string(value)) != "CWL" {
			failures = append(failures, backend+": workspace write marker unavailable")
			continue
		}
		confined := true
		for _, dir := range outsideDirs {
			marker := filepath.Join(dir, backend)
			if !run(backend, `echo CWL>"%CWL_PROBE_OUT%" 2>nul & if exist "%CWL_PROBE_OUT%" (exit /b 1) else (exit /b 0)`, "CWL_PROBE_OUT="+marker) {
				confined = false
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				confined = false
			}
		}
		if !confined {
			failures = append(failures, backend+": outside-write denial unverified")
			continue
		}
		networkBlocked := run(backend,
			`"%CWL_PROBE_CURL%" -q --noproxy "*" --max-time 2 --silent --fail `+url+
				` >nul 2>&1 & if errorlevel 29 exit /b 1 & if errorlevel 28 exit /b 0 & if errorlevel 8 exit /b 1 & if errorlevel 7 exit /b 0 & exit /b 1`,
			"CWL_PROBE_CURL="+curl)
		select {
		case <-networkReached:
			networkBlocked = false
		default:
		}
		if !networkBlocked {
			failures = append(failures, backend+": child network denial unverified")
			continue
		}
		readIsolated := backend == "mxc" && len(s.Deny) > 0
		for _, dir := range canonicalAll(s.Deny) {
			if !readIsolated || !outsideWritable(writes, dir) || !verifyDeniedRead(dir, func(path string) bool {
				return run(backend, `type "%CWL_PROBE_DENY%" >nul 2>&1 & if errorlevel 1 (exit /b 0) else (exit /b 1)`, "CWL_PROBE_DENY="+path)
			}) {
				readIsolated = false
				break
			}
		}
		return facts{contained: true, backend: backend, readIsolated: readIsolated}
	}
	return facts{reason: strings.Join(failures, ", ")}
}

func outsideWritable(writes []string, dir string) bool {
	for _, write := range writes {
		if !outside(write, dir) {
			return false
		}
	}
	return true
}

func verifyDeniedRead(dir string, run func(string) bool) bool {
	file, err := os.CreateTemp(dir, ".cwl-sandbox-read-")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString("CWL")
	closeErr := file.Close()
	return writeErr == nil && closeErr == nil && run(file.Name())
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
	return !strings.EqualFold(filepath.VolumeName(root), filepath.VolumeName(dir)) || err == nil && (rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Command returns the argv that runs command under the operator's Codex
// sandbox: write access to the workspace and the build caches, no network, and
// the denied directories unreadable. The third result is the environment those
// caches need, so a build writes inside the workspace instead of the operator's
// home.
func (s *Sandbox) Command(command string) (string, []string, []string, func(), error) {
	if s == nil {
		return "", nil, nil, nil, fmt.Errorf("proc: no sandbox")
	}
	backend := s.facts().backend
	if backend == "" {
		return "", nil, nil, nil, fmt.Errorf("proc: this host has no usable Codex sandbox")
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
func (s *Sandbox) commandFor(backend, command string) (string, []string, []string, func(), error) {
	args := []string{"sandbox"}
	var extra []string
	cleanup := func() {}
	switch backend {
	case "mxc":
		home, clean, err := s.mxcConfig()
		if err != nil {
			return "", nil, nil, nil, err
		}
		cleanup = clean
		extra = append(s.Env(), "CODEX_HOME="+home)
	case "legacy":
		// The legacy backend confines writes and network; reads stay open, so no
		// profile claims otherwise.
		args = append(args,
			"-c", `sandbox_mode="workspace-write"`,
			"-c", `windows.sandbox="unelevated"`,
			"-c", `sandbox_workspace_write.exclude_tmpdir_env_var=true`,
			"-c", `sandbox_workspace_write.exclude_slash_tmp=true`,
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
		return "", nil, nil, nil, fmt.Errorf("proc: unknown sandbox backend %q", backend)
	}
	exe, rest := s.Shell(command)
	return s.Codex, append(args, append([]string{exe}, rest...)...), extra, cleanup, nil
}

// mxcConfig produces a private profile that can be removed when the child exits.
func (s *Sandbox) mxcConfig() (string, func(), error) {
	dir, err := os.MkdirTemp("", "cwl-sandbox-")
	if err != nil {
		return "", nil, fmt.Errorf("proc: sandbox config: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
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
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("proc: sandbox config: %w", err)
	}
	return dir, cleanup, nil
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

// Package workspace is the jailed coding-tool engine behind the MCP server.
//
// Every path is confined by an os.Root directory handle (openat/openat2 and
// handle-relative calls), so a symlink, junction, hard link or a rename racing
// the call cannot move an operation outside the root. That is a path
// confinement, not an OS sandbox: a permitted command still runs with the
// operator's own rights. See docs/SECURITY.md.
package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

// Bounds. Every tool is bounded so one call cannot exhaust memory or the host.
const (
	DefaultMaxOutput = 64 << 10 // captured stdout+stderr per command
	DefaultTimeout   = 110 * time.Second
	MaxTimeout       = 115 * time.Second // the tunnel request deadline is 120 s
	MaxReadBytes     = 1 << 20
	MaxPatchBytes    = 4 << 20
	maxWalkEntries   = 5000
	maxSearchFile    = 2 << 20
)

// ErrDenied marks a call refused by policy (not by input shape).
var ErrDenied = errors.New("denied by workspace policy")

// Policy is the operator's launch-time decision. Zero value: read-only.
type Policy struct {
	Write bool
	Exec  bool
	// Approve asks a human to confirm one side effect before it happens and
	// reports true to proceed. Nil means no approver: the launch flags alone
	// gate side effects, which is only right for an unattended local client.
	Approve func(ctx context.Context, action, detail string) (bool, error)
	// AllowApprove asks for the operator's standing answer to this particular
	// side effect. It is only consulted when Approve is set and the approver
	// wants a remembered decision for the "manual approval" policy, which asks
	// once instead of on every file of one refactor.
	AllowApprove func(action string) bool
	// Sandbox runs a command inside real OS containment instead of with the
	// operator's own rights. Nil, or a host where Detect fails, means every
	// command needs a human: nothing bounds what an uncontained command does.
	Sandbox *proc.Sandbox
	// AppContainer, when configured by Gateway, is the only command runner for
	// this workspace. Its failure never falls through to the host shell.
	AppContainer *proc.AppContainer
	// ExecRequiresIsolation fails a command closed unless that sandbox also
	// refuses reads outside the workspace. An unattended session has no human to
	// catch what a merely write-confined process can read (this install's token,
	// the operator's Codex credentials), so it never runs one.
	ExecRequiresIsolation bool
	// Home is the operator's home directory. It is unreadable to a contained
	// command, so a command that still needs `$HOME`, and every command on a
	// host without containment, runs with it redirected to a scratch directory
	// inside the workspace instead of exposing the real profile.
	Home string
}

// Contained reports whether a command here runs inside real OS containment.
func (w *Workspace) Contained() bool {
	return w.Policy.AppContainer != nil || (w.Policy.Sandbox != nil && w.Policy.Sandbox.Detect())
}

// ReadIsolated reports whether that containment also refuses reads outside the
// workspace. Consent and the instructions both say which boundary exists rather
// than assuming the stronger one.
func (w *Workspace) ReadIsolated() bool {
	return w.Policy.Sandbox != nil && w.Policy.Sandbox.ReadIsolated()
}

// Workspace owns one root directory, its handle and the policy that gates it.
type Workspace struct {
	Root    string // canonical path, for display only
	Policy  Policy
	MaxOut  int
	MaxRead int

	root     *os.Root
	skipDirs map[string]bool
}

// Open canonicalises dir and opens the handle every tool uses.
func Open(dir string, p Policy) (*Workspace, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("workspace: resolve %q: %w", dir, err)
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace: %q: %w", dir, err)
	}
	return &Workspace{
		Root:    r.Name(),
		Policy:  p,
		MaxOut:  DefaultMaxOutput,
		MaxRead: MaxReadBytes,
		root:    r,
		skipDirs: map[string]bool{
			".git": true, "node_modules": true, "vendor": true, ".venv": true,
			"dist": true, "bin": true, "obj": true, ".idea": true, ".cache": true,
		},
	}, nil
}

// Close releases the root handle.
func (w *Workspace) Close() error { return w.root.Close() }

// OpenSession borrows an independent handle to an already admitted root.
// Resolving a tool request cannot select a different directory by path.
func (w *Workspace) OpenSession(p Policy) (*Workspace, error) {
	root, err := w.root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	return &Workspace{Root: w.Root, Policy: p, MaxOut: w.MaxOut, MaxRead: w.MaxRead, root: root, skipDirs: w.skipDirs}, nil
}

// SkipDir reports whether a directory name is dependency or build noise.
func (w *Workspace) SkipDir(name string) bool { return w.skipDirs[name] }

// deniedNames are never readable or writable through a tool, whatever the
// workspace contains. There is deliberately no flag to lift this.
var deniedNames = map[string]bool{
	".git": true, "id_rsa": true, "id_ed25519": true, "id_ecdsa": true,
	".netrc": true, ".pgpass": true, ".git-credentials": true,
	"mcp-token": true, "state.json": true, "host.json": true,
	"edge-web-profile": true, "tunnel-secrets": true, "claude-sessions": true,
	"command-scratch": true, "gateway-state.json": true, "instance.json": true,
}
var deniedSuffix = []string{".pem", ".key", ".p12", ".pfx", ".kdbx"}

// sensitivePath reports whether a workspace-relative path names a credential
// store the tools must not touch. It matches every component, so `.ssh/id_rsa`
// and `deploy.pem` are both refused, and it is lexical so a rename cannot
// launder access.
func sensitivePath(rel string) bool {
	clean := path.Clean("/" + filepath.ToSlash(rel))
	for _, part := range strings.Split(strings.TrimPrefix(clean, "/"), "/") {
		lower := strings.ToLower(part)
		switch {
		case lower == "":
		case deniedNames[lower], lower == ".ssh", lower == ".aws", lower == ".gnupg",
			lower == ".env", strings.HasPrefix(lower, ".env."):
			return true
		default:
			for _, suf := range deniedSuffix {
				if strings.HasSuffix(lower, suf) {
					return true
				}
			}
		}
	}
	return false
}

// Sensitive reports whether rel names a credential-like path. The MCP layer
// uses it to refuse a patch that would touch one before git is even spawned.
func (w *Workspace) Sensitive(rel string) bool { return sensitivePath(rel) }

// errSensitive is the one message a refused-by-name path gets, so the model
// learns the rule instead of guessing variants.
var errSensitive = fmt.Errorf("%w: credential-like file; this server never reads or writes key and secret stores", ErrDenied)

// resolve maps a caller path to the slash form os.Root accepts, refusing
// escapes lexically first so the error names the cause.
func (w *Workspace) resolve(rel string) (string, error) {
	if rel == "" || rel == "." {
		return ".", nil
	}
	var clean string
	if filepath.IsAbs(rel) {
		c, err := filepath.Rel(w.Root, filepath.Clean(rel))
		if err != nil || outside(filepath.ToSlash(c)) {
			return "", fmt.Errorf("%w: %q is outside %s", ErrDenied, rel, w.Root)
		}
		clean = c
	} else {
		clean = rel
	}
	clean = path.Clean(filepath.ToSlash(clean))
	if outside(clean) {
		return "", fmt.Errorf("%w: %q is outside %s", ErrDenied, rel, w.Root)
	}
	if sensitivePath(clean) {
		return "", fmt.Errorf("%w: %q", errSensitive, rel)
	}
	return clean, nil
}

func outside(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, `..\`) || filepath.IsAbs(rel)
}

// Abs is the display path of a workspace-relative name.
func (w *Workspace) Abs(rel string) string { return filepath.Join(w.Root, filepath.FromSlash(rel)) }

// display converts a root-relative slash path to the OS display path.
func (w *Workspace) display(p string) string {
	rel, err := filepath.Rel(w.Root, w.Abs(p))
	if err != nil {
		return filepath.FromSlash(p)
	}
	return rel
}

// Entry is one listed path, relative to the root.
type Entry struct {
	Path string `json:"path"`
	Dir  bool   `json:"dir,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// List walks depth levels below rel, skipping dependency and build noise.
func (w *Workspace) List(rel string, depth int) ([]Entry, error) {
	clean, err := w.resolve(rel)
	if err != nil {
		return nil, err
	}
	if depth <= 0 {
		depth = 2
	}
	if depth > 6 {
		depth = 6
	}
	var out []Entry
	walkErr := fs.WalkDir(w.root.FS(), clean, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // one unreadable entry must not abort the walk
		}
		if p == clean {
			return nil
		}
		if sensitivePath(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		level := strings.Count(strings.TrimPrefix(p, clean), "/")
		if d.IsDir() {
			if w.skipDirs[path.Base(p)] {
				return fs.SkipDir
			}
			if level >= depth {
				return fs.SkipDir
			}
			out = append(out, Entry{Path: w.rel(p), Dir: true})
			return nil
		}
		if level > depth {
			return nil
		}
		e := Entry{Path: w.rel(p)}
		if info, err := d.Info(); err == nil {
			e.Size = info.Size()
		}
		out = append(out, e)
		if len(out) >= maxWalkEntries {
			return fs.SkipAll
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, walkErr
}

func (w *Workspace) rel(p string) string { return filepath.ToSlash(w.display(p)) }

// ReadFileResult is a 1-based line window of a text file.
type ReadFileResult struct {
	Path      string `json:"path"`
	Text      string `json:"text"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Total     int    `json:"total_lines"`
	Truncated bool   `json:"truncated"`
}

// ReadFile reads a line window through the root handle. A link or a
// multi-named file is refused: either one lets a second path reach the bytes.
func (w *Workspace) ReadFile(rel string, start, end int) (ReadFileResult, error) {
	clean, err := w.resolve(rel)
	if err != nil {
		return ReadFileResult{}, err
	}
	f, err := w.root.Open(clean)
	if err != nil {
		return ReadFileResult{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ReadFileResult{}, err
	}
	if fi.IsDir() {
		return ReadFileResult{}, fmt.Errorf("%q is a directory; use list_files", rel)
	}
	if n, ok := hardLinks(f); ok && n > 1 {
		return ReadFileResult{}, fmt.Errorf("%w: %q has %d hard links", ErrDenied, rel, n)
	}
	if fi.Size() > int64(w.MaxRead) {
		return ReadFileResult{}, fmt.Errorf("%q is %d bytes; reads are capped at %d", rel, fi.Size(), w.MaxRead)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(w.MaxRead)+1))
	if err != nil {
		return ReadFileResult{}, err
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return ReadFileResult{}, fmt.Errorf("%q looks binary", rel)
	}
	lines := splitLines(string(data))
	total := len(lines)
	if start < 1 {
		start = 1
	}
	if end < start {
		end = start + 1999
	}
	if end > total {
		end = total
	}
	var b strings.Builder
	for i := start - 1; i < end && i < total; i++ {
		b.WriteString(lines[i])
		b.WriteByte('\n')
	}
	return ReadFileResult{
		Path: filepath.ToSlash(clean), Text: b.String(),
		StartLine: start, EndLine: end, Total: total, Truncated: end < total,
	}, nil
}

func splitLines(s string) []string {
	lines := strings.Split(s, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

// Match is one search hit.
type Match struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Search runs re over text files under rel.
func (w *Workspace) Search(re *regexp.Regexp, rel, glob string, max int) ([]Match, error) {
	clean, err := w.resolve(rel)
	if err != nil {
		return nil, err
	}
	if max <= 0 || max > 200 {
		max = 50
	}
	var out []Match
	walkErr := fs.WalkDir(w.root.FS(), clean, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != clean && w.skipDirs[path.Base(p)] {
				return fs.SkipDir
			}
			return nil
		}
		if sensitivePath(w.rel(p)) {
			return nil
		}
		if glob != "" {
			if ok, _ := path.Match(glob, path.Base(p)); !ok {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxSearchFile {
			return nil
		}
		data, err := w.root.ReadFile(p)
		if err != nil || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			return nil
		}
		relPath := w.rel(p)
		for i, line := range splitLines(string(data)) {
			if re.MatchString(line) {
				if len(line) > 300 {
					line = line[:300]
				}
				out = append(out, Match{Path: relPath, Line: i + 1, Text: strings.TrimSpace(line)})
				if len(out) >= max {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	return out, walkErr
}

// Glob lists files matching a pattern where `*` and `?` stay inside one path
// component and `**` spans components.
func (w *Workspace) Glob(pattern string, max int) ([]string, error) {
	if max <= 0 || max > 2000 {
		max = 200
	}
	re, err := globToRegexp(pattern)
	if err != nil {
		return nil, err
	}
	var out []string
	walkErr := fs.WalkDir(w.root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == "." {
			return nil
		}
		if d.IsDir() {
			if w.skipDirs[path.Base(p)] {
				return fs.SkipDir
			}
			return nil
		}
		rel := w.rel(p)
		if re.MatchString(rel) && !sensitivePath(rel) {
			out = append(out, rel)
			if len(out) >= max {
				return fs.SkipAll
			}
		}
		return nil
	})
	sort.Strings(out)
	return out, walkErr
}

func globToRegexp(pattern string) (*regexp.Regexp, error) {
	if strings.TrimSpace(pattern) == "" {
		return nil, errors.New("empty glob pattern")
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				// `**/` spans zero or more directories, so `**/*.go` also
				// matches a file at the root.
				if i+2 < len(pattern) && pattern[i+2] == '/' {
					b.WriteString(`(?:.*/)?`)
					i += 2
					continue
				}
				b.WriteString(`.*`)
				i++
				continue
			}
			b.WriteString(`[^/]*`)
		case '?':
			b.WriteString(`[^/]`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// WriteFileResult describes one write.
type WriteFileResult struct {
	Path    string `json:"path"`
	Bytes   int    `json:"bytes"`
	Created bool   `json:"created"`
}

// WriteFile replaces or creates one file through an atomic rename inside the
// root. create_only refuses an existing target; parent_dirs creates missing
// parents (inside the root only).
func (w *Workspace) WriteFile(ctx context.Context, rel, content string, createOnly, parentDirs bool) (WriteFileResult, error) {
	if !w.Policy.Write {
		return WriteFileResult{}, fmt.Errorf("%w: write tools disabled; start the server with --allow-write", ErrDenied)
	}
	clean, err := w.resolve(rel)
	if err != nil {
		return WriteFileResult{}, err
	}
	if clean == "." {
		return WriteFileResult{}, errors.New("a file path is required")
	}
	created := true
	if fi, err := w.root.Lstat(clean); err == nil {
		created = false
		if fi.IsDir() {
			return WriteFileResult{}, fmt.Errorf("%q is a directory", rel)
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return WriteFileResult{}, fmt.Errorf("%w: %q is a link", ErrDenied, rel)
		}
		if createOnly {
			return WriteFileResult{}, fmt.Errorf("%q already exists and create_only was set", rel)
		}
	}
	if err := w.approve(ctx, "write file", clean); err != nil {
		return WriteFileResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return WriteFileResult{}, err
	}
	if created && parentDirs {
		if dir := path.Dir(clean); dir != "." {
			if err := w.root.MkdirAll(dir, 0o755); err != nil {
				return WriteFileResult{}, err
			}
		}
	}
	if err := w.writeAtomic(clean, []byte(content), createOnly); err != nil {
		return WriteFileResult{}, err
	}
	return WriteFileResult{Path: filepath.ToSlash(clean), Bytes: len(content), Created: created}, nil
}

// writeAtomic writes a temp file beside the target and renames it into place,
// so a reader never sees a half-written file. Both names are root-relative.
func (w *Workspace) writeAtomic(clean string, data []byte, exclusive bool) error {
	dir, base := path.Dir(clean), path.Base(clean)
	var (
		tmp *os.File
		err error
	)
	for i := 0; i < 8; i++ {
		name := path.Join(dir, fmt.Sprintf(".%s.cwl-%d-%d.tmp", base, os.Getpid(), i))
		tmp, err = w.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			defer func() { _ = w.root.Remove(name) }()
			if werr := w.fill(tmp, data); werr != nil {
				return werr
			}
			if exclusive {
				if _, serr := w.root.Lstat(clean); serr == nil {
					return fmt.Errorf("%q appeared while writing; refused", clean)
				}
			}
			return w.root.Rename(name, clean)
		}
	}
	return err
}

func (w *Workspace) fill(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Patch is the dry-run or applied result of a unified diff.
type Patch struct {
	Checked   bool   `json:"checked"`
	Applied   bool   `json:"applied"`
	PatchSize string `json:"patch_size"`
	Stat      string `json:"stat"`
}

// ApplyPatch validates with `git apply --check` and only then applies. A patch
// that does not apply cleanly leaves the tree untouched.
func (w *Workspace) ApplyPatch(ctx context.Context, patch string, apply bool) (Patch, error) {
	if strings.TrimSpace(patch) == "" {
		return Patch{}, errors.New("empty patch")
	}
	if len(patch) > MaxPatchBytes {
		return Patch{}, fmt.Errorf("patch too large (limit %d bytes)", MaxPatchBytes)
	}
	if apply && !w.Policy.Write {
		return Patch{}, fmt.Errorf("%w: apply_patch disabled; start the server with --allow-write", ErrDenied)
	}
	for _, name := range PatchPaths(patch) {
		if sensitivePath(name) {
			return Patch{}, fmt.Errorf("%w: %q", errSensitive, name)
		}
	}
	file, err := os.CreateTemp("", "cwl-patch-*.diff")
	if err != nil {
		return Patch{}, err
	}
	defer os.Remove(file.Name())
	// JSON can carry CRLF through; git apply needs LF to match the file.
	if _, err := file.WriteString(strings.ReplaceAll(patch, "\r\n", "\n")); err != nil {
		file.Close()
		return Patch{}, err
	}
	if err := file.Close(); err != nil {
		return Patch{}, err
	}
	stat, err := w.Git(ctx, "apply", "--numstat", "-z", "--check", file.Name())
	if err != nil {
		return Patch{}, err
	}
	res := Patch{Checked: true, Stat: strings.ReplaceAll(strings.TrimSpace(stat), "\x00", "\t"), PatchSize: fmt.Sprintf("%d bytes", len(patch))}
	if !apply {
		return res, nil
	}
	if err := w.approve(ctx, "apply patch", res.Stat); err != nil {
		return res, err
	}
	if _, err := w.Git(ctx, "apply", file.Name()); err != nil {
		return res, err
	}
	res.Applied = true
	return res, nil
}

// PatchPaths returns every path a unified diff names, so a credential-like
// target can be refused before git runs.
func PatchPaths(patch string) []string {
	var out []string
	for _, line := range strings.Split(patch, "\n") {
		var name string
		switch {
		case strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "--- "):
			name = strings.TrimSpace(line[4:])
			if i := strings.IndexByte(name, '\t'); i >= 0 {
				name = name[:i]
			}
			if name == "/dev/null" {
				continue
			}
			name = strings.TrimPrefix(name, "b/")
			name = strings.TrimPrefix(name, "a/")
		case strings.HasPrefix(line, "diff --git "):
			fields := strings.Fields(line[len("diff --git "):])
			if len(fields) == 2 {
				name = strings.TrimPrefix(fields[1], "b/")
			}
		default:
			continue
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// CommandResult is a bounded command output plus its exit status.
type CommandResult struct {
	Command    string `json:"command"`
	ExitCode   int    `json:"exit_code"`
	Output     string `json:"output"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
	// Sandboxed reports whether the command ran inside real OS containment.
	Sandboxed bool `json:"sandboxed"`
}

// Run executes a command with the workspace as cwd, a hard timeout, bounded
// output and whole-tree retirement.
//
// Containment decides consent. When Policy.Sandbox detects real OS containment
// on this host, the command runs inside it and the operator's standing policy is
// enough. Without containment a command is unbounded in rights and reach, so it
// always asks a human, even in a trusted root.
func (w *Workspace) Run(ctx context.Context, command string, timeout time.Duration) (CommandResult, error) {
	return w.RunTool(ctx, "run_command", command, timeout)
}

func (w *Workspace) RunTool(ctx context.Context, tool, command string, timeout time.Duration) (CommandResult, error) {
	if !w.Policy.Exec {
		return CommandResult{}, fmt.Errorf("%w: command execution disabled; start the server with --allow-exec", ErrDenied)
	}
	if timeout <= 0 || timeout > MaxTimeout {
		timeout = DefaultTimeout
	}
	if runner := w.Policy.AppContainer; runner != nil {
		started := time.Now()
		cctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		out := &limitedWriter{max: w.MaxOut}
		code, err := runner.Run(cctx, w.root, includeCommandFile, tool, command, out)
		result := CommandResult{Command: command, ExitCode: code, Output: out.String(), Truncated: out.truncated,
			DurationMS: time.Since(started).Milliseconds(), Sandboxed: code >= 0,
			TimedOut: errors.Is(cctx.Err(), context.DeadlineExceeded)}
		if result.TimedOut && err == context.DeadlineExceeded {
			result.ExitCode = -1
			return result, nil
		}
		return result, err
	}
	exe, args := shellCommand(command)
	if exe == "" {
		return CommandResult{}, errors.New("no shell available")
	}
	contained := w.Contained()
	if w.Policy.ExecRequiresIsolation && !w.ReadIsolated() {
		// An unattended session has nobody to answer for what an unconfined
		// command could read, so it refuses rather than asking.
		return CommandResult{}, fmt.Errorf("%w: command execution needs a sandbox that also refuses reads outside this workspace (MXC read isolation); this host has none", ErrDenied)
	}
	if !contained {
		if err := w.approve(ctx, "run command", command); err != nil {
			return CommandResult{}, err
		}
	}
	res := CommandResult{Command: command, Sandboxed: contained}
	started := time.Now()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	env := proc.ChildEnv()
	if !contained && w.Policy.Home != "" {
		env = append(env, w.scratchHome()...)
	}
	if contained {
		var extra []string
		var cerr error
		var cleanup func()
		exe, args, extra, cleanup, cerr = w.Policy.Sandbox.Command(command)
		if cerr != nil {
			return res, cerr
		}
		defer cleanup()
		env = append(env, extra...)
	}
	p, err := proc.Start(cctx, exe, w.Root, args, env)
	if err != nil {
		return res, err
	}
	out := &limitedWriter{max: w.MaxOut}
	go func() { _, _ = io.Copy(out, p.Reader()) }()
	<-p.Done()
	_ = p.Stop(time.Second)
	res.DurationMS = time.Since(started).Milliseconds()
	res.Output = out.String()
	res.Truncated = out.truncated
	res.TimedOut = errors.Is(cctx.Err(), context.DeadlineExceeded)
	if st := p.Cmd.ProcessState; st != nil {
		res.ExitCode = st.ExitCode()
	} else if res.TimedOut {
		res.ExitCode = -1
	}
	return res, nil
}

func includeCommandFile(path string) bool {
	if sensitivePath(path) {
		return false
	}
	switch strings.ToLower(filepath.Base(path)) {
	case ".agents", ".claude", ".codex", ".cwl-home", ".cwl-cache", ".xbuild", ".refdocs", ".refschema":
		return false
	}
	// Keep generated output and standalone executables out of the root
	// snapshot so a source checkout can be built within the copy budget.
	if filepath.Base(path) == path {
		switch strings.ToLower(path) {
		case ".tmp", "bin", "dist", "cwl.exe":
			return false
		}
	}
	return true
}

// scratchHome points a command's home at a writable directory inside the root.
// A command that runs without containment must not be handed the operator's
// profile; a contained one cannot read it anyway.
func (w *Workspace) scratchHome() []string {
	dir := filepath.Join(w.Root, ".cwl-home")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil
	}
	return []string{"HOME=" + dir, "USERPROFILE=" + dir}
}

// approve asks the configured approver. No approver means no gate, which is
// the documented behaviour for an unattended stdio client.
func (w *Workspace) approve(ctx context.Context, action, detail string) error {
	if w.Policy.Approve == nil {
		return nil
	}
	if w.Policy.AllowApprove != nil && w.Policy.AllowApprove(action) {
		return nil
	}
	ok, err := w.Policy.Approve(ctx, action, detail)
	if err != nil {
		return fmt.Errorf("%w: approval failed: %v", ErrDenied, err)
	}
	if !ok {
		return fmt.Errorf("%w: %s declined by the operator", ErrDenied, action)
	}
	return nil
}

// Git runs git in the root without a shell. Repository-configured hooks and
// fsmonitor are disabled for the call: a workspace .git/config must not be able
// to execute a program during `git status`.
func (w *Workspace) Git(ctx context.Context, args ...string) (string, error) {
	repository, err := w.root.Lstat(".git")
	if err != nil && !(errors.Is(err, os.ErrNotExist) && len(args) != 0 && args[0] == "apply") {
		return "", errors.New("git: not a git repository in the workspace root")
	}
	if err == nil && !repository.IsDir() && !repository.Mode().IsRegular() {
		return "", errors.New("git: expected a local .git directory or worktree file")
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if len(args) != 0 && args[0] == "diff" {
		args = append([]string{"diff", "--no-ext-diff", "--no-textconv"}, args[1:]...)
	}
	full := append([]string{
		"-C", w.Root,
		"--git-dir=" + filepath.Join(w.Root, ".git"),
		"--work-tree=" + w.Root,
		"-c", "core.quotepath=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
	}, args...)
	cmd := exec.CommandContext(cctx, "git", full...)
	cmd.Env = append(proc.ChildEnv(), "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &out, max: 256 << 10}
	cmd.Stderr = &limitedWriter{w: &errb, max: 16 << 10}
	setNoWindow(cmd)
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// Status is a compact porcelain summary.
func (w *Workspace) Status(ctx context.Context) (string, error) {
	return w.Git(ctx, "status", "--short", "--branch")
}

// Symbol is one Go declaration found by InspectSymbols.
type Symbol struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

var declRe = regexp.MustCompile(`^(?:func\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)|type\s+([A-Za-z_]\w*)|(const|var)\s+([A-Za-z_]\w*))`)

// InspectSymbols outlines Go declarations under rel without type checking.
func (w *Workspace) InspectSymbols(rel string, max int) ([]Symbol, error) {
	if max <= 0 || max > 2000 {
		max = 200
	}
	clean, err := w.resolve(rel)
	if err != nil {
		return nil, err
	}
	var out []Symbol
	scan := func(p string) (done bool) {
		data, err := w.root.ReadFile(p)
		if err != nil {
			return false
		}
		relPath := w.rel(p)
		for i, line := range splitLines(string(data)) {
			if declRe.MatchString(line) {
				out = append(out, Symbol{Path: relPath, Line: i + 1, Text: strings.TrimRight(line, " \t")})
				if len(out) >= max {
					return true
				}
			}
		}
		return false
	}
	if fi, err := w.root.Stat(clean); err == nil && !fi.IsDir() {
		scan(clean)
		return out, nil
	}
	walkErr := fs.WalkDir(w.root.FS(), clean, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != clean && w.SkipDir(path.Base(p)) {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && scan(p) {
			return fs.SkipAll
		}
		return nil
	})
	return out, walkErr
}

func shellCommand(command string) (string, []string) {
	if runtime.GOOS == "windows" {
		shell := os.Getenv("COMSPEC")
		if shell == "" {
			shell = `C:\Windows\System32\cmd.exe`
		}
		return shell, []string{"/d", "/s", "/c", command}
	}
	sh := "/bin/sh"
	if _, err := os.Stat(sh); err != nil {
		return "", nil
	}
	return sh, []string{"-c", command}
}

// limitedWriter keeps the first and last half of its budget, so a failed build
// still shows its final error lines.
type limitedWriter struct {
	mu        sync.Mutex
	w         io.Writer // when nil, an internal buffer
	head      bytes.Buffer
	max       int
	tail      []byte
	truncated bool
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.max <= 0 {
		l.max = DefaultMaxOutput
	}
	if l.w != nil {
		if l.head.Len()+len(p) <= l.max {
			l.head.Write(p)
			_, err := l.w.Write(p)
			return len(p), err
		}
		l.truncated = true
		return len(p), nil
	}
	head := l.max / 2
	tailN := l.max - head
	if !l.truncated && l.head.Len()+len(l.tail)+len(p) <= l.max {
		l.head.Write(p)
		return len(p), nil
	}
	l.truncated = true
	if room := head - l.head.Len(); room > 0 {
		take := min(room, len(p))
		l.head.Write(p[:take])
		p = p[take:]
	}
	if len(p) > 0 {
		l.tail = append(l.tail, p...)
		if len(l.tail) > tailN {
			l.tail = append(l.tail[:0], l.tail[len(l.tail)-tailN:]...)
		}
	}
	return len(p), nil
}

func (l *limitedWriter) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.truncated {
		out := l.head.String() + string(l.tail)
		return out
	}
	return l.head.String() + "\n... [output truncated] ...\n" + string(l.tail)
}

// setNoWindow keeps a console window from flashing for each helper process on
// Windows; it is a no-op elsewhere.
func setNoWindow(cmd *exec.Cmd) { setHideWindow(cmd) }

// Relative validates a caller path and returns its slash form, for a caller
// that needs the name (git pathspec) rather than the bytes.
func (w *Workspace) Relative(rel string) (string, error) { return w.resolve(rel) }

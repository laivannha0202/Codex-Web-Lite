// Package workspace is the jailed coding-tool engine behind the MCP server.
// Every path is resolved inside one root; writes and execution are off until
// the operator enables them at launch.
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
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/laivannha0202/codex-web-lite/internal/codex"
)

// Defaults bound every tool so one call cannot exhaust memory or the terminal.
const (
	DefaultMaxOutput = 64 << 10 // captured stdout+stderr per command
	DefaultTimeout   = 120 * time.Second
	MaxReadBytes     = 1 << 20
	MaxPatchBytes    = 4 << 20
	maxSkippedDirs   = 1 << 10
)

// ErrDenied marks a call refused by policy (not by input shape).
var ErrDenied = errors.New("denied by workspace policy")

// Policy is the operator's launch-time decision. Zero value: read-only.
type Policy struct {
	Write bool
	Exec  bool
}

// Workspace owns one root directory and the policy that gates it.
type Workspace struct {
	Root     string
	Policy   Policy
	MaxOut   int
	MaxRead  int
	skipDirs map[string]bool
}

// Open canonicalises root (symlinks resolved) and returns a jailed workspace.
func Open(root string, p Policy) (*Workspace, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("workspace: resolve %q: %w", root, err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace: %q: %w", root, err)
	}
	fi, err := os.Stat(real)
	if err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("workspace: %q is not a directory", root)
	}
	return &Workspace{
		Root:    real,
		Policy:  p,
		MaxOut:  DefaultMaxOutput,
		MaxRead: MaxReadBytes,
		skipDirs: map[string]bool{
			".git": true, "node_modules": true, "vendor": true,
			".venv": true, "dist": true, "bin": true, "obj": true,
		},
	}, nil
}

// Resolve maps a caller path to an absolute path that is inside the root,
// following symlinks when the target exists so a link cannot escape the jail.
func (w *Workspace) Resolve(rel string) (string, error) {
	if rel == "" {
		rel = "."
	}
	var full string
	if filepath.IsAbs(rel) {
		full = filepath.Clean(rel)
	} else {
		full = filepath.Join(w.Root, rel)
	}
	if !within(w.Root, full) {
		return "", fmt.Errorf("%w: %q is outside %s", ErrDenied, rel, w.Root)
	}
	if real, err := filepath.EvalSymlinks(full); err == nil {
		if !within(w.Root, real) {
			return "", fmt.Errorf("%w: %q escapes %s through a link", ErrDenied, rel, w.Root)
		}
		return real, nil
	}
	return full, nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Entry is one listed path, relative to the root.
type Entry struct {
	Path  string `json:"path"`
	Dir   bool   `json:"dir,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Lines int    `json:"lines,omitempty"`
}

// SkipDir reports whether a directory name is build or dependency noise.
func (w *Workspace) SkipDir(name string) bool { return w.skipDirs[name] }

// List walks depth levels below rel, honouring the usual noise directories.
func (w *Workspace) List(rel string, depth int) ([]Entry, error) {
	dir, err := w.Resolve(rel)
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
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a permission error on one entry must not abort the walk
		}
		if p != dir && d.IsDir() && w.skipDirs[d.Name()] {
			return filepath.SkipDir
		}
		relPath, _ := filepath.Rel(w.Root, p)
		relPath = filepath.ToSlash(relPath)
		level := strings.Count(relPath, "/")
		if d.IsDir() {
			if level >= depth {
				return filepath.SkipDir
			}
			out = append(out, Entry{Path: relPath, Dir: true})
			return nil
		}
		if level > depth {
			return nil
		}
		e := Entry{Path: relPath}
		if info, err := d.Info(); err == nil {
			e.Size = info.Size()
		}
		out = append(out, e)
		if len(out) >= 5000 {
			return io.EOF
		}
		return nil
	})
	if errors.Is(err, io.EOF) {
		err = nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}

// ReadFile returns a 1-based line window. Numbers are used, not offsets, so the
// model can line-match a diff.
type ReadFileResult struct {
	Path      string `json:"path"`
	Text      string `json:"text"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Total     int    `json:"total_lines"`
	Truncated bool   `json:"truncated"`
}

func (w *Workspace) ReadFile(rel string, start, end int) (ReadFileResult, error) {
	full, err := w.Resolve(rel)
	if err != nil {
		return ReadFileResult{}, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return ReadFileResult{}, err
	}
	if fi.IsDir() {
		return ReadFileResult{}, fmt.Errorf("%q is a directory; use list_files", rel)
	}
	f, err := os.Open(full)
	if err != nil {
		return ReadFileResult{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(w.MaxRead)+1))
	if err != nil {
		return ReadFileResult{}, err
	}
	if len(data) > w.MaxRead {
		data = data[:w.MaxRead]
	}
	if bytes.IndexByte(data, 0) >= 0 {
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
		Path:      filepath.ToSlash(rel),
		Text:      b.String(),
		StartLine: start,
		EndLine:   end,
		Total:     total,
		Truncated: end < total,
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

// Search runs a regular expression over text files under rel.
func (w *Workspace) Search(pattern, rel, glob string, max int) ([]Match, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("pattern: %w", err)
	}
	dir, err := w.Resolve(rel)
	if err != nil {
		return nil, err
	}
	if max <= 0 || max > 200 {
		max = 50
	}
	const maxFile = 2 << 20
	var out []Match
	skipped := 0
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && w.skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if glob != "" {
			ok, _ := filepath.Match(glob, filepath.Base(p))
			if !ok {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxFile {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			return nil
		}
		relPath, _ := filepath.Rel(w.Root, p)
		for i, line := range splitLines(string(data)) {
			if re.MatchString(line) {
				if len(line) > 300 {
					line = line[:300]
				}
				out = append(out, Match{Path: filepath.ToSlash(relPath), Line: i + 1, Text: strings.TrimSpace(line)})
				if len(out) >= max {
					return io.EOF
				}
			}
		}
		return nil
	})
	if errors.Is(err, io.EOF) {
		err = nil
	}
	_ = skipped
	return out, err
}

// WriteFile replaces or creates one file. parent_dirs creates missing parents.
type WriteFileResult struct {
	Path    string `json:"path"`
	Bytes   int    `json:"bytes"`
	Created bool   `json:"created"`
}

func (w *Workspace) WriteFile(rel, content string, createOnly, parentDirs bool) (WriteFileResult, error) {
	if !w.Policy.Write {
		return WriteFileResult{}, fmt.Errorf("%w: write tools disabled; start the server with --allow-write", ErrDenied)
	}
	full, err := w.Resolve(rel)
	if err != nil {
		return WriteFileResult{}, err
	}
	if fi, err := os.Stat(full); err == nil && fi.IsDir() {
		return WriteFileResult{}, fmt.Errorf("%q is a directory", rel)
	}
	created := false
	if _, err := os.Stat(full); err == nil {
		if createOnly {
			return WriteFileResult{}, fmt.Errorf("%q already exists and create_only was set", rel)
		}
	} else {
		created = true
	}
	if parentDirs {
		dir := filepath.Dir(full)
		if !within(w.Root, dir) {
			return WriteFileResult{}, fmt.Errorf("%w: %q", ErrDenied, rel)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return WriteFileResult{}, err
		}
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return WriteFileResult{}, err
	}
	return WriteFileResult{Path: filepath.ToSlash(rel), Bytes: len(content), Created: created}, nil
}

// Git runs git in the root without a shell and returns trimmed output.
func (w *Workspace) Git(ctx context.Context, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", append([]string{"-C", w.Root, "-c", "core.quotepath=false"}, args...)...)
	cmd.Env = append(cleanEnv(), "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &out, max: 256 << 10}
	cmd.Stderr = &limitedWriter{buf: &errb, max: 16 << 10}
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

// Patch is the dry-run or applied result of a unified diff.
type Patch struct {
	Checked bool   `json:"checked"`
	Applied bool   `json:"applied"`
	Path    string `json:"patch_size"`
	Stat    string `json:"stat"`
}

// ApplyPatch validates with `git apply --check` and only then applies. A patch
// that does not apply cleanly leaves the tree untouched.
func (w *Workspace) ApplyPatch(ctx context.Context, patch string, apply bool) (Patch, error) {
	if len(patch) > MaxPatchBytes {
		return Patch{}, fmt.Errorf("patch too large (limit %d bytes)", MaxPatchBytes)
	}
	if strings.TrimSpace(patch) == "" {
		return Patch{}, errors.New("empty patch")
	}
	if apply && !w.Policy.Write {
		return Patch{}, fmt.Errorf("%w: apply_patch disabled; start the server with --allow-write", ErrDenied)
	}
	file, err := os.CreateTemp("", "cwl-patch-*.diff")
	if err != nil {
		return Patch{}, err
	}
	defer os.Remove(file.Name())
	// A model quotes the patch through JSON, where CRLF can survive. git apply
	// needs LF to match, so normalise before writing it out.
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
	res := Patch{Checked: true, Stat: strings.ReplaceAll(strings.TrimSpace(stat), "\x00", "\t"), Path: fmt.Sprintf("%d bytes", len(patch))}
	if !apply {
		return res, nil
	}
	if _, err := w.Git(ctx, "apply", file.Name()); err != nil {
		return res, err
	}
	res.Applied = true
	return res, nil
}

// CommandResult is a bounded command output plus its exit status.
type CommandResult struct {
	Command    string `json:"command"`
	ExitCode   int    `json:"exit_code"`
	Output     string `json:"output"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
}

// Run executes a command inside the root with a hard timeout and bounded
// output. The whole process tree is owned by codex.Process, so a cancelled
// call (protocol cancellation or timeout) leaves no grandchildren behind.
func (w *Workspace) Run(ctx context.Context, command string, timeout time.Duration) (CommandResult, error) {
	if !w.Policy.Exec {
		return CommandResult{}, fmt.Errorf("%w: run_command disabled; start the server with --allow-exec", ErrDenied)
	}
	if timeout <= 0 || timeout > 10*time.Minute {
		timeout = DefaultTimeout
	}
	exe, args := shellCommand(command)
	if exe == "" {
		return CommandResult{}, errors.New("empty command")
	}
	res := CommandResult{Command: command}
	started := time.Now()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	p, err := codex.Start(cctx, exe, w.Root, args, cleanEnv())
	if err != nil {
		return res, err
	}
	out := &limitedWriter{buf: &bytes.Buffer{}, max: w.MaxOut}
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(out, p.Reader())
		close(done)
	}()
	<-p.Done()
	_ = p.Stop(time.Second)
	<-done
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

func shellCommand(command string) (string, []string) {
	if runtime.GOOS == "windows" {
		shell := os.Getenv("COMSPEC")
		if shell == "" {
			shell = `C:\Windows\System32\cmd.exe`
		}
		return shell, []string{"/d", "/s", "/c", command}
	}
	return "/bin/sh", []string{"-c", command}
}

// cleanEnv passes only what a build needs; tokens and CWL_* state never reach a
// model-proposed child process.
func cleanEnv() []string {
	keep := []string{"PATH", "PATHEXT", "SystemRoot", "SystemDrive", "windir", "COMSPEC",
		"TEMP", "TMP", "HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "PROGRAMFILES",
		"PROGRAMFILES(X86)", "PROGRAMDATA", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE"}
	if runtime.GOOS != "windows" {
		keep = append(keep, "SHELL", "LANG", "LC_ALL", "TZ", "USER")
	}
	out := make([]string, 0, len(keep))
	for _, k := range keep {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// limitedWriter keeps the first and last half of its budget, so a failing build
// still shows its final error lines.
type limitedWriter struct {
	buf       *bytes.Buffer
	max       int
	truncated bool
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.max <= 0 {
		l.max = DefaultMaxOutput
	}
	l.buf.Write(p)
	if l.buf.Len() > l.max {
		l.truncated = true
		b := l.buf.Bytes()
		head := l.max / 2
		tailStart := len(b) - (l.max - head)
		merged := make([]byte, 0, l.max+32)
		merged = append(merged, b[:head]...)
		merged = append(merged, []byte("\n... [output truncated] ...\n")...)
		merged = append(merged, b[tailStart:]...)
		l.buf.Reset()
		l.buf.Write(merged)
	}
	return len(p), nil
}

func (l *limitedWriter) String() string { return l.buf.String() }

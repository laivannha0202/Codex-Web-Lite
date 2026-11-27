// Package mcpserver exposes the coding tool engine over the Model Context
// Protocol. ChatGPT is the model; this process is only the tool side.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/security"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Version is the MCP server version advertised to hosts.
const Version = "0.2.0"

// Options configure one server instance. Root is the only writable tree.
type Options struct {
	Root    string
	Policy  workspace.Policy
	Version string
}

// promptSpec is an MCP prompt the host can offer to the user.
type promptSpec struct {
	name, title, description, template string
}

var prompts = []promptSpec{
	{
		name: "review_workspace", title: "Review the workspace",
		description: "Ask for a read-only review: structure, risks, next steps.",
		template:    "Review this workspace using cwl read-only tools (workspace_status, list_files, read_file, search_files, inspect_symbols, git_status, git_diff). Do not modify anything. Report structure, risks and the three highest-value next steps.",
	},
	{
		name: "fix_failing_tests", title: "Fix failing tests",
		description: "Reproduce a failure, patch minimally, re-run.",
		template:    "Run the project's test command with cwl_run_tests, read the failing output, patch minimally with apply_patch or write_file, then re-run. Show the diff before applying it.",
	},
	{
		name: "commit_summary", title: "Summarize pending change",
		description: "Summarize git_status and git_diff as a commit message.",
		template:    "Read cwl_git_status and cwl_git_diff, then write a commit message: one imperative subject line under 72 characters and a short body naming the affected packages. Do not commit.",
	},
}

// New builds the MCP server with every tool bound to w.
func New(w *workspace.Workspace, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "codex-web-lite", Version: version}, &mcp.ServerOptions{
		Instructions: instructions(w),
	})
	b := &bindings{w: w, started: time.Now(), version: version}
	registerReadTools(s, b)
	registerWriteTools(s, b)
	registerMeta(s, b)
	return s
}

func instructions(w *workspace.Workspace) string {
	policy := "read-only"
	if w.Policy.Write {
		policy = "write enabled"
	}
	if w.Policy.Exec {
		policy += ", command execution enabled"
	}
	return "cwl is a local coding tool server for one workspace: " + w.Root + " (" + policy + "). " +
		"Paths are relative to that root; absolute paths inside it are accepted and anything outside is refused. " +
		"Read before you write: list_files, read_file, search_files, inspect_symbols. " +
		"Prefer inspect_patch with apply=false before apply_patch. Outputs are bounded and redacted. " +
		"Nothing here runs model inference: reasoning happens in this conversation."
}

// bindings carry per-process state into the handlers.
type bindings struct {
	w       *workspace.Workspace
	started time.Time
	version string

	mu    sync.Mutex
	calls int
	last  time.Time
}

func (b *bindings) note() {
	b.mu.Lock()
	b.calls++
	b.last = time.Now()
	b.mu.Unlock()
}

// progress sends a progress notification when the host supplied a token.
func progress(ctx context.Context, req *mcp.CallToolRequest, done, total float64, msg string) {
	if req == nil || req.Params == nil {
		return
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return
	}
	_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
		ProgressToken: token, Progress: done, Total: total, Message: security.Redact(msg),
	})
}

// toolError turns a policy or tool failure into an isError result the model can
// read, instead of a protocol error that hides the reason.
func toolError(err error) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: security.Redact(err.Error())}},
	}, nil, nil
}

func textResult(format string, args ...any) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: security.Redact(fmt.Sprintf(format, args...))}},
	}, nil, nil
}

// structured returns a result whose structured content is v and whose text is
// the same JSON.
func structured(v any) (*mcp.CallToolResult, any, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return toolError(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: security.Redact(string(b))}}}, v, nil
}

func boolPtr(v bool) *bool { return &v }

// ---- read tools ----

type listIn struct {
	Path  string `json:"path,omitempty" jsonschema:"directory to list, relative to the workspace root (default .)"`
	Depth int    `json:"depth,omitempty" jsonschema:"levels below path to walk, 1-6 (default 2)"`
}

type readIn struct {
	Path      string `json:"path" jsonschema:"file path relative to the workspace root"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"first line, 1-based (default 1)"`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"last line, inclusive (default start_line+1999)"`
}

type searchIn struct {
	Pattern string `json:"pattern" jsonschema:"Go regular expression matched per line"`
	Path    string `json:"path,omitempty" jsonschema:"directory to search (default .)"`
	Glob    string `json:"glob,omitempty" jsonschema:"optional file name pattern, e.g. *.go"`
	Max     int    `json:"max,omitempty" jsonschema:"maximum matches (default 50, cap 200)"`
}

type symbolsIn struct {
	Path string `json:"path,omitempty" jsonschema:"directory or file to scan (default .)"`
	Max  int    `json:"max,omitempty" jsonschema:"maximum declarations (default 200)"`
}

type emptyIn struct{}

func registerReadTools(s *mcp.Server, b *bindings) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_files",
		Title:       "List files",
		Description: "List the workspace tree to a bounded depth. Use it when you need to know what exists before reading or editing. Skips .git, node_modules, vendor and build output.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, any, error) {
		b.note()
		entries, err := b.w.List(in.Path, in.Depth)
		if err != nil {
			return toolError(err)
		}
		var sb strings.Builder
		for _, e := range entries {
			if e.Dir {
				sb.WriteString(e.Path + "/\n")
			} else {
				fmt.Fprintf(&sb, "%s (%d B)\n", e.Path, e.Size)
			}
		}
		return textResult("%s", sb.String())
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "read_file",
		Title:       "Read file",
		Description: "Read a UTF-8 text file, whole or a 1-based line window. Use this before editing so a patch matches the real content. Binary files are refused.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, any, error) {
		b.note()
		res, err := b.w.ReadFile(in.Path, in.StartLine, in.EndLine)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", res.Text)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_files",
		Title:       "Search files",
		Description: "Search file contents with a regular expression and return path:line hits. Use it to locate a symbol or string instead of reading whole trees.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
		b.note()
		matches, err := b.w.Search(in.Pattern, in.Path, in.Glob, in.Max)
		if err != nil {
			return toolError(err)
		}
		if len(matches) == 0 {
			return textResult("no matches for %q", in.Pattern)
		}
		var sb strings.Builder
		for _, m := range matches {
			fmt.Fprintf(&sb, "%s:%d: %s\n", m.Path, m.Line, m.Text)
		}
		return textResult("%s", sb.String())
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "inspect_symbols",
		Title:       "Inspect symbols",
		Description: "Outline Go declarations (func, type, const, var, methods) as a lightweight symbol table. Use it instead of reading a large Go file line by line.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in symbolsIn) (*mcp.CallToolResult, any, error) {
		b.note()
		syms, err := inspectSymbols(b.w, in.Path, in.Max)
		if err != nil {
			return toolError(err)
		}
		if len(syms) == 0 {
			return textResult("no Go declarations found")
		}
		var sb strings.Builder
		for _, s := range syms {
			fmt.Fprintf(&sb, "%s:%d: %s\n", s.Path, s.Line, s.Text)
		}
		return textResult("%s", sb.String())
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "workspace_status",
		Title:       "Workspace status",
		Description: "Report the workspace root, enabled policies, bounds and platform of this tool server. Use it first when unsure what the server may do.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		b.note()
		return structured(status(b))
	})
}

// status describes the jail without touching the filesystem tree.
func status(b *bindings) map[string]any {
	return map[string]any{
		"root":        b.w.Root,
		"write":       b.w.Policy.Write,
		"exec":        b.w.Policy.Exec,
		"max_output":  b.w.MaxOut,
		"max_read":    b.w.MaxRead,
		"os":          runtime.GOOS + "/" + runtime.GOARCH,
		"server":      "codex-web-lite " + b.version,
		"uptime_s":    int64(time.Since(b.started).Seconds()),
		"inference":   "none — reasoning happens in the ChatGPT conversation",
		"credentials": "none — no Codex, SIWC or API key is read",
	}
}

// ---- write and exec tools ----

type patchIn struct {
	Patch string `json:"patch" jsonschema:"unified diff in git apply format, paths relative to the workspace root"`
	Apply bool   `json:"apply,omitempty" jsonschema:"false or omitted checks only; true writes the change"`
}

type writeIn struct {
	Path       string `json:"path" jsonschema:"file path relative to the workspace root"`
	Content    string `json:"content" jsonschema:"full file content; this replaces the file"`
	CreateOnly bool   `json:"create_only,omitempty" jsonschema:"refuse when the file already exists"`
	ParentDirs bool   `json:"parent_dirs,omitempty" jsonschema:"create missing parent directories"`
}

type execIn struct {
	Command        string `json:"command,omitempty" jsonschema:"shell command line run in the workspace root; empty selects the detected command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"hard timeout, 1-600 (default 120)"`
}

type gitIn struct {
	Staged bool   `json:"staged,omitempty" jsonschema:"for git_diff: show the staged diff"`
	Path   string `json:"path,omitempty" jsonschema:"for git_diff: limit to one path"`
}

func registerWriteTools(s *mcp.Server, b *bindings) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "apply_patch",
		Title:       "Apply patch",
		Description: "Check a unified diff with `git apply --check` and, when apply=true and writes are enabled, apply it. Use apply=false first to prove the patch fits. Fails closed: nothing is written when the check fails.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: false, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in patchIn) (*mcp.CallToolResult, any, error) {
		b.note()
		progress(ctx, req, 0, 2, "checking patch")
		res, err := b.w.ApplyPatch(ctx, in.Patch, in.Apply)
		if err != nil {
			return toolError(err)
		}
		progress(ctx, req, 2, 2, "patch checked")
		return structured(res)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "write_file",
		Title:       "Write file",
		Description: "Create or replace one file inside the workspace. Use apply_patch for edits to existing files; use this for new files or intentional full rewrites. Needs --allow-write at launch.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, any, error) {
		b.note()
		res, err := b.w.WriteFile(in.Path, in.Content, in.CreateOnly, in.ParentDirs)
		if err != nil {
			return toolError(err)
		}
		return structured(res)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "run_command",
		Title:       "Run command",
		Description: "Run one shell command in the workspace root with a hard timeout, bounded output and full process-tree cleanup. Needs --allow-exec at launch.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: false, OpenWorldHint: boolPtr(true)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in execIn) (*mcp.CallToolResult, any, error) {
		return runTool(ctx, req, b, in)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "run_build",
		Title:       "Build the workspace",
		Description: "Build the project with the toolchain detected in the workspace root (go build, npm run build, cargo build, or make build). Needs --allow-exec.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in execIn) (*mcp.CallToolResult, any, error) {
		return runTool(ctx, req, b, in)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "run_tests",
		Title:       "Run the tests",
		Description: "Run the project's test command (go test, npm test, cargo test, pytest or make test), detected from the workspace root. Needs --allow-exec.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in execIn) (*mcp.CallToolResult, any, error) {
		return runTool(ctx, req, b, in)
	})
}

// runTool executes a command, using the project's detected command when the
// model leaves it empty. An empty command with no detected project fails
// instead of guessing.
func runTool(ctx context.Context, req *mcp.CallToolRequest, b *bindings, in execIn) (*mcp.CallToolResult, any, error) {
	b.note()
	cmd := in.Command
	if cmd == "" {
		cmd = detectCommand(b.w, "test")
		if cmd == "" {
			return toolError(errors.New("no command given and no project file (go.mod, package.json, Cargo.toml, pyproject.toml, Makefile) to detect one from"))
		}
	}
	progress(ctx, req, 0, 1, "running: "+cmd)
	res, err := b.w.Run(ctx, cmd, time.Duration(in.TimeoutSeconds)*time.Second)
	if err != nil {
		return toolError(err)
	}
	return structured(res)
}

// detectCommand finds a project command for root.
func detectCommand(w *workspace.Workspace, kind string) string {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(w.Root, name))
		return err == nil
	}
	switch {
	case has("go.mod"):
		if kind == "test" {
			return "go test ./..."
		}
		return "go build ./..."
	case has("package.json"):
		if kind == "test" {
			return "npm test"
		}
		return "npm run build --if-present"
	case has("Cargo.toml"):
		if kind == "test" {
			return "cargo test"
		}
		return "cargo build"
	case has("pyproject.toml") && kind == "test":
		return "python -m pytest"
	case has("Makefile"):
		return "make " + kind
	}
	return ""
}

// ---- git, instructions and session tools ----

type instructionsIn struct {
	Path string `json:"path,omitempty" jsonschema:"workspace-relative directory holding the instruction files (default .)"`
}

type sessionIn struct {
	Note string `json:"note,omitempty" jsonschema:"free text attached to this status report"`
}

func registerMeta(s *mcp.Server, b *bindings) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "git_status",
		Title:       "Git status",
		Description: "Run `git status --short --branch` in the workspace root. Use it to see what changed before and after your edits.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		b.note()
		out, err := b.w.Status(ctx)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", out)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "git_diff",
		Title:       "Git diff",
		Description: "Show the working-tree or staged diff, optionally limited to one path. Use it to review exactly what changed; it takes no other git arguments.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in gitIn) (*mcp.CallToolResult, any, error) {
		b.note()
		args := []string{"diff", "--no-color"}
		if in.Staged {
			args = append(args, "--cached")
		}
		if in.Path != "" {
			p, err := b.w.Resolve(in.Path)
			if err != nil {
				return toolError(err)
			}
			rel, _ := filepath.Rel(b.w.Root, p)
			args = append(args, "--", filepath.ToSlash(rel))
		}
		out, err := b.w.Git(ctx, args...)
		if err != nil {
			return toolError(err)
		}
		if strings.TrimSpace(out) == "" {
			return textResult("no changes")
		}
		return textResult("%s", out)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "inspect_patch",
		Title:       "Inspect patch",
		Description: "Show a unified diff's per-file change counts and whether it applies cleanly, without writing anything. Use it to review a patch before apply_patch.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in patchIn) (*mcp.CallToolResult, any, error) {
		b.note()
		res, err := b.w.ApplyPatch(ctx, in.Patch, false)
		if err != nil {
			return toolError(err)
		}
		return structured(res)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "read_agents_instructions",
		Title:       "Read agent instructions",
		Description: "Read AGENTS.md, CLAUDE.md and similar instruction files from the workspace so you follow the project's own rules. Use it before making changes.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in instructionsIn) (*mcp.CallToolResult, any, error) {
		b.note()
		out, err := readInstructions(b.w, in.Path)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", out)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "discover_skills",
		Title:       "Discover skills",
		Description: "List skill packages (skills/*/SKILL.md, .claude/skills, .codex/skills) with their names and one-line descriptions.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		b.note()
		skills := discoverSkills(b.w)
		if len(skills) == 0 {
			return textResult("no skill packages found")
		}
		var sb strings.Builder
		for _, s := range skills {
			fmt.Fprintf(&sb, "%s — %s\n", s.Name, s.Description)
		}
		return textResult("%s", sb.String())
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "session_status",
		Title:       "Session status",
		Description: "Report this tool session: root, call count, uptime and the last call time. Use it to confirm the server is alive and what it has done.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in sessionIn) (*mcp.CallToolResult, any, error) {
		b.mu.Lock()
		st := map[string]any{
			"root":      b.w.Root,
			"calls":     b.calls,
			"uptime_s":  int64(time.Since(b.started).Seconds()),
			"last_call": b.last.Format(time.RFC3339),
			"note":      in.Note,
			"transport": "mcp over stdio or Streamable HTTP (see cwl mcp --help)",
		}
		b.mu.Unlock()
		return structured(st)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "context_summary",
		Title:       "Context summary",
		Description: "Summarize the workspace for a fresh conversation: root, git branch, tracked-file count, top-level entries and instruction files. Use it to re-establish context cheaply.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		b.note()
		return structured(summarize(ctx, b))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "cancel_operation",
		Title:       "Cancel operation",
		Description: "Confirm that nothing is left running. Long calls are already ended by the protocol's notifications/cancelled and by their own timeout; this tool is the explicit fallback for hosts that cannot cancel.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		return textResult("no background work is running; every command is bounded by its timeout and dies with its process tree")
	})

	registerResources(s, b)
}

// RunStdio serves the tool engine on stdin/stdout for local MCP clients.
func RunStdio(ctx context.Context, w *workspace.Workspace, version string) error {
	srv := New(w, version)
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := srv.Run(ctx, &mcp.StdioTransport{})
	if err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

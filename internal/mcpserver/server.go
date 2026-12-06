// Package mcpserver exposes the coding tool engine over the Model Context
// Protocol. ChatGPT is the model; this process is only the tool side. It holds
// no credential and calls no inference endpoint.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/security"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Version is the MCP server version advertised to hosts.
const Version = "0.7.0-rc.1"

// promptSpec is an MCP prompt the host can offer to the user.
type promptSpec struct {
	name, title, description, template string
}

var prompts = []promptSpec{
	{
		name: "review_workspace", title: "Review the workspace",
		description: "Ask for a read-only review: structure, risks, next steps.",
		template:    "Review this workspace using the cwl read-only tools (workspace_status, list_files, read_file, search_files, glob_files, inspect_symbols, git_status, git_diff). Do not modify anything. Report structure, risks and the three highest-value next steps.",
	},
	{
		name: "fix_failing_tests", title: "Fix failing tests",
		description: "Reproduce a failure, patch minimally, re-run.",
		template:    "Run the project's test command with run_tests, read the failing output, patch minimally with apply_patch or write_file, then re-run. Show the diff with inspect_patch before applying it.",
	},
	{
		name: "commit_summary", title: "Summarize pending change",
		description: "Summarize git_status and git_diff as a commit message.",
		template:    "Read git_status and git_diff, then write a commit message: one imperative subject line under 72 characters and a short body naming the affected packages. Do not commit.",
	},
}

// New builds the MCP server with every tool bound to w. Each call learns its
// own session identity, so two clients sharing this process share nothing but
// the read-only workspace.
//
// approvals is the local operator gate used for clients that cannot elicit. It
// is required whenever write or exec is enabled: without it, a side effect that
// its client cannot confirm is refused rather than run unattended.
func New(w *workspace.Workspace, version string, approvals *approval.Engine) *mcp.Server {
	return NewTrusted(w, version, approvals, Trust{})
}

// NewTrusted is New with the operator's standing authorization: a trusted
// workspace runs writes and commands allowed by its policy without asking per
// call. The caller sets it only from saved operator consent.
func NewTrusted(w *workspace.Workspace, version string, approvals *approval.Engine, trust Trust) *mcp.Server {
	return NewTaskServer(w, version, approvals, trust)
}

// NewTaskServer is NewTrusted for the harness broker's in-process session: the
// same 19-tool catalog a local MCP client gets, with the operator's policy.
func NewTaskServer(w *workspace.Workspace, version string, approvals *approval.Engine, trust Trust) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "codex-web-lite", Version: version}, &mcp.ServerOptions{
		Instructions: instructionsPolicy(w, approvals != nil, trust.Trusted),
	})
	b := &bindings{w: w, started: time.Now(), version: version, approvals: approvals, trust: trust}
	registerReadTools(s, b)
	registerWriteTools(s, b)
	registerMeta(s, b)
	return s
}

func instructions(w *workspace.Workspace, localApproval bool) string {
	return instructionsPolicy(w, localApproval, false)
}

// instructionsPolicy states the actual policy the session runs under, so the
// model knows whether a side effect will run or must be asked for.
func instructionsPolicy(w *workspace.Workspace, localApproval, trusted bool) string {
	policy := "read-only"
	if w.Policy.Write {
		policy = "write enabled"
	}
	contained, isolated := w.Contained(), w.ReadIsolated()
	if w.Policy.Exec {
		switch {
		case isolated:
			policy += ", command execution enabled inside the operator's Codex sandbox (workspace writable, no network, no read of this install's state or the operator's Codex home)"
		case w.Policy.ExecRequiresIsolation:
			policy += ", command execution is refused on this host: it needs a sandbox that also refuses reads outside the workspace (MXC), and this machine has none"
		case contained:
			policy += ", command execution enabled inside the operator's Codex sandbox (workspace writable, no network; reads elsewhere on the disk are allowed on this host, so a command runs only after a human approves it)"
		default:
			policy += ", command execution enabled, but uncontained on this host: every command needs human approval"
		}
	}

	if trusted {
		policy += "; this is the user's trusted workspace, so allowed writes run without a per-call question"
		if contained {
			policy += " and allowed commands run inside the sandbox"
		}
	}
	if w.Policy.Write || w.Policy.Exec {
		if !trusted {
			policy += "; every write and command needs the user's approval first"
		}
		if localApproval {
			policy += " (if this client cannot ask, the request appears on the cwl terminal and is denied unless a human answers there)"
		}
	}
	return "cwl is a local coding tool server for one workspace: " + w.Root + " (" + policy + "). " +
		"Paths are relative to that root; absolute paths inside it are accepted and anything outside is refused. " +
		"Read before you write: list_files, read_file, search_files, glob_files, inspect_symbols. " +
		"Prefer inspect_patch with apply=false before apply_patch. Credential-like files (.env, *.pem, *.key, .ssh/, id_rsa) are never readable or writable. " +
		"Outputs are bounded and redacted, commands time out after 110 s by default. " +
		"You cannot approve anything yourself: approval is a human action in the client, or on the cwl terminal. " +
		"Nothing here runs model inference: reasoning happens in this conversation."
}

// bindings carry per-process state into the handlers.
type bindings struct {
	w         *workspace.Workspace
	started   time.Time
	version   string
	approvals *approval.Engine
	// trust is the operator's standing authorization for side effects inside
	// the workspace root: the write/exec flags were already consent, so a
	// trusted session runs without a per-call question. It is only ever set by
	// the operator's own policy, never by a tool argument.
	trust Trust
}

// Trust is the operator's standing consent, split by policy: Trusted skips
// every question in the root, while Remembered/Remember let "manual approval"
// ask once per tool and then run the rest of the session on that answer.
type Trust struct {
	Trusted    bool
	Remembered func(tool string) bool
	Remember   func(tool string)
	// LocalApprovalOnly keeps approval decisions outside the MCP client.
	LocalApprovalOnly bool
	// CreateFileTool exposes an explicit create-only operation for hosts with
	// a separate create_file tool contract.
	CreateFileTool bool
	// Contained reports that this host runs a command inside real OS
	// containment. A trusted turn then runs it without asking; without
	// containment a command is unbounded in rights and reach, so it never
	// inherits the standing consent.
	Contained bool
}

// commandTool reports whether a tool runs a program. Without OS containment a
// command never inherits the standing consent: a Windows job object bounds a
// process tree's lifetime and membership, not what that process may read, write
// or reach. With containment (Trust.Contained) the policy applies as written.
func commandTool(tool string) bool {
	switch tool {
	case "run_command", "run_build", "run_tests":
		return true
	}
	return false
}

// approvalKey is the input-request id used for a confirmation. A retry carries
// the answer back under it.
const approvalKey = "approve"

// declined renders a refusal the model can read.
func declined(action string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{
		Text: security.Redact(fmt.Sprintf("%v: %s declined by the operator", workspace.ErrDenied, action)),
	}}}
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
	return toolResult(err)
}

// toolResult is the refusal a handler hands back after deciding the operation
// must not run.
func toolResult(err error) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: security.Redact(err.Error())}},
	}, nil, nil
}

// denied is a refusal that names why consent did not line up.
func denied(why string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{
		Text: security.Redact(fmt.Sprintf("%v: %s", workspace.ErrDenied, why)),
	}}}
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

var readOnly = func() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)}
}

var mutating = func() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: false, OpenWorldHint: boolPtr(false)}
}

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

type globIn struct {
	Pattern string `json:"pattern" jsonschema:"path pattern: * and ? stay inside a component, ** spans directories, e.g. **/*_test.go"`
	Max     int    `json:"max,omitempty" jsonschema:"maximum paths (default 200, cap 2000)"`
}

type symbolsIn struct {
	Path string `json:"path,omitempty" jsonschema:"directory or file to scan (default .)"`
	Max  int    `json:"max,omitempty" jsonschema:"maximum declarations (default 200)"`
}

type emptyIn struct{}

func registerReadTools(s *mcp.Server, b *bindings) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "list_files", Title: "List files",
		Description: "List the workspace tree to a bounded depth. Use it when you need to know what exists before reading or editing. Skips .git, node_modules, vendor and build output.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, any, error) {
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
		if sb.Len() == 0 {
			return textResult("empty directory")
		}
		return textResult("%s", sb.String())
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "read_file", Title: "Read file",
		Description: "Read a UTF-8 text file, whole or a 1-based line window. Use this before editing so a patch matches the real content. Binary and credential files are refused.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, any, error) {
		res, err := b.w.ReadFile(in.Path, in.StartLine, in.EndLine)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", res.Text)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "search_files", Title: "Search files",
		Description: "Search file contents with a regular expression and return path:line hits. Use it to locate a symbol or string instead of reading whole trees.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
		re, err := regexp.Compile(in.Pattern)
		if err != nil {
			return toolError(fmt.Errorf("pattern: %w", err))
		}
		matches, err := b.w.Search(re, in.Path, in.Glob, in.Max)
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
		Name: "glob_files", Title: "Find files by path",
		Description: "List files whose relative path matches a glob pattern (e.g. **/*.go, cmd/**/main.go). Use it to find files by name instead of walking every directory.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in globIn) (*mcp.CallToolResult, any, error) {
		paths, err := b.w.Glob(in.Pattern, in.Max)
		if err != nil {
			return toolError(err)
		}
		if len(paths) == 0 {
			return textResult("no files match %q", in.Pattern)
		}
		return textResult("%s", strings.Join(paths, "\n"))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "inspect_symbols", Title: "Inspect symbols",
		Description: "Outline Go declarations (func, type, const, var, methods) as a lightweight symbol table. Use it instead of reading a large Go file line by line.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in symbolsIn) (*mcp.CallToolResult, any, error) {
		syms, err := b.w.InspectSymbols(in.Path, in.Max)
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
		Name: "workspace_status", Title: "Workspace status",
		Description: "Report the workspace root, enabled policies, bounds and platform of this tool server. Use it first when unsure what the server may do.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		return structured(status(b))
	})
}

// status describes the gate and the jail without touching the filesystem tree.
func status(b *bindings) map[string]any {
	channel := "MCP elicitation only (start cwl from an interactive terminal to also approve there)"
	if b.approvals != nil {
		channel = "MCP elicitation when the client supports it, otherwise the cwl console: a human types y or n"
	}
	return map[string]any{
		"root":              b.w.Root,
		"approval":          channel,
		"write":             b.w.Policy.Write,
		"exec":              b.w.Policy.Exec,
		"max_output":        b.w.MaxOut,
		"max_read":          b.w.MaxRead,
		"command_timeout_s": int64(workspace.DefaultTimeout / time.Second),
		"os":                runtime.GOOS + "/" + runtime.GOARCH,
		"server":            "codex-web-lite " + b.version,
		"uptime_s":          int64(time.Since(b.started).Seconds()),
		"confinement":       confinement(b.w),
		"inference":         "none — reasoning happens in the ChatGPT conversation",
		"credentials":       "none — no Codex credential, account token or API key is read",
	}
}

// confinement states the actual boundary of a command on this host: the
// operator's Codex sandbox with the halves the probe measured, or honestly no OS
// boundary at all.
func confinement(w *workspace.Workspace) string {
	base := "os.Root handle: no escape by symlink, junction or rename; "
	if !w.Policy.Exec {
		return base + "command execution is off, so nothing is executed at all"
	}
	switch {
	case w.Policy.AppContainer != nil:
		return base + "commands execute in a capability-free Windows AppContainer on a disposable workspace copy, with per-command Dashboard approval, a timeout and Job Object cleanup"
	case w.ReadIsolated():
		return base + "commands run inside the operator's Codex sandbox (Windows restricted token or MXC container: workspace and build caches writable, no network, no read outside the workspace and the denied directories), bounded by a job object"
	case w.Contained():
		return base + "commands run inside the operator's Codex sandbox (Windows restricted token: workspace and build caches writable, no network, but reads elsewhere on the disk are allowed on this host), bounded by a job object"
	}
	return base + "a command has no OS containment on this host, so it always needs a human approval and never runs unattended"
}

// sessionLabel names the transport session this call arrived on. Streamable
// HTTP is served stateless, so only stdio or an in-memory client can carry an
// id; both report the transport instead of inventing one.
func (b *bindings) sessionLabel(req *mcp.CallToolRequest) string {
	if req == nil || req.Session == nil {
		return "none"
	}
	if id := req.Session.ID(); id != "" {
		return id
	}
	return "in-process"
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
	Command        string `json:"command,omitempty" jsonschema:"shell command line run in the workspace root; empty selects the detected project command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"hard timeout, 1-115 (default 110)"`
}

type gitIn struct {
	Staged bool   `json:"staged,omitempty" jsonschema:"for git_diff: show the staged diff"`
	Path   string `json:"path,omitempty" jsonschema:"for git_diff: limit to one path"`
}

func registerWriteTools(s *mcp.Server, b *bindings) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "apply_patch", Title: "Apply patch",
		Description: "Check a unified diff with `git apply --check` and, when apply=true and writes are enabled, apply it. Use apply=false first to prove the patch fits. Fails closed: nothing is written when the check fails.",
		Annotations: mutating(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in patchIn) (*mcp.CallToolResult, any, error) {
		progress(ctx, req, 0, 2, "checking patch")
		if in.Apply && b.w.Policy.Write {
			if res, ok := confirm(ctx, req, b, sideEffect{
				tool: "apply_patch", action: "apply this patch",
				target: summaryOf(in.Patch), preview: in.Patch,
				bind: []any{"apply_patch", in.Patch},
			}); !ok {
				return res, nil, nil
			}
		}
		res, err := b.w.ApplyPatch(ctx, in.Patch, in.Apply)
		if err != nil {
			return toolError(err)
		}
		progress(ctx, req, 2, 2, "patch checked")
		return structured(res)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "write_file", Title: "Write file",
		Description: "Create or replace one file inside the workspace. Use apply_patch for edits to existing files; use this for new files or intentional full rewrites. Needs --allow-write at launch and a human approval per call.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, any, error) {
		if !b.w.Policy.Write {
			return toolError(fmt.Errorf("%w: writes are off; restart cwl with --allow-write", workspace.ErrDenied))
		}
		if res, ok := confirm(ctx, req, b, sideEffect{
			tool: "write_file", action: "write this file",
			target: in.Path, preview: previewContent(in.Content),
			bind: []any{"write_file", in.Path, in.Content},
		}); !ok {
			return res, nil, nil
		}
		res, err := b.w.WriteFile(ctx, in.Path, in.Content, in.CreateOnly, in.ParentDirs)
		if err != nil {
			return toolError(err)
		}
		return structured(res)
	})

	execTool := func(name, title, desc string, idempotent bool) {
		mcp.AddTool(s, &mcp.Tool{
			Name: name, Title: title, Description: desc,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: idempotent, OpenWorldHint: boolPtr(true)},
		}, func(ctx context.Context, req *mcp.CallToolRequest, in execIn) (*mcp.CallToolResult, any, error) {
			if !b.w.Policy.Exec {
				return toolError(fmt.Errorf("%w: command execution is off; restart cwl with --allow-exec", workspace.ErrDenied))
			}
			cmd := in.Command
			if cmd == "" {
				cmd = detectCommand(b.w, name)
				if cmd == "" {
					return toolError(errors.New("no command given and no project file (go.mod, package.json, Cargo.toml, pyproject.toml, Makefile) to detect one from"))
				}
			}
			if res, ok := confirm(ctx, req, b, sideEffect{
				tool: name, action: "run this command",
				target: cmd, preview: cmd,
				bind: []any{name, cmd, in.TimeoutSeconds},
			}); !ok {
				return res, nil, nil
			}
			progress(ctx, req, 0, 1, "running: "+cmd)
			res, err := b.w.Run(ctx, cmd, time.Duration(in.TimeoutSeconds)*time.Second)
			if err != nil {
				return toolError(err)
			}
			return structured(res)
		})
	}
	execTool("run_command", "Run command",
		"Run one shell command in the workspace root with a hard timeout, bounded output and full process-tree cleanup. Needs --allow-exec at launch and a human approval per call. This is command execution, not a read-only tool.", false)
	execTool("run_build", "Build the workspace",
		"Build the project with the toolchain detected in the workspace root (go build, npm run build, cargo build, or make build). Needs --allow-exec and a human approval.", true)
	execTool("run_tests", "Run the tests",
		"Run the project's test command (go test, npm test, cargo test, pytest or make test), detected from the workspace root. Needs --allow-exec and a human approval.", true)
}

// previewLimit bounds how much of one operation the approval shows.
const previewLimit = 4000

// previewContent shows what a write will put on disk, truncated once.
func previewContent(content string) string {
	if len(content) > previewLimit {
		return content[:previewLimit] + fmt.Sprintf("\n… (%d more bytes)", len(content)-previewLimit)
	}
	return content
}

// summaryOf names the files a patch touches, for the approval header.
func summaryOf(patch string) string {
	seen := map[string]bool{}
	var files []string
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ b/"):
			line = line[6:]
		case strings.HasPrefix(line, "--- a/"):
			line = line[6:]
		default:
			continue
		}
		if name := strings.TrimSpace(line); name != "" && !seen[name] {
			seen[name] = true
			files = append(files, name)
		}
	}
	if len(files) == 0 {
		return "(patch with no file headers)"
	}
	return strings.Join(files, ", ")
}

// detectCommand finds a project command for the root.
func detectCommand(w *workspace.Workspace, tool string) string {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(w.Root, name))
		return err == nil
	}
	kind := "build"
	if tool == "run_tests" {
		kind = "test"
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

func registerMeta(s *mcp.Server, b *bindings) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "git_status", Title: "Git status",
		Description: "Run `git status --short --branch` in the workspace root. Use it to see what changed before and after your edits.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		out, err := b.w.Status(ctx)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", out)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "git_diff", Title: "Git diff",
		Description: "Show the working-tree or staged diff, optionally limited to one path. Use it to review exactly what changed; it takes no other git arguments.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in gitIn) (*mcp.CallToolResult, any, error) {
		args := []string{"diff", "--no-color"}
		if in.Staged {
			args = append(args, "--cached")
		}
		if in.Path != "" {
			clean, err := b.w.Relative(in.Path)
			if err != nil {
				return toolError(err)
			}
			args = append(args, "--", clean)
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
		Name: "inspect_patch", Title: "Inspect patch",
		Description: "Show a unified diff's per-file change counts and whether it applies cleanly, without writing anything. Use it to review a patch before apply_patch.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in patchIn) (*mcp.CallToolResult, any, error) {
		res, err := b.w.ApplyPatch(ctx, in.Patch, false)
		if err != nil {
			return toolError(err)
		}
		return structured(res)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "read_agents_instructions", Title: "Read agent instructions",
		Description: "Read AGENTS.md, CLAUDE.md and similar instruction files from the workspace so you follow the project's own rules. Use it before making changes.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in instructionsIn) (*mcp.CallToolResult, any, error) {
		out, err := readInstructions(b.w, in.Path)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", out)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "discover_skills", Title: "Discover skills",
		Description: "List skill packages (skills/*/SKILL.md, .claude/skills, .codex/skills) with their names and one-line descriptions.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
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
		Name: "session_status", Title: "Session status",
		Description: "Report this MCP session: id, root, uptime and the transport it arrived on. Use it to confirm which session and workspace you are talking to.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		st := map[string]any{
			"session":   b.sessionLabel(req),
			"root":      b.w.Root,
			"uptime_s":  int64(time.Since(b.started).Seconds()),
			"transport": "mcp over stdio or Streamable HTTP",
		}
		return structured(st)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "context_summary", Title: "Context summary",
		Description: "Summarize the workspace for a fresh conversation: root, git branch, tracked-file count, top-level entries and instruction files. Use it to re-establish context cheaply.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		return structured(summarize(ctx, b))
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "cancel_operation", Title: "Cancel operation",
		Description: "Confirm that nothing is left running. Long calls are already ended by the protocol's notifications/cancelled and by their own timeout; this tool is the explicit fallback for hosts that cannot cancel.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		return textResult("no background work is running; every command is bounded by its timeout and dies with its process tree")
	})

	registerResources(s, b)
}

// RunStdio serves the tool engine on stdin/stdout for local MCP clients. The
// approval console never shares stdin, which carries the protocol.
func RunStdio(ctx context.Context, w *workspace.Workspace, version string, approvals *approval.Engine) error {
	srv := New(w, version, approvals)
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := srv.Run(ctx, &mcp.StdioTransport{})
	if err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

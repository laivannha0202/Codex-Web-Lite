package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// ToolCatalogVersion names the shape of the connector's tool surface. It is
// stable: every tool, its name and its schema change only with this number, so
// the operator installs the ChatGPT connector once and never again per turn.
const ToolCatalogVersion = "1"

// NewConnServer builds the MCP server the ChatGPT connector reaches.
//
// Two things are fixed for the whole process and never per turn:
//   - the endpoint and its bearer, which authenticate this machine, and
//   - the tool catalog below, which is what ChatGPT caches once at install time.
//
// Everything that differs per turn — the task, the workspace, the write/exec
// consent and the answer delivery — is resolved from the secret `turn` argument
// every call carries. A handle is the only way to name a turn, so no argument
// can reach another task, and a task id on its own authorizes nothing.
func NewConnServer(src TurnSource, approvals *approval.Engine, version string, trust Trust) *mcp.Server {
	if version == "" {
		version = Version
	}
	var seq atomic.Int64
	s := mcp.NewServer(&mcp.Implementation{Name: "codex-web-lite", Version: version}, &mcp.ServerOptions{
		Instructions: connectorInstructions,
	})
	// The operator's standing "manual approval" answers belong to the machine,
	// not to one call: a kind answered once here is answered for every turn, so
	// the Web conversation is asked once per tool instead of once per file.
	// A call that carries a handle is stamped with that handle, so every
	// handler reads one resolved turn instead of asking a second time. The
	// catalog lists its tools and nothing else: no tool can invent a turn.
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			ct, ok := req.(*mcp.CallToolRequest)
			if method != "tools/call" || !ok || ct.Params == nil {
				return next(ctx, method, req)
			}
			if handle, _ := argument(ct.Params.Arguments, "turn"); handle != "" {
				ctx = context.WithValue(ctx, turnKey{}, &turnCtx{handle: handle, n: seq.Add(1)})
				if src != nil && ct.Params.Name != "task_deliver" {
					if turn, ok := src.Bind(ctx, handle); ok && turn.Context != nil {
						callCtx, cancel := context.WithCancel(ctx)
						defer cancel()
						stop := context.AfterFunc(turn.Context, cancel)
						defer stop()
						ctx = callCtx
					}
				}
			}
			return next(ctx, method, req)
		}
	})
	registerConnTools(s, src, approvals, trust)
	return s
}

// connectorInstructions is the model-visible contract. It states the one rule
// the whole surface depends on: the handle comes from the turn's own prompt.
const connectorInstructions = "cwl is the local coding tool server for the coding client turn you are answering. " +
	"Every tool takes `turn`: the handle printed in that turn's prompt under `Your turn`. " +
	"Pass it verbatim; it is the only thing that says which project and which consent apply, and it stops working once the answer is delivered. " +
	"Read `task_context` first if the task text is not already in this chat, and end with `task_deliver`. " +
	"Nothing here runs model inference: reasoning happens in this conversation."

// turnKey keys the resolved turn inside a call's context.
type turnKey struct{}

type turnCtx struct {
	handle      string
	n           int64
	trusted     bool
	write       bool
	exec        bool
	recordWrite func()
}

// turnOf returns the turn this call is bound to, or the refusal the model reads.
func turnOf(ctx context.Context) (*turnCtx, *mcp.CallToolResult) {
	t, ok := ctx.Value(turnKey{}).(*turnCtx)
	if !ok || t == nil || t.handle == "" {
		return nil, &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{
			Text: "`turn` is required: pass the handle from this turn's prompt under `Your turn`",
		}}}
	}
	return t, nil
}

// argument reads one string field out of whatever shape Arguments arrived in.
func argument(args any, key string) (string, bool) {
	m, ok := args.(map[string]any)
	if !ok {
		raw, isRaw := args.(json.RawMessage)
		if !isRaw {
			return "", false
		}
		var decoded map[string]any
		if json.Unmarshal(raw, &decoded) != nil {
			return "", false
		}
		m = decoded
	}
	s, ok := m[key].(string)
	return s, ok
}

type turnArgs struct {
	Turn string `json:"turn,omitempty" jsonschema:"the handle from this turn's prompt; the server resolves it to the live turn every call needs"`
}

// live is the one check the task tools need: the handle still names a waiting
// turn. They act on the turn itself, never on its workspace.
func live(ctx context.Context, src TurnSource, handle string) error {
	if src == nil {
		return errors.New("this tool server serves no Codex turn; start `cwl provider` with the harness on")
	}
	if _, ok := src.Bind(ctx, handle); !ok {
		return errors.New("this turn is not live: it finished, expired or was cancelled")
	}
	return nil
}

// ---- the catalog ----

type connListIn struct {
	turnArgs
	Path  string `json:"path,omitempty" jsonschema:"directory to list, relative to the workspace root (default .)"`
	Depth int    `json:"depth,omitempty" jsonschema:"levels below path to walk, 1-6 (default 2)"`
}

type connReadIn struct {
	turnArgs
	Path      string `json:"path" jsonschema:"file path relative to the workspace root"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"first line, 1-based (default 1)"`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"last line, inclusive (default start_line+1999)"`
}

type connSearchIn struct {
	turnArgs
	Pattern string `json:"pattern" jsonschema:"Go regular expression matched per line"`
	Path    string `json:"path,omitempty" jsonschema:"directory to search (default .)"`
	Glob    string `json:"glob,omitempty" jsonschema:"optional file name pattern, e.g. *.go"`
	Max     int    `json:"max,omitempty" jsonschema:"maximum matches (default 50, cap 200)"`
}

type connGlobIn struct {
	turnArgs
	Pattern string `json:"pattern" jsonschema:"path pattern: * and ? stay inside a component, ** spans directories, e.g. **/*_test.go"`
	Max     int    `json:"max,omitempty" jsonschema:"maximum paths (default 200, cap 2000)"`
}

type connSymbolsIn struct {
	turnArgs
	Path string `json:"path,omitempty" jsonschema:"directory or file to scan (default .)"`
	Max  int    `json:"max,omitempty" jsonschema:"maximum declarations (default 200)"`
}

type connPatchIn struct {
	turnArgs
	Patch string `json:"patch" jsonschema:"unified diff in git apply format, paths relative to the workspace root"`
	Apply bool   `json:"apply,omitempty" jsonschema:"false or omitted checks only; true writes the change"`
}

type connCreateIn struct {
	turnArgs
	Path       string `json:"path" jsonschema:"file path relative to the workspace root"`
	Content    string `json:"content" jsonschema:"full file content"`
	ParentDirs bool   `json:"parent_dirs,omitempty" jsonschema:"create missing parent directories"`
}

type connWriteIn struct {
	connCreateIn
	CreateOnly bool `json:"create_only,omitempty" jsonschema:"refuse when the file already exists"`
}

type connExecIn struct {
	turnArgs
	Command        string `json:"command,omitempty" jsonschema:"shell command line run in the workspace root; empty selects the detected project command"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"hard timeout, 1-115 (default 110)"`
}

type connGitIn struct {
	turnArgs
	Staged bool   `json:"staged,omitempty" jsonschema:"for git_diff: show the staged diff"`
	Path   string `json:"path,omitempty" jsonschema:"for git_diff: limit to one path"`
}

type connInstructionsIn struct {
	turnArgs
	Path string `json:"path,omitempty" jsonschema:"workspace-relative directory holding the instruction files (default .)"`
}

type connEmptyIn struct{ turnArgs }

// connDiagIn is empty: connector_status requires no turn.
type connDiagIn struct{}

type connDeliverIn struct {
	turnArgs
	Text string `json:"text" jsonschema:"the complete final answer for the coding client task"`
}

// registerConnTools adds the fixed catalog.
func registerConnTools(s *mcp.Server, src TurnSource, approvals *approval.Engine, trust Trust) {
	// open resolves the call's turn and opens its workspace for this call only.
	// done closes it, so a finished turn never keeps a directory handle alive.
	open := func(ctx context.Context) (*workspace.Workspace, *turnCtx, *mcp.CallToolResult, func()) {
		t, bad := turnOf(ctx)
		if bad != nil {
			return nil, nil, bad, func() {}
		}
		w, turn, err := openTurn(ctx, src, t.handle)
		if err != nil {
			res, _, _ := toolResult(err)
			return nil, nil, res, func() {}
		}
		t.trusted, t.write, t.exec = turn.Trusted, turn.Policy.Write, turn.Policy.Exec
		t.recordWrite = turn.RecordWorkspaceWrite
		return w, t, nil, func() { _ = w.Close() }
	}
	// gate is the operator's consent for one side effect. A trusted turn runs its
	// writes without asking. A command without OS containment always asks,
	// because nothing bounds what it may do; a contained one follows the turn's
	// own policy.
	gate := func(ctx context.Context, req *mcp.CallToolRequest, t *turnCtx, w *workspace.Workspace, e sideEffect) (*mcp.CallToolResult, bool) {
		// The turn's own flags ride on the operator's standing consent, so a
		// remembered "manual approval" answer is honoured for this turn and a
		// trusted root needs no question at all.
		g := trust
		g.Trusted = g.Trusted || t.trusted
		g.Contained = w.Contained()
		turn, ok := src.Bind(ctx, t.handle)
		if !ok || ctx.Err() != nil {
			return denyResult(errors.New("the turn ended before the operation could start"))
		}
		accepted := false
		if turn.ClaimMutation != nil {
			if e.tool == "run_build" || e.tool == "run_tests" {
				e.bind = append(e.bind, turn.WorkspaceRevision)
			}
			finish, ok := turn.ClaimMutation(approval.Digest(e.bind...))
			if !ok {
				return denyResult(errors.New("this operation is already pending or accepted, or the turn's mutation limit was reached"))
			}
			defer func() { finish(accepted) }()
		}
		// An event capability narrows the run: it was minted for one
		// subscriber and one task, so it never widens consent here.
		if res, ok := confirm(ctx, req, &bindings{w: w, approvals: approvals, trust: g}, e); !ok {
			return res, false
		}
		_, ok = src.Bind(ctx, t.handle)
		if !ok || ctx.Err() != nil {
			return denyResult(errors.New("the turn ended before the operation could start"))
		}
		accepted = true
		return nil, true
	}

	mcp.AddTool(s, &mcp.Tool{
		Name: "list_files", Title: "List files",
		Description: "List this turn's workspace tree to a bounded depth. Use it to see what exists before reading or editing.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connListIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		entries, err := w.List(in.Path, in.Depth)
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
		Description: "Read a UTF-8 text file, whole or a 1-based line window. Use it before editing so a patch matches the real content.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connReadIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		res, err := w.ReadFile(in.Path, in.StartLine, in.EndLine)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", res.Text)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "search_files", Title: "Search files",
		Description: "Search file contents with a regular expression and return path:line hits.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connSearchIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		re, err := regexp.Compile(in.Pattern)
		if err != nil {
			return toolError(fmt.Errorf("pattern: %w", err))
		}
		matches, err := w.Search(re, in.Path, in.Glob, in.Max)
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
		Description: "List files whose relative path matches a glob pattern (e.g. **/*.go).",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connGlobIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		paths, err := w.Glob(in.Pattern, in.Max)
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
		Description: "Outline Go declarations (func, type, const, var, methods) as a lightweight symbol table.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connSymbolsIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		syms, err := w.InspectSymbols(in.Path, in.Max)
		if err != nil {
			return toolError(err)
		}
		if len(syms) == 0 {
			return textResult("no Go declarations found")
		}
		var sb strings.Builder
		for _, sym := range syms {
			fmt.Fprintf(&sb, "%s:%d: %s\n", sym.Path, sym.Line, sym.Text)
		}
		return textResult("%s", sb.String())
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "workspace_status", Title: "Workspace status",
		Description: "Report this turn's workspace root, policy, bounds and platform.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connEmptyIn) (*mcp.CallToolResult, any, error) {
		w, t, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		pol := "read-only"
		if t.write {
			pol = "write enabled"
		}
		if t.exec {
			switch {
			case w.Policy.AppContainer != nil:
				pol += ", commands use a temporary AppContainer workspace copy"
			case w.Contained():
				pol += ", command execution enabled inside the operator's Codex sandbox"
			default:
				pol += ", command execution enabled, but uncontained on this host: every command needs a human"
			}
		}
		return structured(map[string]any{
			"root": w.Root, "policy": pol, "write": t.write, "exec": t.exec, "trusted": t.trusted,
			"max_output": w.MaxOut, "max_read": w.MaxRead,
			"command_timeout_s": int64(workspace.DefaultTimeout / time.Second),
			"os":                runtime.GOOS + "/" + runtime.GOARCH,
			"turn_calls":        t.n,
			"confinement":       confinement(w),
			"inference":         "none — reasoning happens in the ChatGPT conversation",
			"credentials":       "none — no Codex credential, account token or API key is read",
		})
	})

	// ---- writes and commands: this turn's policy plus the operator's gate ----

	mcp.AddTool(s, &mcp.Tool{
		Name: "apply_patch", Title: "Apply patch",
		Description: "Check a unified diff with `git apply --check` and, when apply=true and this turn allows writes, apply it. Use apply=false first.",
		Annotations: mutating(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connPatchIn) (*mcp.CallToolResult, any, error) {
		w, t, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		if in.Apply && t.write {
			if res, ok := gate(ctx, req, t, w, sideEffect{
				tool: "apply_patch", action: "apply this patch",
				target: summaryOf(in.Patch), preview: in.Patch,
				bind: []any{t.handle, "apply_patch", in.Patch},
			}); !ok {
				return res, nil, nil
			}
		}
		res, err := w.ApplyPatch(ctx, in.Patch, in.Apply)
		if err != nil {
			return toolError(err)
		}
		if in.Apply && t.recordWrite != nil {
			t.recordWrite()
		}
		return structured(res)
	})

	writeFile := func(ctx context.Context, req *mcp.CallToolRequest, name, action string, in connCreateIn, createOnly bool) (*mcp.CallToolResult, any, error) {
		w, t, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		if !t.write {
			return toolError(fmt.Errorf("%w: writes are off for this turn; the operator enables them on the dashboard's policy page", workspace.ErrDenied))
		}
		if res, ok := gate(ctx, req, t, w, sideEffect{
			tool: name, action: action,
			target: in.Path, preview: previewContent(in.Content),
			bind: []any{t.handle, "write_file", in.Path, in.Content, createOnly, in.ParentDirs},
		}); !ok {
			return res, nil, nil
		}
		res, err := w.WriteFile(ctx, in.Path, in.Content, createOnly, in.ParentDirs)
		if err != nil {
			return toolError(err)
		}
		if t.recordWrite != nil {
			t.recordWrite()
		}
		return structured(res)
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "write_file", Title: "Write file",
		Description: "Create or replace one file inside this turn's workspace. Use apply_patch for edits; use this for new files or full rewrites.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connWriteIn) (*mcp.CallToolResult, any, error) {
		return writeFile(ctx, req, "write_file", "write this file", in.connCreateIn, in.CreateOnly)
	})
	if trust.CreateFileTool {
		mcp.AddTool(s, &mcp.Tool{
			Name: "create_file", Title: "Create file",
			Description: "Create a new file inside this turn's workspace. The operation refuses to replace an existing file.",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)},
		}, func(ctx context.Context, req *mcp.CallToolRequest, in connCreateIn) (*mcp.CallToolResult, any, error) {
			return writeFile(ctx, req, "create_file", "create this file", in, true)
		})
	}

	execTool := func(name, title, desc string, idempotent bool) {
		mcp.AddTool(s, &mcp.Tool{
			Name: name, Title: title, Description: desc,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), IdempotentHint: idempotent, OpenWorldHint: boolPtr(true)},
		}, func(ctx context.Context, req *mcp.CallToolRequest, in connExecIn) (*mcp.CallToolResult, any, error) {
			w, t, bad, done := open(ctx)
			if bad != nil {
				return bad, nil, nil
			}
			defer done()
			if !t.exec {
				return toolError(fmt.Errorf("%w: command execution is off for this turn; the operator enables it on the dashboard's policy page", workspace.ErrDenied))
			}
			cmd := in.Command
			if w.Policy.AppContainer != nil && name != "run_command" {
				if !w.Policy.AppContainer.SupportsGo() {
					return toolError(errors.New("no trusted Go toolchain is configured for this workspace"))
				}
				verb := "build"
				if name == "run_tests" {
					verb = "test"
				}
				expected := "go " + verb + " ./..."
				if cmd != "" && cmd != expected {
					return toolError(errors.New("use the configured Go workspace command for build or test"))
				}
				cmd = expected
			}
			if w.Policy.AppContainer != nil && (strings.TrimSpace(cmd) == "" || len(cmd) > 4096 || strings.ContainsAny(cmd, "\x00\r\n")) {
				return toolError(errors.New("expected one command of at most 4096 bytes"))
			}
			preview := cmd
			if w.Policy.AppContainer != nil {
				seconds := in.TimeoutSeconds
				if seconds < 0 || seconds > int(workspace.MaxTimeout/time.Second) {
					return toolError(errors.New("AppContainer timeout must be between 0 and 115 seconds"))
				}
				if seconds == 0 {
					seconds = int(workspace.DefaultTimeout / time.Second)
				}
				preview = fmt.Sprintf("%s\nAppContainer workspace copy. Timeout: %d seconds.", cmd, seconds)
			}
			if cmd == "" {
				cmd = detectCommand(w, name)
				if cmd == "" {
					return toolError(errors.New("no command given and no project file (go.mod, package.json, Cargo.toml, pyproject.toml, Makefile) to detect one from"))
				}
			}
			if res, ok := gate(ctx, req, t, w, sideEffect{
				tool: name, action: "run this command",
				target: cmd, preview: preview,
				bind: []any{t.handle, name, cmd, in.TimeoutSeconds},
			}); !ok {
				return res, nil, nil
			}
			res, err := w.RunTool(ctx, name, cmd, time.Duration(in.TimeoutSeconds)*time.Second)
			if err != nil {
				return toolError(err)
			}
			return structured(res)
		})
	}
	execTool("run_command", "Run command",
		"Run one shell command in this turn's workspace with a hard timeout and bounded output.", false)
	execTool("run_build", "Build the workspace",
		"Build the project with the toolchain detected in this turn's workspace.", true)
	execTool("run_tests", "Run the tests",
		"Run this turn's project test command, detected from the workspace root.", true)

	// ---- git and context ----

	mcp.AddTool(s, &mcp.Tool{
		Name: "git_status", Title: "Git status",
		Description: "Run `git status --short --branch` in this turn's workspace.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connEmptyIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		out, err := w.Status(ctx)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", out)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "git_diff", Title: "Git diff",
		Description: "Show the working-tree or staged diff, optionally limited to one path.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connGitIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		args := []string{"diff", "--no-color"}
		if in.Staged {
			args = append(args, "--cached")
		}
		if in.Path != "" {
			clean, err := w.Relative(in.Path)
			if err != nil {
				return toolError(err)
			}
			args = append(args, "--", clean)
		}
		out, err := w.Git(ctx, args...)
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
		Description: "Show a unified diff's per-file change counts and whether it applies cleanly, without writing anything.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connPatchIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		res, err := w.ApplyPatch(ctx, in.Patch, false)
		if err != nil {
			return toolError(err)
		}
		return structured(res)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "read_agents_instructions", Title: "Read agent instructions",
		Description: "Read AGENTS.md, CLAUDE.md and similar instruction files from this turn's workspace.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connInstructionsIn) (*mcp.CallToolResult, any, error) {
		w, _, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		out, err := readInstructions(w, in.Path)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", out)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "session_status", Title: "Session status",
		Description: "Report this turn: the workspace root, its policy and how many calls the turn has made.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connEmptyIn) (*mcp.CallToolResult, any, error) {
		w, t, bad, done := open(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		defer done()
		return structured(map[string]any{
			"turn": t.handle[:8] + "…", "root": w.Root,
			"write": t.write, "exec": t.exec, "trusted": t.trusted,
			"turn_calls": t.n, "catalog": ToolCatalogVersion,
		})
	})

	// ---- connector diagnostic: no active turn required ----

	mcp.AddTool(s, &mcp.Tool{
		Name: "connector_status", Title: "Connector status",
		Description: "Read-only diagnostic: which connector this is, its tool catalog version and surface, and approval policy. Needs no active Codex turn and exposes no secret, credential, workspace content or task.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connDiagIn) (*mcp.CallToolResult, any, error) {
		return structured(map[string]any{
			"server": "codex-web-lite", "version": Version,
			"catalog":         ToolCatalogVersion,
			"turn_required":   "connector_status needs none; workspace and task tools require a live turn",
			"approval_source": approvalSource(approvals, trust),
			"containment":     "workspace-confined; whether command reads are also confined is measured per host and reported by workspace_status.confinement",
			"inference":       "none", "credentials": "none",
		})
	})

	// ---- the turn itself ----

	mcp.AddTool(s, &mcp.Tool{
		Name: "task_context", Title: "Read this turn",
		Description: "Return this turn's request, transcript, and tool results. Use it to read the task.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connEmptyIn) (*mcp.CallToolResult, any, error) {
		t, bad := turnOf(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		if err := live(ctx, src, t.handle); err != nil {
			return toolError(err)
		}
		text, err := src.TaskPrompt(t.handle)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", text)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "task_deliver", Title: "Deliver the final answer",
		Description: "Deliver the complete final answer to the coding client and end the turn. Call once per turn.",
		Annotations: mutating(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in connDeliverIn) (*mcp.CallToolResult, any, error) {
		t, bad := turnOf(ctx)
		if bad != nil {
			return bad, nil, nil
		}
		if strings.TrimSpace(in.Text) == "" {
			return toolResult(errors.New("task_deliver needs the final answer in `text`; nothing was delivered"))
		}
		if src == nil {
			return toolResult(errors.New("this tool server serves no coding turn"))
		}
		if err := src.Deliver(ctx, t.handle, in.Text); err != nil {
			return toolError(err)
		}
		return textResult("Final answer accepted by the bridge. This turn has ended.")
	})
}

// approvalSource names where a remaining approval comes from, so nothing is a
// hidden redundant confirmation.
func approvalSource(approvals *approval.Engine, trust Trust) string {
	switch {
	case trust.LocalApprovalOnly && approvals != nil:
		return "per-turn workspace policy: standing consent for trusted autonomous turns; local Dashboard for manual approval"
	case trust.LocalApprovalOnly:
		return "local Dashboard approval unavailable; mutations are off"
	case trust.Trusted:
		return "operator standing consent (autonomous policy): no per-call CWL question; mandatory host confirmations still apply"
	case approvals == nil:
		return "no CWL approval engine; a side effect without host confirmation is refused"
	case trust.Remembered != nil:
		return "CWL manual approval: host confirmation or one operator answer per tool kind"
	default:
		return "CWL per-call approval plus mandatory host confirmations"
	}
}

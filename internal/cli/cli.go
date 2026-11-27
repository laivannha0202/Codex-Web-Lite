// Package cli implements the cwl command surface: help, doctor, login, account,
// models, chat, run, sessions, resume, usage, uninstall.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/laivannha0202/codex-web-lite/internal/codex"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/diagnostics"
	"github.com/laivannha0202/codex-web-lite/internal/security"
	"github.com/laivannha0202/codex-web-lite/internal/session"
)

// Version is the reported application version.
const Version = "0.2.0"

// Env is the process environment the CLI reads. Tests inject a fake.
type Env struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// NonInteractive disables every prompt; approvals fail closed.
	NonInteractive bool
	// Signals delivers one interrupt per Ctrl+C/SIGTERM. The turn in progress is
	// cancelled through native turn/interrupt; a second signal exits the process.
	Signals <-chan os.Signal
}

// Run dispatches argv. It returns a process exit code.
func Run(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stdout, usage)
		return 2
	}
	cmd, rest := args[0], args[1:]
	var err error
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(env.Stdout, usage)
		return 0
	case "version", "--version":
		fmt.Fprintf(env.Stdout, "cwl %s\n", Version)
		return 0
	case "mcp":
		err = cmdMCP(ctx, env, rest)
	case "mcp-probe":
		err = cmdMCPProbe(ctx, env, rest)
	case "doctor":
		err = cmdDoctor(ctx, env, rest)
	case "login":
		err = cmdLogin(ctx, env, rest)
	case "logout":
		err = cmdLogout(ctx, env, rest)
	case "account":
		err = cmdAccount(ctx, env, rest)
	case "models":
		err = cmdModels(ctx, env, rest)
	case "chat":
		err = cmdChat(ctx, env, rest)
	case "run":
		err = cmdRun(ctx, env, rest)
	case "sessions":
		err = cmdSessions(ctx, env, rest)
	case "resume":
		err = cmdResume(ctx, env, rest)
	case "usage":
		err = cmdUsage(ctx, env, rest)
	case "uninstall":
		err = cmdUninstall(ctx, env, rest)
	default:
		fmt.Fprintf(env.Stderr, "cwl: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err != nil {
		var exit exitError
		if errors.As(err, &exit) {
			return exit.code
		}
		fmt.Fprintf(env.Stderr, "cwl: %s error: %s\n", diagnostics.Categorize(err), security.Redact(err.Error()))
		return 1
	}
	return 0
}

// exitError carries an explicit exit status (used by run to report a failed
// turn truthfully).
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

const usage = `cwl — local MCP coding tool server for ChatGPT

Usage: cwl <command> [flags]

  mcp [--root DIR] [--transport stdio|http] [--addr HOST:PORT] [--path /mcp]
      [--allow-write] [--allow-exec]
                         Serve the coding tools over MCP (the primary mode)
  mcp-probe [--root DIR]
                         List the advertised MCP tools and their hints (offline)

Legacy (codex-native, off by default in the MCP product):
  doctor --live          Same, plus an explicit live diagnostic note
  login [--profile ID] [--mode chatgpt-plan|openai-api]
                         Official Sign in with ChatGPT, or explicit API-key mode
  logout [--profile ID] [--yes]
                         Revoke the renewable session and clear local tokens
  account status         Redacted active account, mode, grant and expiry
  account switch         Choose a saved account or add another
  account list           List saved registrations
  models                 Account-aware model catalog (uses the active token)
  chat [--cwd DIR] [--model SLUG] [--effort E] [--sandbox MODE]
                         Interactive native session
  run  [--cwd DIR] [--model SLUG] [--effort E] [--sandbox MODE] -- PROMPT
                         One native task; approvals fail closed
  sessions               Local thread index
  resume <local-id>      Continue a stored native thread
  usage [--open]         Print the ChatGPT usage URL; --open launches a browser
  uninstall [--yes]      Remove only cwl-owned private state

Environment:
  CWL_HOME      override the private state directory
  CWL_MCP_TOKEN bearer token for 'mcp --transport http' (else generated once)

Legacy environment (codex-native only):
  CWL_CODEX     path to the official Codex executable
  CWL_OPENAI_API_KEY   API key for --mode openai-api

Approval policies: --approval untrusted|on-request|never (default on-request)
Sandbox modes:     --sandbox read-only|workspace-write|danger-full-access
                   (default workspace-write)
`

// appCtx is the resolved per-command context: paths, state, profile, binary.
type appCtx struct {
	Paths   config.Paths
	State   config.State
	Profile *config.Profile
	HostID  string
	Codex   codex.Info
}

// resolve loads private state and the active profile. A missing profile is only
// an error when the caller needs one.
func resolve(needProfile bool) (*appCtx, error) {
	paths, err := config.Resolve()
	if err != nil {
		return nil, err
	}
	rt := &appCtx{Paths: paths}
	if rt.State, err = config.LoadState(paths); err != nil {
		return nil, err
	}
	if rt.State.Mode == "" {
		rt.State.Mode = config.ModeChatGPTPlan
	}
	rt.HostID, err = hostID(paths)
	if err != nil {
		return nil, err
	}
	if rt.State.ActiveProfile != "" {
		prof, perr := config.LoadProfile(paths, rt.State.ActiveProfile)
		if perr == nil {
			rt.Profile = &prof
		} else if needProfile {
			return nil, perr
		}
	}
	if needProfile && rt.Profile == nil {
		return nil, errors.New("no active account: run `cwl login`")
	}
	return rt, nil
}

// providerConfig builds the per-process Codex provider configuration for the
// selected mode. Nothing global is written.
func (rt *appCtx) providerConfig(env Env) (codex.Config, error) {
	cfg := codex.Config{Mode: rt.State.Mode}
	switch rt.State.Mode {
	case config.ModeOpenAIAPI:
		key := os.Getenv(codex.EnvAPIKey)
		if key == "" {
			return cfg, fmt.Errorf("openai-api mode needs %s set explicitly (separate API billing)", codex.EnvAPIKey)
		}
		cfg.APIKey = key
		cfg.Mode = config.ModeOpenAIAPI
	case config.ModeChatGPTPlan:
		if rt.Profile == nil {
			return cfg, errors.New("no active account: run `cwl login`")
		}
		if !rt.Profile.HasPlanScope() {
			return cfg, fmt.Errorf("account grant lacks chatgpt.tokens.use.direct: re-run `cwl login` and allow ChatGPT plan usage")
		}
		if err := rt.ensureToken(context.Background()); err != nil {
			return cfg, err
		}
		cfg.AccessToken = rt.Profile.AccessToken
		cfg.Mode = config.ModeChatGPTPlan
	default:
		// An unknown persisted mode must fail closed: guessing could bill the
		// wrong account.
		return cfg, fmt.Errorf("config: unknown provider mode %q (re-run `cwl login`)", rt.State.Mode)
	}
	return cfg, nil
}

// ensureToken refreshes the access token when it is near expiry. Rotation is
// serialized by the state lock so two processes never race the refresh token.
func (rt *appCtx) ensureToken(ctx context.Context) error {
	if rt.Profile == nil || rt.Profile.RefreshToken == "" {
		return nil
	}
	if !expiringSoon(rt.Profile.AccessExpiry, 120) {
		return nil
	}
	unlock, err := config.Lock(rt.Paths)
	if err != nil {
		return err
	}
	defer unlock()
	// Re-read under the lock: another process may have refreshed already.
	prof, err := config.LoadProfile(rt.Paths, rt.Profile.ID)
	if err != nil {
		return err
	}
	if !expiringSoon(prof.AccessExpiry, 120) {
		rt.Profile = &prof
		return nil
	}
	if err := refreshProfile(ctx, rt.Paths, &prof); err != nil {
		return err
	}
	rt.Profile = &prof
	return nil
}

func expiringSoon(unix int64, window int64) bool {
	if unix == 0 {
		return false
	}
	return unix-nowUnix() < window
}

// codexDefaults are the safe defaults the CLI applies when flags are omitted.
const (
	defaultApproval = "on-request"
	defaultSandbox  = "workspace-write"
)

// canonicalCwd resolves and validates a workspace directory.
func canonicalCwd(raw string) (string, error) {
	if raw == "" {
		raw = "."
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("cwd %q: %w", raw, err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("cwd %q: %w", raw, err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("cwd %q is not a directory", raw)
	}
	return abs, nil
}

// signalContext cancels on SIGINT/SIGTERM. A second signal exits immediately.
func signalContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	return ctx, cancel
}

// flagValue pulls `--name value` from args, returning the rest.
func flagValue(args []string, name string) (string, []string, bool) {
	out := make([]string, 0, len(args))
	val, found := "", false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i:]...)
			break
		}
		if a == "--"+name && i+1 < len(args) {
			val, found = args[i+1], true
			i++
			continue
		}
		if strings.HasPrefix(a, "--"+name+"=") {
			val, found = strings.TrimPrefix(a, "--"+name+"="), true
			continue
		}
		out = append(out, a)
	}
	return val, out, found
}

// flagBool reports whether a boolean flag is present.
func flagBool(args []string, name string) (bool, []string) {
	out := make([]string, 0, len(args))
	found := false
	for _, a := range args {
		if a == "--"+name {
			found = true
			continue
		}
		out = append(out, a)
	}
	return found, out
}

// sessionEngine is the subset of session.Client the CLI drives, so tests can
// substitute a fake without an app-server process.
type sessionEngine interface {
	ThreadID() string
	StartThread(ctx context.Context, ts session.ThreadStart) (string, error)
	ResumeThread(ctx context.Context, threadID string) error
	StartTurn(ctx context.Context, text string, opts session.Options) (*session.Turn, error)
	Interrupt(ctx context.Context, turnID string) error
	ForceEnd(turn *session.Turn, status, reason string) bool
	Models(ctx context.Context) ([]session.Model, error)
	Close() error
	StderrTail() string
}

package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/auth"
	"github.com/laivannha0202/codex-web-lite/internal/codex"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/session"
)

func nowUnix() int64 { return time.Now().Unix() }

func hostID(paths config.Paths) (string, error) { return auth.HostID(paths.Host) }

// refreshProfile refreshes and persists one registration. The caller holds the
// state lock.
func refreshProfile(ctx context.Context, paths config.Paths, prof *config.Profile) error {
	if err := auth.Refresh(ctx, prof); err != nil {
		return err
	}
	return config.SaveProfile(paths, *prof)
}

// openBrowser opens a URL in the system browser. Only a URL the user could have
// typed is ever passed; no shell is involved.
func openBrowser(url string) error {
	// Windows hands the URL to the shell in-process: no child argv carries it,
	// so the id_token_hint a reauthorization URL contains never appears in
	// another process list. Other platforms pass it as an argument, which is
	// only readable by the same user (see docs/SECURITY.md).
	if runtime.GOOS == "windows" {
		return shellOpen(url)
	}
	name := "open"
	if runtime.GOOS != "darwin" {
		name = "xdg-open"
	}
	cmd := exec.Command(name, url)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	return cmd.Process.Release()
}

// openInBrowser is the browser-launch operation. It is a package variable so
// tests inject a fake: no offline test may start a real browser.
var openInBrowser = openBrowser

// term is the single owner of terminal input. One goroutine reads lines and
// hands them to whoever holds the prompt lock, so a prompt can be abandoned on
// cancellation without losing the reader or stealing the next line.
type term struct {
	lines chan string
	out   io.Writer
	err   io.Writer
	mu    sync.Mutex
}

func newTerm(env Env) *term {
	t := &term{lines: make(chan string, 16), out: env.Stdout, err: env.Stderr}
	go func() {
		defer close(t.lines)
		in := bufio.NewReaderSize(env.Stdin, 64<<10)
		for {
			line, err := in.ReadString('\n')
			if line != "" {
				t.lines <- strings.TrimRight(line, "\r\n")
			}
			if err != nil {
				return
			}
		}
	}()
	return t
}

// ask prints a prompt and returns one line. ok is false on EOF or cancellation;
// a line read by an abandoned prompt is kept for the next caller.
func (t *term) ask(ctx context.Context, prompt string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if ctx.Err() != nil {
		return "", false
	}
	fmt.Fprint(t.out, prompt)
	select {
	case line, ok := <-t.lines:
		return line, ok
	case <-ctx.Done():
		return "", false
	}
}

// print writes to stdout under the prompt lock.
func (t *term) print(s string) {
	t.mu.Lock()
	fmt.Fprint(t.out, s)
	t.mu.Unlock()
}

// note writes a diagnostic line to stderr.
func (t *term) note(s string) {
	t.mu.Lock()
	fmt.Fprint(t.err, s)
	t.mu.Unlock()
}

// approver implements session.Approver on the terminal. Non-interactive mode
// declines everything: it never grants a permission it cannot ask about.
type approver struct {
	t   *term
	non bool
}

// ApproveCommand renders the exact command, cwd and scope, then waits for the
// decision. Cancellation declines, which is the fail-closed answer.
func (a *approver) ApproveCommand(ctx context.Context, req session.CommandApproval) string {
	if a.non {
		a.t.note("\n[approval required] command declined (non-interactive run)\n  " +
			firstLine(req.Command) + "\n")
		return "decline"
	}
	var b strings.Builder
	b.WriteString("\n── approval: run command ──\n")
	if req.Network != nil && len(req.Network) > 0 && string(req.Network) != "null" {
		b.WriteString("  network: requested for this command\n")
	}
	if req.Kind != "" && req.Kind != "command" {
		fmt.Fprintf(&b, "  kind: %s\n", req.Kind)
	}
	fmt.Fprintf(&b, "  cwd: %s\n  cmd: %s\n", req.Cwd, req.Command)
	if req.Reason != "" {
		fmt.Fprintf(&b, "  why: %s\n", req.Reason)
	}
	b.WriteString("  [y] accept  [a] accept for session  [n] decline  [c] cancel turn\n> ")
	line, ok := a.ask(ctx, b.String())
	if !ok {
		return "cancel"
	}
	return decision(line)
}

// ApproveFileChange asks about proposed edits.
func (a *approver) ApproveFileChange(ctx context.Context, req session.FileChangeApproval) string {
	if a.non {
		a.t.note("\n[approval required] file change declined (non-interactive run)\n")
		return "decline"
	}
	var b strings.Builder
	b.WriteString("\n── approval: apply file changes ──\n")
	if req.Reason != "" {
		fmt.Fprintf(&b, "  why: %s\n", req.Reason)
	}
	if req.GrantRoot != "" {
		fmt.Fprintf(&b, "  wants write access to: %s\n", req.GrantRoot)
	}
	b.WriteString("  [y] accept  [a] accept for session  [n] decline  [c] cancel turn\n> ")
	line, ok := a.ask(ctx, b.String())
	if !ok {
		return "cancel"
	}
	return decision(line)
}

func decision(line string) string {
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return "accept"
	case "a", "all":
		return "acceptForSession"
	case "c", "cancel":
		return "cancel"
	default:
		return "decline"
	}
}

func (a *approver) ask(ctx context.Context, prompt string) (string, bool) {
	return a.t.ask(ctx, prompt)
}

// RequestUserInput relays the agent's question. Empty answers are returned in
// non-interactive mode rather than inventing a choice.
func (a *approver) RequestUserInput(ctx context.Context, req session.UserInputRequest) (map[string][]string, error) {
	if a.non {
		return nil, errNonInteractive
	}
	answers := make(map[string][]string, len(req.Questions))
	for _, q := range req.Questions {
		var b strings.Builder
		fmt.Fprintf(&b, "\n── question: %s ──\n  %s\n", q.Header, q.Quest)
		for i, opt := range q.Options {
			fmt.Fprintf(&b, "  %d) %s", i+1, opt.Label)
			if opt.Description != "" {
				fmt.Fprintf(&b, " — %s", opt.Description)
			}
			b.WriteString("\n")
		}
		b.WriteString("> ")
		line, ok := a.ask(ctx, b.String())
		if !ok {
			return nil, errNonInteractive
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if n, conv := atoi(line); conv && n >= 1 && n <= len(q.Options) {
			answers[q.ID] = []string{q.Options[n-1].Label}
			continue
		}
		answers[q.ID] = []string{line}
	}
	return answers, nil
}

var errNonInteractive = fmt.Errorf("user input is required but the run is non-interactive")

func atoi(s string) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, len(s) > 0
}

func firstLine(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
	if len(s) > 200 {
		return s[:200] + " …"
	}
	return s
}

// tokens refreshes the active registration when app-server asks (401 recovery).
type tokens struct {
	paths config.Paths
	prof  *config.Profile
}

// RefreshTokens rotates the refresh token under the state lock and rejects a
// response that belongs to a different account than the one the server was
// using, so a rotation race cannot silently move the session elsewhere.
func (t *tokens) RefreshTokens(ctx context.Context, previousAccountID string) (string, string, string, error) {
	unlock, err := config.Lock(t.paths)
	if err != nil {
		return "", "", "", err
	}
	defer unlock()
	prof, err := config.LoadProfile(t.paths, t.prof.ID)
	if err != nil {
		return "", "", "", err
	}
	if previousAccountID != "" && prof.AccountID != "" && prof.AccountID != previousAccountID {
		return "", "", "", fmt.Errorf("auth: server asked for account %s but the active account is %s; refusing to cross accounts",
			previousAccountID, prof.AccountID)
	}
	if err := refreshProfile(ctx, t.paths, &prof); err != nil {
		return "", "", "", err
	}
	if previousAccountID != "" && prof.AccountID != previousAccountID {
		return "", "", "", fmt.Errorf("auth: refreshed token belongs to a different account; sign in again")
	}
	*t.prof = prof
	return prof.AccessToken, prof.AccountID, prof.PlanType, nil
}

// engineFactory builds a live session engine. Tests replace it.
var engineFactory func(ctx context.Context, exe string, cfg codex.Config, cwd string, ap session.Approver, tr session.TokenRefresher) (sessionEngine, error) = func(ctx context.Context, exe string, cfg codex.Config, cwd string, ap session.Approver, tr session.TokenRefresher) (sessionEngine, error) {
	return session.Open(ctx, exe, cfg, cwd, ap, tr)
}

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
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open browser: %w", err)
	}
	return cmd.Process.Release()
}

// term is the shared terminal: one buffered reader, serialized prompts.
type term struct {
	in     *bufio.Reader
	out    io.Writer
	err    io.Writer
	mu     sync.Mutex
	closed bool
}

func newTerm(env Env) *term {
	return &term{in: bufio.NewReaderSize(env.Stdin, 64<<10), out: env.Stdout, err: env.Stderr}
}

// ask prints a prompt and reads one line. EOF returns ok=false.
func (t *term) ask(prompt string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	fmt.Fprint(t.out, prompt)
	line, err := t.in.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	return strings.TrimRight(line, "\r\n"), true
}

// print writes a line to stdout under the prompt lock.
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

// ApproveCommand renders the exact command, cwd and scope, then waits.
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
	fmt.Fprintf(&b, "  cwd: %s\n  cmd: %s\n", req.Cwd, req.Command)
	if req.Reason != "" {
		fmt.Fprintf(&b, "  why: %s\n", req.Reason)
	}
	b.WriteString("  [y] accept  [a] accept for session  [n] decline  [c] cancel turn\n> ")
	a.t.mu.Lock()
	fmt.Fprint(a.t.out, b.String())
	line, ok := readAnswer(a.t.in)
	a.t.mu.Unlock()
	if !ok {
		return "decline"
	}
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

// ApproveFileChange asks about proposed edits.
func (a *approver) ApproveFileChange(ctx context.Context, req session.FileChangeApproval) string {
	if a.non {
		a.t.note("\n[approval required] file change declined (non-interactive run)\n")
		return "decline"
	}
	a.t.mu.Lock()
	fmt.Fprint(a.t.out, "\n── approval: apply file changes ──\n")
	if req.Reason != "" {
		fmt.Fprintf(a.t.out, "  why: %s\n", req.Reason)
	}
	if req.GrantRoot != "" {
		fmt.Fprintf(a.t.out, "  wants write access to: %s\n", req.GrantRoot)
	}
	fmt.Fprint(a.t.out, "  [y] accept  [a] accept for session  [n] decline  [c] cancel turn\n> ")
	line, ok := readAnswer(a.t.in)
	a.t.mu.Unlock()
	if !ok {
		return "decline"
	}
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

// RequestUserInput relays the agent's question. Empty answers are returned in
// non-interactive mode rather than inventing a choice.
func (a *approver) RequestUserInput(ctx context.Context, req session.UserInputRequest) (map[string][]string, error) {
	if a.non {
		return nil, errNonInteractive
	}
	answers := make(map[string][]string, len(req.Questions))
	for _, q := range req.Questions {
		a.t.mu.Lock()
		fmt.Fprintf(a.t.out, "\n── question: %s ──\n  %s\n", q.Header, q.Quest)
		for i, opt := range q.Options {
			fmt.Fprintf(a.t.out, "  %d) %s", i+1, opt.Label)
			if opt.Description != "" {
				fmt.Fprintf(a.t.out, " — %s", opt.Description)
			}
			fmt.Fprint(a.t.out, "\n")
		}
		fmt.Fprint(a.t.out, "> ")
		line, ok := readAnswer(a.t.in)
		a.t.mu.Unlock()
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

func readAnswer(r *bufio.Reader) (string, bool) {
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return "", false
	}
	return line, true
}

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
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

// tokens refreshes the active registration when app-server asks (401 recovery).
type tokens struct {
	paths config.Paths
	prof  *config.Profile
}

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
	if err := refreshProfile(ctx, t.paths, &prof); err != nil {
		return "", "", "", err
	}
	*t.prof = prof
	return prof.AccessToken, prof.AccountID, prof.PlanType, nil
}

// engineFactory builds a live session engine. Tests replace it.
var engineFactory func(ctx context.Context, exe string, cfg codex.Config, cwd string, ap session.Approver, tr session.TokenRefresher) (sessionEngine, error) = func(ctx context.Context, exe string, cfg codex.Config, cwd string, ap session.Approver, tr session.TokenRefresher) (sessionEngine, error) {
	return session.Open(ctx, exe, cfg, cwd, ap, tr)
}

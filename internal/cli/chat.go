package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/codex"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/security"
	"github.com/laivannha0202/codex-web-lite/internal/session"
)

// chatFlags are shared by chat, run and resume.
type chatFlags struct {
	cwd      string
	model    string
	effort   string
	sandbox  string
	approval string
}

func parseChatFlags(args []string) (chatFlags, []string, error) {
	var f chatFlags
	var ok bool
	f.cwd, args, _ = flagValue(args, "cwd")
	f.model, args, _ = flagValue(args, "model")
	f.effort, args, _ = flagValue(args, "effort")
	f.sandbox, args, ok = flagValue(args, "sandbox")
	if !ok {
		f.sandbox = defaultSandbox
	}
	f.approval, args, ok = flagValue(args, "approval")
	if !ok {
		f.approval = defaultApproval
	}
	switch f.sandbox {
	case "read-only", "workspace-write", "danger-full-access":
	case "":
		f.sandbox = defaultSandbox
	default:
		return f, args, fmt.Errorf("unknown --sandbox %q", f.sandbox)
	}
	switch f.approval {
	case "untrusted", "on-request", "never":
	default:
		return f, args, fmt.Errorf("unknown --approval %q", f.approval)
	}
	if f.effort != "" {
		switch f.effort {
		case "minimal", "low", "medium", "high", "xhigh":
		default:
			return f, args, fmt.Errorf("unknown --effort %q", f.effort)
		}
	}
	return f, args, nil
}

// startEngine resolves everything needed to run native turns.
func startEngine(ctx context.Context, env Env, f chatFlags) (*appCtx, sessionEngine, *approver, error) {
	rt, err := resolve(true)
	if err != nil {
		return nil, nil, nil, err
	}
	cwd, err := canonicalCwd(f.cwd)
	if err != nil {
		return nil, nil, nil, err
	}
	info, err := codex.Discover()
	if err != nil {
		return nil, nil, nil, err
	}
	cfg, err := rt.providerConfig(env)
	if err != nil {
		return nil, nil, nil, err
	}
	ap := &approver{t: newTerm(env), non: env.NonInteractive}
	var tr session.TokenRefresher
	if rt.Profile != nil && cfg.Mode == config.ModeChatGPTPlan {
		tr = &tokens{paths: rt.Paths, prof: rt.Profile}
	}
	eng, err := engineFactory(ctx, info.Path, cfg, cwd, ap, tr)
	if err != nil {
		return nil, nil, nil, err
	}
	return rt, eng, ap, nil
}

// printHeading states what the run uses and what it may cost.
func printHeading(env Env, rt *appCtx, f chatFlags, cwd string) {
	mode := rt.State.Mode
	who := "API key (separate billing)"
	if mode == config.ModeChatGPTPlan && rt.Profile != nil {
		who = "ChatGPT plan " + rt.Profile.Email
	}
	fmt.Fprintf(env.Stdout, "cwl %s — %s · %s · approval %s · %s\n", Version, mode, who, f.approval, cwd)
}

func cmdRun(ctx context.Context, env Env, args []string) error {
	f, rest, err := parseChatFlags(args)
	if err != nil {
		return err
	}
	prompt := ""
	if i := indexOf(rest, "--"); i >= 0 {
		prompt = strings.Join(rest[i+1:], " ")
		rest = rest[:i]
	} else {
		prompt = strings.Join(rest, " ")
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return errors.New("run: missing prompt (usage: cwl run --cwd DIR -- \"your task\")")
	}
	cwd, err := canonicalCwd(f.cwd)
	if err != nil {
		return err
	}
	// Non-interactive runs must not grant approvals; a needed decision ends the
	// run with an explicit approval-required result.
	env.NonInteractive = env.NonInteractive || !isTTY(env)
	rt, eng, _, err := startEngine(ctx, env, f)
	if err != nil {
		return err
	}
	defer eng.Close()
	printHeading(env, rt, f, cwd)

	model := f.model
	if model == "" {
		model = rt.State.Model
	}
	thread, err := eng.StartThread(ctx, session.ThreadStart{
		Model:          model,
		Cwd:            cwd,
		ApprovalPolicy: f.approval,
		Sandbox:        f.sandbox,
	})
	if err != nil {
		return err
	}
	if err := recordSession(rt.Paths, config.Session{
		LocalID:   newLocalID(),
		ThreadID:  thread,
		ProfileID: profileIDOrEmpty(rt),
		Provider:  rt.State.Mode,
		Model:     model,
		Cwd:       cwd,
		CreatedAt: nowRFC3339(),
		UpdatedAt: nowRFC3339(),
		Status:    "running",
	}); err != nil {
		fmt.Fprintf(env.Stderr, "note: session index not written: %v\n", err)
	}

	status, err := runTurn(ctx, env, eng, prompt, f, model, func(localID, turnID, st string) {
		updateSession(rt.Paths, localID, turnID, st)
	})
	if err != nil {
		return err
	}
	switch status {
	case "completed":
		return nil
	case "interrupted":
		return exitError{code: 130}
	default:
		return exitError{code: 1}
	}
}

// runTurn streams one turn to the terminal and returns the terminal status.
func runTurn(ctx context.Context, env Env, eng sessionEngine, prompt string, f chatFlags, model string, onDone func(localID, turnID, status string)) (string, error) {
	turn, err := eng.StartTurn(ctx, prompt, session.Options{Model: model, Effort: f.effort})
	if err != nil {
		return "", err
	}
	status := renderTurn(ctx, env, eng, turn)
	if onDone != nil {
		onDone("", turn.ID, status)
	}
	return status, nil
}

// renderTurn consumes the event stream. Streaming text goes straight to stdout;
// tool activity is summarized on one line each so the transcript stays readable.
func renderTurn(ctx context.Context, env Env, eng sessionEngine, turn *session.Turn) string {
	var (
		atLineStart   = true
		reasoningOpen bool
		cmdOutputOpen bool
		interrupted   bool
		turnStatus    = "failed"
		failure       string
	)
	stdout := env.Stdout
	finishLine := func() {
		if !atLineStart {
			fmt.Fprint(stdout, "\n")
			atLineStart = true
		}
	}
	for ev := range turn.Events {
		switch ev.Kind {
		case session.EventText:
			if reasoningOpen {
				fmt.Fprint(stdout, "\n")
				reasoningOpen = false
				atLineStart = true
			}
			if cmdOutputOpen {
				fmt.Fprint(stdout, "\n")
				cmdOutputOpen = false
				atLineStart = true
			}
			fmt.Fprint(stdout, ev.Text)
			atLineStart = strings.HasSuffix(ev.Text, "\n")
		case session.EventReasoning:
			if atLineStart {
				fmt.Fprint(stdout, "\x1b[2m· ")
			}
			fmt.Fprint(stdout, strings.ReplaceAll(ev.Text, "\n", "\n· "))
			reasoningOpen = true
			atLineStart = true
		case session.EventOutput:
			if atLineStart {
				fmt.Fprint(stdout, "\x1b[2m│ ")
			}
			fmt.Fprint(stdout, ev.Text)
			cmdOutputOpen = true
			atLineStart = strings.HasSuffix(ev.Text, "\n")
		case session.EventItemStarted:
			finishLine()
			reasoningOpen = false
			cmdOutputOpen = false
			renderItemStarted(env, ev.Item)
		case session.EventItemDone:
			finishLine()
			reasoningOpen = false
			cmdOutputOpen = false
			renderItemDone(env, eng, ev.Item)
		case session.EventServerError:
			fmt.Fprintf(env.Stderr, "\n! server: %s\n", security.Redact(ev.Text))
			failure = ev.Text
		case session.EventWarning:
			fmt.Fprintf(env.Stderr, "\n? %s\n", ev.Text)
		case session.EventTurnDone:
			finishLine()
			turnStatus = ev.Status
			if ev.TurnErr != "" {
				failure = ev.TurnErr
			}
		}
		if interrupted {
			break
		}
	}
	if interrupted && turnStatus == "inProgress" {
		turnStatus = "interrupted"
	}
	if failure != "" {
		fmt.Fprintf(env.Stderr, "\nturn %s: %s\n", turnStatus, security.Redact(failure))
	}
	return turnStatus
}

func renderItemStarted(env Env, it session.Item) {
	switch it.Type {
	case "commandExecution":
		fmt.Fprintf(env.Stdout, "\x1b[2m$ %s\x1b[0m  (%s)\n", firstLine(it.Command), it.Cwd)
	case "fileChange":
		for _, c := range it.Changes {
			fmt.Fprintf(env.Stdout, "\x1b[2m✎ %s %s\x1b[0m\n", c.Kind, c.Path)
		}
	case "webSearch":
		fmt.Fprintf(env.Stdout, "\x1b[2m⌕ %s\x1b[0m\n", it.Text)
	case "mcpToolCall", "dynamicToolCall":
		fmt.Fprintf(env.Stdout, "\x1b[2m⚙ %s/%s\x1b[0m\n", it.Server, it.Tool)
	case "collabAgentToolCall":
		fmt.Fprintf(env.Stdout, "\x1b[2m⤷ agent %s %s\x1b[0m\n", it.Tool, it.Text)
	case "contextCompaction":
		fmt.Fprintf(env.Stdout, "\x1b[2m⋯ context compaction\x1b[0m\n")
	case "enteredReviewMode":
		fmt.Fprintf(env.Stdout, "\x1b[2m⟲ review mode\x1b[0m\n")
	case "plan":
		// Plan text arrives via deltas/items; nothing to add here.
	}
}

func renderItemDone(env Env, eng sessionEngine, it session.Item) {
	switch it.Type {
	case "commandExecution":
		exit := "?"
		if it.Exit != nil {
			exit = fmt.Sprint(*it.Exit)
		}
		fmt.Fprintf(env.Stdout, "\x1b[2m  %s (exit %s)\x1b[0m\n", it.Status, exit)
	case "fileChange":
		fmt.Fprintf(env.Stdout, "\x1b[2m  files %s\x1b[0m\n", it.Status)
	case "mcpToolCall", "dynamicToolCall":
		fmt.Fprintf(env.Stdout, "\x1b[2m  %s %s\x1b[0m\n", it.Tool, it.Status)
	case "imageView":
		fmt.Fprintf(env.Stdout, "\x1b[2m  image %s\x1b[0m\n", it.Text)
	}
	_ = eng
}

func cmdChat(ctx context.Context, env Env, args []string) error {
	f, rest, err := parseChatFlags(args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("chat: unexpected argument %q (start chats with no prompt)", rest[0])
	}
	cwd, err := canonicalCwd(f.cwd)
	if err != nil {
		return err
	}
	rt, eng, _, err := startEngine(ctx, env, f)
	if err != nil {
		return err
	}
	defer eng.Close()
	printHeading(env, rt, f, cwd)
	fmt.Fprintln(env.Stdout, "type a task; /exit ends the session; Ctrl+C interrupts the active turn.")

	model := f.model
	if model == "" {
		model = rt.State.Model
	}
	thread, err := eng.StartThread(ctx, session.ThreadStart{
		Model:          model,
		Cwd:            cwd,
		ApprovalPolicy: f.approval,
		Sandbox:        f.sandbox,
	})
	if err != nil {
		return err
	}
	localID := newLocalID()
	if err := recordSession(rt.Paths, config.Session{
		LocalID:   localID,
		ThreadID:  thread,
		ProfileID: profileIDOrEmpty(rt),
		Provider:  rt.State.Mode,
		Model:     model,
		Cwd:       cwd,
		CreatedAt: nowRFC3339(),
		UpdatedAt: nowRFC3339(),
		Status:    "active",
	}); err != nil {
		fmt.Fprintf(env.Stderr, "note: session index not written: %v\n", err)
	}
	fmt.Fprintf(env.Stdout, "thread %s (local %s)\n", thread, localID)

	t := newTerm(env)
	for {
		prompt, ok := t.ask("\n› ")
		if !ok {
			return nil
		}
		prompt = strings.TrimSpace(prompt)
		if prompt == "" {
			continue
		}
		if prompt == "/exit" || prompt == "/quit" {
			return nil
		}
		if prompt == "/help" {
			fmt.Fprintln(env.Stdout, "commands: /exit  /help  (Ctrl+C interrupts the active turn)")
			continue
		}
		status, err := runTurn(ctx, env, eng, prompt, f, model, nil)
		if err != nil {
			return err
		}
		updateSession(rt.Paths, localID, "", status)
		if status != "completed" {
			fmt.Fprintf(env.Stderr, "(turn %s)\n", status)
		}
	}
}

func cmdResume(ctx context.Context, env Env, args []string) error {
	if len(args) == 0 {
		return errors.New("resume: missing local session id (see `cwl sessions`)")
	}
	localID := args[0]
	f, rest, err := parseChatFlags(args[1:])
	if err != nil {
		return err
	}
	var initial string
	if i := indexOf(rest, "--"); i >= 0 {
		initial = strings.Join(rest[i+1:], " ")
	}
	rt, err := resolve(true)
	if err != nil {
		return err
	}
	var target *config.Session
	for i := range rt.State.Sessions {
		if rt.State.Sessions[i].LocalID == localID {
			target = &rt.State.Sessions[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("resume: unknown local session %q", localID)
	}
	if target.ProfileID != "" && target.ProfileID != profileIDOrEmpty(rt) {
		return fmt.Errorf("resume: session belongs to account %s, active account is %s; switch accounts first",
			target.ProfileID, profileIDOrEmpty(rt))
	}
	if target.Provider != "" && target.Provider != rt.State.Mode {
		return fmt.Errorf("resume: session was created in provider mode %s, active mode is %s; refusing to cross providers",
			target.Provider, rt.State.Mode)
	}
	if f.cwd == "" {
		f.cwd = target.Cwd
	}
	cwd, err := canonicalCwd(f.cwd)
	if err != nil {
		return err
	}
	rt2, eng, _, err := startEngine(ctx, env, chatFlagsFrom(f, cwd))
	if err != nil {
		return err
	}
	defer eng.Close()
	printHeading(env, rt2, f, cwd)
	if err := eng.ResumeThread(ctx, target.ThreadID); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "resumed thread %s\n", target.ThreadID)

	model := f.model
	if model == "" {
		model = target.Model
	}
	if initial = strings.TrimSpace(initial); initial != "" {
		status, err := runTurn(ctx, env, eng, initial, f, model, nil)
		if err != nil {
			return err
		}
		updateSession(rt.Paths, localID, "", status)
		if status != "completed" {
			return exitError{code: 1}
		}
		return nil
	}

	t := newTerm(env)
	for {
		prompt, ok := t.ask("\n› ")
		if !ok {
			return nil
		}
		prompt = strings.TrimSpace(prompt)
		if prompt == "" {
			continue
		}
		if prompt == "/exit" || prompt == "/quit" {
			return nil
		}
		status, err := runTurn(ctx, env, eng, prompt, f, model, nil)
		if err != nil {
			return err
		}
		updateSession(rt.Paths, localID, "", status)
	}
}

func chatFlagsFrom(f chatFlags, cwd string) chatFlags {
	f.cwd = cwd
	return f
}

// ---- session index ----

func newLocalID() string {
	return fmt.Sprintf("s%s", strings.ToLower(randHex(6)))
}

func recordSession(paths config.Paths, s config.Session) error {
	unlock, err := config.Lock(paths)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := config.LoadState(paths)
	if err != nil {
		return err
	}
	st.Sessions = append(st.Sessions, s)
	// Bounded retention: newest 200 entries.
	const keep = 200
	if len(st.Sessions) > keep {
		st.Sessions = st.Sessions[len(st.Sessions)-keep:]
	}
	return config.SaveState(paths, st)
}

// updateSession records the terminal status of the newest session for the given
// local id (or the most recent running one when localID is empty).
func updateSession(paths config.Paths, localID, turnID, status string) {
	unlock, err := config.Lock(paths)
	if err != nil {
		return
	}
	defer unlock()
	st, err := config.LoadState(paths)
	if err != nil {
		return
	}
	idx := -1
	for i := len(st.Sessions) - 1; i >= 0; i-- {
		if localID != "" && st.Sessions[i].LocalID == localID {
			idx = i
			break
		}
		if localID == "" && st.Sessions[i].Status == "running" {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	st.Sessions[idx].Status = status
	st.Sessions[idx].UpdatedAt = nowRFC3339()
	if turnID != "" {
		st.Sessions[idx].TurnID = turnID
	}
	_ = config.SaveState(paths, st)
}

func profileIDOrEmpty(rt *appCtx) string {
	if rt.Profile == nil {
		return ""
	}
	return rt.Profile.ID
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

func indexOf(ss []string, want string) int {
	for i := range ss {
		if ss[i] == want {
			return i
		}
	}
	return -1
}

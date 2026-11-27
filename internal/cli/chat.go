package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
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

// Bounded lifecycle around one turn.
const (
	turnStartTimeout = 60 * time.Second
	interruptTimeout = 5 * time.Second
	interruptWait    = 10 * time.Second
)

// exitInterrupted is returned when the user interrupts; shells treat 130 as
// "terminated by Ctrl+C".
const exitInterrupted = 130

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
	rt, err := resolve(false)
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
	}
	if len(rest) > 0 {
		return fmt.Errorf("run: unexpected argument %q (put the task after --)", rest[0])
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
	localID := newLocalID()
	recordErr := recordSession(rt.Paths, config.Session{
		LocalID:   localID,
		PID:       os.Getpid(),
		ThreadID:  thread,
		ProfileID: profileIDOrEmpty(rt),
		Provider:  rt.State.Mode,
		Model:     model,
		Cwd:       cwd,
		CreatedAt: nowRFC3339(),
		UpdatedAt: nowRFC3339(),
		Status:    "running",
	})
	if recordErr != nil {
		fmt.Fprintf(env.Stderr, "warning: session index not written: %s\n", soc(recordErr))
	}

	switch status := runTurn(env, eng, rt.Paths, localID, prompt, f, model); status {
	case "completed":
		return nil
	case "interrupted":
		return exitError{code: exitInterrupted}
	default:
		return exitError{code: 1}
	}
}

// soc keeps error text free of control sequences before display.
func soc(err error) string { return security.Sanitize(err.Error()) }

// runTurn streams one turn and records its authoritative terminal status. It is
// the only place that starts turns, so exactly one turn is live at a time.
func runTurn(env Env, eng sessionEngine, paths config.Paths, localID, prompt string, f chatFlags, model string) string {
	turnCtx, cancelTurn := cancelOnSignal(env.Signals)
	defer cancelTurn()

	startCtx, cancelStart := context.WithTimeout(context.Background(), turnStartTimeout)
	defer cancelStart()
	turn, err := eng.StartTurn(startCtx, prompt, session.Options{Model: model, Effort: f.effort})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl: turn start failed: %s\n", soc(err))
		_ = updateSession(paths, localID, "", "failed")
		return "failed"
	}

	stopWatch := watchInterrupt(turnCtx, turn, eng)
	status := renderTurn(env, turn)
	stopWatch()

	if err := updateSession(paths, localID, turn.TurnID(), status); err != nil {
		fmt.Fprintf(env.Stderr, "warning: session status not saved: %s\n", soc(err))
	}
	return status
}

// cancelOnSignal cancels the returned context on the next interrupt signal.
// Signals are consumed per turn, so one Ctrl+C cancels exactly one turn.
func cancelOnSignal(sig <-chan os.Signal) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	if sig == nil {
		return ctx, cancel
	}
	go func() {
		select {
		case <-sig:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// watchInterrupt performs the native interrupt on cancellation, waits for the
// authoritative terminal status, and force-ends the turn if it never arrives.
func watchInterrupt(ctx context.Context, turn *session.Turn, eng sessionEngine) func() {
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
		case <-stop:
			return
		}
		waitCtx, cancelWait := context.WithTimeout(context.Background(), interruptWait)
		id, ok := turn.WaitID(waitCtx, interruptTimeout)
		cancelWait()
		if ok {
			ictx, icancel := context.WithTimeout(context.Background(), interruptTimeout)
			if err := eng.Interrupt(ictx, id); err != nil {
				fmt.Fprintf(os.Stderr, "cwl: interrupt: %v\n", err)
			}
			icancel()
		}
		select {
		case <-turn.Done():
		case <-time.After(interruptWait):
			eng.ForceEnd(turn, "interrupted", "forced shutdown: app-server did not confirm the interrupt")
		}
	}()
	return func() { close(stop) }
}

// renderTurn consumes the event stream. Streaming text goes straight to stdout;
// tool activity is summarized on one line each so the transcript stays readable.
// Untrusted server text is stripped of terminal control sequences.
func renderTurn(env Env, turn *session.Turn) string {
	var (
		atLineStart   = true
		reasoningOpen bool
		cmdOutputOpen bool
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
			text := security.Sanitize(ev.Text)
			if reasoningOpen || cmdOutputOpen {
				fmt.Fprint(stdout, "\n")
				reasoningOpen, cmdOutputOpen = false, false
				atLineStart = true
			}
			fmt.Fprint(stdout, text)
			atLineStart = strings.HasSuffix(text, "\n")
		case session.EventReasoning:
			text := security.Sanitize(ev.Text)
			if atLineStart {
				fmt.Fprint(stdout, "\x1b[2m· ")
			}
			fmt.Fprint(stdout, strings.ReplaceAll(text, "\n", "\n· "))
			reasoningOpen = true
			atLineStart = true
		case session.EventOutput:
			text := security.Sanitize(ev.Text)
			if atLineStart {
				fmt.Fprint(stdout, "\x1b[2m│ ")
			}
			fmt.Fprint(stdout, text)
			cmdOutputOpen = true
			atLineStart = strings.HasSuffix(text, "\n")
		case session.EventItemStarted:
			finishLine()
			reasoningOpen, cmdOutputOpen = false, false
			renderItemStarted(env, ev.Item)
		case session.EventItemDone:
			finishLine()
			reasoningOpen, cmdOutputOpen = false, false
			renderItemDone(env, ev.Item)
		case session.EventServerError:
			fmt.Fprintf(env.Stderr, "\n! server: %s\n", security.Sanitize(ev.Text))
			failure = ev.Text
		case session.EventWarning:
			fmt.Fprintf(env.Stderr, "\n? %s\n", security.Sanitize(ev.Text))
		case session.EventTurnDone:
			finishLine()
			turnStatus = ev.Status
			if ev.TurnErr != "" {
				failure = ev.TurnErr
			}
		}
	}
	if failure != "" {
		fmt.Fprintf(env.Stderr, "\nturn %s: %s\n", turnStatus, security.Sanitize(failure))
	}
	return turnStatus
}

func renderItemStarted(env Env, it session.Item) {
	switch it.Type {
	case "commandExecution":
		fmt.Fprintf(env.Stdout, "\x1b[2m$ %s\x1b[0m  (%s)\n", security.Sanitize(firstLine(it.Command)), security.Sanitize(it.Cwd))
	case "fileChange":
		for _, c := range it.Changes {
			fmt.Fprintf(env.Stdout, "\x1b[2m✎ %s %s\x1b[0m\n", security.Sanitize(c.Kind), security.Sanitize(c.Path))
		}
	case "webSearch":
		fmt.Fprintf(env.Stdout, "\x1b[2m⌕ %s\x1b[0m\n", security.Sanitize(it.Text))
	case "mcpToolCall", "dynamicToolCall":
		fmt.Fprintf(env.Stdout, "\x1b[2m⚙ %s/%s\x1b[0m\n", security.Sanitize(it.Server), security.Sanitize(it.Tool))
	case "collabAgentToolCall":
		fmt.Fprintf(env.Stdout, "\x1b[2m⤷ agent %s %s\x1b[0m\n", security.Sanitize(it.Tool), security.Sanitize(it.Text))
	case "contextCompaction":
		fmt.Fprintf(env.Stdout, "\x1b[2m⋯ context compaction\x1b[0m\n")
	case "enteredReviewMode":
		fmt.Fprintf(env.Stdout, "\x1b[2m⟲ review mode\x1b[0m\n")
	case "plan":
		// Plan text arrives via deltas/items; nothing to add here.
	}
}

func renderItemDone(env Env, it session.Item) {
	switch it.Type {
	case "commandExecution":
		exit := "?"
		if it.Exit != nil {
			exit = fmt.Sprint(*it.Exit)
		}
		fmt.Fprintf(env.Stdout, "\x1b[2m  %s (exit %s)\x1b[0m\n", security.Sanitize(it.Status), exit)
	case "fileChange":
		fmt.Fprintf(env.Stdout, "\x1b[2m  files %s\x1b[0m\n", security.Sanitize(it.Status))
	case "mcpToolCall", "dynamicToolCall":
		fmt.Fprintf(env.Stdout, "\x1b[2m  %s %s\x1b[0m\n", security.Sanitize(it.Tool), security.Sanitize(it.Status))
	case "imageView":
		fmt.Fprintf(env.Stdout, "\x1b[2m  image %s\x1b[0m\n", security.Sanitize(it.Text))
	}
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
	t := newTerm(env)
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
		PID:       os.Getpid(),
		ThreadID:  thread,
		ProfileID: profileIDOrEmpty(rt),
		Provider:  rt.State.Mode,
		Model:     model,
		Cwd:       cwd,
		CreatedAt: nowRFC3339(),
		UpdatedAt: nowRFC3339(),
		Status:    "active",
	}); err != nil {
		fmt.Fprintf(env.Stderr, "warning: session index not written: %s\n", soc(err))
	}
	fmt.Fprintf(env.Stdout, "thread %s (local %s)\n", security.Sanitize(thread), localID)

	return chatLoop(ctx, env, rt, eng, t, f, model, localID)
}

// chatLoop is the shared read-turn-read loop for chat and resume.
func chatLoop(ctx context.Context, env Env, rt *appCtx, eng sessionEngine, t *term, f chatFlags, model, localID string) error {
	for {
		promptCtx, cancelPrompt := cancelOnSignal(env.Signals)
		prompt, ok := t.ask(promptCtx, "\n› ")
		interrupted := promptCtx.Err() != nil
		cancelPrompt()
		if !ok {
			if interrupted {
				return exitError{code: exitInterrupted}
			}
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
		if status := runTurn(env, eng, rt.Paths, localID, prompt, f, model); status != "completed" {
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
		rest = rest[:i]
	}
	if len(rest) > 0 {
		return fmt.Errorf("resume: unexpected argument %q", rest[0])
	}
	rt, err := resolve(false)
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
	if target.ProfileID != "" && rt.Profile == nil {
		return fmt.Errorf("resume: session belongs to account %s but no account is signed in; run `cwl login`", target.ProfileID)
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
	fmt.Fprintf(env.Stdout, "resumed thread %s\n", security.Sanitize(target.ThreadID))

	model := f.model
	if model == "" {
		model = target.Model
	}
	if initial = strings.TrimSpace(initial); initial != "" {
		switch status := runTurn(env, eng, rt.Paths, localID, initial, f, model); status {
		case "completed":
			return nil
		case "interrupted":
			return exitError{code: exitInterrupted}
		default:
			return exitError{code: 1}
		}
	}
	return chatLoop(ctx, env, rt, eng, newTerm(env), f, model, localID)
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

// updateSession records the terminal status of the session with this exact local
// id. It never falls back to an arbitrary running session, so parallel CLI
// processes cannot overwrite each other's state.
func updateSession(paths config.Paths, localID, turnID, status string) error {
	if localID == "" {
		return errors.New("updateSession: empty local session id")
	}
	unlock, err := config.Lock(paths)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := config.LoadState(paths)
	if err != nil {
		return err
	}
	for i := range st.Sessions {
		if st.Sessions[i].LocalID != localID {
			continue
		}
		st.Sessions[i].Status = status
		st.Sessions[i].TurnStatus = status
		st.Sessions[i].UpdatedAt = nowRFC3339()
		if turnID != "" {
			st.Sessions[i].TurnID = turnID
		}
		return config.SaveState(paths, st)
	}
	return fmt.Errorf("updateSession: no session %q in the index", localID)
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

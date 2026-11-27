package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/auth"
	"github.com/laivannha0202/codex-web-lite/internal/codex"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/diagnostics"
	"github.com/laivannha0202/codex-web-lite/internal/security"
	"github.com/laivannha0202/codex-web-lite/internal/session"
)

func cmdDoctor(ctx context.Context, env Env, args []string) error {
	live, _ := flagBool(args, "live")
	paths, err := config.Resolve()
	if err != nil {
		return err
	}
	rep := diagnostics.Doctor(ctx, paths, live)
	width := 0
	for _, c := range rep.Checks {
		if len(c.Name) > width {
			width = len(c.Name)
		}
	}
	for _, c := range rep.Checks {
		fmt.Fprintf(env.Stdout, "%-*s  %-4s  %s\n", width, c.Name, c.Status, c.Detail)
	}
	if live {
		fmt.Fprintln(env.Stdout, "\nlive: not executed — a live request consumes account allowance and needs explicit consent.")
	}
	if rep.Failed() {
		return exitError{code: 1}
	}
	return nil
}

func cmdLogin(ctx context.Context, env Env, args []string) error {
	_ = env
	mode, args, _ := flagValue(args, "mode")
	profileID, args, _ := flagValue(args, "profile")
	if mode == "" {
		mode = config.ModeChatGPTPlan
	}
	if mode != config.ModeChatGPTPlan && mode != config.ModeOpenAIAPI {
		return fmt.Errorf("unknown --mode %q (chatgpt-plan|openai-api)", mode)
	}
	rt, err := resolve(false)
	if err != nil {
		return err
	}

	if mode == config.ModeOpenAIAPI {
		if os.Getenv(codex.EnvAPIKey) == "" {
			return fmt.Errorf("openai-api mode is separate billing: set %s first, then re-run", codex.EnvAPIKey)
		}
		rt.State.Mode = config.ModeOpenAIAPI
		if err := config.SaveState(rt.Paths, rt.State); err != nil {
			return err
		}
		fmt.Fprintln(env.Stdout, "mode: openai-api (separate API billing; no ChatGPT plan usage)")
		return nil
	}

	var existing *config.Profile
	if profileID != "" {
		prof, perr := config.LoadProfile(rt.Paths, profileID)
		if perr != nil {
			return perr
		}
		existing = &prof
	}

	flow, err := auth.NewFlow()
	if err != nil {
		return err
	}
	t := newTerm(env)
	fmt.Fprintln(env.Stdout, "Sign in with ChatGPT — the browser will ask you to choose an account and allow")
	fmt.Fprintln(env.Stdout, "ChatGPT plan usage for \""+auth.AppTitle+"\". This may use your plan allowance.")
	// A reauthorization URL carries id_token_hint, which is a credential: it
	// goes to the browser and the authorization endpoint only, never to the
	// terminal. A fresh registration URL has no secret and is printed so the
	// operator can open it by hand.
	hideURL := existing != nil && existing.IDToken != ""
	res, err := flow.Login(ctx, rt.HostID, existing, auth.Hooks{
		Waiting: func(redirectURI string) {
			fmt.Fprintf(env.Stdout, "callback: %s\n", redirectURI)
		},
		BrowserURL: func(u string) error {
			if hideURL {
				fmt.Fprintln(env.Stdout, "opening your browser (the sign-in link contains an account hint and is not printed).")
			} else {
				fmt.Fprintln(env.Stdout, "opening your browser; if it does not open, visit the URL printed below.")
				fmt.Fprintln(env.Stdout, "authorize: "+security.RedactURL(u))
			}
			if err := openInBrowser(u); err != nil {
				fmt.Fprintf(env.Stderr, "note: %v\n", err)
				if hideURL {
					fmt.Fprintln(env.Stderr, "open the sign-in link from the browser prompt, or sign out and sign in again.")
				}
			}
			_ = t
			return nil
		},
	})
	if err != nil {
		return err
	}
	prof := res.Profile
	if existing != nil {
		prof.ID = existing.ID
	} else {
		prof.ID = profileLabel(prof)
	}
	if err := config.SaveProfile(rt.Paths, *prof); err != nil {
		return err
	}
	rt.State.ActiveProfile = prof.ID
	rt.State.Mode = config.ModeChatGPTPlan
	if err := config.SaveState(rt.Paths, rt.State); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "\nsigned in: %s (plan: %s, client: %s)\n", prof.Email, planLabel(prof.PlanType), prof.ClientID)
	if !prof.HasPlanScope() {
		fmt.Fprintln(env.Stderr, "warning: grant is missing chatgpt.tokens.use.direct — plan inference is disabled.")
		fmt.Fprintln(env.Stderr, "         re-run `cwl login` and allow ChatGPT plan usage, or use `--mode openai-api`.")
	} else {
		fmt.Fprintln(env.Stdout, "plan usage: granted (usage counts against your ChatGPT plan: https://chatgpt.com/settings/usage)")
	}
	fmt.Fprintln(env.Stdout, "next: cwl models")
	return nil
}

// profileLabel derives a stable local label from the validated identity. Same
// account+client keeps the same label; a different registration stays separate.
func profileLabel(p *config.Profile) string {
	sum := sha256.Sum256([]byte(p.Subject + "\x00" + p.ClientID))
	return "acct-" + hex.EncodeToString(sum[:6])
}

func planLabel(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func cmdLogout(ctx context.Context, env Env, args []string) error {
	yes, _ := flagBool(args, "yes")
	id, _, _ := flagValue(args, "profile")
	rt, err := resolve(false)
	if err != nil {
		return err
	}
	target := id
	if target == "" {
		target = rt.State.ActiveProfile
	}
	if target == "" {
		return errors.New("no saved account to sign out")
	}
	prof, err := config.LoadProfile(rt.Paths, target)
	if err != nil {
		return err
	}
	if !yes {
		if env.NonInteractive {
			return errors.New("logout removes credentials; re-run with --yes to confirm")
		}
		ans, ok := newTerm(env).ask(ctx, fmt.Sprintf("Sign out %s and revoke its refresh token? [y/N] ", prof.Email))
		if !ok || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(ans)), "y") {
			return errors.New("cancelled")
		}
	}
	if err := auth.Revoke(ctx, "", &prof); err != nil {
		fmt.Fprintf(env.Stderr, "warning: remote revocation not confirmed: %v\n", err)
		fmt.Fprintln(env.Stderr, "you can also disconnect this app in ChatGPT Settings.")
	}
	if err := config.DeleteProfile(rt.Paths, target); err != nil {
		return err
	}
	_ = prof
	if rt.State.ActiveProfile == target {
		rt.State.ActiveProfile = ""
	}
	if err := config.SaveState(rt.Paths, rt.State); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "signed out: %s (local tokens cleared)\n", target)
	return nil
}

func cmdAccount(ctx context.Context, env Env, args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "status":
		rt, err := resolve(false)
		if err != nil {
			return err
		}
		if rt.Profile == nil {
			fmt.Fprintln(env.Stdout, "account: none (run `cwl login`)")
			return nil
		}
		p := rt.Profile
		exp := "unknown"
		if p.AccessExpiry > 0 {
			exp = time.Unix(p.AccessExpiry, 0).Local().Format(time.RFC3339)
		}
		fmt.Fprintf(env.Stdout, "account:  %s\n", p.Email)
		fmt.Fprintf(env.Stdout, "profile:  %s\n", p.ID)
		fmt.Fprintf(env.Stdout, "mode:     %s\n", rt.State.Mode)
		fmt.Fprintf(env.Stdout, "plan:     %s\n", planLabel(p.PlanType))
		fmt.Fprintf(env.Stdout, "grant:    %s\n", grantLabel(p))
		fmt.Fprintf(env.Stdout, "token:    expires %s\n", exp)
		fmt.Fprintf(env.Stdout, "host:     %s\n", p.HostID)
		fmt.Fprintf(env.Stdout, "usage:    https://chatgpt.com/settings/usage\n")
		return nil
	case "list":
		rt, err := resolve(false)
		if err != nil {
			return err
		}
		profs, err := config.ListProfiles(rt.Paths)
		if err != nil {
			return err
		}
		if len(profs) == 0 {
			fmt.Fprintln(env.Stdout, "no saved accounts")
			return nil
		}
		for _, p := range profs {
			mark := " "
			if p.ID == rt.State.ActiveProfile {
				mark = "*"
			}
			fmt.Fprintf(env.Stdout, "%s %s  %-32s %s\n", mark, p.ID, p.Email, grantLabel(&p))
		}
		return nil
	case "switch":
		return cmdAccountSwitch(ctx, env, args[1:])
	default:
		return fmt.Errorf("unknown account subcommand %q (status|list|switch)", sub)
	}
}

func grantLabel(p *config.Profile) string {
	if p.HasPlanScope() {
		return "plan usage granted"
	}
	return "plan usage MISSING"
}

func cmdAccountSwitch(ctx context.Context, env Env, args []string) error {
	_ = ctx
	id, _, _ := flagValue(args, "profile")
	rt, err := resolve(false)
	if err != nil {
		return err
	}
	profs, err := config.ListProfiles(rt.Paths)
	if err != nil {
		return err
	}
	if id == "" && len(profs) > 0 && !env.NonInteractive {
		t := newTerm(env)
		fmt.Fprintln(env.Stdout, "saved accounts:")
		for i, p := range profs {
			fmt.Fprintf(env.Stdout, "  %d) %s  %s\n", i+1, p.ID, p.Email)
		}
		ans, ok := t.ask(ctx, "switch to [number], or press enter to add a new account: ")
		if !ok {
			return errors.New("cancelled")
		}
		ans = strings.TrimSpace(ans)
		if n, conv := atoi(ans); conv && n >= 1 && n <= len(profs) {
			id = profs[n-1].ID
		}
	}
	if id == "" {
		// Add a new registration through the documented flow.
		return cmdLogin(ctx, env, nil)
	}
	prof, err := config.LoadProfile(rt.Paths, id)
	if err != nil {
		return err
	}
	rt.State.ActiveProfile = prof.ID
	rt.State.Mode = config.ModeChatGPTPlan
	// Sessions stay bound to their original profile; nothing is migrated.
	if err := config.SaveState(rt.Paths, rt.State); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "active account: %s (%s)\n", prof.Email, prof.ID)
	fmt.Fprintln(env.Stdout, "note: existing threads keep their original account binding; start a new thread for this one.")
	return nil
}

func cmdModels(ctx context.Context, env Env, args []string) error {
	// API-key mode needs no ChatGPT profile; plan mode checks for one in
	// providerConfig, which is the single place that says what a mode needs.
	rt, err := resolve(false)
	if err != nil {
		return err
	}
	cfg, err := rt.providerConfig(env)
	if err != nil {
		return err
	}
	token := cfg.AccessToken
	if cfg.Mode == config.ModeOpenAIAPI {
		token = cfg.APIKey
	}
	label := "OpenAI API key (separate billing)"
	if cfg.Mode == config.ModeChatGPTPlan && rt.Profile != nil {
		label = "ChatGPT plan (" + rt.Profile.Email + ")"
	}
	list, err := modelCatalog(ctx, "", token)
	if err == nil && len(list) > 0 {
		fmt.Fprintf(env.Stdout, "source: GET /v1/models  %s\n", label)
		for _, m := range list {
			fmt.Fprintf(env.Stdout, "%-28s %s\n", m.Slug, m.DisplayName)
		}
		return nil
	}
	catalogErr := err

	// Fallback: the app-server catalog. It is a bundled list, not an
	// entitlement check, so it is labeled as such.
	info, derr := codex.Discover()
	if derr != nil {
		if catalogErr != nil {
			return fmt.Errorf("models: %v (app-server fallback unavailable: %w)", catalogErr, derr)
		}
		return derr
	}
	eng, eerr := engineFactory(ctx, info.Path, cfg, ".", &approver{non: true}, nil)
	if eerr != nil {
		if catalogErr != nil {
			return fmt.Errorf("models: %v (app-server fallback failed: %w)", catalogErr, eerr)
		}
		return eerr
	}
	defer eng.Close()
	models, merr := eng.Models(ctx)
	if merr != nil {
		if catalogErr != nil {
			return fmt.Errorf("models: %v (app-server fallback failed: %w)", catalogErr, merr)
		}
		return merr
	}
	fmt.Fprintf(env.Stdout, "source: app-server model/list (bundled catalog; not an entitlement check)\n")
	if catalogErr != nil {
		fmt.Fprintf(env.Stderr, "note: account catalog unavailable: %v\n", catalogErr)
	}
	for _, m := range models {
		if m.Hidden {
			continue
		}
		name := m.DisplayName
		if name == "" {
			name = m.Model
		}
		fmt.Fprintf(env.Stdout, "%-28s %s\n", m.ID, name)
	}
	return nil
}

// modelCatalog is the account-aware catalog call; tests replace it so no test
// touches the network.
var modelCatalog = session.ModelCatalog

func cmdSessions(ctx context.Context, env Env, args []string) error {
	_ = ctx
	rt, err := resolve(false)
	if err != nil {
		return err
	}
	if len(rt.State.Sessions) == 0 {
		fmt.Fprintln(env.Stdout, "no sessions yet")
		return nil
	}
	rows := append([]config.Session(nil), rt.State.Sessions...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].UpdatedAt > rows[j].UpdatedAt })
	for _, s := range rows {
		fmt.Fprintf(env.Stdout, "%-14s %-12s %-9s %-24s %s\n", s.LocalID, s.Status, s.Model, trimMiddle(s.Cwd, 24), s.UpdatedAt)
	}
	return nil
}

func trimMiddle(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n < 8 {
		return s[:n]
	}
	return s[:n/2-1] + "…" + s[len(s)-n/2+2:]
}

// planUsageURL is the official ChatGPT plan-usage page. It is printed, never
// opened unless the operator asks with --open: a plain command must have no
// side effect outside the terminal.
const planUsageURL = "https://chatgpt.com/settings/usage"

func cmdUsage(ctx context.Context, env Env, args []string) error {
	_ = ctx
	open, rest := flagBool(args, "open")
	if len(rest) > 0 {
		return fmt.Errorf("usage: unexpected argument %q (usage: cwl usage [--open])", rest[0])
	}
	fmt.Fprintf(env.Stdout, "usage: %s\n", planUsageURL)
	if !open {
		fmt.Fprintln(env.Stdout, "add --open to launch it in your browser.")
		return nil
	}
	if err := openInBrowser(planUsageURL); err != nil {
		return fmt.Errorf("usage: %w", err)
	}
	return nil
}

func cmdUninstall(ctx context.Context, env Env, args []string) error {
	_ = ctx
	yes, _ := flagBool(args, "yes")
	paths, err := config.Resolve()
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "cwl private state: %s\n", paths.Root)
	fmt.Fprintln(env.Stdout, "this removes only cwl-owned files (credentials, host id, session index).")
	fmt.Fprintln(env.Stdout, "your Codex configuration, auth and history are untouched.")
	if !yes {
		if env.NonInteractive {
			return errors.New("uninstall deletes credentials; re-run with --yes to confirm")
		}
		ans, ok := newTerm(env).ask(ctx, "remove it? [y/N] ")
		if !ok || !strings.HasPrefix(strings.ToLower(strings.TrimSpace(ans)), "y") {
			return errors.New("cancelled")
		}
	}
	if msgs := removeState(paths); len(msgs) > 0 {
		return fmt.Errorf("uninstall: %s", strings.Join(msgs, "; "))
	}
	fmt.Fprintln(env.Stdout, "removed.")
	return nil
}

// removeState deletes the cwl-owned tree, refusing anything that is a symlink or
// resolves outside the resolved root.
func removeState(paths config.Paths) []string {
	root, err := filepath.EvalSymlinks(paths.Root)
	if err != nil {
		root = paths.Root
	}
	if fi, err := os.Lstat(paths.Root); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return []string{"refusing to remove " + paths.Root}
	}
	var msgs []string
	for _, sub := range []string{"profiles", "host.json", "state.json", "state.lock", "tmp"} {
		p := filepath.Join(root, sub)
		if err := os.RemoveAll(p); err != nil {
			msgs = append(msgs, err.Error())
		}
	}
	if err := os.Remove(root); err != nil && !errors.Is(err, os.ErrNotExist) {
		msgs = append(msgs, err.Error())
	}
	return msgs
}

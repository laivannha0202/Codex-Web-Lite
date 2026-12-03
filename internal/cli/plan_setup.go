package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
)

func planSetup(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan setup", flag.ContinueOnError)
	account := fs.String("account", "", "saved account to use (default: active)")
	model := fs.String("model", "", "model slug (default: account default or first listed)")
	addr := fs.String("addr", chatgptplan.DefaultProxyAddr, "loopback provider address")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	blocked := func(err error) int {
		fmt.Fprintf(env.Stderr, "cwl plan setup: BLOCKED: %s\n", oneLine(err))
		return 1
	}
	if err := chatgptplan.ValidateProxyAddr(*addr); err != nil {
		return blocked(err)
	}
	info := integration.Discover(integration.Home())
	if info.Err != "" {
		return blocked(fmt.Errorf("%s", info.Err))
	}
	st, err := planStore()
	if err != nil {
		return blocked(err)
	}
	if *account == "" {
		_, saved, err := st.Active()
		if err != nil {
			return blocked(err)
		}
		if !saved {
			if code := planLogin(ctx, env, nil); code != 0 {
				return blocked(fmt.Errorf("sign-in or consent did not complete"))
			}
		}
	}
	a, err := planAccount(st, *account)
	if err != nil {
		return blocked(err)
	}
	slug, _, err := installPlanProfile(ctx, st, a, *model, *addr, true)
	if err != nil {
		return blocked(err)
	}
	token, err := st.ProxyToken()
	if err != nil {
		return blocked(err)
	}
	stop, err := ensurePlanProxy(ctx, env, st, a.Label, token, *addr)
	if err != nil {
		return blocked(err)
	}
	defer stop()

	fmt.Fprintf(env.Stdout, "ChatGPT Plan: %s, smoke model %s\n", info.Version, slug)
	smoke, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	work, err := os.MkdirTemp("", "cwl-plan-setup-")
	if err != nil {
		return blocked(err)
	}
	defer os.Remove(work)
	cmd := exec.CommandContext(smoke, info.Bin, "-p", chatgptplan.ProfileName, "exec",
		"--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only",
		"Reply with exactly CWL_PLAN_READY. No tools are needed.")
	cmd.Dir = work
	cmd.Env = chatgptplan.CodexEnv(os.Environ(), token)
	cmd.Stdin = strings.NewReader("")
	cmd.Stderr = env.Stderr
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return blocked(fmt.Errorf("Codex smoke: %w", err))
	}
	if strings.TrimSpace(string(out)) != "CWL_PLAN_READY" {
		return blocked(fmt.Errorf("Codex smoke returned an unexpected reply"))
	}
	fmt.Fprintln(env.Stdout, "READY — cwl plan codex")
	return 0
}

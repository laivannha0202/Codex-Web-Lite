package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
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
	if *model == "" {
		return blocked(fmt.Errorf("select an authorized model with --model SLUG; list models with cwl plan models"))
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
	route := launcherRoute{Provider: "plan", Account: a.Label, Model: *model, Addr: *addr}
	fmt.Fprintf(env.Stdout, "ChatGPT Plan: %s, smoke model %s (uses account allowance)\n", info.Version, *model)
	smoke, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	work, err := os.MkdirTemp("", "cwl-plan-setup-")
	if err != nil {
		return blocked(err)
	}
	defer os.RemoveAll(work)
	var out bytes.Buffer
	smokeEnv := Env{Stdout: &out, Stderr: env.Stderr, Stdin: strings.NewReader("")}
	if code := launchPlan(smoke, smokeEnv, route, false, []string{"exec", "-C", work,
		"--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only",
		"Reply with exactly CWL_PLAN_READY. No tools are needed."}, info.Bin); code != 0 {
		return blocked(fmt.Errorf("Codex smoke exited %d", code))
	}
	if strings.TrimSpace(out.String()) != "CWL_PLAN_READY" {
		return blocked(fmt.Errorf("Codex smoke returned an unexpected reply"))
	}
	if err := chatgptplan.InstallAgents(info.Home); err != nil {
		return blocked(err)
	}
	if err := saveRoute(route); err != nil {
		return blocked(err)
	}
	fmt.Fprintln(env.Stdout, "READY — codex uses ChatGPT Plan when the CWL launcher is on PATH")
	return 0
}

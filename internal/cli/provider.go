package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// runProvider serves the local Responses endpoint Codex selects. It is the
// terminal equivalent of the dashboard's Model Provider page.
func runProvider(ctx context.Context, env Env, args []string) int {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		mgr, err := app.New(app.Options{Version: Version})
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl provider: %s\n", oneLine(err))
			return 1
		}
		defer mgr.Close()
		return providerAccount(ctx, env, args, mgr)
	}
	fs := flag.NewFlagSet("provider", flag.ContinueOnError)
	addr := fs.String("addr", "", "loopback listen address (default: saved, 127.0.0.1:8766)")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl provider: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	if *addr != "" {
		p := mgr.SettingsQuiet().Provider
		p.Addr = *addr
		if err := mgr.SaveProvider(p); err != nil {
			fmt.Fprintf(env.Stderr, "cwl provider: %s\n", oneLine(err))
			return 1
		}
	}
	if err := mgr.StartProvider(ctx); err != nil {
		fmt.Fprintf(env.Stderr, "cwl provider: %s\n", oneLine(err))
		return 1
	}
	cat := mgr.Catalog(ctx)
	fmt.Fprintf(env.Stderr, "provider: http://%s/v1  backend=%s models=%d\n", mgr.ProviderAddr(), cat.Backend, len(cat.Entries))
	if cat.Err != "" {
		fmt.Fprintf(env.Stderr, "provider: %s\n", cat.Err)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return 0
}

// runCodex dispatches the four integration subcommands.
func runCodex(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, usageCodex)
		return 2
	}
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	switch args[0] {
	case "install":
		info, err := mgr.InstallCodex(ctx)
		printCodex(env, info)
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
			return 1
		}
		return 0
	case "remove":
		info, err := mgr.RemoveCodex()
		printCodex(env, info)
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
			return 1
		}
		return 0
	case "status":
		info := integration.Discover(integration.Home())
		printCodex(env, info)
		if info.Bin == "" || info.Err != "" {
			return 1
		}
		return 0
	case "launch":
		dir := "."
		if len(args) > 1 {
			dir = args[1]
		}
		cmd, err := mgr.LaunchCodex(dir)
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "launched: %s\n", cmd)
		return 0
	case "profile":
		fmt.Fprint(env.Stdout, mgr.ProfileText())
		return 0
	default:
		fmt.Fprintf(env.Stderr, "cwl codex: unknown subcommand %q\n\n"+usageCodex, args[0])
		return 2
	}
}

// providerAccount handles `cwl provider login|logout|status|models`.
func providerAccount(ctx context.Context, env Env, args []string, mgr *app.Manager) int {
	switch args[0] {
	case "login":
		fmt.Fprintf(env.Stderr, "opening the ChatGPT sign-in page; approve %q in the browser\n", localapi.ActivationScope)
		a, err := mgr.LoginChatGPT(ctx)
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl provider login: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "signed in as %s (plan %s, expires %s)\n", valueOr(a.Email, "unknown"), valueOr(a.Plan, "unspecified"), a.Expiry.Format(time.RFC3339))
		return 0
	case "logout":
		if err := mgr.LogoutChatGPT(); err != nil {
			fmt.Fprintf(env.Stderr, "cwl provider logout: %s\n", oneLine(err))
			return 1
		}
		return 0
	case "models":
		cat := mgr.Catalog(ctx)
		if cat.Err != "" {
			fmt.Fprintf(env.Stderr, "cwl provider models: %s\n", cat.Err)
			return 1
		}
		for _, e := range cat.Entries {
			fmt.Fprintf(env.Stdout, "%-32s %s\n", e.Slug, e.Display)
		}
		return 0
	case "status":
		a, err := mgr.Account()
		if err != nil {
			fmt.Fprintln(env.Stdout, "chatgpt  not signed in (run `cwl provider login`)")
			return 1
		}
		fmt.Fprintf(env.Stdout, "chatgpt  %s plan=%s expires=%s\n", valueOr(a.Email, "unknown"), valueOr(a.Plan, "unspecified"), a.Expiry.Format(time.RFC3339))
		fmt.Fprintf(env.Stdout, "provider %s\n", mgr.ProviderAddr())
		return 0
	default:
		fmt.Fprintf(env.Stderr, "cwl provider: unknown subcommand %q\n\n"+usageProvider, args[0])
		return 2
	}
}

const usageProvider = `cwl provider — the ChatGPT-backed model endpoint Codex selects

cwl provider login     sign in to ChatGPT in the browser (plan usage)
cwl provider logout    forget the account and its model catalog
cwl provider status    show the signed-in account and the endpoint
cwl provider models    list the account's model catalog
cwl provider           serve 127.0.0.1:8766/v1 until Ctrl-C

Inference goes to the documented plan-usage endpoint with the account's own
token. No browser session is read, no key is invented, no other model answers.
`

// printCodex reports detection facts, never a secret.
func printCodex(env Env, info integration.Info) {
	fmt.Fprintf(env.Stdout, "codex   %s\n", valueOr(info.Bin, "not found"))
	fmt.Fprintf(env.Stdout, "version %s\n", valueOr(info.Version, "-"))
	fmt.Fprintf(env.Stdout, "home    %s\n", info.Home)
	fmt.Fprintf(env.Stdout, "profile %s (%s)\n", info.Profile, installedWord(info.Installed))
	if info.Err != "" {
		fmt.Fprintf(env.Stdout, "problem %s\n", info.Err)
	}
}

func valueOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func installedWord(ok bool) string {
	if ok {
		return "installed"
	}
	return "not installed"
}

const usageCodex = `cwl codex — the native Codex integration

cwl codex install          write the cwl profile and model catalog into Codex
cwl codex remove           delete only the profile cwl wrote
cwl codex status           show the detected Codex and the profile state
cwl codex launch [DIR]     start Codex on this provider in DIR
cwl codex profile          print the exact profile file cwl writes

Nothing here edits Codex's config.toml or auth.json, and no binary is patched.
`

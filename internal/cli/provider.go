package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
)

// runProvider serves the local Responses endpoint Codex selects. It is the
// terminal equivalent of the dashboard's Model Provider page.
func runProvider(ctx context.Context, env Env, args []string) int {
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

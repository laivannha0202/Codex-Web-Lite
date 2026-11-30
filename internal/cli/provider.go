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
		return providerInfo(ctx, env, args, mgr)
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
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return 0
}

// runCodex dispatches the integration subcommands.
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
		global := false
		for _, a := range args[1:] {
			if a == "--global" || a == "-g" {
				global = true
			}
		}
		info, gerr := mgr.InstallCodex(ctx)
		printCodex(env, info)
		if gerr != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(gerr))
			return 1
		}
		if !global {
			fmt.Fprintln(env.Stdout, "profile only; add --global for the codex launcher, or run: cwl install")
			return 0
		}
		g, err := mgr.InstallCodexGlobal(ctx)
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "launcher  %s\n", g.Launcher)
		fmt.Fprintf(env.Stdout, "path      %s\n", onOff(g.PATH))
		fmt.Fprintln(env.Stdout, "open a new terminal, then run: cwl-codex")
		return 0
	case "uninstall":
		g, err := mgr.UninstallCodexGlobal()
		if g.Launcher != "" {
			fmt.Fprintf(env.Stdout, "removed   %s\n", g.Launcher)
		}
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintln(env.Stdout, "profile, launcher, PATH entry and config marker removed")
		return 0
	case "restore":
		p, err := mgr.RestoreCodexConfig()
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "restored  %s\n", p)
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
		// `codex [args]` in the current directory: every argument after the
		// subcommand belongs to Codex, and the working directory is inherited.
		code, err := mgr.RunCodex(ctx, "", args[1:])
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
			return 1
		}
		return code
	case "diagnose":
		d, err := mgr.DiagnoseCodex(ctx)
		fmt.Fprintf(env.Stdout, "profile   %s\n", onOff(d.ProfileOK))
		fmt.Fprintf(env.Stdout, "catalog   %s\n", d.CatalogFile)
		for _, s := range d.Slugs {
			fmt.Fprintf(env.Stdout, "model     %s\n", s)
		}
		if d.CatalogErr != "" {
			fmt.Fprintf(env.Stdout, "catalog   %s\n", d.CatalogErr)
		}
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl codex: %s\n", oneLine(err))
			return 1
		}
		return 0
	case "profile":
		fmt.Fprint(env.Stdout, mgr.ProfileText())
		return 0
	default:
		fmt.Fprintf(env.Stderr, "cwl codex: unknown subcommand %q\n\n"+usageCodex, args[0])
		return 2
	}
}

// providerInfo handles `cwl provider status|models`.
func providerInfo(ctx context.Context, env Env, args []string, mgr *app.Manager) int {
	switch args[0] {
	case "models":
		for _, e := range mgr.Catalog(ctx).Entries {
			fmt.Fprintf(env.Stdout, "%-16s %s\n", e.Slug, e.Display)
		}
		return 0
	case "status":
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		st := mgr.Provider(ctx)
		fmt.Fprintf(env.Stdout, "provider  %s  %s\n", st.BaseURL, onOff(st.Running))
		fmt.Fprintf(env.Stdout, "codex     %s\n", valueOr(st.Codex.Version, "not found"))
		fmt.Fprintf(env.Stdout, "harness   %s\n", onOff(st.HarnessUp))
		// The running process's own report wins over a local struct: that is what
		// keeps this line and the dashboard from disagreeing.
		fmt.Fprintf(env.Stdout, "policy    %s\n", valueOr(st.Policy, "not set"))
		if len(st.Roots) > 0 {
			fmt.Fprintf(env.Stdout, "roots     %s\n", strings.Join(st.Roots, ", "))
		}
		fmt.Fprintf(env.Stdout, "tasks     %d open\n", len(st.Tasks))
		return 0
	default:
		fmt.Fprintf(env.Stderr, "cwl provider: unknown subcommand %q\n\n"+usageProvider, args[0])
		return 2
	}
}

const usageProvider = `cwl provider — the ChatGPT Web handoff endpoint Codex selects

cwl provider           serve 127.0.0.1:8766/v1 until Ctrl-C
cwl provider status    show the endpoint, Codex integration and open tasks
cwl provider models    list the two handoff models

No inference happens here. Each Codex turn becomes a task you hand to your own
ChatGPT Web conversation; cwl reports the answer back. Run "cwl web" to drive it.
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

func onOff(ok bool) string {
	if ok {
		return "on"
	}
	return "off"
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

cwl codex install [--global]  write the cwl profile and model catalog into Codex;
                              --global also installs the codex launcher on PATH
                              (the everyday path is simply: cwl install)
cwl codex uninstall           remove the launcher, PATH entry and config marker
cwl codex restore             put back the pre-install config.toml
cwl codex remove              delete only the profile cwl wrote
cwl codex status              show the detected Codex and the profile state
cwl codex diagnose            what Codex's own model picker lists for the profile
cwl codex launch [DIR]        run the operator's Codex on this provider in DIR
cwl codex profile             print the exact profile file cwl writes

Nothing here edits auth.json and no binary is patched. The launcher runs the
operator's own Codex; codex-native always stays the untouched original.
`

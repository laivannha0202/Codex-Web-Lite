package cli

import (
	"context"
	"flag"
	"fmt"
	"os/exec"
	"runtime"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/dashboard"
	"github.com/laivannha0202/codex-web-lite/internal/host"
)

// runUI is the everyday entry: no flags, no PowerShell. It serves the dashboard
// on loopback and prints a one-time sign-in link. Starting or stopping a saved
// connection happens in the page, never from a shell.
func runUI(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	addr := fs.String("addr", "", "loopback address for the dashboard (default: saved setting, 127.0.0.1:8788)")
	open := fs.Bool("open", true, "show the dashboard: a native window when WebView2 exists, otherwise the default browser")
	console := fs.Bool("console", true, "also offer approvals on this terminal when one is attached")
	firstRun := fs.Bool("first-run", false, "open the first-run wizard even if a connection is saved")
	page := fs.String("page", "", "start on one page: overview, settings, logs")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	paths, err := config.Resolve()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl ui: %s\n", oneLine(err))
		return 1
	}
	settings, err := config.LoadSettings(paths)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl ui: %s\n", oneLine(err))
		return 1
	}
	listen := *addr
	if listen == "" {
		listen = settings.Dashboard.Addr
	}
	opt := app.Options{Version: Version}
	if *console {
		opt.Console = func() (*approval.Engine, error) { return approval.Open() }
	}
	mgr, err := app.New(opt)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl ui: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	// The provider is the reason Codex can select cwl as a model, so the
	// everyday entry (double-click) starts it alongside the dashboard. A
	// missing local backend is logged, never fatal: the tunnel half still works.
	if err := mgr.StartProvider(ctx); err != nil {
		// An address in use is usually a provider that is already serving; the
		// dashboard still shows it and the page can start it again.
		fmt.Fprintf(env.Stderr, "provider: not started here: %s\n", oneLine(err))
	}
	dash, err := dashboard.New(mgr, dashboard.Options{
		Addr: listen, Version: Version, FirstRun: *firstRun, Page: *page,
		OpenURL: func(u string) {
			fmt.Fprintf(env.Stderr, "dashboard: %s\n", u)
			if !*open {
				return
			}
			// The window is the everyday surface; the browser is the fallback
			// and the honest report when this machine has no WebView2 runtime.
			if host.Window() && host.Open(ctx, u, "cwl "+Version) {
				return
			}
			openBrowser(u, env)
		},
	})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl ui: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(env.Stderr, "cwl %s: dashboard http://%s (loopback only, this process only)\n", Version, listen)
	fmt.Fprintf(env.Stderr, "state: %s  keystore: %s\n", paths.Root, mgr.Secrets())
	fmt.Fprintln(env.Stderr, "The sign-in link below works once. Approvals of writes and commands appear in the page.")
	if err := dash.Serve(ctx); err != nil {
		fmt.Fprintf(env.Stderr, "cwl ui: %s\n", oneLine(err))
		return 1
	}
	return 0
}

// openBrowser asks the desktop to show url. It never passes the URL through a
// shell, so no quoting can turn it into a command.
func openBrowser(url string, env Env) {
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
		fmt.Fprintf(env.Stderr, "open %s in a browser (could not launch one: %v)\n", url, err)
	}
}

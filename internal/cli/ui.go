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
	// The dashboard is the operator's window; the runtime is a separate process
	// (`cwl up`), so opening the dashboard never makes this process the thing
	// that answers Codex turns. A missing runtime is reported, never fatal.
	if _, err := mgr.Reconcile(Version); err != nil {
		fmt.Fprintf(env.Stderr, "version store: %s\n", oneLine(err))
	}
	if !app.ProviderUp(mgr.ProviderAddr()) {
		if err := mgr.Spawn(ctx); err != nil {
			fmt.Fprintf(env.Stderr, "runtime: not started: %s\n", oneLine(err))
		}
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

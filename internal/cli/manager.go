package cli

// `cwl up`, `cwl down`, `cwl status`, `cwl backend`, `cwl versions` are the
// manager's own surface: what answers Codex turns, which release runs, and how
// to stop, restart or roll it back. None of it touches a model endpoint.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/backend"
)

const usageUp = `cwl up — start the manager in this terminal

cwl up              start the runtime and supervise it until Ctrl-C
cwl up --detach     start it detached and return once it answers
cwl status          what runs where, and which backend it serves
cwl down            stop the supervised runtime
cwl versions        installed releases, current and rollback target
cwl rollback        return to the previous release (verified before switching)
cwl backend list    every backend and its measured capabilities
cwl backend check [id]  verify one backend without starting it

Codex turns are answered by the configured backend only. ` + "`cwl up`" + ` never
switches provider, spends API credits or automates a browser.
`

func runUp(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	detach := fs.Bool("detach", false, "start the runtime in the background and return")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl up: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	if _, err := mgr.Reconcile(Version); err != nil {
		fmt.Fprintf(env.Stderr, "cwl up: version store: %s\n", oneLine(err))
	}
	if *detach {
		return runUpDetached(env, mgr)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintf(env.Stdout, "cwl %s — backend %s, release %s\n", Version, mgr.Backend().ID, Version)
	fmt.Fprintf(env.Stdout, "provider http://%s/v1 · tools %s\n", mgr.ProviderAddr(), mgr.MCPURL())
	if err := mgr.Run(ctx); err != nil && ctx.Err() == nil {
		fmt.Fprintf(env.Stderr, "cwl up: %s\n", oneLine(err))
		return 1
	}
	return 0
}

// runUpDetached starts one background `cwl up` and returns once its health
// route answers, or reports the timeout without claiming success.
func runUpDetached(env Env, mgr *app.Manager) int {
	addr := mgr.ProviderAddr()
	if app.ProviderUp(addr) {
		fmt.Fprintf(env.Stdout, "already running on %s\n", addr)
		return 0
	}
	if err := mgr.Spawn(ctxFor()); err != nil {
		fmt.Fprintf(env.Stderr, "cwl up: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(env.Stdout, "runtime started on %s\n", addr)
	return 0
}

// ctxFor is a background context for one short wait.
func ctxFor() context.Context { return context.Background() }

func runDown(ctx context.Context, env Env, args []string) int {
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl down: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	if err := mgr.Shutdown(ctx); err != nil {
		fmt.Fprintf(env.Stderr, "cwl down: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintln(env.Stdout, "runtime stopped")
	return 0
}

func runStatus(ctx context.Context, env Env, args []string) int {
	asJSON := false
	for _, a := range args {
		switch a {
		case "--json", "-json":
			asJSON = true
		case "-h", "--help", "help":
			fmt.Fprint(env.Stdout, usageUp)
			return 0
		default:
			fmt.Fprint(env.Stderr, usageUp)
			return 2
		}
	}
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl status: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	rep := struct {
		Provider string           `json:"provider"`
		Running  bool             `json:"running"`
		Release  string           `json:"release"`
		Backend  app.BackendState `json:"backend"`
		Roots    []string         `json:"roots,omitempty"`
		Policy   string           `json:"policy"`
	}{Provider: mgr.ProviderAddr(), Running: app.ProviderUp(mgr.ProviderAddr()),
		Release: Version, Backend: mgr.BackendState(), Policy: mgr.SettingsQuiet().Provider.Policy,
		Roots: mgr.SettingsQuiet().Provider.Roots}
	if asJSON {
		_ = json.NewEncoder(env.Stdout).Encode(rep)
		return 0
	}
	state := "stopped"
	if rep.Running {
		state = "running"
	}
	fmt.Fprintf(env.Stdout, "provider  %s (%s)\n", rep.Provider, state)
	fmt.Fprintf(env.Stdout, "backend   %s — %s\n", rep.Backend.ID, rep.Backend.Verdict)
	fmt.Fprintf(env.Stdout, "release   %s\n", rep.Release)
	if len(rep.Roots) > 0 {
		fmt.Fprintf(env.Stdout, "roots     %s\n", joinOr(rep.Roots, "-"))
	}
	return 0
}

func runBackend(ctx context.Context, env Env, args []string) int {
	action := "list"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		action, args = args[0], args[1:]
	}
	for _, a := range args {
		if a == "-h" || a == "--help" || a == "help" {
			fmt.Fprint(env.Stdout, usageUp)
			return 0
		}
	}
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl backend: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	switch action {
	case "list":
		for _, b := range mgr.Backends() {
			fmt.Fprintf(env.Stdout, "%s\t%s\n", b.ID, verdictState(b))
			for _, c := range b.Capabilities {
				fmt.Fprintf(env.Stdout, "  %-10s %-4s %s\n", c.Name, passWord(c.Holds), c.Why)
			}
		}
		return 0
	case "check":
		id := mgr.BackendState().ID
		if len(args) > 0 {
			id = args[0]
		}
		rep, err := mgr.Registry().Verify(id)
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl backend: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "%s\t%s\n", rep.ID, verdictState(rep))
		for _, c := range rep.Capabilities {
			fmt.Fprintf(env.Stdout, "  %-10s %-4s %s\n", c.Name, passWord(c.Holds), c.Why)
		}
		if err := rep.Check(); err != nil {
			fmt.Fprintf(env.Stderr, "%s\n", oneLine(err))
			return 1
		}
		return 0
	case "set":
		if len(args) == 0 {
			fmt.Fprintf(env.Stderr, "cwl backend set: name the backend\n")
			return 2
		}
		if err := mgr.SetBackend(args[0]); err != nil {
			fmt.Fprintf(env.Stderr, "cwl backend: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "backend %s saved\n", args[0])
		return 0
	default:
		fmt.Fprint(env.Stderr, usageUp)
		return 2
	}
}

func runVersions(env Env, args []string) int {
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl versions: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	v := mgr.ReleaseList()
	if len(v.Releases) == 0 {
		fmt.Fprintln(env.Stdout, "no release is stored; `cwl install` writes one")
		return 0
	}
	for _, r := range v.Releases {
		mark := " "
		if r.Current {
			mark = "*"
		}
		fmt.Fprintf(env.Stdout, "%s %-12s %s\n", mark, r.Version, shortHash(r.Hash))
	}
	if v.Previous != "" {
		fmt.Fprintf(env.Stdout, "rollback target: %s\n", v.Previous)
	}
	return 0
}

func runRollback(env Env, args []string) int {
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl rollback: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	ver, err := mgr.Rollback()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl rollback: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(env.Stdout, "now running release %s\n", ver)
	return 0
}

func verdictState(b backend.Report) string {
	if b.Ready {
		return "ready"
	}
	if err := b.Check(); err != nil {
		return "not usable — " + oneLine(err)
	}
	return "not usable"
}

func verdict(b app.BackendState) string {
	if b.Ready {
		return "ready"
	}
	if b.Verdict == "" {
		return "not usable"
	}
	return "not usable — " + b.Verdict
}

func passWord(ok bool) string {
	if ok {
		return "ok"
	}
	return "FAIL"
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

var _ = time.Second

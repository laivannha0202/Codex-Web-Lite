package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

type launcherRoute struct {
	Provider string `json:"provider"`
	Account  string `json:"account,omitempty"`
	Model    string `json:"model,omitempty"`
	Addr     string `json:"addr,omitempty"`
}

func routeFile() (string, error) {
	paths, err := config.Resolve()
	if err != nil {
		return "", err
	}
	return filepath.Join(paths.Root, "launcher.json"), nil
}

func saveRoute(route launcherRoute) error {
	path, err := routeFile()
	if err != nil {
		return err
	}
	return config.WriteAtomic(path, route)
}

func loadRoute() (launcherRoute, error) {
	var route launcherRoute
	path, err := routeFile()
	if err != nil {
		return route, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return route, errors.New("select a route with cwl codex route or complete cwl plan setup --model SLUG")
	}
	if err != nil {
		return route, err
	}
	err = json.Unmarshal(b, &route)
	return route, err
}

func chooseRoute(ctx context.Context, env Env, args []string) int {
	fail := func(err error) int {
		fmt.Fprintln(env.Stderr, "cwl codex route:", err)
		return 1
	}
	if len(args) == 0 {
		route, err := loadRoute()
		if err != nil {
			return fail(err)
		}
		fmt.Fprintln(env.Stdout, route.Provider)
		return 0
	}
	route := launcherRoute{Provider: args[0]}
	switch route.Provider {
	case "plan":
		if len(args) != 3 {
			return fail(errors.New("usage: cwl codex route plan ACCOUNT MODEL"))
		}
		route.Account, route.Model, route.Addr = args[1], args[2], chatgptplan.DefaultProxyAddr
		st, err := planStore()
		if err != nil {
			return fail(err)
		}
		a, err := planAccount(st, route.Account)
		if err != nil {
			return fail(err)
		}
		if _, err := accountModel(ctx, st, a, route.Model); err != nil {
			return fail(err)
		}
	case "web-handoff", "native", "web-direct":
		if len(args) != 1 {
			return fail(errors.New("this route does not take an account or model argument"))
		}
	default:
		return fail(errors.New("expected plan ACCOUNT MODEL, web-handoff, web-direct or native"))
	}
	if err := saveRoute(route); err != nil {
		return fail(err)
	}
	fmt.Fprintln(env.Stdout, route.Provider)
	return 0
}

func runLauncher(ctx context.Context, env Env, args []string, native bool) int {
	fail := func(err error) int {
		fmt.Fprintln(env.Stderr, "cwl launcher:", err)
		return 1
	}
	if native || nativeMetadata(args) {
		return launchNative(ctx, env, args)
	}
	route, err := loadRoute()
	if err != nil {
		return fail(err)
	}
	switch route.Provider {
	case "native":
		return launchNative(ctx, env, args)
	case "web-direct":
		return fail(errors.New("ChatGPT Web Direct: AUTOMATIC_WEB_BACKEND_BLOCKED"))
	case "plan":
		return launchPlan(ctx, env, route, true, args, "")
	case "web-handoff":
		forward, model, err := managedArgs(args, integration.ProfileName)
		if err != nil {
			return fail(err)
		}
		if model != "" && model != "cwl-web" && model != "cwl-web-thinks" {
			return fail(fmt.Errorf("model %q is not available on Web Handoff", model))
		}
		if model != "" {
			forward = append([]string{"--model", model}, forward...)
		}
		mgr, err := app.New(app.Options{Version: Version})
		if err != nil {
			return fail(err)
		}
		defer mgr.Close()
		fmt.Fprintln(env.Stderr, "provider=web-handoff usage=operator's ChatGPT conversation")
		code, err := mgr.RunCodex(ctx, "", forward)
		if err != nil {
			return fail(err)
		}
		return code
	default:
		return fail(errors.New("invalid saved Codex route"))
	}
}

func launchNative(ctx context.Context, env Env, args []string) int {
	info := integration.Discover(integration.Home())
	if info.Err != "" {
		fmt.Fprintln(env.Stderr, info.Err)
		return 1
	}
	if !nativeMetadata(args) {
		fmt.Fprintln(env.Stderr, "provider=native usage=Codex account configuration")
	}
	cmd := exec.CommandContext(ctx, info.Bin, args...)
	return runNativeCommand(env, cmd)
}

func runNativeCommand(env Env, cmd *exec.Cmd) int {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = env.input(), env.Stdout, env.Stderr
	return nativeExit(env, cmd.Run())
}

func nativeExit(env Env, err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return exit.ExitCode()
	}
	fmt.Fprintln(env.Stderr, "cwl launcher:", err)
	return 1
}

func nativeMetadata(args []string) bool {
	if len(args) == 1 {
		switch args[0] {
		case "-V", "--version", "-h", "--help", "help":
			return true
		}
	}
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "login", "logout", "help":
		return true
	case "exec", "e", "resume", "fork", "review":
		return len(args) == 2 && (args[1] == "--help" || args[1] == "-h")
	}
	return false
}

// managedArgs validates provider selectors and removes supported profile and
// model flags. The launcher applies the effective settings for this route.
func managedArgs(args []string, profile string) ([]string, string, error) {
	var forward []string
	var model string
	firstPositional := true
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(forward, args[i:]...), model, nil
		}
		name, value, inline := strings.Cut(arg, "=")
		if !strings.HasPrefix(arg, "-") {
			if firstPositional {
				switch arg {
				case "agents", "cloud", "app", "app-server", "remote-control", "exec-server", "mcp", "plugin", "debug", "sandbox", "queue", "update":
					return nil, "", fmt.Errorf("%q requires codex-native or an explicit CWL command", arg)
				}
				firstPositional = false
			}
			forward = append(forward, arg)
			continue
		}
		switch name {
		case "-p", "--profile", "-m", "--model":
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if value == "" || strings.HasPrefix(value, "-") {
				return nil, "", fmt.Errorf("%s requires a value", name)
			}
			if name == "-p" || name == "--profile" {
				if value != profile {
					return nil, "", fmt.Errorf("profile %q conflicts with the selected route (%s)", value, profile)
				}
			} else {
				if model != "" && model != value {
					return nil, "", errors.New("conflicting model selections")
				}
				model = value
			}
		case "-C", "--cd", "--add-dir", "-s", "--sandbox", "-a", "--ask-for-approval",
			"-i", "--image", "-o", "--output-last-message", "--output-schema", "--color":
			forward = append(forward, arg)
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
				forward = append(forward, value)
			}
			if strings.HasPrefix(value, "-") || value == "" || (name == "-s" || name == "--sandbox") && value == "danger-full-access" {
				return nil, "", fmt.Errorf("unsupported value for %s on the selected route", name)
			}
		case "-", "--json", "--ephemeral", "--skip-git-repo-check", "--last", "--all",
			"--include-non-interactive", "--no-alt-screen", "--no-daemon", "--strict-config",
			"--worktree", "-h", "--help", "-V", "--version":
			forward = append(forward, arg)
		default:
			return nil, "", fmt.Errorf("unsupported Codex option %q on the selected route", name)
		}
	}
	return forward, model, nil
}

func accountModel(ctx context.Context, st *chatgptplan.Store, a chatgptplan.Account, model string) ([]chatgptplan.Model, error) {
	if model == "" {
		return nil, errors.New("select an account model explicitly with --model")
	}
	models, err := planCatalog(ctx, st, a.Label)
	if err != nil {
		return nil, err
	}
	for _, entry := range models {
		if entry.Slug == model {
			return models, nil
		}
	}
	return nil, fmt.Errorf("model %q is not listed for this Plan account", model)
}

func launchPlan(ctx context.Context, env Env, route launcherRoute, agents bool, args []string, bin string, appServerArgs ...string) int {
	fail := func(err error) int {
		fmt.Fprintln(env.Stderr, "cwl plan:", err)
		return 1
	}
	forward, model, err := managedArgs(args, chatgptplan.ProfileName)
	if err != nil {
		return fail(err)
	}
	if model != "" {
		route.Model = model
	}
	if err := chatgptplan.ValidateProxyAddr(route.Addr); err != nil {
		return fail(err)
	}
	if bin == "" {
		info := integration.Discover(integration.Home())
		if info.Err != "" {
			return fail(errors.New(info.Err))
		}
		bin = info.Bin
	}
	st, err := planStore()
	if err != nil {
		return fail(err)
	}
	a, err := planAccount(st, route.Account)
	if err != nil {
		return fail(err)
	}
	model = firstNonEmptyCLI(route.Model, a.DefaultModel)
	models, err := accountModel(ctx, st, a, model)
	if err != nil {
		return fail(err)
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	bundled := chatgptplan.BundledModels(probe, bin)
	cancel()
	if bundled[model] == nil {
		return fail(fmt.Errorf("native Codex capabilities are unknown for model %q; use an exact match from this Codex version or cwl plan infer for text", model))
	}
	compatible := make([]chatgptplan.Model, 0, len(models))
	for _, row := range models {
		if bundled[row.Slug] != nil {
			compatible = append(compatible, row)
		}
	}
	catalog, err := chatgptplan.CatalogJSONWith("", bundled, compatible)
	if err != nil {
		return fail(err)
	}
	f, err := os.CreateTemp(st.Dir(), "session-catalog-*.json")
	if err != nil {
		return fail(err)
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(catalog)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return fail(err)
	}
	token, err := st.ProxyToken()
	if err != nil {
		return fail(err)
	}
	lease, err := ensurePlanProxy(ctx, a, token, route.Addr)
	if err != nil {
		return fail(err)
	}
	defer lease.Release()
	argv := chatgptplan.SessionOverrides(route.Addr, f.Name(), model, agents)
	if len(appServerArgs) == 0 {
		argv = append(argv, "--no-daemon")
	} else {
		argv = append(argv, appServerArgs...)
	}
	cmd := exec.CommandContext(lease.Context, bin, append(argv, forward...)...)
	cmd.Env = chatgptplan.CodexEnv(os.Environ(), token)
	fmt.Fprintf(env.Stderr, "provider=chatgpt-plan model=%s account=%s entitlement=verified usage=ChatGPT Plan\n", model, a.Label)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = env.input(), env.Stdout, env.Stderr
	cmd.WaitDelay = time.Second
	return nativeExit(env, proc.RunInteractive(lease.Context, cmd))
}

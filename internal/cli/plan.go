package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
)

// runPlan is the official Sign in with ChatGPT plan route. It is separate from
// the ChatGPT Web handoff: this path uses OAuth, the account's own model list
// and the documented Responses endpoint, never a browser session.
func runPlan(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, planUsage)
		return 2
	}
	switch args[0] {
	case "setup":
		return planSetup(ctx, env, args[1:])
	case "login":
		return planLogin(ctx, env, args[1:])
	case "logout":
		return planLogout(ctx, env, args[1:])
	case "status":
		return planStatus(ctx, env, args[1:])
	case "list":
		return planList(ctx, env, args[1:])
	case "use":
		return planUse(ctx, env, args[1:])
	case "models":
		return planModels(ctx, env, args[1:])
	case "infer":
		return planInfer(ctx, env, args[1:])
	case "serve":
		return planServe(ctx, env, args[1:])
	case "codex":
		return planCodex(ctx, env, args[1:])
	case "install":
		return planInstall(ctx, env, args[1:])
	case "uninstall":
		return planUninstall(ctx, env, args[1:])
	case "app-server":
		return planAppServer(ctx, env, args[1:])
	case "help", "-h", "--help":
		fmt.Fprint(env.Stdout, planUsage)
		return 0
	default:
		fmt.Fprintf(env.Stderr, "cwl plan: unknown command %q\n\n"+planUsage, args[0])
		return 2
	}
}

const planUsage = `cwl plan — ChatGPT Plan chính thức (Sign in with ChatGPT / OAuth)

  cwl plan setup [--model SLUG]      cấp quyền, ghi profile, chạy một lượt smoke bằng plan
  cwl plan login [--account LABEL]   đăng nhập bằng trình duyệt hệ thống (OAuth + PKCE)
  cwl plan logout [--account LABEL]  thu hồi phiên từ xa rồi xoá credential cục bộ
  cwl plan list                      các tài khoản đã lưu (không có token)
  cwl plan use LABEL                 chọn tài khoản đang dùng
  cwl plan status [--json]           trạng thái tài khoản, model, proxy (không cần mạng)
  cwl plan models [--account LABEL]  model thật của tài khoản, theo thứ tự máy chủ
  cwl plan infer MODEL               gửi một prompt text từ stdin tới Responses
  cwl plan install [--model SLUG]    ghi profile Codex "cwl-plan" + catalog + subagent
  cwl plan uninstall                 xoá profile/catalog/subagent do cwl ghi
  cwl plan serve [--addr HOST:PORT]  chạy proxy loopback (8768) cho Codex
  cwl plan codex [--model SLUG] [--] chạy Codex native với harness/subagent đầy đủ
  cwl plan app-server --native PATH  chuyển tiếp JSON-RPC app-server qua stdio

Không có API key, cookie hay điều khiển trình duyệt. Access token chỉ nằm trong
keystore của HĐH; Codex chỉ nhận bearer loopback. Thiếu scope
chatgpt.tokens.use.direct thì đăng nhập vẫn hợp lệ nhưng suy luận bị từ chối.
`

func planStore() (*chatgptplan.Store, error) { return chatgptplan.OpenStore() }

func planAccount(st *chatgptplan.Store, label string) (chatgptplan.Account, error) {
	if label != "" {
		a, ok, err := st.Account(label)
		if err != nil {
			return chatgptplan.Account{}, err
		}
		if !ok {
			return chatgptplan.Account{}, fmt.Errorf("no saved ChatGPT plan account %q", label)
		}
		return a, nil
	}
	a, ok, err := st.Active()
	if err != nil {
		return chatgptplan.Account{}, err
	}
	if !ok {
		return chatgptplan.Account{}, errors.New("no ChatGPT plan account is saved; run: cwl plan login")
	}
	return a, nil
}

func planLogin(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan login", flag.ContinueOnError)
	account := fs.String("account", "", "reauthorize this saved account label; omit to add an account")
	email := fs.String("email", "", "optional login_hint for a returning account")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan login: %v\n", err)
		return 1
	}
	host, err := st.HostID()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan login: %v\n", err)
		return 1
	}
	reg := chatgptplan.Registration{HostID: host}
	if *account != "" {
		a, ok, err := st.Account(*account)
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl plan login: %v\n", err)
			return 1
		}
		if !ok {
			fmt.Fprintf(env.Stderr, "cwl plan login: no saved account %q (use cwl plan list)\n", *account)
			return 1
		}
		reg.ClientID, reg.Subject = a.ClientID, a.Subject
		if *email == "" {
			*email = a.Email
		}
	}
	oidc, err := chatgptplan.NewOIDC(ctx, chatgptplan.Issuer)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan login: %v\n", err)
		return 1
	}
	// The system opener receives the authorization URL as an argument.
	// Keep the optional ID-token hint out of that URL.
	profile, err := chatgptplan.SignInWithHints(ctx, reg, "", *email, openAuthBrowser, oidc.Verify)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan login: %v\n", err)
		return 1
	}
	saved, err := st.Save(profile, *account)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan login: %v\n", err)
		return 1
	}
	if err := st.SetActive(saved.Label); err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan login: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "ChatGPT plan: signed in as %s (account %s)\n", displayAccount(saved), saved.Label)
	if !profile.PlanEnabled() {
		fmt.Fprintln(env.Stdout, "Plan usage is not authorized for this account. Sign in again and approve ChatGPT plan access before inference.")
	}
	return 0
}

func planLogout(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan logout", flag.ContinueOnError)
	account := fs.String("account", "", "saved account label (default: active)")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan logout: %v\n", err)
		return 1
	}
	a, err := planAccount(st, *account)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan logout: %v\n", err)
		return 1
	}
	remoteConfirmed := true
	if p, err := st.Profile(a.Label); err == nil {
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := chatgptplan.Revoke(rctx, p); err != nil {
			remoteConfirmed = false
			fmt.Fprintf(env.Stderr, "warning: remote revocation was not confirmed (%v); clearing local credentials anyway\n", err)
		}
		cancel()
	}
	if err := st.Remove(a.Label); err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan logout: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "ChatGPT plan: signed out %s\n", a.Label)
	if !remoteConfirmed {
		fmt.Fprintln(env.Stdout, "Remote session was not confirmed revoked; disconnect the app in ChatGPT Settings if it still appears.")
	}
	return 0
}

func planStatus(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "machine-readable output")
	addr := fs.String("addr", chatgptplan.DefaultProxyAddr, "proxy address to probe")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan status: %v\n", err)
		return 1
	}
	accounts, err := st.Accounts()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan status: %v\n", err)
		return 1
	}
	active, hasActive, _ := st.Active()
	info := integration.Discover(integration.Home())
	rep := map[string]any{
		"backend":      "chatgpt-plan",
		"accounts":     accounts,
		"active":       active.Label,
		"has_account":  hasActive,
		"proxy_addr":   *addr,
		"proxy_health": proxyHealth(ctx, *addr),
		"codex": map[string]any{
			"bin": info.Bin, "version": info.Version,
			"profile_installed": fileExists(chatgptplan.ProfilePath(info.Home)),
			"profile":           chatgptplan.ProfilePath(info.Home),
		},
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Fprintln(env.Stdout, string(b))
		return 0
	}
	fmt.Fprintf(env.Stdout, "backend     chatgpt-plan (official OAuth)\n")
	if !hasActive {
		fmt.Fprintln(env.Stdout, "accounts    none; run: cwl plan login")
	} else {
		fmt.Fprintf(env.Stdout, "account     %s  plan=%v  expires=%s\n", displayAccount(active), active.PlanEnabled, active.ExpiresAt.Local().Format(time.RFC3339))
	}
	fmt.Fprintf(env.Stdout, "accounts    %d saved\n", len(accounts))
	for _, a := range accounts {
		mark := " "
		if a.Label == active.Label {
			mark = "*"
		}
		fmt.Fprintf(env.Stdout, "  %s %-24s %-32s plan=%v\n", mark, a.Label, displayAccount(a), a.PlanEnabled)
	}
	health := proxyHealth(ctx, *addr)
	if ok, _ := health["ok"].(bool); ok {
		fmt.Fprintf(env.Stdout, "proxy       %s  answering\n", *addr)
	} else {
		fmt.Fprintf(env.Stdout, "proxy       %s  not running\n", *addr)
	}
	fmt.Fprintf(env.Stdout, "codex       %s\n", firstNonEmptyCLI(info.Version, "not found"))
	fmt.Fprintf(env.Stdout, "profile     %s (installed=%v)\n", chatgptplan.ProfilePath(info.Home), fileExists(chatgptplan.ProfilePath(info.Home)))
	return 0
}

func planList(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan list", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan list: %v\n", err)
		return 1
	}
	accounts, err := st.Accounts()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan list: %v\n", err)
		return 1
	}
	active, _, _ := st.Active()
	if *asJSON {
		b, _ := json.MarshalIndent(accounts, "", "  ")
		fmt.Fprintln(env.Stdout, string(b))
		return 0
	}
	if len(accounts) == 0 {
		fmt.Fprintln(env.Stdout, "no saved ChatGPT plan account")
		return 0
	}
	for _, a := range accounts {
		mark := " "
		if a.Label == active.Label {
			mark = "*"
		}
		fmt.Fprintf(env.Stdout, "%s %-24s %-32s plan=%v default=%s\n", mark, a.Label, displayAccount(a), a.PlanEnabled, a.DefaultModel)
	}
	return 0
}

func planUse(ctx context.Context, env Env, args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(env.Stderr, "usage: cwl plan use LABEL")
		return 2
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan use: %v\n", err)
		return 1
	}
	if err := st.SetActive(args[0]); err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan use: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "ChatGPT plan: active account is %s\n", args[0])
	return 0
}

func planModels(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan models", flag.ContinueOnError)
	account := fs.String("account", "", "saved account label (default: active)")
	asJSON := fs.Bool("json", false, "machine-readable output")
	setDefault := fs.Bool("default", false, "save the first listed model as this account's default")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan models: %v\n", err)
		return 1
	}
	a, err := planAccount(st, *account)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan models: %v\n", err)
		return 1
	}
	models, err := planCatalog(ctx, st, a.Label)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan models: %v\n", err)
		return 1
	}
	if *setDefault && len(models) > 0 {
		if err := st.SetDefaultModel(a.Label, models[0].Slug); err != nil {
			fmt.Fprintf(env.Stderr, "cwl plan models: %v\n", err)
			return 1
		}
	}
	if *asJSON {
		b, _ := json.MarshalIndent(models, "", "  ")
		fmt.Fprintln(env.Stdout, string(b))
		return 0
	}
	for _, m := range models {
		fmt.Fprintf(env.Stdout, "%-32s %s\n", m.Slug, m.DisplayName)
	}
	return 0
}

func planInfer(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan infer", flag.ContinueOnError)
	account := fs.String("account", "", "saved account label (default: active)")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(env.Stderr, "usage: cwl plan infer MODEL (prompt on stdin)")
		return 2
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan infer: %v\n", err)
		return 1
	}
	a, err := planAccount(st, *account)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan infer: %v\n", err)
		return 1
	}
	prompt, err := io.ReadAll(io.LimitReader(env.input(), (4<<20)+1))
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan infer: %v\n", err)
		return 1
	}
	if len(prompt) > 4<<20 || strings.TrimSpace(string(prompt)) == "" {
		fmt.Fprintln(env.Stderr, "cwl plan infer: prompt must be nonempty and at most 4 MiB")
		return 2
	}
	p, err := st.EnsureGrant(ctx, a.Label)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan infer: %v\n", err)
		return 1
	}
	c, err := chatgptplan.New(p.Grant)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan infer: %v\n", err)
		return 1
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	err = c.StreamText(rctx, chatgptplan.TextRequest{Model: fs.Arg(0), Input: []chatgptplan.Message{{Role: "user", Content: string(prompt)}}}, func(s string) error {
		_, werr := fmt.Fprint(env.Stdout, s)
		return werr
	})
	if err != nil {
		fmt.Fprintf(env.Stderr, "\ncwl plan infer: %v\n", err)
		return 1
	}
	fmt.Fprintln(env.Stdout)
	return 0
}

func planServe(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan serve", flag.ContinueOnError)
	account := fs.String("account", "", "saved account label (default: active)")
	addr := fs.String("addr", chatgptplan.DefaultProxyAddr, "loopback host:port")
	concurrency := fs.Int("concurrency", chatgptplan.DefaultConcurrency, "maximum simultaneous turns (1–16)")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	if *concurrency < 1 || *concurrency > 16 {
		fmt.Fprintln(env.Stderr, "cwl plan serve: --concurrency must be between 1 and 16")
		return 2
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan serve: %v\n", err)
		return 1
	}
	a, err := planAccount(st, *account)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan serve: %v\n", err)
		return 1
	}
	token, err := st.ProxyToken()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan serve: %v\n", err)
		return 1
	}
	proxy, err := chatgptplan.NewProxy(token, st, a.Label)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan serve: %v\n", err)
		return 1
	}
	proxy.Log = func(s string) { fmt.Fprintln(env.Stdout, s) }
	proxy.MaxConcurrent = *concurrency
	if err := proxy.Serve(ctx, *addr); err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan serve: %v\n", err)
		return 1
	}
	return 0
}

func planInstall(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan install", flag.ContinueOnError)
	account := fs.String("account", "", "saved account label (default: active)")
	model := fs.String("model", "", "model slug (default: account default or first listed)")
	addr := fs.String("addr", chatgptplan.DefaultProxyAddr, "loopback provider address")
	noAgents := fs.Bool("no-subagents", false, "do not install the cwl-architect/developer/reviewer agent files")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan install: %v\n", err)
		return 1
	}
	a, err := planAccount(st, *account)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan install: %v\n", err)
		return 1
	}
	slug, models, err := installPlanProfile(ctx, st, a, *model, *addr, !*noAgents)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan install: %v\n", err)
		return 1
	}
	fmt.Fprintf(env.Stdout, "ChatGPT plan: %d model(s), profile model %s\n", len(models), slug)
	fmt.Fprintf(env.Stdout, "profile: %s\n", chatgptplan.ProfilePath(integration.Home()))
	fmt.Fprintln(env.Stdout, "run: cwl plan codex")
	return 0
}

func planUninstall(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan uninstall", flag.ContinueOnError)
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	if err := chatgptplan.RemoveProfile(integration.Home()); err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan uninstall: %v\n", err)
		return 1
	}
	if st, err := planStore(); err == nil {
		if err := os.Remove(filepath.Join(st.Dir(), "codex-catalog.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(env.Stderr, "cwl plan uninstall: catalog: %v\n", err)
			return 1
		}
	}
	fmt.Fprintln(env.Stdout, "ChatGPT plan: Codex profile, catalog and cwl agent files removed; credentials were not touched")
	return 0
}

func planCodex(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan codex", flag.ContinueOnError)
	account := fs.String("account", "", "saved account label (default: active)")
	model := fs.String("model", "", "model slug (default: account default or first listed)")
	addr := fs.String("addr", chatgptplan.DefaultProxyAddr, "loopback provider address")
	noAgents := fs.Bool("no-subagents", false, "do not install the cwl agent files")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	extra := fs.Args()
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan codex: %v\n", err)
		return 1
	}
	a, err := planAccount(st, *account)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan codex: %v\n", err)
		return 1
	}
	slug, _, err := installPlanProfile(ctx, st, a, *model, *addr, !*noAgents)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan codex: %v\n", err)
		return 1
	}
	token, err := st.ProxyToken()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan codex: %v\n", err)
		return 1
	}
	stop, err := ensurePlanProxy(ctx, env, st, a.Label, token, *addr)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan codex: %v\n", err)
		return 1
	}
	defer stop()
	info := integration.Discover(integration.Home())
	if info.Bin == "" {
		fmt.Fprintf(env.Stderr, "cwl plan codex: %s\n", firstNonEmptyCLI(info.Err, "Codex not found; install Codex CLI or set "+integration.EnvBin))
		return 1
	}
	argv := append([]string{"-p", chatgptplan.ProfileName}, extra...)
	cmd := exec.CommandContext(ctx, info.Bin, argv...)
	cmd.Stdin = env.input()
	cmd.Stdout = env.Stdout
	cmd.Stderr = env.Stderr
	cmd.Env = chatgptplan.CodexEnv(os.Environ(), token)
	fmt.Fprintf(env.Stdout, "ChatGPT plan: %s, model %s, account %s\n", info.Version, slug, a.Label)
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode()
		}
		fmt.Fprintf(env.Stderr, "cwl plan codex: %v\n", err)
		return 1
	}
	return 0
}

func planAppServer(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan app-server", flag.ContinueOnError)
	account := fs.String("account", "", "saved account label (default: active)")
	native := fs.String("native", "", "absolute path to the native Codex executable")
	model := fs.String("model", "", "model slug (default: account default or first listed)")
	addr := fs.String("addr", chatgptplan.DefaultProxyAddr, "loopback provider address")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	bin := *native
	if bin == "" {
		bin = integration.Discover(integration.Home()).Bin
	}
	if bin == "" || !filepath.IsAbs(bin) {
		fmt.Fprintln(env.Stderr, "cwl plan app-server: an absolute native Codex path is required (--native PATH)")
		return 2
	}
	st, err := planStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan app-server: %v\n", err)
		return 1
	}
	a, err := planAccount(st, *account)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan app-server: %v\n", err)
		return 1
	}
	slug, _, err := installPlanProfile(ctx, st, a, *model, *addr, true)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan app-server: %v\n", err)
		return 1
	}
	token, err := st.ProxyToken()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan app-server: %v\n", err)
		return 1
	}
	stop, err := ensurePlanProxy(ctx, env, st, a.Label, token, *addr)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan app-server: %v\n", err)
		return 1
	}
	defer stop()
	catalog := filepath.Join(st.Dir(), "codex-catalog.json")
	if err := chatgptplan.RunAppServer(ctx, bin, token, *addr, catalog, slug, env.input(), env.Stdout); err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan app-server: %v\n", err)
		return 1
	}
	return 0
}

// installPlanProfile writes the account catalog and Codex profile, then
// returns the selected model and the full list.
func installPlanProfile(ctx context.Context, st *chatgptplan.Store, a chatgptplan.Account, want, addr string, agents bool) (string, []chatgptplan.Model, error) {
	if err := chatgptplan.ValidateProxyAddr(addr); err != nil {
		return "", nil, err
	}
	models, err := planCatalog(ctx, st, a.Label)
	if err != nil {
		return "", nil, err
	}
	slug, err := writePlanProfile(ctx, st, a, want, addr, agents, models)
	return slug, models, err
}

// writePlanProfile is the offline half of install: it needs model metadata but
// no network, so a generated profile can be checked without a live grant.
func writePlanProfile(ctx context.Context, st *chatgptplan.Store, a chatgptplan.Account, want, addr string, agents bool, models []chatgptplan.Model) (string, error) {
	if len(models) == 0 {
		return "", errors.New("the account lists no model")
	}
	slug := want
	if slug == "" {
		slug = a.DefaultModel
	}
	if slug == "" {
		slug = models[0].Slug
	}
	found := false
	for _, m := range models {
		if m.Slug == slug {
			found = true
			break
		}
	}
	if !found {
		return "", fmt.Errorf("model %q is not listed for this account", slug)
	}
	info := integration.Discover(integration.Home())
	var bundled map[string]map[string]any
	if info.Bin != "" {
		tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		bundled = chatgptplan.BundledModels(tctx, info.Bin)
		cancel()
	}
	catalog, err := chatgptplan.CatalogJSONWith("", bundled, models)
	if err != nil {
		return "", err
	}
	catalogPath := filepath.Join(st.Dir(), "codex-catalog.json")
	if err := config.WriteFileAtomic(catalogPath, catalog); err != nil {
		return "", err
	}
	body := chatgptplan.ProfileTOML("http://"+addr+"/v1", catalogPath, slug)
	if _, err := chatgptplan.WriteProfile(info.Home, body); err != nil {
		return "", err
	}
	if agents {
		if err := chatgptplan.InstallAgents(info.Home); err != nil {
			return "", err
		}
	}
	if a.DefaultModel != slug {
		_ = st.SetDefaultModel(a.Label, slug)
	}
	return slug, nil
}

func planCatalog(ctx context.Context, st *chatgptplan.Store, label string) ([]chatgptplan.Model, error) {
	p, err := st.EnsureGrant(ctx, label)
	if err != nil {
		return nil, err
	}
	c, err := chatgptplan.New(p.Grant)
	if err != nil {
		return nil, err
	}
	rctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return c.Models(rctx)
}

// ensurePlanProxy reuses a healthy proxy for this account or starts one on the
// requested loopback address. The returned stop function only stops a proxy
// this call started.
func ensurePlanProxy(ctx context.Context, env Env, st *chatgptplan.Store, account, token, addr string) (func(), error) {
	if err := chatgptplan.ValidateProxyAddr(addr); err != nil {
		return nil, err
	}
	matches := func(h map[string]any) bool {
		return h["ok"] == true && h["backend"] == "chatgpt-plan" &&
			h["account"] == account && h["instance"] == chatgptplan.TokenID(token)
	}
	if h := proxyHealth(ctx, addr); h != nil {
		if matches(h) {
			return func() {}, nil
		}
		return nil, fmt.Errorf("another service owns %s; stop it or choose another --addr", addr)
	}
	proxy, err := chatgptplan.NewProxy(token, st, account)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	go func() { errCh <- proxy.Serve(runCtx, addr) }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			cancel()
			return nil, ctx.Err()
		case err := <-errCh:
			cancel()
			return nil, fmt.Errorf("proxy did not start: %w", err)
		default:
		}
		if matches(proxyHealth(ctx, addr)) {
			return func() {
				cancel()
				<-errCh
			}, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	return nil, fmt.Errorf("proxy did not answer on %s", addr)
}

// proxyHealth reads the unauthenticated loopback health record. It returns nil
// when nothing answers.
func proxyHealth(ctx context.Context, addr string) map[string]any {
	if chatgptplan.ValidateProxyAddr(addr) != nil {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, "http://"+addr+"/health", nil)
	if err != nil {
		return nil
	}
	client := &http.Client{
		Timeout:       1500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	var out map[string]any
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out) != nil {
		return nil
	}
	return out
}

func openAuthBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func displayAccount(a chatgptplan.Account) string {
	if strings.TrimSpace(a.Email) != "" {
		return a.Email
	}
	if len(a.Subject) > 12 {
		return a.Subject[:12] + "…"
	}
	return a.Subject
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func firstNonEmptyCLI(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

package cli

// `cwl install` is the one-time installer behind a double-click: it copies the
// executable to a stable per-user directory, writes the Codex profile and model
// catalog, installs the `codex` and `codex-native` launchers, repairs the user
// PATH, and verifies the result with Codex's own commands. Repeating it is the
// repair path; `cwl uninstall` reverses it.

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
)

// runInstall performs the install (default), --repair, or reports with --check.
func runInstall(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	check := fs.Bool("check", false, "verify the install and change nothing")
	quiet := fs.Bool("quiet", false, "print only failures (the double-click case)")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	if *check {
		return installStatus(ctx, env)
	}
	out := env.Stdout
	if *quiet {
		out = env.Stderr
	}
	paths, err := config.Resolve()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl install: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(out, "cwl %s — cài đặt cho người dùng hiện tại\n", Version)

	self, err := integration.InstallSelf(Version)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl install: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(out, "  thư mục   %s\n", self.Dir)
	if self.Copied {
		fmt.Fprintf(out, "  bản sao   %s (mới)\n", self.Exe)
	} else {
		fmt.Fprintf(out, "  bản sao   %s (giữ nguyên)\n", self.Exe)
	}

	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl install: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()

	info, err := mgr.InstallCodex(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl install: profile: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(out, "  codex     %s (%s)\n", valueOr(info.Bin, "chưa tìm thấy"), valueOr(info.Version, "-"))
	g, err := mgr.InstallCodexGlobal(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl install: launcher: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(out, "  lệnh      %s\n", g.CWL)
	fmt.Fprintf(out, "            %s\n", g.Launcher)
	fmt.Fprintf(out, "  native    %s\n", g.Native)
	fmt.Fprintf(out, "  PATH      %s\n", onOff(g.PATH))

	// Codex's own answer about the catalog, not cwl's claim about it.
	if d, derr := mgr.DiagnoseCodex(ctx); derr == nil {
		if d.CatalogErr != "" {
			fmt.Fprintf(env.Stderr, "  model     catalog: %s\n", d.CatalogErr)
		} else {
			fmt.Fprintf(out, "  model     %s\n", joinOr(d.Slugs, "-"))
		}
	}
	fmt.Fprintf(out, "  cấu hình  %s\n", paths.SettingsPath())
	if !*quiet {
		fmt.Fprintln(out, "")
		fmt.Fprintln(out, "Xong. Mở CMD hoặc PowerShell mới trong thư mục dự án, gõ: codex")
		fmt.Fprintln(out, "Codex gốc không qua cwl: codex-native")
	}
	return 0
}

// installStatus reports what is on disk without changing it.
func installStatus(ctx context.Context, env Env) int {
	bad := 0
	self := integration.InstallDir()
	exe := integration.InstalledExe()
	if fi, err := os.Stat(exe); err != nil || fi.IsDir() {
		fmt.Fprintf(env.Stdout, "FAIL  cwl.exe       %s (chưa cài)\n", exe)
		bad++
	} else {
		fmt.Fprintf(env.Stdout, "PASS  cwl.exe       %s\n", exe)
	}
	bin := integration.InstallBin()
	haveCodex := false
	for _, name := range []string{"cwl.cmd", "codex.cmd", "codex-native.cmd"} {
		p := bin + string(os.PathSeparator) + name
		if _, err := os.Stat(p); err != nil {
			fmt.Fprintf(env.Stdout, "FAIL  launcher      %s\n", p)
			bad++
			continue
		}
		fmt.Fprintf(env.Stdout, "PASS  launcher      %s\n", p)
		if name == "codex.cmd" {
			haveCodex = true
		}
	}
	if haveCodex && !integration.OnUserPATH(bin) {
		fmt.Fprintf(env.Stdout, "FAIL  PATH          %s chưa có trong PATH người dùng\n", bin)
		bad++
	} else if haveCodex {
		fmt.Fprintf(env.Stdout, "PASS  PATH          %s\n", bin)
	}
	info := integration.Discover(integration.Home())
	switch {
	case info.Bin == "":
		fmt.Fprintf(env.Stdout, "FAIL  codex gốc     %s\n", info.Err)
		bad++
	case !info.Installed:
		fmt.Fprintf(env.Stdout, "FAIL  profile       %s (chưa cài)\n", info.Profile)
		bad++
	default:
		fmt.Fprintf(env.Stdout, "PASS  profile       %s\n", info.Profile)
	}
	mgr, err := app.New(app.Options{Version: Version})
	if err == nil {
		defer mgr.Close()
		if d, derr := mgr.DiagnoseCodex(ctx); derr == nil && d.CatalogErr == "" {
			fmt.Fprintf(env.Stdout, "PASS  model         %s\n", joinOr(d.Slugs, "-"))
		} else if derr != nil {
			fmt.Fprintf(env.Stdout, "FAIL  model         %s\n", oneLine(derr))
			bad++
		}
	}
	if bad > 0 {
		fmt.Fprintf(env.Stdout, "\n%d mục cần sửa: chạy `cwl install`\n", bad)
		return 1
	}
	fmt.Fprintf(env.Stdout, "\nCài đặt OK — %s\n", self)
	return 0
}

// runUninstall reverses `cwl install`: both launchers, the PATH entry, the
// config marker and the cwl profile. The operator's own Codex, auth.json and
// unrelated files are never touched.
func runUninstall(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	all := fs.Bool("all", false, "also remove the installed cwl.exe")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl uninstall: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()
	_ = mgr.StopProvider()
	if g, err := mgr.UninstallCodexGlobal(); err != nil {
		fmt.Fprintf(env.Stderr, "cwl uninstall: %s\n", oneLine(err))
		return 1
	} else {
		fmt.Fprintf(env.Stdout, "removed  %s\n", g.CWL)
		fmt.Fprintf(env.Stdout, "removed  %s\n", g.Launcher)
		fmt.Fprintf(env.Stdout, "removed  %s\n", g.Native)
	}
	if _, err := mgr.RemoveCodex(); err != nil {
		fmt.Fprintf(env.Stdout, "note     %s\n", oneLine(err))
	}
	if *all {
		// The executable may still be running (this shell), so removal is best
		// effort and reported rather than pretended.
		if err := os.Remove(integration.InstalledExe()); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(env.Stdout, "note     cwl.exe vẫn đang dùng: %s\n", oneLine(err))
		}
	}
	fmt.Fprintln(env.Stdout, "Codex gốc, auth.json và các tệp khác không bị thay đổi.")
	return 0
}

// joinOr is the one listing helper the CLI prints with.
func joinOr(list []string, fallback string) string {
	if len(list) == 0 {
		return fallback
	}
	out := list[0]
	for _, s := range list[1:] {
		out += ", " + s
	}
	return out
}

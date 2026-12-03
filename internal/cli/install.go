package cli

// `cwl install` is the one-time installer behind a double-click: it copies the
// executable to a stable per-user directory, writes the Codex profile and model
// catalog, installs the `codex` and `codex-native` launchers, repairs the user
// PATH, and verifies the result with Codex's own commands. Repeating it is the
// repair path; `cwl uninstall` reverses it.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// runInstall performs the install (default), --repair, or reports with --check.
func runInstall(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	check := fs.Bool("check", false, "verify the install and change nothing")
	profileOnly := fs.Bool("profile-only", false, "install just the Web handoff profile and catalog")
	quiet := fs.Bool("quiet", false, "print only failures (the double-click case)")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	if *check {
		if *profileOnly {
			fmt.Fprintln(env.Stderr, "cwl install: --check and --profile-only are mutually exclusive")
			return 2
		}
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
	if *profileOnly {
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
		fmt.Fprintln(out, info.Profile)
		return 0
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

	// The release store is what `cwl up`, `cwl versions` and the rollback path
	// read. It is verified by starting that copy once, so a build that cannot
	// run is never made current over a working runtime.
	if err := mgr.InstallAndVerify(Version); err != nil {
		fmt.Fprintf(env.Stderr, "cwl install: release: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(out, "  release   %s → %s\n", Version, mgr.RunningExe())
	info, err := mgr.InstallCodex(ctx)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl install: profile: %s\n", oneLine(err))
		return 1
	}
	if err := mgr.SelfCheck(); err != nil {
		fmt.Fprintf(env.Stderr, "cwl install: %s\n", oneLine(err))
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

// installStatus reports what is on disk without changing it: no install, no
// migration, no credential, no write. It also answers the two questions the
// operator's incident turned on — is the installed cwl.exe this release, and
// does the profile point at this install — because a stale binary and a foreign
// catalog both produce "it works" followed by "nothing happens".
func installStatus(ctx context.Context, env Env) int {
	bad := 0
	fail := func(row, msg string, args ...any) {
		fmt.Fprintf(env.Stdout, "FAIL  %-10s %s\n", row, fmt.Sprintf(msg, args...))
		bad++
	}
	pass := func(row, msg string, args ...any) {
		fmt.Fprintf(env.Stdout, "PASS  %-10s %s\n", row, fmt.Sprintf(msg, args...))
	}
	exe := integration.InstalledExe()
	if fi, err := os.Stat(exe); err != nil || fi.IsDir() {
		fail("cwl.exe", "%s (chưa cài)", exe)
	} else if got, err := fileSHA256(exe); err != nil {
		fail("cwl.exe", "%s: %s", exe, oneLine(err))
	} else if self := integration.SelfHash(); self != "" && !strings.EqualFold(got, self) {
		fail("cwl.exe", "%s KHÁC binary đang chạy (sha256 %s, cần %s): chạy `cwl install` để cập nhật", exe, got[:12], self[:12])
	} else {
		pass("cwl.exe", "%s (sha256 %s)", exe, got[:12])
	}
	bin := integration.InstallBin()
	haveCodex := false
	for _, name := range []string{"cwl.cmd", "codex.cmd", "codex-native.cmd"} {
		p := filepath.Join(bin, name)
		if _, err := os.Stat(p); err != nil {
			fail("launcher", "%s", p)
			continue
		}
		pass("launcher", "%s", p)
		if name == "codex.cmd" {
			haveCodex = true
		}
	}
	if haveCodex && !integration.OnUserPATH(bin) {
		fail("PATH", "%s chưa có trong PATH người dùng", bin)
	} else if haveCodex {
		pass("PATH", "%s", bin)
	}
	info := integration.Discover(integration.Home())
	switch {
	case info.Bin == "":
		fail("codex gốc", "%s", info.Err)
	case !info.Installed:
		fail("profile", "%s (chưa cài)", info.Profile)
	default:
		pass("profile", "%s", info.Profile)
	}
	paths, perr := config.Resolve()
	if perr != nil {
		fail("cấu hình", "%s", oneLine(perr))
	}
	// The profile must name this release's catalog: a profile written by an
	// older install calls a model row this build no longer serves.
	if info.Installed && perr == nil {
		if want := localapi.CatalogPath(paths); !integration.ProfileNames(info.Profile, want) {
			fail("model", "%s không trỏ tới %s", info.Profile, want)
		}
	}
	mgr, err := app.New(app.Options{Version: Version, NoSeed: true})
	if err != nil {
		fail("cấu hình", "%s", oneLine(err))
	} else {
		defer mgr.Close()
		if st, serr := mgr.Settings(); serr != nil {
			fail("cấu hình", "%s", oneLine(serr))
		} else if st.Active != "" {
			if _, ok := st.Connection(st.Active); !ok {
				fail("cấu hình", "kết nối mặc định %q không còn trong cấu hình", st.Active)
			}
		}
		if d, derr := mgr.DiagnoseCodex(ctx); derr != nil {
			fail("model", "%s", oneLine(derr))
		} else if d.CatalogErr != "" {
			fail("model", "catalog: %s", d.CatalogErr)
		} else {
			pass("model", "%s", joinOr(d.Slugs, "-"))
		}
	}
	if bad > 0 {
		fmt.Fprintf(env.Stdout, "\n%d mục cần sửa: chạy `cwl install`\n", bad)
		return 1
	}
	fmt.Fprintf(env.Stdout, "\nCài đặt OK — %s\n", integration.InstallDir())
	return 0
}

// fileSHA256 is the identity `install --check` compares with the release hash.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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

package integration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// Global is what a per-user install looks like: one profile inside CODEX_HOME
// (so the cwl profile never has to be named on the command line), one stable
// executable, three launchers on the user's PATH — `cwl` (this program),
// `codex` (this provider) and `codex-native` (the operator's own Codex,
// untouched) — and a reversible marker in config.toml.
type Global struct {
	Home     string `json:"home"`
	Profile  string `json:"profile"`
	CWL      string `json:"cwl_launcher,omitempty"`
	Launcher string `json:"launcher,omitempty"`
	Native   string `json:"native_launcher,omitempty"`
	// LauncherDir is the user-level bin directory put on PATH.
	LauncherDir string `json:"launcher_dir,omitempty"`
	PATH        bool   `json:"path"`
	// Native is the operator's own Codex executable, recorded for the launcher.
	NativeBin string `json:"native,omitempty"`
	// Exe is the installed cwl.exe both launchers call.
	Exe string `json:"exe,omitempty"`
}

// The three commands: `cwl` is this program (its exe sits in the install root,
// not the bin directory PATH holds, so it needs the launcher too), `codex` is
// the everyday one (native Codex on this provider), `codex-native` is the
// operator's own Codex with nothing layered on it. `.cmd` is what CMD and
// PowerShell 5.1 both run without a policy change.
const (
	cwlLauncherName    = "cwl.cmd"
	launcherName       = "codex.cmd"
	nativeLauncherName = "codex-native.cmd"
)

// InstallGlobal writes the profile, both launchers, the user PATH entry and the
// config marker, and reports exactly what it did. Repeating it is safe: it
// replaces a launcher it wrote, and a file it did not write stops it.
func InstallGlobal(home, base, catalog string) (Global, error) {
	g := Global{Home: home, Profile: ProfilePath(home), LauncherDir: InstallBin()}
	if home == "" {
		return g, errors.New("codex: CODEX_HOME is not known")
	}
	info := Discover(home)
	g.NativeBin = info.Bin
	g.Exe = InstalledExe()
	if _, err := Install(home, base, catalog); err != nil {
		return g, err
	}
	if g.LauncherDir == "" || g.Exe == "" {
		return g, errors.New("codex: no per-user installation directory could be resolved")
	}
	if err := os.MkdirAll(g.LauncherDir, 0o700); err != nil {
		return g, fmt.Errorf("codex: create %s: %w", g.LauncherDir, err)
	}
	if _, err := os.Stat(g.Exe); err != nil {
		return g, fmt.Errorf("codex: %s is not installed yet; run cwl install first (%w)", g.Exe, err)
	}
	if g.NativeBin != "" {
		if err := RecordNative(g.NativeBin); err != nil {
			return g, err
		}
	}
	g.CWL = filepath.Join(g.LauncherDir, cwlLauncherName)
	g.Launcher = filepath.Join(g.LauncherDir, launcherName)
	g.Native = filepath.Join(g.LauncherDir, nativeLauncherName)
	if err := writeAtomic(g.CWL, []byte(cwlLauncherScript(g.Exe))); err != nil {
		return g, err
	}
	if err := writeAtomic(g.Launcher, []byte(launcherScript(g.NativeBin))); err != nil {
		return g, err
	}
	if err := writeAtomic(g.Native, []byte(nativeLauncherScript())); err != nil {
		return g, err
	}
	path, err := installPATH(g.LauncherDir)
	if err != nil {
		return g, err
	}
	g.PATH = path
	// A repair must not leave the pre-0.7 directory behind, where a stale
	// cwl-codex.cmd would shadow nothing but still sit first on PATH.
	if old := legacyBin(); old != "" && !strings.EqualFold(old, g.LauncherDir) {
		_ = uninstallPATH(old)
	}
	if err := addConfigMarker(filepath.Join(home, "config.toml")); err != nil {
		return g, err
	}
	return g, nil
}

// UninstallGlobal removes only what InstallGlobal added: both launchers, the
// PATH entry and the marker. The profile is left to `codex remove`, which
// already refuses a file it did not write.
func UninstallGlobal(home string) (Global, error) {
	g := Global{Home: home, Profile: ProfilePath(home), LauncherDir: InstallBin()}
	if g.LauncherDir != "" {
		for _, name := range []string{cwlLauncherName, launcherName, nativeLauncherName, "cwl-codex.cmd"} {
			p := filepath.Join(g.LauncherDir, name)
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			if !strings.Contains(string(b), launcherMark) {
				continue
			}
			if err := os.Remove(p); err != nil {
				return g, err
			}
		}
		if err := uninstallPATH(g.LauncherDir); err != nil {
			return g, err
		}
		// The dir the pre-0.7 build left on PATH, so a repaired install does not
		// keep two entries.
		_ = uninstallPATH(legacyBin())
	}
	if err := removeConfigMarker(filepath.Join(home, "config.toml")); err != nil {
		return g, err
	}
	_ = RecordNative("")
	return g, nil
}

// installPATH and uninstallPATH are the user PATH writes a global install
// performs; a test swaps them so it never edits the operator's real PATH.
var (
	installPATH = func(dir string) (bool, error) {
		if underTest() {
			return false, errors.New("codex: refusing to edit the user PATH from a test build")
		}
		return ensureUserPATH(dir)
	}
	uninstallPATH = func(dir string) error {
		if underTest() {
			return nil
		}
		return removeUserPATH(dir)
	}
)

// underTest reports whether this process is a `go test` binary. A PATH entry is
// an operator-visible, machine-wide mutation, so a test build never performs
// one even if a handler it reaches would: the same class of bug that installed
// a test binary must not be able to rewrite PATH either.
func underTest() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	base := strings.ToLower(filepath.Base(exe))
	return strings.HasSuffix(base, ".test.exe") || strings.HasSuffix(base, ".test") ||
		strings.Contains(strings.ToLower(exe), string(os.PathSeparator)+"go-build"+string(os.PathSeparator))
}

// launcherMark identifies a script cwl wrote; removal checks it.
const launcherMark = "generated by cwl"

// cwlLauncherScript makes `cwl` reachable: the executable lives in the install
// root while PATH holds only the bin directory beside this script. `%*` forwards
// every argument unchanged and the exit code is the program's own.
func cwlLauncherScript(exe string) string {
	return "@echo off\r\n" +
		"rem " + launcherMark + " (Codex Web Lite). Remove with: cwl uninstall\r\n" +
		"rem This program: install, setup, provider, tunnel, web, doctor.\r\n" +
		"\"" + exe + "\" %*\r\n"
}

// launcherScript is the everyday `codex`: the operator's own Codex started
// directly in the current project directory, with no shim, no supervisor and no
// extra process in the path. Codex selects the cwl backend from the profile the
// installer wrote and the runtime is started by whatever serves it, so a crash
// in this launcher is not a crash in the thing that answers turns.
func launcherScript(nativeBin string) string {
	return "@echo off\r\n" +
		"rem " + launcherMark + " (Codex Web Lite). Remove with: cwl uninstall\r\n" +
		"rem Your own Codex with the cwl profile; plain Codex is `codex-native`.\r\n" +
		"\"" + nativeBin + "\" %*\r\n"
}

// nativeLauncherScript runs the operator's Codex exactly as installed: the
// recorded absolute path, so it can never re-enter this shim.
func nativeLauncherScript() string {
	p := NativeExe()
	return "@echo off\r\n" +
		"rem " + launcherMark + " (Codex Web Lite). Remove with: cwl uninstall\r\n" +
		"rem The operator's own Codex, unchanged: no cwl profile, no provider.\r\n" +
		"for /f \"usebackq delims=\" %%p in (\"" + p + "\") do @\"%%~p\" %*\r\n"
}

// legacyBin is where the previous build put its launcher; an upgrade removes it
// from PATH so the operator cannot keep calling a stale shim.
func legacyBin() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(base), "Programs", "cwl", "bin")
}

// Diagnose answers, with Codex's own commands, the two questions that decide
// whether `/model` can ever show cwl:
//
//   - `codex -p cwl debug prompt-input` proves the profile parses and loads (its
//     output is discarded). `debug models` does not take --profile, and running
//     it with one is a hard error, which is why the two steps differ.
//   - `codex debug models -c model_catalog_json=<catalog>` renders the catalog
//     file cwl wrote, so a rejected or empty catalog is visible as Codex's own
//     answer rather than a claim by cwl.
func Diagnose(ctx context.Context, home, catalogFile string) (Diag, error) {
	info := Discover(home)
	d := Diag{Codex: info, CatalogFile: catalogFile}
	if info.Bin == "" {
		return d, errors.New("codex: " + info.Err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	probe := exec.CommandContext(ctx, info.Bin, "-p", ProfileName, "debug", "prompt-input")
	probe.Stdin = strings.NewReader("\n")
	if out, err := probe.CombinedOutput(); err != nil {
		return d, fmt.Errorf("Codex rejected the cwl profile: %s", strings.TrimSpace(string(out)+" "+oneLine(err)))
	}
	d.ProfileOK = true

	out, err := exec.CommandContext(ctx, info.Bin, "debug", "models",
		"-c", "model_catalog_json="+quoteTOML(d.CatalogFile)).Output()
	if err != nil {
		d.CatalogErr = oneLine(err)
		return d, nil
	}
	d.Slugs, d.CatalogErr = localapi.CatalogSlugs(out)
	return d, nil
}

// Diag is Codex's own answer about the cwl profile.
type Diag struct {
	Codex       Info     `json:"codex"`
	ProfileOK   bool     `json:"profile_ok"`
	CatalogFile string   `json:"catalog_file"`
	Slugs       []string `json:"slugs"`
	CatalogErr  string   `json:"catalog_error,omitempty"`
}

// quoteTOML renders a Windows path as a TOML string for -c.
func quoteTOML(p string) string { return `"` + strings.ReplaceAll(p, `\`, `\\`) + `"` }

// ensureUserPATH appends dir to the per-user PATH when it is missing and
// reports whether the entry is now present. It writes HKCU, never HKLM, and
// never fires a system-wide environment broadcast.
func ensureUserPATH(dir string) (bool, error) {
	if runtime.GOOS != "windows" {
		return false, errors.New("codex: user PATH integration is implemented for Windows; on this platform add " + dir + " to PATH yourself")
	}
	return setUserPATH(dir, true)
}

func removeUserPATH(dir string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	_, err := setUserPATH(dir, false)
	return err
}

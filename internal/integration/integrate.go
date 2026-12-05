// Package codex installs and removes the Codex-side half of Codex Web Lite:
// one profile file inside the operator's CODEX_HOME, one generated model
// catalog, and nothing else. It never edits config.toml, never reads auth.json,
// never patches a binary, and never rewrites unrelated profiles — removal puts
// the tree back exactly as it was.
package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// ProfileName is the file Codex layers when started as `codex -p cwl`.
const ProfileName = "cwl"

// EnvBin lets the operator name a Codex executable the PATH does not carry.
const EnvBin = "CWL_CODEX_BIN"

// Info is what detection found.
type Info struct {
	Bin     string `json:"bin,omitempty"`
	Version string `json:"version,omitempty"`
	Home    string `json:"home"`
	Profile string `json:"profile"`
	// Installed reports the profile file's presence.
	Installed bool   `json:"installed"`
	Err       string `json:"error,omitempty"`
}

// Discover locates Codex: env override, then PATH, then the Windows app
// package installation. Absence is reported, never guessed past.
func Discover(home string) Info {
	info := Info{Home: home}
	if bin := strings.TrimSpace(os.Getenv(EnvBin)); bin != "" {
		info.Bin = bin
	} else if p, err := exec.LookPath("codex"); err == nil && !ownLauncher(p) {
		info.Bin = p
	} else if p := RecordedNative(); p != "" {
		// PATH now names cwl's own `codex.cmd`: the native binary it forwards to
		// is the one to ask, never the shim (which would call cwl again).
		info.Bin = p
	} else if p := windowsApp(); p != "" {
		info.Bin = p
	} else if p := userLocalCodex(); p != "" {
		info.Bin = p
	}
	info.Profile = ProfilePath(home)
	if _, err := os.Stat(info.Profile); err == nil {
		info.Installed = true
	}
	if info.Bin == "" {
		info.Err = "codex is not on PATH and no app package was found; install Codex CLI or set " + EnvBin
		return info
	}
	if !filepath.IsAbs(info.Bin) || ownLauncher(info.Bin) || sameExecutable(info.Bin) ||
		runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(info.Bin), ".exe") {
		info.Bin = ""
		info.Err = "an absolute native Codex executable is required; set " + EnvBin
		return info
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// WaitDelay: a shim that leaves a pipe open (cwl's own codex.cmd forwards to
	// a supervisor) must not hold this probe past its deadline.
	cmd := exec.CommandContext(ctx, info.Bin, "--version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		info.Err = "codex --version failed: " + oneLine(err)
		return info
	}
	info.Version = strings.TrimSpace(string(out))
	return info
}

func sameExecutable(path string) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	if strings.EqualFold(filepath.Clean(path), filepath.Clean(self)) {
		return true
	}
	a, errA := os.Stat(path)
	b, errB := os.Stat(self)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

// ownLauncher reports a `codex` found inside cwl's own install: running it from
// here would call this process again, so it is never the Codex cwl speaks to.
func ownLauncher(path string) bool {
	bin := InstallBin()
	if bin == "" {
		return false
	}
	rel, err := filepath.Rel(bin, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// versionRe reads the CLI banner, e.g. "codex-cli 0.171.0".
var versionRe = regexp.MustCompile(`\d+\.\d+\.\d+([-.][0-9A-Za-z.]+)?`)

// Semver extracts the numeric version from a banner, or "".
func Semver(banner string) string { return versionRe.FindString(banner) }

// ProfilePath is the profile file Codex layers with `-p cwl`.
func ProfilePath(home string) string { return filepath.Join(home, ProfileName+".config.toml") }

// ProfileNames reports whether profile still points at catalogPath, i.e. the
// profile was written by this install rather than an older one.
func ProfileNames(profile, catalogPath string) bool {
	b, err := os.ReadFile(profile)
	if err != nil || catalogPath == "" {
		return false
	}
	return strings.Contains(string(b), catalogPath) || strings.Contains(string(b), strings.ReplaceAll(catalogPath, `\`, `\\`))
}

// Install writes the profile and catalog for this provider and returns the
// paths. base is the provider root (e.g. http://127.0.0.1:8766/v1).
func Install(home, base, catalogPath string) (Info, error) {
	if home == "" {
		return Info{}, errors.New("codex: CODEX_HOME is not known")
	}
	if !localapi.FileExists(catalogPath) {
		return Info{}, fmt.Errorf("codex: model catalog %s is missing; refresh the model catalog first", catalogPath)
	}
	if _, err := os.Stat(home); err != nil {
		return Info{}, fmt.Errorf("codex: CODEX_HOME %s does not exist: %w", home, err)
	}
	body := localapi.ProviderTOML(base, catalogPath)
	if err := checkOwnedFile(ProfilePath(home), "Written by cwl"); err != nil {
		return Info{}, err
	}
	if err := writeAtomic(ProfilePath(home), []byte(body)); err != nil {
		return Info{}, err
	}
	return Discover(home), nil
}

func checkOwnedFile(path, marker string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("codex: %s is not a regular managed file", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Contains(b, []byte(marker)) {
		return fmt.Errorf("codex: %s was not written by cwl; leaving it untouched", path)
	}
	return nil
}

// Remove deletes only the profile this package wrote. A file that does not
// carry the cwl header is left alone and reported, because it is not ours.
func Remove(home string) (Info, error) {
	p := ProfilePath(home)
	if b, err := os.ReadFile(p); err == nil && !bytes.Contains(b, []byte("Written by cwl")) {
		return Info{Home: home, Profile: p}, fmt.Errorf("codex: %s was not written by cwl; leaving it untouched", p)
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Info{Home: home, Profile: p}, err
	}
	return Discover(home), nil
}

// writeAtomic replaces one file inside an existing directory.
func writeAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return fmt.Errorf("codex: create temp beside %s: %w", path, err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// windowsApp finds the Codex app package's bundled CLI. The package repository
// key names the installed package; a glob over WindowsApps cannot see it because
// that directory refuses enumeration to a standard user.
func windowsApp() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	root := os.Getenv("ProgramFiles")
	if root == "" {
		return ""
	}
	for _, name := range appPackageNames() {
		if !strings.HasPrefix(name, "OpenAI.Codex_") {
			continue
		}
		bin := filepath.Join(root, "WindowsApps", name, "app", "resources", "codex.exe")
		if localapi.FileExists(bin) {
			return bin
		}
	}
	pkgs, err := filepath.Glob(filepath.Join(root, "WindowsApps", "OpenAI.Codex_*"))
	if err != nil {
		return ""
	}
	for _, p := range pkgs {
		bin := filepath.Join(p, "app", "resources", "codex.exe")
		if localapi.FileExists(bin) {
			return bin
		}
	}
	return ""
}

// userLocalCodex finds the per-user Codex install. A shell whose PATH predates
// that install cannot see `codex`, and the operator should not have to open a
// new terminal for cwl to find what `codex` already works with.
func userLocalCodex() string {
	base := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if base == "" {
		return ""
	}
	for _, rel := range []string{
		filepath.Join("Programs", "OpenAI", "Codex", "bin", "codex.exe"),
		filepath.Join("Programs", "OpenAI", "Codex", "codex.exe"),
	} {
		if p := filepath.Join(base, rel); localapi.FileExists(p) {
			return p
		}
	}
	return ""
}

// StateDir is this install's private directory (settings, secrets, tokens):
// the directory a contained command must not read.
func StateDir() string {
	if p, err := config.Resolve(); err == nil {
		return p.Root
	}
	return ""
}

// Home resolves the Codex home: CODEX_HOME when set, otherwise ~/.codex.
func Home() string {
	if h := strings.TrimSpace(os.Getenv("CODEX_HOME")); h != "" {
		return h
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(u, ".codex")
}

func oneLine(err error) string {
	if err == nil {
		return ""
	}
	return strings.Join(strings.Fields(err.Error()), " ")
}

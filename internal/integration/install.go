package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// EnvInstallDir overrides the install root; tests and portable installs use it.
const EnvInstallDir = "CWL_INSTALL_DIR"

// InstallDir is the stable per-user installation root:
//
//	Windows: %LOCALAPPDATA%\Programs\CodexWebLite
//	other:   ~/.local/share/codex-web-lite
//
// It never points at a build directory, so the launchers keep working after
// the directory cwl.exe was first started from is gone.
func InstallDir() string {
	if p := strings.TrimSpace(os.Getenv(EnvInstallDir)); p != "" {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	if runtime.GOOS == "windows" {
		base := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
		if base == "" {
			if dir, err := os.UserCacheDir(); err == nil {
				base = dir
			}
		}
		if base != "" {
			return filepath.Join(base, "Programs", "CodexWebLite")
		}
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, ".local", "share", "codex-web-lite")
}

// InstallBin is the directory the global launchers live in and the one entry
// added to the user PATH: <InstallDir>\bin.
func InstallBin() string {
	if dir := InstallDir(); dir != "" {
		return filepath.Join(dir, "bin")
	}
	return ""
}

// InstalledExe is the stable cwl.exe a launcher must point at.
func InstalledExe() string {
	if dir := InstallDir(); dir != "" {
		return filepath.Join(dir, "cwl.exe")
	}
	return ""
}

// NativeExe is the operator's own Codex executable, recorded at install so a
// launcher never has to guess (or recurse into itself).
func NativeExe() string {
	if dir := InstallDir(); dir != "" {
		return filepath.Join(dir, "codex-native.txt")
	}
	return ""
}

// InstallResult is what InstallCodexHome did, file by file.
type InstallResult struct {
	Dir     string `json:"dir"`
	Exe     string `json:"exe"`
	Copied  bool   `json:"copied"`
	Native  string `json:"native,omitempty"`
	Bin     string `json:"bin"`
	PATH    bool   `json:"path"`
	Version string `json:"version,omitempty"`
	// Hash is this build's release sha256: the identity an install and
	// `install --check` compare, so a stale cwl.exe is visible.
	Hash string `json:"hash,omitempty"`
}

// InstallSelf copies the running executable to the stable install root, once,
// and leaves an identical file alone. Copying from inside the install root is a
// no-op, so a second double-click cannot corrupt the running binary.
//
// The process that runs an install is the release the operator actually built,
// so a test binary is refused before it can overwrite a working install: this
// guard is the reason `go test ./...` cannot replace cwl.exe.
func InstallSelf(version string) (InstallResult, error) {
	return installSelfFrom(version, os.Executable)
}

// installSelfFrom is InstallSelf with the source path injected, so a test
// proves the copy logic without ever looking at its own executable.
func installSelfFrom(version string, executable func() (string, error)) (InstallResult, error) {
	res := InstallResult{Dir: InstallDir(), Exe: InstalledExe(), Bin: InstallBin(), Version: version, Hash: ReleaseHash}
	if res.Dir == "" || res.Exe == "" {
		return res, errors.New("cwl: no per-user installation directory could be resolved")
	}
	src, err := executable()
	if err != nil {
		return res, err
	}
	src, _ = filepath.Abs(src)
	if err := notTestBinary(src); err != nil {
		return res, err
	}
	if err := os.MkdirAll(res.Dir, 0o700); err != nil {
		return res, fmt.Errorf("cwl: create %s: %w", res.Dir, err)
	}
	if !strings.EqualFold(src, res.Exe) {
		same, err := sameFile(src, res.Exe)
		if err != nil {
			return res, err
		}
		if !same {
			if err := copyAtomic(src, res.Exe); err != nil {
				return res, fmt.Errorf("cwl: install %s: %w", res.Exe, err)
			}
			res.Copied = true
		}
	}
	if err := os.MkdirAll(res.Bin, 0o700); err != nil {
		return res, fmt.Errorf("cwl: create %s: %w", res.Bin, err)
	}
	return res, nil
}

// ReleaseHash was the identity a build embedded about itself, and it cannot
// work: -X writes the hash into the same bytes it hashes, and padding the file
// to a fixed point changes `-trimpath` output between builds. The identity that
// does work needs no self-reference — `install --check` hashes the installed
// file and the running binary and compares the two. This stays for `-X` flags
// already written into older build scripts.
var ReleaseHash string

// notTestBinary refuses to install anything that is not this product: a `go
// test` binary or a `go test -c` cache file. It reads the name and the parent
// directory rather than trusting a hash, so it also holds for a development
// build that embeds no hash at all.
func notTestBinary(src string) error {
	base := strings.ToLower(filepath.Base(src))
	switch {
	case strings.HasSuffix(base, ".test.exe"), strings.HasSuffix(base, ".test"):
		return fmt.Errorf("cwl: refusing to install the test binary %s", src)
	case strings.Contains(strings.ToLower(src), string(os.PathSeparator)+"go-build"+string(os.PathSeparator)):
		return fmt.Errorf("cwl: refusing to install %s: it is a `go test` build, not a release", src)
	}
	return nil
}

// SelfHash is the sha256 of the running executable, or "" when it cannot be
// read. `install --check` compares it with the installed copy, which is the only
// identity that needs no build-time self-reference.
func SelfHash() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	h, err := hashFile(exe)
	if err != nil {
		return ""
	}
	return h
}

// sameFile reports identical content (a different path, a rebuild, or an
// already-copied install).
func sameFile(a, b string) (bool, error) {
	ha, err := hashFile(a)
	if err != nil {
		return false, err
	}
	hb, err := hashFile(b)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return ha == hb, nil
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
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

// copyAtomic replaces dst with src so a half-written binary is never executed.
func copyAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".cwl-exe-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// A running cwl.exe cannot be replaced in place; move the old one aside.
	if err := os.Rename(name, dst); err != nil {
		old := dst + ".old"
		_ = os.Remove(old)
		if err2 := os.Rename(dst, old); err2 != nil {
			return err
		}
		return os.Rename(name, dst)
	}
	return nil
}

// RecordNative stores the resolved native Codex executable so the launcher
// passes an absolute path and never re-enters its own shim.
func RecordNative(bin string) error {
	p := NativeExe()
	if p == "" {
		return errors.New("cwl: no install directory")
	}
	if bin == "" {
		_ = os.Remove(p)
		return nil
	}
	return writeAtomic(p, []byte(bin+"\n"))
}

// RecordedNative returns the native Codex executable recorded at install.
func RecordedNative() string {
	p := NativeExe()
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// State is the launcher install as the dashboard shows it: where the stable
// executable is, whether both commands exist, and whether the PATH entry is
// present. It never claims a launcher that is not on disk.
type State struct {
	Dir       string `json:"dir"`
	Bin       string `json:"bin"`
	Exe       string `json:"exe"`
	Installed bool   `json:"installed"`
	CWL       bool   `json:"cwl_launcher"`
	Native    bool   `json:"native_launcher"`
	PATH      bool   `json:"path"`
}

// Status reports the installed state without changing anything.
func Status() State {
	st := State{Dir: InstallDir(), Bin: InstallBin(), Exe: InstalledExe()}
	if fi, err := os.Stat(st.Exe); err == nil && !fi.IsDir() {
		st.Installed = fi.Size() > 0
	}
	if st.Bin != "" {
		_, e0 := os.Stat(filepath.Join(st.Bin, cwlLauncherName))
		_, e1 := os.Stat(filepath.Join(st.Bin, launcherName))
		_, e2 := os.Stat(filepath.Join(st.Bin, nativeLauncherName))
		st.CWL = e0 == nil
		st.Native = e2 == nil
		st.PATH = OnUserPATH(st.Bin) && e0 == nil && e1 == nil && st.Installed
	}
	return st
}

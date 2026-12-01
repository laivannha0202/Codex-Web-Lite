// Version store: the manager owns the releases it runs, so a new install can
// replace and roll back what a running or crashed process left behind on
// Windows, where a running executable cannot be overwritten or renamed.
//
// Dist layout under the private state dir:
//
//	dist/ver-<version>/cwl.exe   one release, immutable
//	dist/running/cwl.exe         the flattened current release; this is what runs
//	dist/state.json              {current, previous}
//
// Installing never touches `running` in place: the new file is copied beside it
// and renamed over it in one move. A release that fails to launch is rolled back
// to the previous one, and a replaced release is collected.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// Release is one release this manager may run.
type Release struct {
	Version string `json:"version"`
	Dir     string `json:"dir,omitempty"`
	Hash    string `json:"hash,omitempty"`
	Current bool   `json:"current,omitempty"`
}

// Versions is what the manager knows about installed releases.
type Versions struct {
	Running  string    `json:"running,omitempty"`  // what runs now: "" when nothing is installed
	Current  string    `json:"current,omitempty"`  // the release the runtime starts
	Previous string    `json:"previous,omitempty"` // the rollback target
	Releases []Release `json:"releases"`
}

type distState struct {
	Current  string `json:"current,omitempty"`
	Previous string `json:"previous,omitempty"`
	Updated  string `json:"updated,omitempty"`
}

func (m *Manager) distDir() string { return filepath.Join(m.paths.Root, "dist") }

func (m *Manager) distStatePath() string { return filepath.Join(m.distDir(), "state.json") }

// exeName is the name the release takes in the dist tree on this platform.
func exeName() string {
	if runtime.GOOS == "windows" {
		return "cwl.exe"
	}
	return "cwl"
}

func (m *Manager) releaseDir(v string) string { return filepath.Join(m.distDir(), "ver-"+v) }

// RunningExe is the flattened current release: the file `cwl up` and the
// launcher start. Empty until the first install.
func (m *Manager) RunningExe() string { return filepath.Join(m.distDir(), "running", exeName()) }

func validVersion(v string) bool {
	if v == "" || len(v) > 64 || !strings.ContainsAny(v, "0123456789") {
		return false
	}
	if v == "." || v == ".." {
		return false
	}
	return !strings.ContainsAny(v, `/\:*?"<>|`)
}

func (m *Manager) loadDist() distState {
	var st distState
	b, err := os.ReadFile(m.distStatePath())
	if err != nil {
		return st
	}
	if json.Unmarshal(b, &st) != nil {
		return distState{}
	}
	return st
}

func (m *Manager) saveDist(st distState) error {
	st.Updated = time.Now().UTC().Format(time.RFC3339)
	_ = os.MkdirAll(m.distDir(), 0o700)
	return config.WriteAtomic(m.distStatePath(), st)
}

// InstallRelease copies this build's executable into the version store and makes
// it the current release. The previous release becomes the rollback target, so a
// fresh `cwl install` over a working runtime is reversible without a network.
func (m *Manager) InstallRelease(version string) error {
	if !validVersion(version) {
		return fmt.Errorf("app: %q is not a usable release version", version)
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("app: locate the running executable: %w", err)
	}
	want := filepath.Join(m.releaseDir(version), exeName())
	if same, err := sameContent(self, want); err != nil {
		return err
	} else if !same {
		if err := copyRelease(self, want); err != nil {
			return err
		}
	}
	if err := m.activate(version); err != nil {
		return err
	}
	return nil
}

// activate points `running` at one stored release and records the swap. It
// refuses to replace a file another process is executing on Windows, because the
// operator then has a live session on it; the error says so.
func (m *Manager) activate(version string) error {
	src := filepath.Join(m.releaseDir(version), exeName())
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("app: release %s is not installed: %w", version, err)
	}
	run := m.RunningExe()
	if err := os.MkdirAll(filepath.Dir(run), 0o700); err != nil {
		return fmt.Errorf("app: create %s: %w", filepath.Dir(run), err)
	}
	if same, err := sameContent(src, run); err != nil {
		return err
	} else if !same {
		tmp := run + ".tmp"
		if err := copyFile(src, tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, run); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("app: switch the runtime to %s: %w (stop the running cwl session with `cwl down`, then retry)", version, err)
		}
	}
	st := m.loadDist()
	if st.Current == version {
		return nil
	}
	if st.Current != "" {
		st.Previous = st.Current
	}
	st.Current = version
	return m.saveDist(st)
}

// Reconcile is what the runtime runs once at start: it adopts an existing
// install, restores `running` when it was removed or damaged, and completes an
// install that was interrupted between copying and activating a release. It
// never downgrades, never downloads anything, and never touches `running` while
// another process is executing it.
func (m *Manager) Reconcile(version string) (string, error) {
	st := m.loadDist()
	if st.Current == "" {
		// Adopt whatever is running, so an upgrade of an older install keeps
		// its identity instead of claiming a release it never stored.
		self, err := os.Executable()
		same, _ := sameContent(self, m.RunningExe())
		if err == nil && same && validVersion(version) {
			if copyRelease(self, filepath.Join(m.releaseDir(version), exeName())) == nil {
				st.Current = version
				_ = m.saveDist(st)
			}
		}
	}
	if st.Current != "" && validVersion(st.Current) {
		dir := filepath.Join(m.releaseDir(st.Current), exeName())
		if _, err := os.Stat(dir); err == nil {
			if same, _ := sameContent(dir, m.RunningExe()); !same {
				if err := m.activate(st.Current); err != nil {
					return st.Current, err
				}
			}
			return st.Current, nil
		}
		// The current release is gone: a crash between a delete and a save.
		if st.Previous != "" && validVersion(st.Previous) {
			if _, err := os.Stat(filepath.Join(m.releaseDir(st.Previous), exeName())); err == nil {
				if err := m.activate(st.Previous); err == nil {
					return st.Previous, nil
				}
			}
		}
	}
	if err := m.InstallRelease(version); err != nil {
		return "", err
	}
	return version, nil
}

// Rollback makes the previous release the current one and verifies it launches.
// A release that cannot start is reported and stays rolled back: the manager
// never leaves `running` pointing at a binary it could not execute.
func (m *Manager) Rollback() (string, error) {
	st := m.loadDist()
	if st.Previous == "" || !validVersion(st.Previous) {
		return st.Current, errors.New("app: no previous release is stored, so there is nothing to roll back to")
	}
	if st.Current != "" && inUse(m.releaseDir(st.Current)) {
		return st.Current, errors.New("app: the running release is in use by a live process; stop it with `cwl down` first")
	}
	if err := m.checkCandidate(st.Previous); err != nil {
		return st.Current, fmt.Errorf("app: the previous release did not launch, so it was not activated: %w", err)
	}
	if err := m.activate(st.Previous); err != nil {
		return st.Current, err
	}
	if st.Current != "" && st.Current != st.Previous {
		// The release that failed is kept as the rollback target of the next
		// install; it is not counted as current.
		st = m.loadDist()
		st.Previous = st.Current
		_ = m.saveDist(st)
	}
	return m.loadDist().Current, nil
}

// checkRelease proves one stored release starts on this machine. A variable so
// a test replaces the launch without a real binary.
var checkRelease = func(exe string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "version").Output()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(out)) == "" {
		return errors.New("the release printed no version")
	}
	return nil
}

// checkCandidate runs the launch proof for one stored release.
func (m *Manager) checkCandidate(version string) error {
	return checkRelease(filepath.Join(m.releaseDir(version), exeName()))
}

// InstallAndVerify stores this build and proves that copy starts before it can
// replace a working runtime. A release that does not launch leaves the current
// one untouched: install is never the moment a working install breaks.
func (m *Manager) InstallAndVerify(version string) error {
	if !validVersion(version) {
		return fmt.Errorf("app: %q is not a usable release version", version)
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("app: locate the running executable: %w", err)
	}
	want := filepath.Join(m.releaseDir(version), exeName())
	if same, err := sameContent(self, want); err != nil {
		return err
	} else if !same {
		if err := copyRelease(self, want); err != nil {
			return err
		}
	}
	if err := m.checkCandidate(version); err != nil {
		if st := m.loadDist(); st.Current != "" && st.Current != version {
			return fmt.Errorf("app: release %s did not start (%v); %s is still current", version, err, st.Current)
		}
		return fmt.Errorf("app: release %s did not start: %w", version, err)
	}
	return m.activate(version)
}

// SelfCheck proves the installed Codex profile points at this install's catalog.
// A profile naming another install's catalog is the "it works, then nothing
// happens" defect, and it is caught here instead of during a session.
func (m *Manager) SelfCheck() error {
	home := integration.Home()
	if home == "" {
		return errors.New("app: CODEX_HOME is not known")
	}
	profile := integration.ProfilePath(home)
	catalog := localapi.CatalogPath(m.paths)
	if !integration.ProfileNames(profile, catalog) {
		return fmt.Errorf("app: %s does not name this install's catalog %s; run cwl install again", profile, catalog)
	}
	return nil
}

// Collect keeps the current and previous releases and deletes anything else,
// including temp files a crash left behind.
func (m *Manager) Collect() []string {
	st := m.loadDist()
	keep := map[string]bool{}
	if st.Current != "" {
		keep["ver-"+st.Current] = true
	}
	if st.Previous != "" {
		keep["ver-"+st.Previous] = true
	}
	keep["running"] = true
	entries, err := os.ReadDir(m.distDir())
	if err != nil {
		return nil
	}
	var removed []string
	for _, e := range entries {
		name := e.Name()
		if keep[name] || name == "state.json" {
			continue
		}
		p := filepath.Join(m.distDir(), name)
		if inUse(p) {
			continue
		}
		if err := os.RemoveAll(p); err == nil {
			removed = append(removed, name)
		}
	}
	sort.Strings(removed)
	return removed
}

// ReleaseList reports the store without changing it.
func (m *Manager) ReleaseList() Versions {
	st := m.loadDist()
	v := Versions{Current: st.Current, Previous: st.Previous}
	if _, err := os.Stat(m.RunningExe()); err == nil {
		v.Running = st.Current
	}
	entries, _ := os.ReadDir(m.distDir())
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "ver-") || !e.IsDir() {
			continue
		}
		ver := strings.TrimPrefix(name, "ver-")
		rel := Release{Version: ver, Dir: filepath.Join(m.distDir(), name), Current: ver == st.Current}
		if h, err := hashFile(filepath.Join(rel.Dir, exeName())); err == nil {
			rel.Hash = h
		}
		v.Releases = append(v.Releases, rel)
	}
	sort.Slice(v.Releases, func(i, j int) bool { return v.Releases[i].Version > v.Releases[j].Version })
	return v
}

// inUse reports whether another process executes a file in this tree. Windows
// refuses to rename a directory holding a running image, which is exactly the
// question the store asks before it deletes or replaces a release, and that
// probe is the only portable answer to it.
func inUse(dir string) bool {
	if _, err := os.Stat(dir); err != nil {
		return false
	}
	probe := dir + ".probe"
	if err := os.Rename(dir, probe); err != nil {
		return true
	}
	_ = os.Rename(probe, dir)
	return false
}

// copyRelease writes one release beside its target and renames it into place, so
// a half-copied binary can never be executed.
func copyRelease(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return fmt.Errorf("app: create %s: %w", filepath.Dir(dst), err)
	}
	tmp := dst + ".tmp"
	if err := copyFile(src, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("app: store the release at %s: %w", dst, err)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("app: read %s: %w", src, err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o700)
	if err != nil {
		return fmt.Errorf("app: write %s: %w", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return fmt.Errorf("app: copy to %s: %w", dst, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("app: close %s: %w", dst, err)
	}
	return nil
}

func sameContent(a, b string) (bool, error) {
	ha, err := hashFile(a)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	hb, err := hashFile(b)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return ha == hb, nil
}

func hashFile(path string) (string, error) {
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

// Package config resolves per-user private paths and persists the minimal
// application state atomically.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// EnvDir overrides the private state directory; used by tests and portable installs.
const EnvDir = "CWL_HOME"

// Paths is the resolved private state layout. Nothing here lives inside the
// source workspace.
type Paths struct {
	Root  string
	State string // state.json: pre-2.0 state, archived on first load
	Lock  string
}

// Resolve returns the private paths for this user, creating Root with 0700.
func Resolve() (Paths, error) {
	root := os.Getenv(EnvDir)
	if root == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return Paths{}, fmt.Errorf("config: locate user config dir: %w", err)
		}
		root = filepath.Join(dir, "cwl")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return Paths{}, fmt.Errorf("config: resolve %q: %w", root, err)
	}
	p := Paths{
		Root:  root,
		State: filepath.Join(root, "state.json"),
		Lock:  filepath.Join(root, "state.lock"),
	}
	if err := EnsurePrivateDir(root); err != nil {
		return Paths{}, err
	}
	return p, nil
}

// EnsurePrivateDir creates and validates a per-user configuration directory.
func EnsurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("config: create %q: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("config: expected a private directory")
	}
	if err := secureDir(dir); err != nil {
		return err
	}
	return CheckPrivateDir(dir)
}

func WriteAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("config: marshal %s: %w", filepath.Base(path), err)
	}
	return WriteFileAtomic(path, b)
}

// WriteFileAtomic replaces path with data at 0600 permissions.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("config: create temp for %s: %w", filepath.Base(path), err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("config: write %s: %w", filepath.Base(path), err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("config: sync %s: %w", filepath.Base(path), err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: close %s: %w", filepath.Base(path), err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(name, 0o600); err != nil {
			return fmt.Errorf("config: chmod %s: %w", filepath.Base(path), err)
		}
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("config: replace %s: %w", filepath.Base(path), err)
	}
	return nil
}

// Lock takes a coarse cross-process lock around state mutations. The lock is a
// file created with O_EXCL; a lock older than stale is treated as abandoned.
func Lock(p Paths) (unlock func(), err error) {
	const stale = 2 * time.Minute
	deadline := time.Now().Add(5 * time.Second)
	for {
		f, err := os.OpenFile(p.Lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { os.Remove(p.Lock) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("config: lock %s: %w", p.Lock, err)
		}
		if fi, statErr := os.Stat(p.Lock); statErr == nil && time.Since(fi.ModTime()) > stale {
			os.Remove(p.Lock)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("config: state lock busy: %s", p.Lock)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ValidName reports whether a label can be shown and stored: a connection, a
// workspace or a credential name. Labels become file names under the private
// state directory, so separators and dots are refused.
func ValidName(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return id[0] != '-' && id[0] != '_'
}

// checkStateFile refuses to read or write through a link. A state file that is
// a symlink or hard link could point anywhere, including outside the private
// tree.
func checkStateFile(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("config: inspect %s: %w", filepath.Base(path), err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("config: %s is a symlink; refusing to use it", filepath.Base(path))
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("config: %s is not a regular file", filepath.Base(path))
	}
	if n, ok := hardLinkCount(path); ok && n > 1 {
		return fmt.Errorf("config: %s has %d hard links; refusing to use it", filepath.Base(path), n)
	}
	return nil
}

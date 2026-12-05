// Package secret stores the one credential this product needs — the Secure MCP
// Tunnel runtime API key — in the operating system's user keystore, never in
// configuration, logs, argv or a browser.
//
// On Windows each value is encrypted with DPAPI (CryptProtectData) under the
// current user, so another account on the same machine cannot read it and a
// copied file is useless on another machine. On other systems the file is
// written 0600 inside the private state directory; that is a real limit and is
// documented rather than hidden.
package secret

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// ErrNotFound reports a credential that was never saved.
var ErrNotFound = errors.New("secret: no saved credential")

// ErrInvalidName refuses names that could escape the keystore directory. The
// name is usually a saved connection name, never operator-typed JSON.
var ErrInvalidName = errors.New("secret: invalid credential name")

// Store is the per-user keystore.
type Store struct {
	dir string
	// backend is "dpapi" or "file", reported by diagnostics so the operator
	// knows exactly what protects the key.
	backend string
}

// Open resolves the keystore inside the private state directory.
func Open() (*Store, error) {
	p, err := config.Resolve()
	if err != nil {
		return nil, err
	}
	return OpenAt(filepath.Join(p.Root, "secrets"))
}

// OpenAt opens a keystore inside a caller-owned private data directory.
func OpenAt(dir string) (*Store, error) {
	if err := config.EnsurePrivateDir(dir); err != nil {
		return nil, err
	}
	return &Store{dir: dir, backend: backendName}, nil
}

// Backend names the protection in use, for the diagnostics page.
func (s *Store) Backend() string { return s.backend }

// Has reports whether a credential is saved, without decrypting it.
func (s *Store) Has(name string) bool {
	path, err := s.path(name)
	if err != nil {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// Names lists the saved credential names.
func (s *Store) Names() []string {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), suffix); ok && !e.IsDir() {
			out = append(out, name)
		}
	}
	return out
}

// Set stores or replaces a credential. The value never reaches disk in clear
// text on Windows and is never returned to a caller that only writes.
func (s *Store) Set(name, value string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	if strings.TrimSpace(value) == "" {
		return errors.New("secret: refusing to store an empty value")
	}
	blob, err := seal(name, []byte(value))
	if err != nil {
		return err
	}
	if err := config.WriteFileAtomic(path, blob); err != nil {
		return err
	}
	// A replaced file must not be readable through a stale handle.
	return os.Chmod(path, 0o600)
}

// Get returns the stored value, decrypted for this user.
func (s *Store) Get(name string) (string, error) {
	path, err := s.path(name)
	if err != nil {
		return "", err
	}
	blob, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("secret: read %s: %w", name, err)
	}
	plain, err := unseal(name, blob)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// Delete removes a credential; deleting one that is absent is not an error.
func (s *Store) Delete(name string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("secret: delete %s: %w", name, err)
	}
	return nil
}

// path maps a name to a file inside the keystore, refusing anything that is not
// a plain label.
func (s *Store) path(name string) (string, error) {
	if !config.ValidName(name) {
		return "", fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return filepath.Join(s.dir, name+suffix), nil
}

// suffix keeps keystore files distinguishable from a directory listing.
const suffix = ".key"

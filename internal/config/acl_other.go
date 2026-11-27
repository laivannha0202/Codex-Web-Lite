//go:build !windows

package config

import (
	"fmt"
	"os"
)

// CheckPrivateDir verifies the mode of the credential directory. POSIX mode
// bits decide who may read or replace the files inside it.
func CheckPrivateDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("config: inspect %s: %w", dir, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s is a symlink", errNotPrivate, dir)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", errNotPrivate, dir)
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("%w: %s has mode %04o", errNotPrivate, dir, perm)
	}
	return nil
}

// secureDir tightens the directory to owner-only. The credential root must not
// stay readable just because a permissive umask created it.
func secureDir(dir string) error {
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("config: restrict %s: %w", dir, err)
	}
	return nil
}

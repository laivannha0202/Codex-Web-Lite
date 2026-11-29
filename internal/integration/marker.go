package integration

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The config marker exists so a global install can be discovered without being
// required: the operator's config.toml keeps its own content, and the marked
// block is small enough to read at a glance and removed byte-for-byte. Neither
// function writes anything else, so an operator edit after install survives.
const (
	markBegin = "# >>> cwl (Codex Web Lite) — managed, remove with: cwl codex uninstall"
	markEnd   = "# <<< cwl"
)

// markerBlock is what gets appended. It carries a pointer, not an active model:
// the model stays Codex's own unless the operator selects the profile.
func markerBlock() string {
	return strings.Join([]string{
		markBegin,
		"# Select the cwl Web backend for one session with: codex --profile cwl",
		"# Nothing here changes the default model or provider.",
		markEnd,
		"",
	}, "\n")
}

// addConfigMarker appends the block when it is absent. A file that is not TOML
// or that already carries the block is left as it is.
func addConfigMarker(path string) error {
	cur, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("codex: read %s: %w", path, err)
	}
	if bytes.Contains(cur, []byte(markBegin)) {
		return nil
	}
	body := append(append([]byte(nil), cur...), []byte(markerBlock())...)
	if len(cur) > 0 && !bytes.HasSuffix(cur, []byte("\n")) {
		body = append(append([]byte(nil), cur...), '\n')
		body = append(body, []byte(markerBlock())...)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := backupOnce(path); err != nil {
		return err
	}
	return writeAtomic(path, body)
}

// removeConfigMarker deletes exactly the marked block and the backup is left as
// the restore point. A file without the marker is not touched.
func removeConfigMarker(path string) error {
	cur, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	i := bytes.Index(cur, []byte(markBegin))
	if i < 0 {
		return nil
	}
	j := bytes.Index(cur[i:], []byte(markEnd))
	if j < 0 {
		return nil
	}
	end := i + j + len(markEnd)
	if end < len(cur) && cur[end] == '\n' {
		end++
	}
	out := append(append([]byte(nil), cur[:i]...), cur[end:]...)
	return writeAtomic(path, out)
}

// backupOnce preserves the first pre-cwl copy of config.toml as the restore
// point; later installs never overwrite it, so the operator's original survives
// repeated upgrades.
func backupOnce(path string) error {
	bak := path + ".cwl-backup"
	if _, err := os.Stat(bak); err == nil {
		return nil
	}
	cur, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return writeAtomic(bak, cur)
}

// RestoreConfig puts the backup back, so the operator can return to the exact
// file they had before the first install.
func RestoreConfig(home string) (string, error) {
	path := filepath.Join(home, "config.toml")
	bak := path + ".cwl-backup"
	b, err := os.ReadFile(bak)
	if err != nil {
		return "", fmt.Errorf("codex: no backup at %s: %w", bak, err)
	}
	if err := writeAtomic(path, b); err != nil {
		return "", err
	}
	return path, nil
}

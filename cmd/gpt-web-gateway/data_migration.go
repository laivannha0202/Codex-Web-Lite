package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// migrateGatewayData snapshots a stopped installation. Leave the source intact
// until the operator has restarted Gateway and verified the integrations.
func migrateGatewayData(ctx context.Context, source, destination string, out io.Writer) error {
	if !filepath.IsAbs(source) || !filepath.IsAbs(destination) {
		return errors.New("migration requires absolute -migrate-data-from and -data-dir paths")
	}
	source, destination = filepath.Clean(source), filepath.Clean(destination)
	parent := filepath.Dir(destination)
	for _, dir := range []string{source, parent} {
		actual, err := filepath.EvalSymlinks(dir)
		if err != nil || !strings.EqualFold(actual, dir) {
			return errors.New("migration requires existing directories without symbolic links or junctions")
		}
	}
	if migrationContains(source, destination) || migrationContains(destination, source) {
		return errors.New("the old and new Gateway data directories must be separate")
	}
	if _, err := os.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("the destination already exists or cannot be inspected")
	}
	if err := config.CheckPrivateDir(source); err != nil {
		return errors.New("the original Gateway data directory could not be verified as private")
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		return errors.New("cannot open the original Gateway data directory")
	}
	defer root.Close()
	state, err := root.Lstat("gateway-state.json")
	if err != nil || !state.Mode().IsRegular() || state.Size() == 0 {
		return errors.New("the original directory does not contain Gateway state")
	}
	if info, err := root.Lstat("gateway.lock"); err == nil && !info.Mode().IsRegular() {
		return errors.New("invalid Gateway data lock")
	}
	lock, err := lease(filepath.Join(source, "gateway.lock"))
	if err != nil {
		return errors.New("close the existing Gateway and its dedicated Edge profile before migration")
	}
	defer lock.Close()
	unlockEdge, err := lockGatewayEdgeProfile(source)
	if err != nil {
		return err
	}
	defer unlockEdge()

	stage, err := os.MkdirTemp(parent, filepath.Base(destination)+".migration-")
	if err != nil {
		return errors.New("cannot stage the Gateway data migration")
	}
	defer os.RemoveAll(stage)
	if err := config.EnsurePrivateDir(stage); err != nil {
		return errors.New("cannot secure the Gateway migration directory")
	}
	stagedBackup := filepath.Join(stage, "backup")
	want, err := copyGatewaySnapshot(ctx, root, stagedBackup)
	if err != nil {
		return err
	}
	if err := verifyGatewaySnapshot(ctx, root, want); err != nil {
		return err
	}
	if err := verifyGatewaySnapshotDir(ctx, stagedBackup, want); err != nil {
		return err
	}
	id := strings.TrimPrefix(filepath.Base(stage), filepath.Base(destination)+".migration-")
	backupDir := destination + ".backup-" + id
	if err := publishGatewaySnapshot(stagedBackup, backupDir); err != nil {
		return errors.New("cannot publish the verified Gateway data backup")
	}
	fmt.Fprintln(out, "Verified Gateway data backup:", backupDir)

	backup, err := os.OpenRoot(backupDir)
	if err != nil {
		return errors.New("cannot open the verified Gateway data backup")
	}
	defer backup.Close()
	stagedData := filepath.Join(stage, "data")
	if _, err := copyGatewaySnapshot(ctx, backup, stagedData); err != nil {
		return err
	}
	if err := verifyGatewaySnapshotDir(ctx, stagedData, want); err != nil {
		return err
	}
	if err := publishGatewaySnapshot(stagedData, destination); err != nil {
		return errors.New("cannot publish verified Gateway data in the new directory")
	}
	fmt.Fprintln(out, "Verified Gateway data directory:", destination)
	return nil
}

func migrationContains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type migrationDigest struct {
	directory bool
	content   [sha256.Size]byte
}

func copyGatewaySnapshot(ctx context.Context, src *os.Root, dir string) (map[string]migrationDigest, error) {
	if err := config.EnsurePrivateDir(dir); err != nil {
		return nil, errors.New("cannot secure the Gateway data copy")
	}
	dst, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("cannot open the Gateway data copy")
	}
	defer dst.Close()
	return gatewaySnapshot(ctx, src, dst)
}

func verifyGatewaySnapshot(ctx context.Context, root *os.Root, want map[string]migrationDigest) error {
	got, err := gatewaySnapshot(ctx, root, nil)
	if err != nil {
		return err
	}
	if !maps.Equal(got, want) {
		return errors.New("Gateway data changed during migration. Keep the original and retry after closing Gateway and Edge.")
	}
	return nil
}

func verifyGatewaySnapshotDir(ctx context.Context, path string, want map[string]migrationDigest) error {
	root, err := os.OpenRoot(path)
	if err != nil {
		return errors.New("cannot verify a Gateway data copy")
	}
	defer root.Close()
	return verifyGatewaySnapshot(ctx, root, want)
}

func gatewaySnapshot(ctx context.Context, src, dst *os.Root) (map[string]migrationDigest, error) {
	manifest := make(map[string]migrationDigest)
	err := fs.WalkDir(src.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return errors.New("cannot enumerate the Gateway data. Close Gateway and Edge.")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		if strings.EqualFold(path, "edge-web-profile/lockfile") {
			return nil
		}
		if !strings.Contains(path, "/") {
			name := strings.ToLower(path)
			switch {
			case name == "command-scratch", name == "claude-sessions":
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			case name == "gateway.lock", name == "instance.json",
				strings.HasPrefix(name, "tunnel-health-") && strings.HasSuffix(name, ".url"):
				return nil
			}
		}
		local, err := filepath.Localize(path)
		if err != nil {
			return errors.New("Gateway data contains an invalid path")
		}
		if entry.IsDir() {
			manifest[path] = migrationDigest{directory: true}
			if dst != nil && dst.Mkdir(local, 0o700) != nil {
				return errors.New("cannot create a directory in the Gateway data copy")
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return errors.New("Gateway data contains a symbolic link or unsupported file")
		}
		digest, err := snapshotGatewayFile(src, dst, local)
		manifest[path] = migrationDigest{content: digest}
		return err
	})
	return manifest, err
}

func snapshotGatewayFile(src, dst *os.Root, path string) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	file, err := src.Open(path)
	if err != nil {
		return digest, errors.New("cannot read a Gateway data file. Close Gateway and Edge.")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return digest, errors.New("Gateway data contains an unsupported file")
	}
	hash := sha256.New()
	if dst == nil {
		if _, err := io.Copy(hash, file); err != nil {
			return digest, errors.New("cannot verify a Gateway data file. Close Gateway and Edge.")
		}
	} else {
		copy, err := dst.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return digest, errors.New("cannot create a Gateway data file")
		}
		_, writeErr := io.Copy(io.MultiWriter(copy, hash), file)
		syncErr := copy.Sync()
		closeErr := copy.Close()
		if errors.Join(writeErr, syncErr, closeErr) != nil || dst.Chtimes(path, info.ModTime(), info.ModTime()) != nil {
			return digest, errors.New("cannot preserve a Gateway data file. Close Gateway and Edge.")
		}
	}
	hash.Sum(digest[:0])
	return digest, nil
}

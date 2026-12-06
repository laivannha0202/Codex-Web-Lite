package main

import (
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

const (
	packageName   = "GPT-Web-Gateway.exe"
	packageMarker = ".gpt-web-gateway-package"
	markerBody    = "GPT Web Gateway Windows package v1\n"
	maxPackage    = 128 << 20
)

func runPackage(action, dir, source, expected string, out io.Writer) error {
	switch action {
	case "install", "update", "rollback", "status", "uninstall":
	default:
		return errors.New("unknown package action")
	}
	if dir == "" {
		var err error
		dir, err = defaultInstallDir()
		if err != nil {
			return err
		}
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == filepath.VolumeName(dir)+string(filepath.Separator) {
		return errors.New("the package directory must be an absolute non-root path")
	}
	dir = filepath.Clean(dir)
	if action == "install" || action == "update" || action == "rollback" {
		expected = strings.ToLower(expected)
		if sum, err := hex.DecodeString(expected); err != nil || len(sum) != sha256.Size {
			return errors.New("supply the expected SHA-256 with -package-sha256")
		}
	}
	if err := openPackageDir(dir, action == "install"); err != nil {
		return err
	}
	lock, err := lease(filepath.Join(dir, ".package.lock"))
	if err != nil {
		return fmt.Errorf("lock Windows package directory: %w", err)
	}
	defer lock.Close()
	target := filepath.Join(dir, packageName)
	current, err := packageDigest(target, nil)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	switch action {
	case "status":
		return showPackageStatus(out, dir, current)
	case "uninstall":
		if current != "" {
			if err := os.Remove(target); err != nil {
				return fmt.Errorf("stop the installed Gateway before uninstalling: %w", err)
			}
		}
		_, err := fmt.Fprintln(out, "Gateway executable removed. Settings and rollback packages are available for recovery.")
		return err
	case "install":
		if current != "" {
			return errors.New("Gateway is installed; use -package update")
		}
	case "update":
		if current == "" {
			return errors.New("Gateway is not installed; use -package install")
		}
	case "rollback":
		if source != "" {
			return errors.New("rollback uses the saved package identified by -package-sha256")
		}
		source = backupPath(dir, expected)
	}
	if source == "" {
		source, err = os.Executable()
		if err != nil {
			return err
		}
	}
	if err := publishPackage(dir, target, source, expected, current); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s\nSHA-256 %s\n", target, expected)
	return err
}

func openPackageDir(dir string, create bool) error {
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("the Windows package directory is missing or is not a regular directory")
	}
	marker := filepath.Join(dir, packageMarker)
	if fi, err := os.Lstat(marker); err == nil {
		if !fi.Mode().IsRegular() || fi.Size() != int64(len(markerBody)) {
			return errors.New("unrecognized Windows package directory")
		}
		body, err := os.ReadFile(marker)
		if err != nil || string(body) != markerBody {
			return errors.New("unrecognized Windows package directory")
		}
		return config.CheckPrivateDir(dir)
	} else if !create || !errors.Is(err, os.ErrNotExist) {
		return errors.New("unrecognized Windows package directory; install first")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		return errors.New("install requires a new or empty package directory")
	}
	if err := config.EnsurePrivateDir(dir); err != nil {
		return err
	}
	return config.WriteFileAtomic(marker, []byte(markerBody))
}

func showPackageStatus(out io.Writer, dir, current string) error {
	if current == "" {
		fmt.Fprintln(out, "Gateway executable is not installed.")
	} else {
		fmt.Fprintf(out, "Installed SHA-256 %s\n", current)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if prefix, ok := strings.CutPrefix(entry.Name(), "rollback-"); ok && !entry.IsDir() {
			if sum, ok := strings.CutSuffix(prefix, ".exe"); ok && len(sum) == sha256.Size*2 {
				fmt.Fprintf(out, "Rollback SHA-256 %s\n", sum)
			}
		}
	}
	return nil
}

func backupPath(dir, digest string) string { return filepath.Join(dir, "rollback-"+digest+".exe") }

func publishPackage(dir, target, source, expected, current string) error {
	stage, err := stagePackage(dir, source, expected)
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	if current == expected {
		return nil
	}
	if current == "" {
		return os.Rename(stage, target)
	}
	backup := backupPath(dir, current)
	if err := retainPackageBackup(dir, target, backup, current); err != nil {
		return err
	}
	if err := replacePackage(target, stage); err != nil {
		if _, statErr := os.Lstat(target); errors.Is(statErr, os.ErrNotExist) {
			recovery, recoveryErr := stagePackage(dir, backup, current)
			if recoveryErr == nil {
				defer os.Remove(recovery)
				recoveryErr = os.Rename(recovery, target)
			}
			err = errors.Join(err, recoveryErr)
		}
		return fmt.Errorf("package replacement failed; stop Gateway before updating, or use its saved rollback package: %w", err)
	}
	return nil
}

func retainPackageBackup(dir, target, backup, current string) error {
	digest, err := packageDigest(backup, nil)
	if !errors.Is(err, os.ErrNotExist) {
		if err != nil || digest != current {
			return errors.New("existing rollback package does not match its SHA-256")
		}
		return nil
	}
	saved, err := stagePackage(dir, target, current)
	if err != nil {
		return err
	}
	defer os.Remove(saved)
	return os.Rename(saved, backup)
}

func stagePackage(dir, source, expected string) (string, error) {
	tmp, err := os.CreateTemp(dir, ".gateway-package-*.exe")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	digest, err := packageDigest(source, tmp)
	if err == nil && digest == expected {
		err = errors.Join(tmp.Sync(), tmp.Close())
		if err == nil {
			return name, nil
		}
	} else if err == nil {
		err = errors.New("package SHA-256 does not match the expected digest")
	}
	_ = tmp.Close()
	_ = os.Remove(name)
	return "", err
}

func packageDigest(path string, copyTo io.Writer) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxPackage {
		return "", errors.New("package must be a regular Windows x64 executable within the size limit")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	image, err := pe.NewFile(file)
	if err != nil || image.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || image.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return "", errors.New("package must be a Windows x64 executable")
	}
	hash := sha256.New()
	var dst io.Writer = hash
	if copyTo != nil {
		dst = io.MultiWriter(hash, copyTo)
	}
	if size, err := io.Copy(dst, io.LimitReader(file, maxPackage+1)); err != nil || size != fi.Size() {
		return "", errors.New("package could not be read completely")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

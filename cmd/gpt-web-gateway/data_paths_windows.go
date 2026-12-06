//go:build windows

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"golang.org/x/sys/windows"
)

const gatewayDataName = "GPT Web Gateway"

func defaultGatewayDataDir() (string, error) {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", err
	}
	roaming, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0)
	if err != nil {
		return "", err
	}
	return chooseGatewayDataDir(filepath.Join(local, gatewayDataName), filepath.Join(roaming, gatewayDataName))
}

func chooseGatewayDataDir(local, roaming string) (string, error) {
	for _, dir := range []string{local, roaming} {
		for _, marker := range []string{"gateway-state.json", "edge-web-profile", "plan", "tunnel-secrets"} {
			info, err := os.Lstat(filepath.Join(dir, marker))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil || (marker == "gateway-state.json" && !info.Mode().IsRegular()) ||
				(marker != "gateway-state.json" && !info.IsDir()) {
				return "", errors.New("cannot verify the existing Gateway data directory")
			}
			base, err := os.Lstat(dir)
			if err != nil || !base.IsDir() || config.CheckPrivateDir(dir) != nil {
				return "", errors.New("the existing Gateway data directory is not private")
			}
			return dir, nil
		}
	}
	return local, nil
}

// Chromium holds edge-web-profile/lockfile for the lifetime of its Windows
// process. Use a share-denying handle for the duration of the copy, so a
// dedicated Edge process cannot start mutating the profile during migration.
func lockGatewayEdgeProfile(source string) (func(), error) {
	profile := filepath.Join(source, "edge-web-profile")
	info, err := os.Lstat(profile)
	if errors.Is(err, fs.ErrNotExist) {
		return func() {}, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errors.New("cannot verify the original Gateway Edge profile")
	}
	path, err := windows.UTF16PtrFromString(filepath.Join(profile, "lockfile"))
	if err != nil {
		return nil, errors.New("invalid Gateway Edge profile path")
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		return nil, errors.New("close the dedicated Gateway Edge window and retry migration")
	}
	return func() { _ = windows.CloseHandle(handle) }, nil
}

func publishGatewaySnapshot(source, destination string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}

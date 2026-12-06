//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/gateway"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func openWebProfile(dataDir string) error {
	if err := checkEdgeProfilePolicy(); err != nil {
		return err
	}
	edge, err := installedEdge()
	if err != nil {
		return err
	}
	profile := filepath.Join(dataDir, "edge-web-profile")
	if err := config.EnsurePrivateDir(profile); err != nil {
		return err
	}
	cmd := exec.Command(edge, "--user-data-dir="+profile, gateway.ChatGPTWebURL)
	cmd.Dir, cmd.Env = filepath.Dir(edge), proc.ChildEnv()
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func installedEdge() (string, error) {
	for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_ProgramFiles} {
		root, err := windows.KnownFolderPath(folder, 0)
		if err == nil {
			candidate := filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe")
			if fi, err := os.Lstat(candidate); err == nil && fi.Mode().IsRegular() {
				return candidate, nil
			}
		}
	}
	return "", errors.New("Microsoft Edge is not installed in a Windows Program Files directory")
}

// Edge documents that a mandatory UserDataDir overrides the command line.
// Refuse to launch in that case so the link cannot open another Edge profile.
func checkEdgeProfilePolicy() error {
	const edgePolicy = `Software\Policies\Microsoft\Edge`
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			key, err := registry.OpenKey(root, edgePolicy, registry.QUERY_VALUE|view)
			if errors.Is(err, registry.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			_, _, err = key.GetValue("UserDataDir", nil)
			key.Close()
			if !errors.Is(err, registry.ErrNotExist) {
				return errors.New("Microsoft Edge policy may override the private browser profile")
			}
		}
	}
	return nil
}

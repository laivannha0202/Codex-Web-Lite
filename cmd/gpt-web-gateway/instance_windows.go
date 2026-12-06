//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func openAdmin(url string) error {
	target, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, target, nil, nil, windows.SW_SHOWNORMAL)
}

func configureExplorer(action, addr, dataDir string) error {
	const path = `Software\Classes\Directory\shell\GPTWebGateway`
	const owner = "CodexWebLite.GPTWebGateway"
	if action != "enable" && action != "disable" {
		return errors.New("-explorer requires enable or disable")
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE|registry.CREATE_SUB_KEY)
	if err == nil {
		defer key.Close()
		value, _, err := key.GetStringValue("GatewayOwner")
		if err != nil || value != owner {
			return errors.New("Explorer already has an entry with this name owned by another installation")
		}
	} else if !errors.Is(err, registry.ErrNotExist) {
		return errors.New("Cannot access the per-user Explorer menu")
	} else if action == "disable" {
		return nil
	}
	if action == "disable" {
		if err := registry.DeleteKey(key, "command"); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return registry.DeleteKey(registry.CURRENT_USER, path)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{exe}
	if addr != "127.0.0.1:8787" {
		if !validAddress(addr) {
			return errors.New("Gateway requires a numeric loopback address")
		}
		args = append(args, "-listen", addr)
	}
	if dataDir != "" {
		dir, err := gatewayDir(dataDir)
		if err != nil {
			return err
		}
		args = append(args, "-data-dir", dir)
	}
	if key == 0 {
		var existing bool
		key, existing, err = registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE|registry.CREATE_SUB_KEY)
		if err != nil {
			return err
		}
		defer key.Close()
		if existing {
			return errors.New("Explorer menu changed while Gateway was configuring it")
		}
		if err := key.SetStringValue("GatewayOwner", owner); err != nil {
			return err
		}
	}
	if err := key.SetStringValue("", "Open with GPT Web Gateway"); err != nil {
		return err
	}
	command, _, err := registry.CreateKey(key, "command", registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer command.Close()
	return command.SetStringValue("", windows.ComposeCommandLine(args)+` -project "%1"`)
}

func configureAutostart(action, addr, dir string) error {
	const path = `Software\Microsoft\Windows\CurrentVersion\Run`
	const name = "GPTWebGateway"
	access := uint32(registry.QUERY_VALUE)
	if action == "enable" || action == "disable" {
		access |= registry.SET_VALUE
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, path, access)
	if err != nil {
		return err
	}
	defer key.Close()
	switch action {
	case "enable":
		if !validAddress(addr) {
			return errors.New("gateway requires a numeric loopback host and port")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args := []string{exe, "-no-browser", "-listen", addr}
		if dir != "" {
			dir, err = filepath.Abs(dir)
			if err != nil {
				return err
			}
			args = append(args, "-data-dir", dir)
		}
		command := windows.ComposeCommandLine(args)
		if len(command) > 260 {
			return errors.New("Windows logon command exceeds the Run value limit")
		}
		return key.SetStringValue(name, command)
	case "disable":
		err := key.DeleteValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	case "status":
		_, _, err := key.GetStringValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			fmt.Println("disabled")
			return nil
		}
		if err == nil {
			fmt.Println("enabled")
		}
		return err
	default:
		return errors.New("-autostart requires enable, disable or status")
	}
}

func lease(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err != nil {
		file.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, errInstanceRunning
		}
		return nil, err
	}
	return file, nil
}

//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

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

func showAdminPassword(password string) {
	title, _ := windows.UTF16PtrFromString("GPT Web Gateway")
	body, _ := windows.UTF16PtrFromString("Mật khẩu Web Admin cho lần chạy này:\n\n" + password +
		"\n\nNhấn Ctrl+C để sao chép nội dung hộp thoại.")
	show := windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")
	_, _, _ = show.Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), 0x40|0x10000)
}

//go:build windows

package main

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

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

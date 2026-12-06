//go:build windows

package main

import (
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func defaultInstallDir() (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "Programs", "GPTWebGateway"), nil
}

func replacePackage(target, stage string) error {
	replace := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")
	a, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(stage)
	if err != nil {
		return err
	}
	result, _, err := replace.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 0, 0, 0, 0)
	if result == 0 {
		return err
	}
	return nil
}

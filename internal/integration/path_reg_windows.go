//go:build windows

package integration

import (
	"errors"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"os"
	"strings"
	"unsafe"
)

// openUserEnv opens HKCU\Environment for read and write.
func openUserEnv() (registry.Key, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return 0, errNoRegistry
	}
	return k, nil
}

func closeUserEnv(k registry.Key) { _ = k.Close() }

// readUserPATH reads the operator's own Path value; a missing value is empty,
// not an error.
func readUserPATH(k registry.Key) (string, error) {
	v, _, err := k.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return v, err
}

// writeUserPATH keeps REG_EXPAND_SZ when the value still references a %VAR%, so
// a PATH the operator wrote is not silently expanded, and tells every process
// that the environment changed. Without the broadcast a newly opened terminal
// keeps the PATH inherited at login — which is exactly how a correct install
// still answers "the term 'codex' is not recognized".
func writeUserPATH(k registry.Key, v string) error {
	expand := strings.Contains(v, "%")
	var err error
	if expand {
		err = k.SetExpandStringValue("Path", v)
	} else {
		err = k.SetStringValue("Path", v)
	}
	broadcastEnv()
	return err
}

// broadcastEnv sends WM_SETTINGCHANGE with "Environment", so Explorer, Windows
// Terminal and every terminal opened afterwards read the new value.
func broadcastEnv() {
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001A
		smtoAbortIfHung = 0x0002
	)
	name, err := windows.UTF16PtrFromString("Environment")
	if err != nil {
		return
	}
	var result uintptr
	_, _, _ = procSendMessageTimeout.Call(hwndBroadcast, wmSettingChange, 0,
		uintptr(unsafe.Pointer(name)), smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result)))
}

var procSendMessageTimeout = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")

//go:build windows

package main

import (
	"context"
	"os/exec"
	"syscall"
	"unsafe"

	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"golang.org/x/sys/windows"
)

func trustedClaudeSignature(path string) bool {
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	file := windows.WinTrustFileInfo{FilePath: wide}
	file.Size = uint32(unsafe.Sizeof(file))
	data := windows.WinTrustData{
		UIChoice: windows.WTD_UI_NONE, UnionChoice: windows.WTD_CHOICE_FILE,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file), StateAction: windows.WTD_STATEACTION_VERIFY,
		ProvFlags: windows.WTD_CACHE_ONLY_URL_RETRIEVAL | windows.WTD_DISABLE_MD2_MD4,
	}
	data.Size = uint32(unsafe.Sizeof(data))
	action := &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, action, &data)
	defer func() {
		data.StateAction = windows.WTD_STATEACTION_CLOSE
		_ = windows.WinVerifyTrustEx(windows.InvalidHWND, action, &data)
	}()
	if err != nil {
		return false
	}
	// Identify the signer of the signature that WinVerifyTrust accepted.
	trust := windows.NewLazySystemDLL("wintrust.dll")
	provider, _, _ := trust.NewProc("WTHelperProvDataFromStateData").Call(uintptr(data.StateData))
	if provider == 0 {
		return false
	}
	signer, _, _ := trust.NewProc("WTHelperGetProvSignerFromChain").Call(provider, 0, 0, 0)
	if signer == 0 {
		return false
	}
	cert, _, _ := trust.NewProc("WTHelperGetProvCertFromChain").Call(signer, 0)
	if cert == 0 {
		return false
	}
	// Only the leading DWORD and certificate context in CRYPT_PROVIDER_CERT are needed.
	var leaf struct {
		Size    uint32
		Context uintptr
	}
	if windows.ReadProcessMemory(windows.CurrentProcess(), cert, (*byte)(unsafe.Pointer(&leaf)), unsafe.Sizeof(leaf), nil) != nil || leaf.Context == 0 {
		return false
	}
	var name [256]uint16
	n, _, _ := windows.NewLazySystemDLL("crypt32.dll").NewProc("CertGetNameStringW").Call(leaf.Context,
		windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, 0, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	return n != 0 && windows.UTF16ToString(name[:]) == "Anthropic, PBC"
}

func hideClaudeCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func runClaudeConsole(ctx context.Context, bin, root string, args, env []string) error {
	return proc.RunInteractiveConsole(ctx, bin, root, args, env)
}

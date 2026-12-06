//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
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

func checkClaudeManagedPolicy() error {
	const keyName = `SOFTWARE\Policies\ClaudeCode`
	blocked := errors.New("Phát hiện policy quản trị Claude Code. Gateway không thể đảm bảo chỉ dùng loopback và tool đã giới hạn.")
	unknown := errors.New("Không kiểm tra được policy quản trị Claude Code.")
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			key, err := registry.OpenKey(root, keyName, registry.QUERY_VALUE|view)
			if errors.Is(err, registry.ErrNotExist) {
				continue
			}
			if err != nil {
				return unknown
			}
			names, err := key.ReadValueNames(-1)
			_ = key.Close()
			if err != nil {
				return unknown
			}
			for _, name := range names {
				if strings.EqualFold(name, "Settings") {
					return blocked
				}
			}
		}
	}
	// Check supported locations and the older ProgramData layout for already
	// installed releases. Lstat also treats a policy symlink as present.
	programFiles, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
	if err != nil {
		return unknown
	}
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return unknown
	}
	for _, parent := range []string{programFiles, programData, os.Getenv("ProgramFiles"), os.Getenv("ProgramData")} {
		if !filepath.IsAbs(parent) {
			continue
		}
		for _, file := range []string{"managed-settings.json", "managed-settings.d", "managed-mcp.json"} {
			_, err := os.Lstat(filepath.Join(parent, "ClaudeCode", file))
			if err == nil {
				return blocked
			}
			if !errors.Is(err, os.ErrNotExist) {
				return unknown
			}
		}
	}
	return nil
}

func configureClaudeLauncher(ctx context.Context, action, dataDir, override, tunnelGoRoot string, out io.Writer) error {
	access := uint32(registry.QUERY_VALUE)
	switch action {
	case "status":
	case "enable", "disable":
		access |= registry.SET_VALUE
	default:
		return errors.New("-claude-launcher requires enable, disable or status")
	}
	dir, err := claudeLauncherDir()
	if err != nil {
		return err
	}
	if strings.ContainsAny(dir, `;%"`) {
		return errors.New("the Claude launcher directory cannot be represented safely in the Windows user PATH")
	}
	target := filepath.Join(dir, "claude.exe")
	env, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, access)
	if err != nil {
		return fmt.Errorf("open the Windows user PATH: %w", err)
	}
	defer env.Close()
	if action == "status" {
		path, _, err := readClaudeUserPATH(env)
		if err != nil {
			return err
		}
		_, err = loadClaudeLauncherConfig(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		registered := path == claudeUserPATH(path, dir, true)
		fi, statErr := os.Lstat(target)
		switch {
		case statErr != nil && !errors.Is(statErr, os.ErrNotExist):
			return statErr
		case err != nil || statErr != nil || !fi.Mode().IsRegular():
			if registered {
				_, err = fmt.Fprintln(out, "User PATH đã đăng ký nhưng thiếu tệp launcher hợp lệ. Chạy lại cài đặt Gateway.")
				return err
			}
			_, err = fmt.Fprintln(out, "Claude Code Gateway launcher disabled")
			return err
		case !registered:
			_, err = fmt.Fprintln(out, "Claude Code Gateway launcher đã được cài nhưng chưa đứng đầu User PATH.")
			return err
		default:
			if err := config.CheckPrivateDir(dir); err != nil {
				return err
			}
			if _, err := fmt.Fprintln(out, "Claude Code Gateway launcher enabled:", target); err != nil {
				return err
			}
			return reportClaudeResolution(out, target)
		}
	}
	if action == "enable" {
		if err := checkClaudeManagedPolicy(); err != nil {
			return err
		}
		if tunnelGoRoot != "" && (!filepath.IsAbs(tunnelGoRoot) || strings.HasPrefix(tunnelGoRoot, `\\`) || strings.ContainsAny(tunnelGoRoot, "\x00\r\n")) {
			return errors.New("-tunnel-go-root requires an absolute local path")
		}
		dataDir, err = gatewayDir(dataDir)
		if err != nil {
			return err
		}
		if err := config.EnsurePrivateDir(dataDir); err != nil {
			return err
		}
		c := claudeInstallation{dir: dataDir, override: override, slot: make(chan struct{}, 1)}
		bin, version, err := c.executable(ctx, false)
		if err != nil {
			return err
		}
		source, err := os.Executable()
		if err != nil {
			return err
		}
		settings := claudeLauncherConfig{
			Owner: claudeLauncherOwner, DataDir: dataDir, ClaudeBin: bin, DiscoverClaude: override == "",
			GatewayBin: source, TunnelGoRoot: tunnelGoRoot,
		}
		if err := installClaudeLauncher(dir, settings, func() error { return updateClaudeUserPATH(env, dir, true) }); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "Đã cài launcher Claude Code %s qua Gateway.\n", version); err != nil {
			return err
		}
		return reportClaudeResolution(out, target)
	}
	if _, err := loadClaudeLauncherConfig(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := config.CheckPrivateDir(dir); err != nil {
		return err
	}
	lock, err := lease(filepath.Join(dir, "launcher.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := updateClaudeUserPATH(env, dir, false); err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("close running Claude Code Gateway terminals, then disable the launcher again: %w", err)
	}
	_, err = fmt.Fprintln(out, "Claude Code Gateway launcher disabled")
	return err
}

func installClaudeLauncher(dir string, settings claudeLauncherConfig, register func() error) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("the Claude Code launcher directory must be a regular directory")
	}
	_, settingsErr := loadClaudeLauncherConfig(dir)
	if errors.Is(settingsErr, os.ErrNotExist) {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			return errors.New("the Claude Code launcher directory already contains unrelated files")
		}
	} else if settingsErr != nil {
		return settingsErr
	}
	if err := config.EnsurePrivateDir(dir); err != nil {
		return err
	}
	lock, err := lease(filepath.Join(dir, "launcher.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	sum, err := packageDigest(settings.GatewayBin, nil)
	if err != nil {
		return err
	}
	target := filepath.Join(dir, "claude.exe")
	old, err := packageDigest(target, nil)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if old != sum {
		stage, err := stagePackage(dir, settings.GatewayBin, sum)
		if err != nil {
			return err
		}
		defer os.Remove(stage)
		if old == "" {
			err = os.Rename(stage, target)
		} else {
			err = replacePackage(target, stage)
		}
		if err != nil {
			return err
		}
	}
	if err := config.WriteAtomic(filepath.Join(dir, claudeLauncherFile), settings); err != nil {
		if errors.Is(settingsErr, os.ErrNotExist) {
			err = errors.Join(err, os.Remove(target))
		}
		return err
	}
	return register()
}

func claudeUserPATH(path, dir string, enable bool) string {
	parts := strings.Split(path, ";")
	kept := make([]string, 0, len(parts)+1)
	if enable {
		kept = append(kept, dir)
	}
	if path != "" {
		for _, part := range parts {
			if !strings.EqualFold(filepath.Clean(strings.Trim(part, " \t\"")), filepath.Clean(dir)) {
				kept = append(kept, part)
			}
		}
	}
	return strings.Join(kept, ";")
}

func reportClaudeResolution(out io.Writer, target string) error {
	if machine := machinePATHClaude(); machine != "" && !strings.EqualFold(filepath.Clean(machine), target) {
		if _, err := fmt.Fprintln(out, "PATH hệ thống có lệnh Claude được ưu tiên trước User PATH:", machine); err != nil {
			return err
		}
	}
	path, err := exec.LookPath("claude")
	if err == nil && strings.EqualFold(filepath.Clean(path), target) {
		_, err = fmt.Fprintln(out, "PATH của tiến trình này phân giải tới launcher Gateway.")
		return err
	}
	if path != "" {
		if _, err := fmt.Fprintln(out, "Tiến trình hiện tại phân giải claude tới:", path); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(out, "Thoát hẳn VS Code hoặc ứng dụng terminal, mở lại từ Start hoặc Explorer, rồi tạo terminal mới để nhận PATH đã cập nhật.")
	return err
}

func machinePATHClaude() string {
	const path = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
	env, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer env.Close()
	value, kind, err := env.GetStringValue("Path")
	if err != nil {
		return ""
	}
	if kind == registry.EXPAND_SZ {
		value, err = registry.ExpandString(value)
		if err != nil {
			return ""
		}
	}
	for _, dir := range filepath.SplitList(value) {
		if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
			continue
		}
		for _, name := range []string{"claude.exe", "claude.com", "claude.cmd", "claude.bat", "claude.ps1"} {
			path := filepath.Join(dir, name)
			if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

func readClaudeUserPATH(env registry.Key) (string, uint32, error) {
	path, kind, err := env.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return "", 0, fmt.Errorf("read the Windows user PATH: %w", err)
	}
	return path, kind, nil
}

func updateClaudeUserPATH(env registry.Key, dir string, enable bool) error {
	before, kind, err := readClaudeUserPATH(env)
	if err != nil {
		return err
	}
	after := claudeUserPATH(before, dir, enable)
	if before != after {
		if kind == registry.EXPAND_SZ {
			err = env.SetExpandStringValue("Path", after)
		} else {
			err = env.SetStringValue("Path", after)
		}
		if err != nil {
			return fmt.Errorf("set the Windows user PATH: %w", err)
		}
	}
	// A previous registration may already be present when we repair a missing
	// shim. Refresh Explorer even if the registry value itself has not changed.
	name, _ := windows.UTF16PtrFromString("Environment")
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001a
		smtoAbortIfHung = 0x0002
	)
	var result uintptr
	_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(
		hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(name)), smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&result)))
	return nil
}

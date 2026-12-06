//go:build windows

package proc

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// RunInteractiveConsole gives the child a new Windows console with standard
// console handles and owns its process tree until exit or cancellation.
func RunInteractiveConsole(ctx context.Context, exe, dir string, args, env []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	application, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return err
	}
	cwd, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	orderedEnv := slices.Clone(env)
	slices.SortFunc(orderedEnv, func(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) })
	block := utf16.Encode([]rune(strings.Join(orderedEnv, "\x00") + "\x00\x00"))
	startup := windows.StartupInfo{}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	var child windows.ProcessInformation
	const flags = windows.CREATE_NEW_CONSOLE | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT
	if err := windows.CreateProcess(application, command, nil, nil, false, flags, &block[0], cwd, &startup, &child); err != nil {
		return fmt.Errorf("create Windows console: %w", err)
	}
	defer windows.CloseHandle(child.Process)
	defer windows.CloseHandle(child.Thread)
	job, err := attachTreePID(child.ProcessId, 0, 0)
	if err != nil {
		_ = windows.TerminateProcess(child.Process, 1)
		return fmt.Errorf("attach console Job Object: %w", err)
	}
	defer job.close()
	if previous, err := windows.ResumeThread(child.Thread); err != nil || previous != 1 {
		return errors.New("could not resume the suspended console process")
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = job.kill()
		case <-done:
		}
	}()
	if _, err := windows.WaitForSingleObject(child.Process, windows.INFINITE); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(child.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("console process exited with code %d", code)
	}
	return nil
}

// setProcessGroup puts the child in its own console process group, so a
// targeted CTRL_BREAK reaches only the native tree and not this client.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200} // CREATE_NEW_PROCESS_GROUP
}

// startGuarded starts the process suspended so no descendant can leave before
// the kill-on-close Job Object is assigned. Go closes the primary thread
// handle during Start, so enumerate the suspended child's single thread.
func startGuarded(cmd *exec.Cmd) (*treeGuard, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	job, err := attachTree(cmd.Process)
	if err == nil {
		err = resumeInitialThread(uint32(cmd.Process.Pid))
	}
	if err != nil {
		job.close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("attach Windows Job Object before running: %w", err)
	}
	return job, nil
}

func resumeInitialThread(pid uint32) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	var threadID uint32
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err := windows.Thread32First(snapshot, &entry); ; err = windows.Thread32Next(snapshot, &entry) {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if err != nil {
			return err
		}
		if entry.OwnerProcessID == pid {
			if threadID != 0 {
				return errors.New("suspended process has multiple threads")
			}
			threadID = entry.ThreadID
		}
	}
	if threadID == 0 {
		return errors.New("suspended process has no primary thread")
	}
	thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, threadID)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(thread)
	previous, err := windows.ResumeThread(thread)
	if err != nil {
		return err
	}
	if previous != 1 {
		return fmt.Errorf("unexpected primary thread suspension count %d", previous)
	}
	return nil
}

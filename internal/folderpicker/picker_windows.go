//go:build windows

package folderpicker

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The shell's IFileOpenDialog with FOS_PICKFOLDERS. It runs on its own locked
// OS thread because COM apartments are thread-affine, and it is created per
// call so nothing outlives the request.
const (
	fosPickFolders     = 0x00000020
	fosForceFileSystem = 0x00000040
	fosPathMustExist   = 0x00000800
	sigdnFileSysPath   = 0x80058000
)

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}

	ole32 = windows.NewLazySystemDLL("ole32.dll")
)

// com is one interface pointer; method 0..2 are IUnknown.
type com struct{ v unsafe.Pointer }

func (c com) call(index int, args ...uintptr) uintptr {
	if c.v == nil {
		return 0x80004003 // E_POINTER
	}
	vtbl := *(*unsafe.Pointer)(c.v)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(index)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(c.v)}, args...)...)
	return r
}

func (c com) release() {
	if c.v != nil {
		c.call(2)
	}
}

func init() { pickDirectory = pickDirectoryWindows }

var activeDialog atomic.Bool

func pickDirectoryWindows(ctx context.Context) (out string, err error) {
	if !activeDialog.CompareAndSwap(false, true) {
		return "", errors.New("the Windows folder picker is already open")
	}
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer activeDialog.Store(false)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		p, err := openFolderDialog()
		done <- result{p, err}
	}()
	select {
	case r := <-done:
		return r.path, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func openFolderDialog() (string, error) {
	if err := ole32.Load(); err != nil {
		return "", ErrUnavailable
	}
	hr, _, _ := ole32.NewProc("CoInitializeEx").Call(0, 2) // COINIT_APARTMENTTHREADED
	if int32(hr) < 0 {
		return "", ErrUnavailable
	}
	defer ole32.NewProc("CoUninitialize").Call()
	var p unsafe.Pointer
	r, _, _ := ole32.NewProc("CoCreateInstance").Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&p)),
	)
	if int32(r) < 0 || p == nil {
		return "", ErrUnavailable
	}
	dlg := com{p}
	defer dlg.release()
	opts := uintptr(0)
	if int32(dlg.call(10, uintptr(unsafe.Pointer(&opts)))) < 0 || int32(dlg.call(9, opts|fosPickFolders|fosForceFileSystem|fosPathMustExist)) < 0 {
		return "", ErrUnavailable
	}
	dlg.call(17, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Chọn thư mục dự án")))) // SetTitle
	dlg.call(18, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Mở dự án"))))           // SetOkButtonLabel
	if hr := dlg.call(3, 0); uint32(hr) == 0x800704C7 {                                   // HRESULT_FROM_WIN32(ERROR_CANCELLED)
		return "", ErrCancelled
	} else if int32(hr) < 0 {
		return "", ErrUnavailable
	}
	var item unsafe.Pointer
	if int32(dlg.call(20, uintptr(unsafe.Pointer(&item)))) < 0 || item == nil {
		return "", errors.New("the folder dialog returned nothing")
	}
	it := com{item}
	defer it.release()
	var wide *uint16
	if int32(it.call(5, sigdnFileSysPath, uintptr(unsafe.Pointer(&wide)))) < 0 || wide == nil {
		return "", errors.New("the chosen folder has no filesystem path")
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(wide))
	return windows.UTF16PtrToString(wide), nil
}

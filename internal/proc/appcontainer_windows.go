//go:build windows

package proc

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

func NewAppContainer(scratch, goRoot string) (*AppContainer, error) {
	if runtime.GOARCH != "amd64" || !filepath.IsAbs(scratch) {
		return nil, errors.New("Gateway AppContainer requires Windows x64 and a private absolute scratch path")
	}
	if goRoot != "" {
		if !filepath.IsAbs(goRoot) {
			return nil, errors.New("supply the absolute path of a trusted installed Go toolchain")
		}
		var err error
		goRoot, err = filepath.EvalSymlinks(goRoot)
		if err != nil {
			return nil, err
		}
		if info, err := os.Stat(filepath.Join(goRoot, "bin", "go.exe")); err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("the selected Go toolchain has no bin/go.exe")
		}
	}
	if err := config.EnsurePrivateDir(scratch); err != nil {
		return nil, err
	}
	return &AppContainer{scratch: scratch, goRoot: goRoot, slot: make(chan struct{}, 1)}, nil
}

func (a *AppContainer) run(ctx context.Context, root *os.Root, include func(string) bool, tool, command string, output io.Writer) (code int, err error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	goCommand := tool != "run_command"
	if goCommand && !a.SupportsGo() {
		return -1, errors.New("select a trusted Go toolchain to enable build and test")
	}
	name, sid, err := createCommandProfile()
	if err != nil {
		return -1, err
	}
	defer func() {
		if cleanupErr := deleteCommandProfile(name, sid); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	base, err := os.MkdirTemp(a.scratch, "command-")
	if err != nil {
		return -1, err
	}
	defer func() {
		if cleanupErr := removeCommandScratch(a.scratch, filepath.Base(base)); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	inside := filepath.Join(base, "sandbox")
	if err := os.Mkdir(inside, 0o700); err != nil {
		return -1, err
	}
	if err := grantContainerDirectory(inside, sid); err != nil {
		return -1, err
	}
	work := filepath.Join(inside, "work")
	tmp := filepath.Join(inside, "temp")
	for _, dir := range []string{work, tmp} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return -1, err
		}
	}
	if err := copyContainerTree(ctx, root.FS(), work, include, 5000, 64<<20); err != nil {
		return -1, fmt.Errorf("prepare isolated workspace: %w", err)
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return -1, err
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return -1, err
	}
	env := []string{"LOCALAPPDATA=" + local, "SYSTEMROOT=" + filepath.Dir(sys), "TEMP=" + tmp, "TMP=" + tmp,
		"USERPROFILE=" + tmp, "HOME=" + tmp, "APPDATA=" + tmp, "PATH=" + sys}
	exe := filepath.Join(sys, "cmd.exe")
	line := windows.ComposeCommandLine([]string{exe, "/d", "/s", "/c"}) + ` "` + command + `"`
	if goCommand {
		verb := "build"
		if tool == "run_tests" {
			verb = "test"
		}
		if command != "go "+verb+" ./..." {
			return -1, errors.New("AppContainer build and test accept the workspace Go command only")
		}
		toolchain := filepath.Join(inside, "go")
		if err := os.Mkdir(toolchain, 0o700); err != nil {
			return -1, err
		}
		tools, err := os.OpenRoot(a.goRoot)
		if err != nil {
			return -1, fmt.Errorf("open trusted Go toolchain: %w", err)
		}
		defer tools.Close()
		if err := copyContainerTree(ctx, tools.FS(), toolchain, goRuntimeFile, 32000, 384<<20); err != nil {
			return -1, fmt.Errorf("stage trusted Go toolchain: %w", err)
		}
		exe = filepath.Join(toolchain, "bin", "go.exe")
		line = windows.ComposeCommandLine([]string{exe, verb, "-p=2", "./..."})
		env = append(env, "GOROOT="+toolchain, "GOCACHE="+filepath.Join(inside, "cache"), "GOPATH="+filepath.Join(inside, "gopath"),
			"GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off", "CGO_ENABLED=0")
	}
	return runContainerProcess(ctx, sid, exe, line, work, env, output)
}

func removeCommandScratch(scratch, name string) error {
	root, err := os.OpenRoot(scratch)
	if err != nil {
		return err
	}
	defer root.Close()
	// A terminated Windows process may still have its executable mapped for
	// a short time even after the job reports zero active processes.
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(40 * time.Millisecond) {
		err = root.RemoveAll(name)
		if err == nil || time.Now().After(deadline) || (!errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION)) {
			return err
		}
	}
}

func goRuntimeFile(path string) bool {
	return path == "bin" || path == "bin/go.exe" || path == "go.env" || path == "VERSION" ||
		path == "src" || path == "pkg" || path == "lib" || strings.HasPrefix(path, "src/") ||
		strings.HasPrefix(path, "pkg/") || strings.HasPrefix(path, "lib/")
}

func copyContainerTree(ctx context.Context, source fs.FS, target string, include func(string) bool, entries int, budget int64) error {
	snapshot := &commandSnapshotFS{FS: source, ctx: ctx, entries: entries}
	return fs.WalkDir(snapshot, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		name := entry.Name()
		if strings.TrimRight(name, ". ") != name || strings.ContainsRune(name, ':') {
			return errors.New("snapshot refused a non-canonical Windows path")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !include(path) || reparsePoint(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		dest := filepath.Join(target, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.Mkdir(dest, 0o700)
		}
		return copyContainerFile(ctx, source, path, dest, &budget)
	})
}

type commandSnapshotFS struct {
	fs.FS
	ctx     context.Context
	entries int
}

func (s *commandSnapshotFS) ReadDir(path string) ([]fs.DirEntry, error) {
	f, err := s.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dir, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil, errors.New("snapshot source does not support directory streaming")
	}
	// WalkDir sorts whole directory listings. Limit each listing before it
	// allocates, and charge entries when they first enter memory.
	var list []fs.DirEntry
	for {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := dir.ReadDir(min(128, s.entries+1))
		s.entries -= len(batch)
		if s.entries < 0 {
			return nil, errors.New("snapshot entry limit exceeded")
		}
		list = append(list, batch...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(list, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return list, nil
}

func reparsePoint(info fs.FileInfo) bool {
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func copyContainerFile(ctx context.Context, source fs.FS, path, dest string, budget *int64) error {
	// Both admitted workspace and trusted Go source expose an OS file handle.
	in, err := source.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	file, ok := in.(*os.File)
	if !ok {
		return errors.New("snapshot source has no Windows file handle")
	}
	var meta windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &meta); err != nil {
		return err
	}
	if meta.NumberOfLinks != 1 || meta.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 {
		return errors.New("snapshot refused a linked or non-regular file")
	}
	size := int64(uint64(meta.FileSizeHigh)<<32 | uint64(meta.FileSizeLow))
	if size < 0 || size > *budget {
		return errors.New("snapshot byte limit exceeded")
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(commandSnapshotReader{ctx: ctx, reader: in}, *budget+1))
	*budget -= n
	if *budget < 0 {
		copyErr = errors.Join(copyErr, errors.New("snapshot byte limit exceeded"))
	}
	return errors.Join(copyErr, out.Close())
}

type commandSnapshotReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r commandSnapshotReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

var appContainerDLL = windows.NewLazySystemDLL("userenv.dll")

func createCommandProfile() (*uint16, *windows.SID, error) {
	name, err := windows.UTF16PtrFromString("GPTWebGateway.Command." + rand.Text())
	if err != nil {
		return nil, nil, err
	}
	create := appContainerDLL.NewProc("CreateAppContainerProfile")
	if err := create.Find(); err != nil {
		return nil, nil, err
	}
	var sid *windows.SID
	ptr := uintptr(unsafe.Pointer(name))
	hresult, _, _ := create.Call(ptr, ptr, ptr, 0, 0, uintptr(unsafe.Pointer(&sid)))
	runtime.KeepAlive(name)
	if int32(hresult) < 0 || sid == nil {
		return nil, nil, fmt.Errorf("create AppContainer: HRESULT %#x", uint32(hresult))
	}
	return name, sid, nil
}

func deleteCommandProfile(name *uint16, sid *windows.SID) error {
	defer windows.FreeSid(sid)
	remove := appContainerDLL.NewProc("DeleteAppContainerProfile")
	if err := remove.Find(); err != nil {
		return err
	}
	hresult, _, _ := remove.Call(uintptr(unsafe.Pointer(name)))
	if int32(hresult) < 0 {
		return fmt.Errorf("delete AppContainer: HRESULT %#x", uint32(hresult))
	}
	return nil
}

func grantContainerDirectory(dir string, sid *windows.SID) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;0x1201ff;;;" + sid.String() + ")S:(ML;OICI;NW;;;LW)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	label, _, err := sd.SACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION, nil, nil, dacl, label)
}

func runContainerProcess(ctx context.Context, sid *windows.SID, exe, cmd, dir string, env []string, output io.Writer) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	read, write, err := os.Pipe()
	if err != nil {
		return -1, err
	}
	defer read.Close()
	defer write.Close()
	input, err := os.Open(os.DevNull)
	if err != nil {
		return -1, err
	}
	defer input.Close()
	var handles [2]windows.Handle
	defer func() {
		for _, handle := range handles {
			if handle != 0 {
				_ = windows.CloseHandle(handle)
			}
		}
	}()
	for i, file := range []*os.File{input, write} {
		self := windows.CurrentProcess()
		if err := windows.DuplicateHandle(self, windows.Handle(file.Fd()), self, &handles[i], 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
			return -1, err
		}
	}
	info, err := startContainerProcess(sid, exe, cmd, dir, env, handles)
	if err != nil {
		return -1, err
	}
	defer windows.CloseHandle(info.Process)
	defer windows.CloseHandle(info.Thread)
	_ = write.Close()
	// Do not keep the inherited write end in the host while draining output.
	_ = windows.CloseHandle(handles[1])
	handles[1] = 0
	job, err := attachTreePID(info.ProcessId, 24, 1536<<20)
	if err != nil {
		_ = windows.TerminateProcess(info.Process, 1)
		return -1, fmt.Errorf("guard suspended AppContainer: %w", err)
	}
	defer job.close()
	if err := confirmAppContainer(info.Process); err != nil {
		return -1, err
	}
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if _, err := windows.ResumeThread(info.Thread); err != nil {
		return -1, err
	}
	drained := make(chan error, 1)
	go func() {
		_, err := io.Copy(output, read)
		drained <- err
	}()
	var status uint32
	for ctx.Err() == nil {
		var state uint32
		state, err = windows.WaitForSingleObject(info.Process, 50)
		if err != nil {
			break
		}
		if state == windows.WAIT_OBJECT_0 {
			err = windows.GetExitCodeProcess(info.Process, &status)
			break
		}
	}
	stopErr := stopContainerJob(job)
	job.close()
	// Drain until the job retires all children, and bound the wait on failure.
	select {
	case readErr := <-drained:
		if err == nil && stopErr == nil && readErr == nil {
			return int(status), ctx.Err()
		}
		return -1, errors.Join(ctx.Err(), err, stopErr, readErr)
	case <-time.After(3 * time.Second):
		_ = read.Close()
		<-drained
		return -1, errors.Join(ctx.Err(), err, stopErr, errors.New("AppContainer output did not close after job cleanup"))
	}
}

func confirmAppContainer(process windows.Handle) error {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	const tokenIsAppContainer = 29
	var value, size uint32
	if err := windows.GetTokenInformation(token, tokenIsAppContainer, (*byte)(unsafe.Pointer(&value)), uint32(unsafe.Sizeof(value)), &size); err != nil {
		return err
	}
	if value != 1 {
		return errors.New("refused to resume process without an AppContainer token")
	}
	return nil
}

func stopContainerJob(job *treeGuard) error {
	if err := job.kill(); err != nil {
		return err
	}
	var accounting struct {
		Times                             [4]int64
		PageFaults, Total, Active, Exited uint32
	}
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if err := windows.QueryInformationJobObject(windows.Handle(job.handle()), windows.JobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil); err != nil {
			return err
		}
		if accounting.Active == 0 {
			return nil
		}
	}
	return errors.New("Windows Job Object did not retire all command processes")
}

func startContainerProcess(sid *windows.SID, exe, cmd, dir string, env []string, handles [2]windows.Handle) (windows.ProcessInformation, error) {
	type capabilities struct {
		SID      *windows.SID
		Entries  *windows.SIDAndAttributes
		Count    uint32
		Reserved uint32
	}
	var info windows.ProcessInformation
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return info, err
	}
	defer attrs.Delete()
	caps := capabilities{SID: sid}
	const securityCapabilities = 0x00020009
	if err := attrs.Update(securityCapabilities, unsafe.Pointer(&caps), unsafe.Sizeof(caps)); err != nil {
		return info, err
	}
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles)); err != nil {
		return info, err
	}
	start := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	start.Cb = uint32(unsafe.Sizeof(start))
	start.Flags = windows.STARTF_USESTDHANDLES
	start.StdInput, start.StdOutput, start.StdErr = handles[0], handles[1], handles[1]
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return info, err
	}
	line, err := windows.UTF16PtrFromString(cmd)
	if err != nil {
		return info, err
	}
	cwd, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return info, err
	}
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	err = windows.CreateProcess(app, line, nil, nil, true, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_SUSPENDED|windows.CREATE_NO_WINDOW,
		&block[0], cwd, &start.StartupInfo, &info)
	runtime.KeepAlive(caps)
	runtime.KeepAlive(handles)
	return info, err
}

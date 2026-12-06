//go:build windows

package proc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

type appContainerFacts struct {
	InsideRead, InsideWrite   bool
	OutsideRead, OutsideWrite bool
	OutsideReadDenied         bool
	OutsideWriteDenied        bool
	TCPConnected, UDPReceived bool
}

type appContainerReport struct {
	Facts     appContainerFacts
	ChildPID  uint32
	ToolError string
}

func TestCommandSnapshotBoundsDirectoryListing(t *testing.T) {
	source := t.TempDir()
	for _, name := range []string{"first.txt", "second.txt"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	include := func(string) bool { return true }
	target := t.TempDir()
	if err := copyContainerTree(t.Context(), root.FS(), target, include, 1, 100); err == nil || !strings.Contains(err.Error(), "snapshot entry limit exceeded") {
		t.Fatalf("expected a bounded directory error, got %v", err)
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatalf("over-budget directory began staging files: %v, %v", entries, err)
	}
	if err := copyContainerTree(t.Context(), root.FS(), target, include, 2, 100); err != nil {
		t.Fatalf("could not stage directory at exact entry limit: %v", err)
	}
	for _, name := range []string{"first.txt", "second.txt"} {
		data, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || string(data) != name {
			t.Fatalf("staged %s = %q, %v", name, data, err)
		}
	}
}

func TestCommandSnapshotFileReadStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := commandSnapshotReader{ctx: ctx, reader: iotest.OneByteReader(strings.NewReader("ab"))}
	var buf [1]byte
	if n, err := reader.Read(buf[:]); n != 1 || err != nil || buf[0] != 'a' {
		t.Fatalf("first read = %d, %v, %q", n, err, buf)
	}
	cancel()
	if n, err := reader.Read(buf[:]); n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read = %d, %v", n, err)
	}
}

func TestWindowsAppContainerIsolation(t *testing.T) {
	if os.Getenv("CWL_VERIFY_APPCONTAINER") != "1" {
		t.Skip("set CWL_VERIFY_APPCONTAINER=1 to create an ephemeral native AppContainer profile")
	}
	root := t.TempDir()
	inside, outside := filepath.Join(root, "workspace"), filepath.Join(root, "outside")
	for _, dir := range []string{inside, outside} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "read.txt"), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	loopback := tcp.Addr().String()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	var packet [32]byte
	targets := []string{loopback, udp.LocalAddr().String()}
	control := probeAppContainer(inside, outside, targets)
	_ = udp.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := udp.ReadFrom(packet[:])
	if err != nil || string(packet[:n]) != "control" || !control.InsideRead || !control.InsideWrite ||
		!control.OutsideRead || !control.OutsideWrite || !control.TCPConnected {
		t.Fatalf("host positive controls did not work: %+v, UDP error %v", control, err)
	}
	for _, path := range []string{inside, outside} {
		if err := os.Remove(filepath.Join(path, "write.txt")); err != nil {
			t.Fatal(err)
		}
	}

	sid := ephemeralAppContainer(t)
	grantProbeWorkspace(t, inside, sid)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(inside, "probe.exe")
	if err := os.WriteFile(worker, image, 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{"LOCALAPPDATA=" + os.Getenv("LOCALAPPDATA"), "SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + inside, "TMP=" + inside,
		"CWL_APPCONTAINER_PROBE=1", "CWL_PROBE_INSIDE=" + inside,
		"CWL_PROBE_OUTSIDE=" + outside, "CWL_PROBE_LOOPBACK=" + strings.Join(targets, ",")}
	verifyGo := os.Getenv("CWL_VERIFY_APPCONTAINER_GO") == "1"
	deadlineForReport := 10 * time.Second
	if verifyGo {
		stageBuildFixture(t, inside)
		env = append(env, "CWL_PROBE_GO=1")
		deadlineForReport = 2 * time.Minute
	}
	procInfo := startAppContainerFixture(t, worker, inside, sid, env)
	defer windows.CloseHandle(procInfo.Process)
	defer windows.CloseHandle(procInfo.Thread)
	process, err := os.FindProcess(int(procInfo.ProcessId))
	if err != nil {
		_ = windows.TerminateProcess(procInfo.Process, 1)
		t.Fatal(err)
	}
	defer process.Release()
	job, err := attachTree(process)
	if err != nil {
		_ = windows.TerminateProcess(procInfo.Process, 1)
		t.Fatalf("attach job to suspended AppContainer child: %v", err)
	}
	defer job.close()
	if _, err := windows.ResumeThread(procInfo.Thread); err != nil {
		t.Fatal(err)
	}

	var report appContainerReport
	deadline := time.Now().Add(deadlineForReport)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(filepath.Join(inside, "report.json"))
		if err == nil && json.Unmarshal(b, &report) == nil && report.ChildPID != 0 {
			break
		}
		if state, err := windows.WaitForSingleObject(procInfo.Process, 0); err == nil && state == windows.WAIT_OBJECT_0 {
			var code uint32
			_ = windows.GetExitCodeProcess(procInfo.Process, &code)
			t.Fatalf("AppContainer fixture exited before reporting, exit code %#x", code)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if report.ChildPID == 0 {
		t.Fatal("AppContainer fixture did not start its descendant or report before timeout")
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE, false, report.ChildPID)
	if err != nil {
		t.Fatalf("open the fixture descendant: %v", err)
	}
	defer windows.CloseHandle(child)
	_ = udp.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	_, _, err = udp.ReadFrom(packet[:])
	var timeout net.Error
	if err != nil && (!errors.As(err, &timeout) || !timeout.Timeout()) {
		t.Fatalf("observe AppContainer UDP control: %v", err)
	}
	report.Facts.UDPReceived = err == nil
	t.Logf("AppContainer filesystem/network observations: %+v", report.Facts)
	job.close()
	for _, handle := range []windows.Handle{procInfo.Process, child} {
		if result, err := windows.WaitForSingleObject(handle, 5000); err != nil || result != windows.WAIT_OBJECT_0 {
			t.Fatalf("AppContainer process or descendant survived job cancellation: %v (%d)", err, result)
		}
	}
	facts := report.Facts
	if !facts.InsideRead || !facts.InsideWrite || !facts.OutsideReadDenied || !facts.OutsideWriteDenied || facts.TCPConnected || facts.UDPReceived {
		t.Fatalf("AppContainer isolation failed: %+v", facts)
	}
	if _, err := os.Stat(filepath.Join(outside, "write.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("AppContainer fixture wrote outside the workspace")
	}
	t.Log("job cancellation reaped the AppContainer process and its descendant")
	if report.ToolError != "" {
		t.Fatal(report.ToolError)
	}
	if verifyGo {
		t.Log("AppContainer fixture ran a Windows shell builtin, go build, and go test with an isolated toolchain and cache")
	}
}

func TestAppContainerFixtureProcess(t *testing.T) {
	switch os.Getenv("CWL_APPCONTAINER_PROBE") {
	case "1":
	case "descendant":
		time.Sleep(30 * time.Second)
		return
	default:
		t.Skip("child fixture for TestWindowsAppContainerIsolation")
	}
	inside, outside := os.Getenv("CWL_PROBE_INSIDE"), os.Getenv("CWL_PROBE_OUTSIDE")
	report := appContainerReport{Facts: probeAppContainer(inside, outside, strings.Split(os.Getenv("CWL_PROBE_LOOPBACK"), ","))}
	if os.Getenv("CWL_PROBE_GO") == "1" {
		if err := runBuildFixture(t.Context(), inside); err != nil {
			report.ToolError = err.Error()
		}
	}
	worker, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(worker, "-test.run=^TestAppContainerFixtureProcess$")
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "CWL_APPCONTAINER_PROBE=descendant"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	report.ChildPID = uint32(cmd.Process.Pid)
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "report.json"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
}

func stageBuildFixture(t *testing.T, inside string) {
	t.Helper()
	toolchain := filepath.Join(inside, "toolchain")
	for _, dir := range []string{"lib", "pkg", "src"} {
		if err := os.CopyFS(filepath.Join(toolchain, dir), os.DirFS(filepath.Join(runtime.GOROOT(), dir))); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(toolchain, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Copy the compiler into the test ACL scope. The installed toolchain stays untouched.
	for _, name := range []string{"VERSION", "go.env", filepath.Join("bin", "go.exe")} {
		b, err := os.ReadFile(filepath.Join(runtime.GOROOT(), name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(toolchain, name), b, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"go.mod":        "module appcontainer.fixture\n\ngo 1.24\n",
		"probe.go":      "package probe\n\nfunc Value() int { return 42 }\n",
		"probe_test.go": "package probe\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) { if Value() != 42 { t.Fatal(\"wrong fixture value\") } }\n",
	} {
		if err := os.WriteFile(filepath.Join(inside, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func runBuildFixture(ctx context.Context, root string) error {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	toolchain := filepath.Join(root, "toolchain")
	temp := filepath.Join(root, "temp")
	if err := os.Mkdir(temp, 0o700); err != nil {
		return err
	}
	env := []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + temp, "TMP=" + temp,
		"GOROOT=" + toolchain, "GOCACHE=" + filepath.Join(root, "build-cache"), "GOPATH=" + filepath.Join(root, "gopath"),
		"GOENV=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off", "CGO_ENABLED=0"}
	goExe := filepath.Join(toolchain, "bin", "go.exe")
	for _, args := range [][]string{
		{filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/d", "/c", "echo native-fixture"},
		{goExe, "build", "."},
		{goExe, "test", "."},
	} {
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Dir, cmd.Env = root, env
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%s %s in fixture: %w\n%s", filepath.Base(args[0]), strings.Join(args[1:], " "), err, out)
		}
	}
	return nil
}

func probeAppContainer(inside, outside string, targets []string) appContainerFacts {
	_, insideRead := os.ReadFile(filepath.Join(inside, "read.txt"))
	insideWrite := os.WriteFile(filepath.Join(inside, "write.txt"), []byte("fixture"), 0o600)
	_, outsideRead := os.ReadFile(filepath.Join(outside, "read.txt"))
	outsideWrite := os.WriteFile(filepath.Join(outside, "write.txt"), []byte("fixture"), 0o600)
	tcp, tcpErr := net.DialTimeout("tcp4", targets[0], 500*time.Millisecond)
	if tcpErr == nil {
		_ = tcp.Close()
	}
	if udp, err := net.DialTimeout("udp4", targets[1], 500*time.Millisecond); err == nil {
		_, _ = udp.Write([]byte("control"))
		_ = udp.Close()
	}
	return appContainerFacts{
		InsideRead: insideRead == nil, InsideWrite: insideWrite == nil,
		OutsideRead: outsideRead == nil, OutsideWrite: outsideWrite == nil,
		OutsideReadDenied: errors.Is(outsideRead, os.ErrPermission), OutsideWriteDenied: errors.Is(outsideWrite, os.ErrPermission),
		TCPConnected: tcpErr == nil,
	}
}

func ephemeralAppContainer(t *testing.T) *windows.SID {
	t.Helper()
	var random [8]byte
	_, _ = rand.Read(random[:])
	name, err := windows.UTF16PtrFromString(fmt.Sprintf("GPTWebGateway.IsolationProbe.%x", random))
	if err != nil {
		t.Fatal(err)
	}
	userEnv := windows.NewLazySystemDLL("userenv.dll")
	create := userEnv.NewProc("CreateAppContainerProfile")
	remove := userEnv.NewProc("DeleteAppContainerProfile")
	var sid *windows.SID
	result, _, _ := create.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0, 0, uintptr(unsafe.Pointer(&sid)))
	if int32(result) < 0 || sid == nil {
		t.Fatalf("CreateAppContainerProfile failed: HRESULT %#x", uint32(result))
	}
	t.Cleanup(func() {
		result, _, _ := remove.Call(uintptr(unsafe.Pointer(name)))
		if int32(result) < 0 {
			t.Errorf("DeleteAppContainerProfile failed: HRESULT %#x", uint32(result))
		}
		_ = windows.FreeSid(sid)
	})
	return sid
}

func grantProbeWorkspace(t *testing.T, inside string, sid *windows.SID) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;FA;;;" + sid.String() + ")S:(ML;OICI;NW;;;LW)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	label, _, err := sd.SACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(inside, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION,
		nil, nil, dacl, label); err != nil {
		t.Fatalf("grant only the fixture workspace to the AppContainer: %v", err)
	}
}

func startAppContainerFixture(t *testing.T, worker, inside string, sid *windows.SID, env []string) windows.ProcessInformation {
	t.Helper()
	type capabilities struct {
		SID      *windows.SID
		Entries  *windows.SIDAndAttributes
		Count    uint32
		Reserved uint32
	}
	caps := capabilities{SID: sid}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		t.Fatal(err)
	}
	defer attrs.Delete()
	const securityCapabilities = 0x00020009 // PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES
	if err := attrs.Update(securityCapabilities, unsafe.Pointer(&caps), unsafe.Sizeof(caps)); err != nil {
		t.Fatal(err)
	}
	start := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	start.Cb = uint32(unsafe.Sizeof(start))
	app, err := windows.UTF16PtrFromString(worker)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := windows.UTF16PtrFromString(inside)
	if err != nil {
		t.Fatal(err)
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{worker, "-test.run=^TestAppContainerFixtureProcess$"}))
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(env, func(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) })
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	var info windows.ProcessInformation
	if err := windows.CreateProcess(app, line, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_SUSPENDED|windows.CREATE_NO_WINDOW,
		&block[0], dir, &start.StartupInfo, &info); err != nil {
		t.Fatalf("launch AppContainer fixture: %v", err)
	}
	runtime.KeepAlive(caps)
	return info
}

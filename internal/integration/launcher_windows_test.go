//go:build windows

package integration

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"testing"
)

func TestWindowsLauncherForwardsDirectoryArgumentsAndExit(t *testing.T) {
	base := t.TempDir()
	install := filepath.Join(base, "Bản cài có dấu")
	bin := filepath.Join(install, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(base, "fixture.go")
	const fixture = `package main
import ("encoding/json"; "os")
func main() {
	dir, err := os.Getwd()
	if err != nil || json.NewEncoder(os.Stdout).Encode(append([]string{dir}, os.Args[1:]...)) != nil { os.Exit(1) }
	os.Exit(37)
}
`
	if err := os.WriteFile(source, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go.exe"),
		"build", "-o", filepath.Join(install, "cwl.exe"), source)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build launcher fixture: %v %s", err, out)
	}
	work := filepath.Join(base, "Dự án khác")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ file, script, route string }{
		{"codex.cmd", launcherScript(), "launch-codex"},
		{"codex-native.cmd", nativeLauncherScript(), "launch-native"},
	} {
		t.Run(test.file, func(t *testing.T) {
			path := filepath.Join(bin, test.file)
			if err := os.WriteFile(path, []byte(test.script), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Getenv("COMSPEC"))
			cmd.Dir = work
			cmd.SysProcAttr = &syscall.SysProcAttr{
				CmdLine: `cmd.exe /d /s /c ""` + path + `" exec --cd "D:\một dự án" "a & b!" "" "`,
			}
			out, err := cmd.Output()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 37 {
				t.Fatalf("exit status was changed: %v %s", err, out)
			}
			var got []string
			want := []string{work, test.route, "exec", "--cd", `D:\một dự án`, "a & b!", ""}
			if err := json.Unmarshal(out, &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("argument forwarding: got %q, want %q (%v)", got, want, err)
			}
		})
	}
}

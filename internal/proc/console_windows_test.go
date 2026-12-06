//go:build windows

package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestInteractiveConsoleOwnsHandlesAndCancels(t *testing.T) {
	const worker = "CWL_CONSOLE_TEST_WORKER"
	if os.Getenv(worker) == "1" {
		for _, device := range []uint32{windows.STD_INPUT_HANDLE, windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE} {
			handle, err := windows.GetStdHandle(device)
			var mode uint32
			if err != nil || windows.GetConsoleMode(handle, &mode) != nil {
				t.Fatal("child did not get a console handle")
			}
		}
		if err := os.WriteFile("console-ready", []byte("ready"), 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		return
	}
	if os.Getenv("CWL_GATEWAY_CONSOLE_SMOKE") != "1" {
		t.Skip("set CWL_GATEWAY_CONSOLE_SMOKE=1 to create a Windows console")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- RunInteractiveConsole(ctx, exe, root, []string{"-test.run=^TestInteractiveConsoleOwnsHandlesAndCancels$"}, append(os.Environ(), worker+"=1"))
	}()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-result:
			t.Fatalf("console stopped before checking handles and working directory: %v", err)
		case <-ctx.Done():
			t.Fatal("console worker did not start")
		case <-tick.C:
			if _, err := os.Stat(filepath.Join(root, "console-ready")); err != nil {
				continue
			}
			cancel()
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("console cancellation returned %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("console process did not stop on cancellation")
			}
			return
		}
	}
}

//go:build windows

package approval

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

type terminal struct {
	in, out *os.File
}

// openTerminal opens the Windows console device directly, so approval prompts
// work even when stdout carries the MCP protocol.
func openTerminal() (*terminal, error) {
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return nil, errors.New("approval: no console attached; run cwl from an interactive terminal so a human can approve")
	}
	out, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if err != nil {
		in.Close()
		return nil, errors.New("approval: console output unavailable; run cwl from an interactive terminal so a human can approve")
	}
	return &terminal{in: in, out: out}, nil
}

// close releases the console devices. A pending console read cannot be
// interrupted on Windows, so closing that handle would block until the operator
// typed something; instead the read is cancelled and the handle is left to the
// process. Shutdown stays instant and the terminal keeps working.
func (t *terminal) close() {
	_ = windows.CancelIoEx(windows.Handle(t.in.Fd()), nil)
	_ = t.out.Close()
}

// Interactive reports whether a console can be opened for approvals.
func Interactive() bool {
	t, err := openTerminal()
	if err != nil {
		return false
	}
	t.close()
	return true
}

//go:build windows

package approval

import (
	"errors"
	"os"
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

func (t *terminal) close() { _ = t.in.Close(); _ = t.out.Close() }

// Interactive reports whether a console can be opened for approvals.
func Interactive() bool {
	t, err := openTerminal()
	if err != nil {
		return false
	}
	t.close()
	return true
}

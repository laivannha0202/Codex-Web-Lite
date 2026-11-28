//go:build !windows

package approval

import (
	"errors"
	"os"
)

type terminal struct {
	in, out *os.File
}

// openTerminal opens the controlling tty, so approval prompts work even when
// stdout carries the MCP protocol.
func openTerminal() (*terminal, error) {
	in, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, errors.New("approval: no controlling terminal; run cwl from an interactive shell so a human can approve")
	}
	return &terminal{in: in, out: in}, nil
}

func (t *terminal) close() { _ = t.in.Close() }

// Interactive reports whether this process has a controlling terminal.
func Interactive() bool {
	t, err := openTerminal()
	if err != nil {
		return false
	}
	t.close()
	return true
}

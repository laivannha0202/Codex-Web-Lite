package app

import (
	"strings"
	"sync"

	"github.com/laivannha0202/codex-web-lite/internal/security"
)

// LogBuffer keeps the most recent lines for the dashboard. Everything that
// enters is redacted and stripped of terminal escapes first: the page is a
// display, never a channel for a credential or a control sequence.
type LogBuffer struct {
	mu    sync.Mutex
	max   int
	lines []string
}

// NewLogBuffer keeps the newest max lines.
func NewLogBuffer(max int) *LogBuffer {
	if max <= 0 {
		max = 500
	}
	return &LogBuffer{max: max}
}

// Add appends one entry, oldest entries falling off the front.
func (b *LogBuffer) Add(line string) {
	line = strings.TrimRight(security.Sanitize(security.Redact(line)), " \t")
	if line == "" {
		return
	}
	if len(line) > 4000 {
		line = line[:4000] + "…"
	}
	b.mu.Lock()
	b.lines = append(b.lines, line)
	if len(b.lines) > b.max {
		b.lines = append([]string(nil), b.lines[len(b.lines)-b.max:]...)
	}
	b.mu.Unlock()
}

// Lines is a copy of the buffer, oldest first.
func (b *LogBuffer) Lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.lines...)
}

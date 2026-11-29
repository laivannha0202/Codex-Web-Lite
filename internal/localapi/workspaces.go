package localapi

import "sync"

// Dirs ties a Codex session to the directory its turns resolved to, so a
// harness capability names the session and gets that session's own workspace
// instead of a machine-wide "current project". The mapping is written from the
// turn Codex actually sent, never from a model argument.
type Dirs struct {
	mu sync.Mutex
	m  map[string]string
}

// NewDirs starts an empty session table.
func NewDirs() *Dirs { return &Dirs{m: map[string]string{}} }

// Set records the directory a session works in.
func (d *Dirs) Set(session, dir string) {
	if session == "" || dir == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.m) > 512 {
		d.m = map[string]string{}
	}
	d.m[session] = dir
}

// Get returns the directory recorded for a session.
func (d *Dirs) Get(session string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.m[session]
}

// All lists the live session-to-directory bindings, for the dashboard.
func (d *Dirs) All() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]string, len(d.m))
	for k, v := range d.m {
		out[k] = v
	}
	return out
}

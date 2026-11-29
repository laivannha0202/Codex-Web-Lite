package app

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/security"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
)

// Dep is one external dependency the product needs, as the dashboard shows it.
type Dep struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Found   bool   `json:"found"`
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Install string `json:"install_url,omitempty"`
}

// Deps reports the real state of every dependency the dashboard can check
// without a credential. Running the client's `--version` spawns a process, so
// it only happens when the operator opted into dashboard process execution.
func (m *Manager) Deps(ctx context.Context, probeVersion bool) []Dep {
	d := Dep{Name: "tunnel-client", Install: tunnel.ReleasesURL}
	path, err := tunnel.Discover("")
	if err != nil {
		d.Detail = err.Error()
		return []Dep{d}
	}
	d.Found, d.Path = true, path
	if !probeVersion {
		d.Detail = "found; the version probe needs the Exec opt-in in Settings"
		return []Dep{d}
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--version").CombinedOutput()
	text := strings.TrimSpace(security.Redact(string(out)))
	if err != nil && text == "" {
		text = err.Error()
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	if err != nil {
		d.Detail = text
		return []Dep{d}
	}
	d.Version, d.Detail = text, runtime.GOOS+"/"+runtime.GOARCH
	return []Dep{d}
}

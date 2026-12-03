package cli

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// check is one offline prerequisite row.
type check struct {
	Name   string `json:"name"`
	State  string `json:"state"` // pass | warn | fail
	Detail string `json:"detail,omitempty"`
}

// runDoctor checks this machine without any network call to a model provider.
func runDoctor(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	root := fs.String("root", ".", "workspace root to inspect")
	addr := fs.String("addr", "127.0.0.1:8765", "a running cwl http listener to probe")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	checks := []check{
		{Name: "build", State: "pass", Detail: fmt.Sprintf("cwl %s on %s/%s, %s", Version, runtime.GOOS, runtime.GOARCH, runtime.Version())},
	}
	if w, err := workspace.Open(*root, workspace.Policy{}); err != nil {
		checks = append(checks, check{Name: "workspace", State: "fail", Detail: oneLine(err)})
	} else {
		entries, _ := w.List("", 200)
		checks = append(checks, check{Name: "workspace", State: "pass", Detail: fmt.Sprintf("%s, %d entries", w.Root, len(entries))})
		w.Close()
	}
	if p, err := mcpserver.TokenPath(); err != nil {
		checks = append(checks, check{Name: "token file", State: "warn", Detail: oneLine(err)})
	} else if fi, err := os.Stat(p); err == nil {
		// Windows synthesizes 0666 from the read-only bit; the real protection is
		// the profile ACL, so print no fake POSIX mode there.
		perm := "owner-only by the profile ACL"
		if runtime.GOOS != "windows" {
			perm = fi.Mode().Perm().String()
		}
		checks = append(checks, check{Name: "token file", State: "pass", Detail: fmt.Sprintf("%s (%s)", p, perm)})
	} else {
		checks = append(checks, check{Name: "token file", State: "warn", Detail: "not created yet; the server writes it on first http run"})
	}
	if p, err := tunnel.Discover(""); err != nil {
		checks = append(checks, check{Name: "tunnel-client", State: "warn", Detail: "official client not found; local MCP works without it"})
	} else {
		st, err := os.Stat(p)
		size := int64(0)
		if err == nil {
			size = st.Size()
		}
		checks = append(checks, check{Name: "tunnel-client", State: "pass", Detail: fmt.Sprintf("%s (%d bytes)", p, size)})
	}
	if strings.TrimSpace(os.Getenv(tunnel.EnvTunnel)) == "" {
		checks = append(checks, check{Name: "tunnel id", State: "warn", Detail: tunnel.EnvTunnel + " is unset; needed only for `cwl tunnel`"})
	} else {
		checks = append(checks, check{Name: "tunnel id", State: "pass", Detail: "set in the environment"})
	}
	if strings.TrimSpace(os.Getenv(tunnel.EnvAPIKey)) != "" {
		checks = append(checks, check{Name: "runtime api key", State: "pass", Detail: "set in the environment"})
	} else if saved, backend := tunnelKeySaved(); saved {
		checks = append(checks, check{Name: "runtime api key", State: "pass", Detail: "saved in the OS keystore (" + backend + ")"})
	} else {
		checks = append(checks, check{Name: "runtime api key", State: "warn", Detail: tunnel.EnvAPIKey + " is unset; save one with `cwl tunnel key set`"})
	}
	checks = append(checks, probeListener(ctx, *addr))

	fail := 0
	for _, c := range checks {
		if c.State == "fail" {
			fail++
		}
		detail := c.Detail
		if detail != "" {
			detail = " — " + detail
		}
		fmt.Fprintf(env.Stdout, "%-4s %-16s%s\n", c.State, c.Name, detail)
	}
	if fail > 0 {
		return 1
	}
	return 0
}

// probeListener reports whether a cwl server already answers on addr.
func probeListener(ctx context.Context, addr string) check {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return check{Name: "local listener", State: "warn", Detail: oneLine(err)}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return check{Name: "local listener", State: "warn", Detail: "nothing listening; start `cwl mcp --transport http`"}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return check{Name: "local listener", State: "warn", Detail: fmt.Sprintf("%s answered %d", addr, res.StatusCode)}
	}
	return check{Name: "local listener", State: "pass", Detail: "healthy at " + addr + "/healthz"}
}

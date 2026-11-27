// Package diagnostics implements the doctor report and typed error categories.
package diagnostics

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/auth"
	"github.com/laivannha0202/codex-web-lite/internal/codex"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/security"
)

// Check is one doctor line.
type Check struct {
	Name   string
	Status string // OK | WARN | FAIL
	Detail string
}

// Report is the assembled doctor output.
type Report struct {
	Checks []Check
}

// Failed reports whether any check is FAIL.
func (r Report) Failed() bool {
	for _, c := range r.Checks {
		if c.Status == "FAIL" {
			return true
		}
	}
	return false
}

// Doctor inspects local state only. It transmits no code and makes no
// inference request.
func Doctor(ctx context.Context, paths config.Paths, live bool) Report {
	var r Report
	add := func(name, status, detail string) {
		r.Checks = append(r.Checks, Check{Name: name, Status: status, Detail: detail})
	}

	add("go", "OK", runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH)

	info, err := codex.Discover()
	if err != nil {
		add("codex", "FAIL", err.Error())
	} else {
		vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		ver, verr := codex.Version(vctx, info.Path)
		cancel()
		if verr != nil {
			add("codex", "FAIL", fmt.Sprintf("%s: %v", info.Path, verr))
		} else {
			add("codex", "OK", ver+" "+info.Path)
		}
	}

	st, err := config.LoadState(paths)
	if err != nil {
		add("state", "FAIL", err.Error())
	} else {
		add("state", "OK", fmt.Sprintf("%s (%d sessions)", paths.Root, len(st.Sessions)))
	}

	hostID, herr := auth.HostID(paths.Host)
	if herr != nil {
		add("host", "FAIL", herr.Error())
	} else {
		add("host", "OK", hostID)
	}

	if st.ActiveProfile == "" {
		add("profile", "WARN", "no active account; run `cwl login`")
		return r
	}
	prof, perr := config.LoadProfile(paths, st.ActiveProfile)
	if perr != nil {
		add("profile", "FAIL", perr.Error())
		return r
	}
	mode := st.Mode
	if mode == "" {
		mode = config.ModeChatGPTPlan
	}
	add("profile", "OK", fmt.Sprintf("%s mode=%s client=%s plan_usage=%s",
		prof.Email, mode, shorten(prof.ClientID), prof.PlanUsageGrant))
	if !prof.HasPlanScope() {
		add("plan-scope", "WARN", "grant lacks "+auth.PlanScope+"; plan inference will fail")
	} else {
		add("plan-scope", "OK", auth.PlanScope)
	}
	if prof.AccessExpiry > 0 {
		left := time.Until(time.Unix(prof.AccessExpiry, 0)).Round(time.Second)
		status := "OK"
		if left <= 0 {
			status = "WARN"
		}
		add("access-token", status, "expires in "+left.String())
	}
	if live {
		add("live", "WARN", "live inference needs explicit operator consent; not run")
	}
	return r
}

func shorten(s string) string {
	if len(s) <= 12 {
		return s
	}
	return s[:8] + "…"
}

// Error category labels used in user-facing messages.
const (
	CategoryAuth      = "auth"
	CategoryTransport = "transport"
	CategoryProtocol  = "protocol"
	CategoryApproval  = "approval"
	CategoryLimit     = "limit"
	CategoryConfig    = "config"
)

// Categorize maps an error to a stable category for reporting.
func Categorize(err error) string {
	if err == nil {
		return ""
	}
	msg := security.Redact(strings.ToLower(err.Error()))
	switch {
	case strings.Contains(msg, "chatgpt.tokens.use.direct"),
		strings.Contains(msg, "401"), strings.Contains(msg, "unauthorized"),
		strings.Contains(msg, "subscription_sharing"),
		strings.Contains(msg, "invalid_grant"):
		return CategoryAuth
	case strings.Contains(msg, "429"), strings.Contains(msg, "usage_limit"):
		return CategoryLimit
	case strings.Contains(msg, "rpc:"), strings.Contains(msg, "connection"), strings.Contains(msg, "pipe"):
		return CategoryTransport
	case strings.Contains(msg, "approval"):
		return CategoryApproval
	case strings.Contains(msg, "no active account"), strings.Contains(msg, "re-run with"),
		strings.Contains(msg, "config"), strings.Contains(msg, "not found"):
		return CategoryConfig
	default:
		return CategoryProtocol
	}
}

// Package cli is the cwl command line: a local MCP tool server for ChatGPT.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Version is the released build, shared with the MCP handshake.
const Version = mcpserver.Version

// Env is everything the process touches that a test needs to replace.
type Env struct {
	Stdout io.Writer
	Stderr io.Writer
	// Stdin feeds commands that accept a credential without putting it on the
	// command line. Nil means os.Stdin.
	Stdin io.Reader
}

// input returns the configured stdin, or the process stdin for a real run.
func (e Env) input() io.Reader {
	if e.Stdin != nil {
		return e.Stdin
	}
	return os.Stdin
}

// usage is the whole surface: setup, the everyday dashboard, the Web handoff,
// and the diagnostics an operator rarely needs.
const usage = `cwl — Codex Web Lite, ChatGPT Web làm nguồn suy luận cho Codex native (%s)

cài đặt một lần
  cwl install     cài/ sửa: chép cwl.exe vào thư mục chuẩn, profile Codex,
                  model catalog, lệnh "cwl", "codex" + "codex-native", PATH người dùng
  cwl install --check   kiểm tra lại cài đặt, không thay đổi gì
  cwl uninstall   gỡ lệnh, profile và PATH; [--all] xoá luôn cwl.exe
  cwl setup       mở dashboard ở trang thiết lập lần đầu

dùng hằng ngày
  cwl             mở dashboard (loopback)
  codex           Codex native trên provider này (sau khi cài)
  codex-native    Codex gốc, không qua cwl
  cwl web         nhận / trả lượt Codex cho hội thoại ChatGPT Web của bạn
  cwl plan        ChatGPT Plan chính thức (OAuth): login, models, codex, serve

quản lý runtime (không suy luận)
  cwl up          chạy và giám sát runtime; [--detach] chạy nền rồi trả về
  cwl down        dừng runtime đang chạy
  cwl status      endpoint, backend và release đang phục vụ
  cwl backend     list | check [id] | set <id>: backend thay thế được
  cwl versions    bản đã cài, bản hiện tại và bản rollback
  cwl rollback    quay lại bản trước (chỉ sau khi bản đó chạy được)

dịch vụ và chẩn đoán
  cwl provider    phục vụ endpoint Responses loopback cho Codex
  cwl mcp         phục vụ MCP tool (stdio) hoặc qua tunnel (http)
  cwl mcp-probe   liệt kê và gọi thử một tool
  cwl tunnel      chạy tunnel-client chính thức; key lưu trong keystore HĐH
  cwl codex       profile, diagnose, launch, status của tích hợp Codex
  cwl autostart   bật/tắt chạy provider cùng phiên Windows (on|off|status)
  cwl doctor      kiểm tra điều kiện máy, offline
  cwl version     in phiên bản
  cwl help        in trợ giúp này

Không suy luận tại máy: không API key, không credential Codex, không điều khiển
trình duyệt. Mọi thao tác ghi/chạy lệnh theo đúng một chính sách thực thi do bạn
đặt trong dashboard.
`

// Run dispatches one command and returns the process exit status.
//
// Bare `cwl` is the everyday entry — the dashboard that owns the provider and
// every tunnel — so it never writes the install. Only `cwl install` does, and
// that is the one place a test can reach, through its own arguments.
func Run(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 {
		return runUI(ctx, env, nil)
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(env.Stdout, fmt.Sprintf(usage, Version))
		return 0
	case "version", "-v", "--version":
		fmt.Fprintln(env.Stdout, Version)
		return 0
	case "install":
		return runInstall(ctx, env, args[1:])
	case "uninstall":
		return runUninstall(ctx, env, args[1:])
	case "setup":
		return runUI(ctx, env, append([]string{"--first-run"}, args[1:]...))
	case "ui":
		return runUI(ctx, env, args[1:])
	case "mcp":
		return runMCP(ctx, env, args[1:])
	case "mcp-probe":
		return runProbe(ctx, env, args[1:])
	case "tunnel":
		return runTunnel(ctx, env, args[1:])
	case "doctor":
		return runDoctor(ctx, env, args[1:])
	case "provider":
		return runProvider(ctx, env, args[1:])
	case "web":
		return runWeb(ctx, env, args[1:])
	case "plan":
		return runPlan(ctx, env, args[1:])
	case "autostart":
		return runAutostart(ctx, env, args[1:])
	case "codex":
		if len(args) > 1 && args[1] == "route" {
			return chooseRoute(ctx, env, args[2:])
		}
		return runCodex(ctx, env, args[1:])
	case "launch-codex", "launch-native":
		return runLauncher(ctx, env, args[1:], args[0] == "launch-native")
	case "up":
		return runUp(ctx, env, args[1:])
	case "down":
		return runDown(ctx, env, args[1:])
	case "status":
		return runStatus(ctx, env, args[1:])
	case "backend":
		return runBackend(ctx, env, args[1:])
	case "versions":
		return runVersions(env, args[1:])
	case "rollback":
		return runRollback(env, args[1:])
	default:
		fmt.Fprintf(env.Stderr, "cwl: unknown command %q\n\n"+usage, args[0], Version)
		return 2
	}
}

// policyFlags are the two side-effect switches every serving command shares.
func policyFlags(fs *flag.FlagSet) (root *string, write, exec *bool) {
	root = fs.String("root", ".", "workspace root; every path a tool takes is resolved inside it")
	write = fs.Bool("allow-write", false, "allow file writes and patches, each confirmed by the user")
	exec = fs.Bool("allow-exec", false, "allow build and test commands, each confirmed by the user")
	return root, write, exec
}

// open builds the workspace, applying the flags. Commands run inside the
// operator's Codex sandbox when this host has one; without containment the tool
// layer refuses to run a command without a human.
func open(root string, write, exec bool) (*workspace.Workspace, error) {
	pol := workspace.Policy{Write: write, Exec: exec, Home: homeDir()}
	if exec {
		pol.Sandbox = sandbox(root)
	}
	return workspace.Open(root, pol)
}

// sandbox is the operator's Codex containment for this root, or nil when this
// host has none.
func sandbox(root string) *proc.Sandbox {
	bin := integration.Discover(integration.Home()).Bin
	if bin == "" {
		return nil
	}
	return &proc.Sandbox{
		Codex: bin, Workdir: root,
		Roots: []string{filepath.Join(root, ".cwl-cache")},
		Shell: workspace.ShellCommand,
	}
}

// homeDir is the operator's home, redirected for an uncontained command.
func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

// parse parses flags and reports a clean exit for -h.
func parse(fs *flag.FlagSet, env Env, args []string) (ok bool, code int) {
	fs.SetOutput(env.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(env.Stderr, "usage: cwl %s [flags]\n", fs.Name())
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return false, 0
		}
		return false, 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(env.Stderr, "cwl %s: unexpected argument %q\n", fs.Name(), fs.Arg(0))
		return false, 2
	}
	return true, 0
}

// oneLine trims a message to something a terminal or a log line can hold.
func oneLine(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	return s
}

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/folderpicker"
	"github.com/laivannha0202/codex-web-lite/internal/gateway"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

const terminalClaudeHelp = `GPT Web Gateway · Claude Code
	  claude                    Mở dự án hiện tại hoặc chọn thư mục dự án
  claude -p "yêu cầu"        Gửi một lượt Web handoff thủ công
  claude --version          Kiểm tra bản Claude Code chính thức đã cài`

const terminalDaemonArg = "--_gpt-web-gateway-daemon"

// The per-user shim serves Gateway itself when started in the background. It
// must never launch the release EXE from a project that it later allows to write.
func runTerminalDaemon(ctx context.Context) error {
	cfg, err := readClaudeLauncherConfig()
	if err != nil {
		return err
	}
	options := runtimeOptions{address: "127.0.0.1:8787", dataDir: cfg.DataDir, provider: defaultProvider,
		timeout: 10 * time.Minute, claudeBin: cfg.claudeOverride(), tunnelGoRoot: cfg.TunnelGoRoot, fallbackPort: true}
	for {
		err = run(ctx, options)
		if !errors.Is(err, errRestart) || ctx.Err() != nil {
			return err
		}
	}
}

func terminalClaudeArgs(args []string) (action string, extra []string, err error) {
	switch {
	case len(args) == 0:
		return "session", nil, nil
	case len(args) == 1 && (args[0] == "--version" || args[0] == "-v"):
		return "version", nil, nil
	case len(args) == 1 && (args[0] == "--help" || args[0] == "-h"):
		return "help", nil, nil
	case len(args) == 2 && (args[0] == "--print" || args[0] == "-p") && strings.TrimSpace(args[1]) != "":
		// The delimiter prevents a prompt from being interpreted as a CLI option.
		return "session", []string{"--print", "--", args[1]}, nil
	default:
		return "", nil, errors.New("Tùy chọn không khả dụng trong phiên Gateway. Xem claude --help.")
	}
}

func runTerminalClaude(ctx context.Context, args []string) error {
	action, extra, err := terminalClaudeArgs(args)
	if err != nil {
		return err
	}
	if action == "help" {
		fmt.Fprintln(os.Stdout, terminalClaudeHelp)
		return nil
	}
	cfg, err := readClaudeLauncherConfig()
	if err != nil {
		return err
	}
	return startTerminalClaude(ctx, cfg, ".", "127.0.0.1:8787", action, extra)
}

func startTerminalClaude(ctx context.Context, cfg claudeLauncherConfig, path, address, action string, extra []string) error {
	dir, err := gatewayDir(cfg.DataDir)
	if err != nil {
		return err
	}
	if err := config.EnsurePrivateDir(dir); err != nil {
		return err
	}
	var root string
	if action != "version" {
		root, err = terminalProjectPath(ctx, path, dir, folderpicker.Pick)
		if errors.Is(err, folderpicker.ErrCancelled) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := checkClaudeManagedPolicy(); err != nil {
			return err
		}
	}
	c := &claudeInstallation{dir: dir, override: cfg.claudeOverride(), slot: make(chan struct{}, 1)}
	bin, version, err := c.executable(ctx, false)
	if err != nil {
		return err
	}
	if action == "version" {
		fmt.Fprintln(os.Stdout, version+" (Claude Code)")
		return nil
	}
	fmt.Fprintln(os.Stderr, "GPT Web Gateway · Đang xác minh Secure MCP Tunnel và workspace…")
	active, err := ensureTerminalGateway(ctx, cfg, dir, address, bin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	grant, lease, err := openTerminalLease(ctx, active, root)
	if err != nil {
		return err
	}
	defer lease.Close()
	go func() {
		// The response remains open while the project is active. If Gateway
		// stops it, terminate the Claude process tree as well.
		_, _ = io.Copy(io.Discard, lease)
		cancel()
	}()
	fmt.Fprintf(os.Stderr, "GPT Web Gateway · %s · %s\nWeb handoff thủ công · AUTOMATIC_WEB_BACKEND_BLOCKED\nMở Dashboard Gateway để chuyển yêu cầu vào chat có app MCP.\n", version, grant.Mode)
	return runManagedClaude(ctx, dir, bin, grant.Root, "http://"+active.Address, grant.Key, extra,
		func(ctx context.Context, bin, root string, args, env []string) error {
			cmd := exec.Command(bin, args...)
			cmd.Dir, cmd.Env = root, env
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			return proc.RunInteractive(ctx, cmd)
		})
}

func terminalProjectPath(ctx context.Context, path, data string, pick func(context.Context) (string, error)) (string, error) {
	data, err := filepath.EvalSymlinks(data)
	if err != nil {
		return "", errors.New("Không thể xác minh vị trí dữ liệu Gateway.")
	}
	if path, err := filepath.Abs(path); err == nil {
		if root, err := gateway.ResolveProjectPath(path, data); err == nil {
			return root, nil
		}
	}
	fmt.Fprintln(os.Stderr, gateway.ErrProjectFolder)
	for {
		selected, err := pick(ctx)
		if errors.Is(err, folderpicker.ErrUnavailable) {
			return "", errors.New("Không thể mở hộp chọn thư mục Windows. Hãy chạy claude trong thư mục dự án từ terminal tương tác.")
		}
		if err != nil {
			return "", err
		}
		if root, err := gateway.ResolveProjectPath(selected, data); err == nil {
			return root, nil
		}
		fmt.Fprintln(os.Stderr, gateway.ErrProjectFolder)
	}
}

func ensureTerminalGateway(ctx context.Context, cfg claudeLauncherConfig, dir, address, bin string) (instance, error) {
	if active, err := findRunningInstance(ctx, dir); err == nil || ctx.Err() != nil {
		return active, err
	}
	if !validAddress(address) {
		return instance{}, errors.New("Kiểm tra đường dẫn EXE và địa chỉ loopback Gateway.")
	}
	exe, err := os.Executable()
	if err != nil {
		return instance{}, err
	}
	args := []string{"-no-browser", "-data-dir", dir, "-listen", address, "-claude-bin", bin}
	if cfg.TunnelGoRoot != "" {
		args = append(args, "-tunnel-go-root", cfg.TunnelGoRoot)
	}
	if isClaudeLauncher() {
		args = []string{terminalDaemonArg}
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir, cmd.Env = dir, proc.ChildEnv()
	hideClaudeCommand(cmd)
	if err := cmd.Start(); err != nil {
		return instance{}, errors.New("Không thể khởi động EXE Gateway đã cấu hình.")
	}
	go func() { _ = cmd.Wait() }()
	active, err := waitRunningInstance(ctx, dir, 15*time.Second)
	if err != nil && ctx.Err() == nil {
		return instance{}, errors.New("Gateway không xác minh được phiên loopback. Chạy EXE Gateway trực tiếp để kiểm tra lỗi khởi động.")
	}
	return active, err
}

type terminalLeaseGrant struct{ Root, Key, Mode string }

func openTerminalLease(ctx context.Context, active instance, root string) (terminalLeaseGrant, io.ReadCloser, error) {
	if !active.Bootstrap || !validAddress(active.Address) {
		return terminalLeaseGrant{}, nil, errors.New("Dừng phiên Gateway cũ trước khi mở Claude Code trong terminal.")
	}
	body, err := json.Marshal(struct{ Path string }{root})
	if err != nil {
		return terminalLeaseGrant{}, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+active.Address+"/native/project-session", bytes.NewReader(body))
	if err != nil {
		return terminalLeaseGrant{}, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+active.Proof)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 180 * time.Second, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return terminalLeaseGrant{}, nil, fmt.Errorf("Không thể chuẩn bị phiên Claude Code qua Gateway: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		defer res.Body.Close()
		if res.StatusCode == http.StatusConflict || res.StatusCode == http.StatusServiceUnavailable {
			message, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
			return terminalLeaseGrant{}, nil, errors.New(strings.TrimSpace(string(message)))
		}
		return terminalLeaseGrant{}, nil, errors.New("Gateway đang chạy không hỗ trợ launcher terminal này hoặc từ chối xác thực.")
	}
	var grant terminalLeaseGrant
	reader := bufio.NewReaderSize(res.Body, 16<<10)
	line, err := reader.ReadSlice('\n')
	if err == nil {
		err = json.Unmarshal(line, &grant)
	}
	hexKey, hasPrefix := strings.CutPrefix(grant.Key, "gw_")
	if _, keyErr := hex.DecodeString(hexKey); err != nil || keyErr != nil || !hasPrefix || len(hexKey) != 64 || !filepath.IsAbs(grant.Root) || strings.HasPrefix(grant.Root, `\\`) {
		_ = res.Body.Close()
		return terminalLeaseGrant{}, nil, errors.New("Gateway không cấp phiên dự án hợp lệ.")
	}
	if rel, err := filepath.Rel(root, grant.Root); err != nil || rel != "." {
		_ = res.Body.Close()
		return terminalLeaseGrant{}, nil, errors.New("Thư mục Gateway cấp đã thay đổi. Hãy chạy claude lại trong thư mục dự án.")
	}
	return grant, terminalLeaseBody{Reader: reader, Closer: res.Body}, nil
}

type terminalLeaseBody struct {
	io.Reader
	io.Closer
}

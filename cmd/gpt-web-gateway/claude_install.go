package main

import (
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

const claudeReleaseURL = "https://downloads.claude.ai/claude-code-releases"
const maxClaudeBinary = 640 << 20
const claudeLauncherFile = "launcher.json"
const claudeLauncherOwner = "GPT Web Gateway terminal launcher v1"

var claudeVersionPattern = regexp.MustCompile(`^([0-9]{1,5})\.([0-9]{1,5})\.([0-9]{1,5})$`)

type claudeInstallation struct {
	dir, override string
	slot          chan struct{}
}

type claudeLauncherConfig struct {
	Owner          string `json:"owner"`
	DataDir        string `json:"data_dir"`
	ClaudeBin      string `json:"claude_bin"`
	DiscoverClaude bool   `json:"discover_claude,omitempty"`
	GatewayBin     string `json:"gateway_bin"`
	TunnelGoRoot   string `json:"tunnel_go_root,omitempty"`
}

func (c claudeLauncherConfig) claudeOverride() string {
	if c.DiscoverClaude {
		return ""
	}
	return c.ClaudeBin
}

func claudeLauncherDir() (string, error) {
	dir, err := defaultInstallDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(dir), "GPTWebGatewayLauncher"), nil
}

func isClaudeLauncher() bool {
	path, err := os.Executable()
	return err == nil && strings.EqualFold(filepath.Base(path), "claude.exe")
}

func readClaudeLauncherConfig() (claudeLauncherConfig, error) {
	path, err := os.Executable()
	if err != nil {
		return claudeLauncherConfig{}, err
	}
	dir := filepath.Dir(path)
	if err := config.CheckPrivateDir(dir); err != nil {
		return claudeLauncherConfig{}, err
	}
	return loadClaudeLauncherConfig(dir)
}

func loadClaudeLauncherConfig(dir string) (claudeLauncherConfig, error) {
	var settings claudeLauncherConfig
	path := filepath.Join(dir, claudeLauncherFile)
	info, err := os.Lstat(path)
	if err != nil {
		return settings, err
	}
	badConfig := errors.New("Cấu hình launcher Claude Code của Gateway không hợp lệ.")
	if !info.Mode().IsRegular() || info.Size() > 16<<10 {
		return settings, badConfig
	}
	file, err := os.Open(path)
	if err != nil {
		return settings, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, 16<<10+1))
	if err != nil || len(body) > 16<<10 || json.Unmarshal(body, &settings) != nil || settings.Owner != claudeLauncherOwner {
		return settings, badConfig
	}
	paths := []string{settings.DataDir, settings.ClaudeBin, settings.GatewayBin}
	if settings.TunnelGoRoot != "" {
		paths = append(paths, settings.TunnelGoRoot)
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || strings.ContainsAny(path, "\x00\r\n") {
			return settings, badConfig
		}
	}
	if strings.EqualFold(filepath.Base(settings.GatewayBin), "claude.exe") ||
		strings.EqualFold(filepath.Clean(settings.ClaudeBin), filepath.Join(dir, "claude.exe")) {
		return settings, badConfig
	}
	return settings, nil
}

func provisionClaude(ctx context.Context, data, override string) error {
	dir, err := gatewayDir(data)
	if err != nil {
		return err
	}
	if err := config.EnsurePrivateDir(dir); err != nil {
		return err
	}
	lock, err := lease(filepath.Join(dir, "gateway.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	c := claudeInstallation{dir: dir, override: override, slot: make(chan struct{}, 1)}
	version, err := c.prepare(ctx, true)
	if err == nil {
		fmt.Fprintln(os.Stdout, "Claude Code", version)
	}
	return err
}

func (c *claudeInstallation) prepare(ctx context.Context, install bool) (string, error) {
	_, version, err := c.executable(ctx, install)
	return version, err
}

func (c *claudeInstallation) executable(ctx context.Context, install bool) (string, string, error) {
	select {
	case c.slot <- struct{}{}:
		defer func() { <-c.slot }()
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
	var failure error
	for _, path := range c.candidates() {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		native, version, err := checkClaudeBinary(ctx, c.dir, path)
		if err == nil {
			return native, version, nil
		}
		failure = err
	}
	if c.override != "" {
		return "", "", errors.New("Claude Code tại đường dẫn tùy chỉnh thiếu, không tương thích hoặc chưa xác minh được chữ ký.")
	}
	if !install {
		if failure != nil {
			return "", "", failure
		}
		return "", "", errors.New("Không tìm thấy Claude Code native. Dùng -claude-bin để chọn bản đã cài.")
	}
	path := filepath.Join(c.dir, "claude-bin", "claude.exe")
	version, err := c.install(ctx, path)
	return path, version, err
}

func (c *claudeInstallation) candidates() []string {
	if c.override != "" {
		return []string{c.override}
	}
	var paths []string
	seen := make(map[string]bool)
	if dir, err := claudeLauncherDir(); err == nil {
		seen[strings.ToUpper(filepath.Join(dir, "claude.exe"))] = true
	}
	add := func(path string) {
		if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
			return
		}
		path = filepath.Clean(path)
		key := strings.ToUpper(path)
		if !seen[key] {
			seen[key] = true
			paths = append(paths, path)
		}
	}
	// An outdated or unsigned entry early in PATH must not hide a later
	// compatible installation. Never use PATH entries relative to a project.
	// Prefer operator-installed releases over a previous Gateway-cached copy.
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		add(filepath.Join(dir, "claude.exe"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".local", "bin", "claude.exe"))
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		add(filepath.Join(local, "Microsoft", "WinGet", "Links", "claude.exe"))
	}
	if programFiles := os.Getenv("ProgramFiles"); programFiles != "" {
		add(filepath.Join(programFiles, "WinGet", "Links", "claude.exe"))
	}
	add(filepath.Join(c.dir, "claude-bin", "claude.exe"))
	return paths
}

func compatibleClaudeVersion(version string) bool {
	matches := claudeVersionPattern.FindStringSubmatch(version)
	if matches == nil {
		return false
	}
	major, _ := strconv.Atoi(matches[1])
	minor, _ := strconv.Atoi(matches[2])
	patch, _ := strconv.Atoi(matches[3])
	return major > 2 || major == 2 && (minor > 1 || minor == 1 && patch >= 286)
}

func checkClaudeBinary(ctx context.Context, dir, path string) (string, string, error) {
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
		return "", "", errors.New("Claude Code phải nằm trên ổ đĩa cục bộ.")
	}
	native, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(native) || strings.HasPrefix(native, `\\`) {
		return "", "", errors.New("Không xác minh được vị trí cục bộ của Claude Code.")
	}
	if isClaudeLauncher() {
		shim, err := os.Executable()
		if err != nil {
			return "", "", err
		}
		shimInfo, shimErr := os.Stat(shim)
		nativeInfo, nativeErr := os.Stat(native)
		if shimErr != nil || nativeErr != nil || os.SameFile(shimInfo, nativeInfo) {
			return "", "", errors.New("Launcher Gateway không phải executable Claude Code chính thức.")
		}
	}
	path = native
	file, err := pe.Open(path)
	if err != nil {
		return "", "", errors.New("Không đọc được executable Claude Code.")
	}
	amd64 := file.Machine == pe.IMAGE_FILE_MACHINE_AMD64
	_ = file.Close()
	if !amd64 || !trustedClaudeSignature(path) {
		return "", "", errors.New("Không xác minh được Claude Code Windows x64 có chữ ký Anthropic.")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Dir, cmd.Env = dir, append(managedClaudeEnv(), "CLAUDE_CONFIG_DIR="+filepath.Join(dir, "claude-check"))
	hideClaudeCommand(cmd)
	body, err := cmd.Output()
	if ctx.Err() != nil {
		return "", "", errors.New("Claude Code --version không phản hồi trong thời gian cho phép.")
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", "", fmt.Errorf("Claude Code --version dừng với mã %d", exit.ExitCode())
		}
		return "", "", errors.New("Không khởi chạy được Claude Code --version.")
	}
	version, _ := strings.CutSuffix(strings.TrimSpace(string(body)), " (Claude Code)")
	if !compatibleClaudeVersion(version) {
		return "", "", errors.New("Cần Claude Code 2.1.286 trở lên để chạy profile Gateway.")
	}
	return native, version, nil
}

func checkClaudeExecutableOutsideWorkspace(bin, root string) error {
	native, err := filepath.EvalSymlinks(bin)
	if err != nil {
		return errors.New("Không xác minh được vị trí Claude Code native.")
	}
	project, err := filepath.EvalSymlinks(root)
	if err != nil {
		return errors.New("Không xác minh được thư mục dự án Claude Code.")
	}
	if rel, err := filepath.Rel(project, native); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("Chọn thư mục dự án không chứa executable Claude Code native.")
	}
	return nil
}

func (c *claudeInstallation) install(ctx context.Context, target string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	defer client.CloseIdleConnections()
	if err := config.EnsurePrivateDir(filepath.Dir(target)); err != nil {
		return "", errors.New("Không thể tạo thư mục cài Claude Code của Gateway.")
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), "install-")
	if err != nil {
		return "", errors.New("Không thể chuẩn bị thư mục tải Claude Code.")
	}
	defer os.RemoveAll(stage)
	path := filepath.Join(stage, "claude.exe")
	version, err := downloadClaude(ctx, client, claudeReleaseURL, path)
	if err != nil {
		return "", fmt.Errorf("Cài Claude Code từ Anthropic: %w", err)
	}
	_, verified, err := checkClaudeBinary(ctx, c.dir, path)
	if err != nil {
		return "", err
	}
	if verified != version {
		return "", errors.New("Phiên bản Claude Code không khớp manifest Anthropic.")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.Rename(path, target); err != nil {
		return "", errors.New("Không lưu được executable Claude Code đã xác minh.")
	}
	return verified, nil
}

func downloadClaude(ctx context.Context, client *http.Client, base, target string) (string, error) {
	fetch := func(path string, limit int64, dst io.Writer) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return errors.New("không kết nối được máy chủ phát hành chính thức")
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("máy chủ phát hành trả HTTP %d", res.StatusCode)
		}
		n, err := io.Copy(dst, io.LimitReader(res.Body, limit+1))
		if err != nil || n > limit {
			return errors.New("tệp phát hành tải thiếu hoặc vượt giới hạn kích thước")
		}
		return nil
	}
	var data strings.Builder
	if err := fetch("/stable", 128, &data); err != nil {
		return "", err
	}
	version := strings.TrimSpace(data.String())
	if !compatibleClaudeVersion(version) {
		return "", errors.New("bản stable hiện không có phiên bản tương thích")
	}
	data.Reset()
	if err := fetch("/"+version+"/manifest.json", 128<<10, &data); err != nil {
		return "", err
	}
	var manifest struct {
		Platforms map[string]struct{ Checksum string }
	}
	if json.Unmarshal([]byte(data.String()), &manifest) != nil {
		return "", errors.New("manifest phát hành không hợp lệ")
	}
	const platform = "win32-x64"
	digest, err := hex.DecodeString(manifest.Platforms[platform].Checksum)
	if err != nil || len(digest) != sha256.Size {
		return "", errors.New("manifest thiếu SHA-256 Windows x64")
	}
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", errors.New("không ghi được executable Claude Code")
	}
	hash := sha256.New()
	fetchErr := fetch("/"+version+"/"+platform+"/claude.exe", maxClaudeBinary, io.MultiWriter(file, hash))
	if err := errors.Join(fetchErr, file.Close()); err != nil {
		return "", err
	}
	if string(hash.Sum(nil)) != string(digest) {
		return "", errors.New("SHA-256 executable không khớp manifest Anthropic")
	}
	return version, nil
}

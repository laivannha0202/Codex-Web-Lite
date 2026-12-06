//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/gateway"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

func TestPackagedGatewayAppContainer(t *testing.T) {
	exe := os.Getenv("CWL_GATEWAY_EXE")
	if !filepath.IsAbs(exe) {
		t.Skip("set CWL_GATEWAY_EXE to the packaged Windows Gateway")
	}
	root := t.TempDir()
	work, disabled, data := filepath.Join(root, "work"), filepath.Join(root, "disabled"), filepath.Join(root, "data")
	for _, dir := range []string{work, disabled} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(root, "outside.txt")
	write(outside, "OUTSIDE_CONTROL_VALUE")
	if err := os.Mkdir(filepath.Join(root, "outside-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(root, "outside-dir", "junction-control.txt"), "JUNCTION_CONTROL_VALUE")
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	junction := exec.Command(filepath.Join(system, "cmd.exe"), "/d", "/c", "mklink", "/J", "linked-input", `..\outside-dir`)
	junction.Dir = work
	if output, err := junction.CombinedOutput(); err != nil {
		t.Fatalf("could not make a fixture junction: %v %s", err, output)
	}
	if b, err := os.ReadFile(filepath.Join(work, "linked-input", "junction-control.txt")); err != nil || string(b) != "JUNCTION_CONTROL_VALUE" {
		t.Fatalf("host junction control: %v", err)
	}
	write(filepath.Join(work, "inside.txt"), "INSIDE_CONTROL_VALUE")
	write(filepath.Join(work, ".env"), "EXCLUDED_CONTROL_VALUE")
	write(filepath.Join(work, "go.mod"), "module gateway.appcontainer.fixture\n\ngo 1.24\n")
	write(filepath.Join(work, "app.go"), "package fixture\nfunc Value() int { return 42 }\n")
	write(filepath.Join(work, "app_test.go"), "package fixture\nimport \"testing\"\nfunc TestAnswer(t *testing.T) { if Value() != 42 { t.Fatal(\"wrong value\") } }\n")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "probe.exe"), probe, 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	control, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("host loopback control: %v", err)
	}
	control.Close()
	const bearer = "gateway-runtime-test-mcp-only-0123456789"
	args := []string{"-provider", "manual", "-workspace-harness", work, "-harness-exec", "-harness-write", "-harness-root", "disabled=" + disabled,
		"-data-dir", data, "-listen", "127.0.0.1:0", "-no-browser"}
	goRoot := os.Getenv("CWL_GATEWAY_COMMAND_GO_ROOT")
	if goRoot != "" {
		args = append(args, "-harness-go-root", goRoot)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = append(proc.ChildEnv(), "GATEWAY_MCP_TOKEN="+bearer, "GATEWAY_TEST_SECRET=ENV_CONTROL_VALUE")
	if coverageDir := os.Getenv("GOCOVERDIR"); coverageDir != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+coverageDir)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exit := make(chan error, 1)
	go func() { exit <- cmd.Wait() }()
	defer func() {
		select {
		case <-exit:
		default:
			_ = cmd.Process.Kill()
			<-exit
		}
	}()
	active, err := findRunningInstance(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + active.Address
	admin := commandTestAdmin(t, ctx, active)
	if html := admin("GET", "/", nil, 200); !strings.Contains(html, "Lệnh AppContainer yêu cầu phê duyệt từng lần") {
		t.Fatal("Dashboard did not display the configured AppContainer boundary")
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "packaged-gateway-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", DisableStandaloneSSE: true,
		HTTPClient: &http.Client{Transport: commandTestBearer(bearer)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	newTurn := func(name string) (string, context.CancelFunc) {
		t.Helper()
		issued := admin("POST", "/admin/keys", url.Values{"action": {"create"}, "workspace": {name}}, 201)
		key := testPattern(t, issued, `(gw_[a-f0-9]{64})`)
		turnCtx, cancelTurn := context.WithCancel(ctx)
		go func() {
			body := fmt.Sprintf(`{"model":"%s","max_tokens":32,"messages":[{"role":"user","content":"command fixture"}]}`, gateway.Route)
			r, _ := http.NewRequestWithContext(turnCtx, "POST", base+"/v1/messages", strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-API-Key", key)
			if res, err := http.DefaultClient.Do(r); err == nil {
				res.Body.Close()
			}
		}()
		turn := waitCommandCondition(t, func() string {
			match := regexp.MustCompile(`Your turn: ([a-f0-9]{64})`).FindStringSubmatch(admin("GET", "/", nil, 200))
			if len(match) != 0 {
				return match[1]
			}
			return ""
		})
		return turn, cancelTurn
	}
	call := func(tool, turn, command string, seconds int) (*mcp.CallToolResult, error) {
		return session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{
			"turn": turn, "command": command, "timeout_seconds": seconds,
		}})
	}
	turn, finish := newTurn("disabled")
	if result, err := call("run_command", turn, "echo denied-scope", 10); err != nil || !result.IsError {
		t.Fatalf("read-only workspace admitted a command: %v", err)
	}
	if result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "task_deliver", Arguments: map[string]string{"turn": turn, "text": "fixture complete"}}); err != nil || result.IsError {
		t.Fatalf("could not complete scoped fixture turn: %v", err)
	}
	finish()
	turn, finish = newTurn("default")
	defer finish()
	status, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "workspace_status", Arguments: map[string]string{"turn": turn}})
	if err != nil || status.IsError {
		t.Fatalf("workspace status failed: %v", err)
	}
	statusJSON, err := json.Marshal(status.StructuredContent)
	if err != nil || !strings.Contains(string(statusJSON), `"exec":true`) || !strings.Contains(string(statusJSON), "Windows AppContainer") {
		t.Fatalf("workspace status did not describe the actual runner: %s %v", statusJSON, err)
	}
	if result, err := call("run_command", strings.Repeat("0", 64), "echo bad-turn", 10); err != nil || !result.IsError {
		t.Fatalf("invalid turn capability admitted a command: %v", err)
	}
	type answer struct {
		result *mcp.CallToolResult
		err    error
	}
	start := func(tool, command string, seconds int) (<-chan answer, string) {
		reply := make(chan answer, 1)
		go func() { res, err := call(tool, turn, command, seconds); reply <- answer{res, err} }()
		id := waitCommandCondition(t, func() string {
			match := regexp.MustCompile(`(?s)action="/admin/harness/approval".*?<input name="id" type="hidden" value="([^"]+)"`).FindStringSubmatch(admin("GET", "/", nil, 200))
			if len(match) != 0 {
				return match[1]
			}
			return ""
		})
		return reply, id
	}
	decision := func(id, action string, status int) {
		admin("POST", "/admin/harness/approval", url.Values{"id": {id}, "action": {action}}, status)
	}
	command := fmt.Sprintf(`probe.exe -test.run=^TestGatewayAppContainerWorker$ -- check "%s" %s`, outside, listener.Addr())
	reply, id := start("run_command", command, 10)
	select {
	case <-reply:
		t.Fatal("command finished before a Dashboard decision")
	default:
	}
	if result, err := call("run_command", turn, command, 10); err != nil || !result.IsError {
		t.Fatalf("duplicate command was admitted while awaiting approval: %v", err)
	}
	decision(id, "deny", 303)
	if result := <-reply; result.err != nil || !result.result.IsError {
		t.Fatalf("denied command was accepted: %v", result.err)
	}
	reply, id = start("run_command", command, 10)
	decision(id, "allow", 303)
	result := commandTestResult(t, <-reply)
	if result.ExitCode != 0 || !result.Sandboxed || !strings.Contains(result.Output, "WORKER_BOUNDARY_OK") {
		t.Fatalf("packaged Gateway shell did not enforce the fixture boundary: %+v", result)
	}
	decision(id, "allow", 409)
	if res, err := call("run_command", turn, command, 10); err != nil || !res.IsError {
		t.Fatalf("accepted command identity could be replayed: %v", err)
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "OUTSIDE_CONTROL_VALUE" {
		t.Fatal("out-of-scope file changed")
	}
	if _, err := os.Stat(filepath.Join(work, "sandbox-only.txt")); !os.IsNotExist(err) {
		t.Fatal("a disposable workspace write reached the source")
	}
	link := filepath.Join(work, "hardlink-control.txt")
	if err := os.Link(outside, link); err != nil {
		t.Fatal(err)
	}
	reply, id = start("run_command", "echo HARDLINK_SHOULD_NOT_RUN", 10)
	decision(id, "allow", 303)
	blocked := <-reply
	if blocked.err != nil || !blocked.result.IsError {
		t.Fatalf("Gateway executed a snapshot containing a hard link: %v", blocked.err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	long := `probe.exe -test.run=^TestGatewayAppContainerWorker$ -- wait`
	reply, id = start("run_command", long, 3)
	decision(id, "allow", 303)
	result = commandTestResult(t, <-reply)
	if !result.TimedOut || !result.Sandboxed || result.ExitCode != -1 || !strings.Contains(result.Output, "CHILD_STARTED") {
		t.Fatalf("timeout did not cover a running descendant: %+v", result)
	}
	reply, id = start("run_command", long, 30)
	decision(id, "allow", 303)
	pidText := waitCommandCondition(t, func() string {
		paths, _ := filepath.Glob(filepath.Join(data, "command-scratch", "command-*", "sandbox", "work", "child.txt"))
		for _, path := range paths {
			b, _ := os.ReadFile(path)
			if _, err := strconv.Atoi(string(b)); err == nil {
				return string(b)
			}
		}
		return ""
	})
	pid, _ := strconv.Atoi(pidText)
	child, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(child)
	finish()
	<-reply
	if status, err := windows.WaitForSingleObject(child, 3000); status != windows.WAIT_OBJECT_0 || err != nil {
		t.Fatalf("descendant survived turn cancellation: %d, %v", status, err)
	}
	waitCommandCondition(t, func() string {
		entries, _ := os.ReadDir(filepath.Join(data, "command-scratch"))
		if len(entries) == 0 {
			return "clean"
		}
		return ""
	})
	admin("POST", "/admin/execution", url.Values{"action": {"save"}, "workspace": {"default"}, "mode": {config.PolicyAutonomous}}, 303)
	turn, finish = newTurn("default")
	defer finish()
	autoTool := func(name string, args map[string]any, refused bool) {
		t.Helper()
		args["turn"] = turn
		callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		reply, err := session.CallTool(callCtx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || reply.IsError != refused {
			t.Fatalf("autonomous %s (refused=%t): %v", name, refused, err)
		}
	}
	autoTool("write_file", map[string]any{"path": "auto.txt", "content": "before\n"}, false)
	autoTool("create_file", map[string]any{"path": "new.txt", "content": "first\n"}, false)
	autoTool("apply_patch", map[string]any{"apply": true, "patch": "diff --git a/auto.txt b/auto.txt\n--- a/auto.txt\n+++ b/auto.txt\n@@ -1 +1 @@\n-before\n+after\n"}, false)
	if data, err := os.ReadFile(filepath.Join(work, "auto.txt")); err != nil || strings.ReplaceAll(string(data), "\r\n", "\n") != "after\n" {
		t.Fatalf("autonomous patch did not change the real file: %q, %v", data, err)
	}
	autoTool("write_file", map[string]any{"path": "../outside.txt", "content": "forbidden"}, true)
	autoCommand := func(tool, command string, seconds int) workspace.CommandResult {
		t.Helper()
		reply, err := call(tool, turn, command, seconds)
		result := commandTestResult(t, answer{reply, err})
		if result.ExitCode != 0 || !result.Sandboxed {
			t.Fatalf("autonomous %s did not run in the sandbox: %+v", tool, result)
		}
		t.Logf("autonomous %s finished in %d ms", tool, result.DurationMS)
		return result
	}
	if output := autoCommand("run_command", command, 10).Output; !strings.Contains(output, "WORKER_BOUNDARY_OK") {
		t.Fatal("autonomous AppContainer boundary check failed")
	}
	autoTool("run_command", map[string]any{"command": command, "timeout_seconds": 10}, true)
	if goRoot != "" {
		autoCommand("run_build", "", 115)
		autoTool("write_file", map[string]any{"path": "app.go", "content": "package fixture\nfunc Value() int { return 0 }\n"}, false)
		reply, err := call("run_tests", turn, "", 115)
		failed := commandTestResult(t, answer{reply, err})
		if failed.ExitCode != 1 || !failed.Sandboxed || !strings.Contains(failed.Output, "wrong value") {
			t.Fatalf("expected the isolated project test to report the broken code: %+v", failed)
		}
		autoTool("run_tests", map[string]any{"timeout_seconds": 115}, true)
		autoTool("write_file", map[string]any{"path": "app.go", "content": "package fixture\nfunc Value() int { return 6 * 7 }\n"}, false)
		if output := autoCommand("run_tests", "", 115).Output; !strings.Contains(output, "gateway.appcontainer.fixture") {
			t.Fatal("autonomous test retry returned no test output")
		}
	}
	if html := admin("GET", "/admin/live", nil, 200); !strings.Contains(html, "run_command") || strings.Contains(html, "Phê duyệt thao tác workspace") {
		t.Fatal("autonomous tools were not reflected in live activity or left an approval pending")
	}
	admin("POST", "/admin/execution", url.Values{"action": {"revoke"}, "workspace": {"default"}}, 303)
	autoTool("session_status", map[string]any{}, true)
	turn, finish = newTurn("default")
	defer finish()
	autoTool("write_file", map[string]any{"path": "forbidden.txt", "content": "revoked"}, true)
	autoTool("list_files", map[string]any{}, false)
	admin("POST", "/admin/execution", url.Values{"action": {"stop-all"}}, 303)
	autoTool("session_status", map[string]any{}, true)
	admin("POST", "/admin/stop", url.Values{"action": {"stop"}}, 202)
	select {
	case err := <-exit:
		exit <- err // let the cleanup defer observe and preserve the clean exit
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("Gateway did not stop cleanly")
	}
}

func TestGatewayAppContainerWorker(t *testing.T) {
	args := os.Args
	if len(args) < 4 || args[2] != "--" {
		t.Skip("worker for the packaged Gateway test")
	}
	switch args[3] {
	case "child":
		time.Sleep(time.Minute)
	case "wait":
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.Command(exe, "-test.run=^TestGatewayAppContainerWorker$", "--", "child")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("child.txt", []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
			t.Fatal(err)
		}
		fmt.Println("CHILD_STARTED")
		_ = child.Wait()
	case "check":
		inside, err := os.ReadFile("inside.txt")
		if err != nil || string(inside) != "INSIDE_CONTROL_VALUE" {
			t.Fatal("could not read staged workspace")
		}
		if err := os.WriteFile("sandbox-only.txt", []byte("sandbox"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadFile(".env"); !os.IsNotExist(err) || os.Getenv("GATEWAY_TEST_SECRET") != "" {
			t.Fatal("the worker received excluded credentials")
		}
		if _, err := os.Lstat("linked-input"); !os.IsNotExist(err) {
			t.Fatalf("the workspace snapshot retained a junction: %v", err)
		}
		if _, err := os.ReadFile(args[4]); !os.IsPermission(err) {
			t.Fatalf("outside read gave %v", err)
		}
		if err := os.WriteFile(args[4], []byte("unexpected"), 0o600); !os.IsPermission(err) {
			t.Fatalf("outside write gave %v", err)
		}
		if c, err := net.DialTimeout("tcp4", args[5], time.Second); err == nil {
			c.Close()
			t.Fatal("connected to the host's loopback listener")
		}
		fmt.Println("WORKER_BOUNDARY_OK")
	}
}

func commandTestResult(t *testing.T, answer struct {
	result *mcp.CallToolResult
	err    error
}) workspace.CommandResult {
	t.Helper()
	if answer.err != nil {
		t.Fatal(answer.err)
	}
	if answer.result.IsError {
		b, _ := json.Marshal(answer.result.Content)
		t.Fatalf("command rejected: %s", b)
	}
	b, err := json.Marshal(answer.result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var result workspace.CommandResult
	if err := json.Unmarshal(b, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

type commandTestBearer string

func (b commandTestBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func commandTestAdmin(t *testing.T, ctx context.Context, active instance) func(string, string, url.Values, int) string {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base := "http://" + active.Address
	get, _ := http.NewRequestWithContext(ctx, "GET", gateway.DesktopBootstrapURL(active.Address, active.Proof), nil)
	resp, err := client.Do(get)
	if err != nil || resp.StatusCode != 303 {
		t.Fatal("could not bootstrap packaged Gateway Dashboard")
	}
	resp.Body.Close()
	var csrf string
	admin := func(method, path string, values url.Values, status int) string {
		t.Helper()
		if values != nil {
			values.Set("csrf", csrf)
		}
		r, _ := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(values.Encode()))
		if values != nil {
			r.Header.Set("Origin", base)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("Dashboard %s %s: HTTP %d, want %d", method, path, res.StatusCode, status)
		}
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	csrf = testPattern(t, admin("GET", "/", nil, 200), `name="csrf" value="([a-f0-9]{64})"`)
	return admin
}

func testPattern(t *testing.T, text, pattern string) string {
	t.Helper()
	parts := regexp.MustCompile(pattern).FindStringSubmatch(text)
	if len(parts) != 2 {
		t.Fatalf("missing expected Dashboard field %s", pattern)
	}
	return parts[1]
}

func waitCommandCondition(t *testing.T, check func() string) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		if value := check(); value != "" {
			return value
		}
	}
	t.Fatal("packaged Gateway condition did not arrive")
	return ""
}

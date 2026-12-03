package chatgptplan

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCodexConsumesPlanProxy is the opt-in integration gate for the real Codex
// binary. It drives the actual loopback proxy, while the upstream is a labeled
// mock: no ChatGPT account or live entitlement is involved.
//
//	CWL_CODEX_SMOKE=1 CWL_CODEX_BIN=/path/to/codex go test ./internal/chatgptplan -run CodexConsumes -v
func TestCodexConsumesPlanProxy(t *testing.T) {
	if os.Getenv("CWL_CODEX_SMOKE") != "1" {
		t.Skip("set CWL_CODEX_SMOKE=1 and CWL_CODEX_BIN to run the native Codex smoke")
	}
	bin := os.Getenv("CWL_CODEX_BIN")
	if bin == "" {
		t.Skip("CWL_CODEX_BIN is not set")
	}
	st := testStore(t)
	acct, err := st.Save(profileFor("codex-smoke@example.com", time.Now().Add(time.Hour)), "")
	if err != nil {
		t.Fatal(err)
	}
	models := []Model{{Slug: "gpt-6.2-sol", DisplayName: "Mock model", Visibility: "list"}}
	var requestBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access-1" {
			t.Errorf("upstream bearer = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/models":
			fmt.Fprint(w, `{"models":[{"slug":"gpt-6.2-sol","display_name":"Mock model","visibility":"list"}]}`)
		case "/responses":
			body, _ := io.ReadAll(r.Body)
			requestBody = body
			if !bytes.Contains(body, []byte(`"store":false`)) || !bytes.Contains(body, []byte(`"stream":true`)) {
				t.Errorf("proxy did not force the documented transport: %s", body)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, mockResponsesSSE)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	proxy, err := NewProxy(loopbackToken, st, acct.Label)
	if err != nil {
		t.Fatal(err)
	}
	proxy.Upstream = upstream.URL
	proxy.HTTP = upstream.Client()
	server := httptest.NewServer(proxy.Handler())
	defer server.Close()

	home := t.TempDir()
	bctx, bcancel := context.WithTimeout(context.Background(), 30*time.Second)
	bundled := BundledModels(bctx, bin)
	bcancel()
	catalog, err := CatalogJSONWith("", bundled, models)
	if err != nil {
		t.Fatal(err)
	}
	catalogPath := filepath.Join(home, "catalog.json")
	if err := os.WriteFile(catalogPath, catalog, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteProfile(home, ProfileTOML(server.URL+"/v1", catalogPath, "gpt-6.2-sol")); err != nil {
		t.Fatal(err)
	}
	if err := InstallAgents(home); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-p", ProfileName, "exec", "--skip-git-repo-check", "--sandbox", "read-only", "say hi")
	cmd.Dir = t.TempDir()
	cmd.Env = smokeEnv(home)
	cmd.Stdin = strings.NewReader("")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("codex exit: %v\nstdout:\n%s\nstderr:\n%s", err, out, stderr.String())
	}
	if !strings.Contains(string(out), "MOCK_PLAN_OK") {
		t.Fatalf("Codex did not render the forwarded answer:\n%s\nstderr:\n%s", out, stderr.String())
	}
	for _, name := range []string{"cwl_architect", "cwl_developer", "cwl_reviewer"} {
		if !bytes.Contains(requestBody, []byte(name)) {
			t.Errorf("Codex did not advertise %s in the plan request", name)
		}
	}
	t.Run("app-server initialize", func(t *testing.T) {
		t.Setenv("CODEX_HOME", home)
		t.Setenv("ACCESS_TOKEN", "fixture-parent-access-token")
		cmd, err := appServerCommand(ctx, bin, loopbackToken, server.Listener.Addr().String(), catalogPath, "gpt-6.2-sol")
		if err != nil {
			t.Fatal(err)
		}
		cmd.Dir = t.TempDir()
		var appStderr bytes.Buffer
		cmd.Stderr = &appStderr
		if strings.Contains(strings.Join(cmd.Env, "\n"), "fixture-parent-access-token") {
			t.Fatal("app-server inherited the upstream credential")
		}
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			in.Close()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}()
		_, err = fmt.Fprintln(in, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"cwl_smoke","version":"1.0"}}}`)
		if err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(out).ReadBytes('\n')
		var result struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if err != nil || json.Unmarshal(line, &result) != nil || result.ID != 1 || len(result.Result) == 0 {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("Codex app-server initialize: %v %s\n%s", err, line, appStderr.String())
		}
	})
}

// smokeEnv keeps the host's CODEX_HOME and unrelated credentials out of the
// child, then adds only the loopback bearer the profile names.
func smokeEnv(home string) []string {
	var out []string
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		switch strings.ToUpper(k) {
		case "CODEX_HOME", LocalTokenEnv, "ACCESS_TOKEN", "OPENAI_API_KEY":
			continue
		}
		out = append(out, e)
	}
	return append(out, "CODEX_HOME="+home, LocalTokenEnv+"="+loopbackToken)
}

const mockResponsesSSE = `data: {"type":"response.created","response":{"id":"resp_mock","object":"response","created_at":1764800000,"status":"in_progress","model":"gpt-6.2-sol","output":[]}}

data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_mock","type":"message","status":"in_progress","role":"assistant","content":[]}}

data: {"type":"response.content_part.added","item_id":"msg_mock","output_index":0,"content_index":0,"part":{"type":"output_text","text":""}}

data: {"type":"response.output_text.delta","item_id":"msg_mock","output_index":0,"content_index":0,"delta":"MOCK_PLAN_OK"}

data: {"type":"response.output_text.done","item_id":"msg_mock","output_index":0,"content_index":0,"text":"MOCK_PLAN_OK"}

data: {"type":"response.content_part.done","item_id":"msg_mock","output_index":0,"content_index":0,"part":{"type":"output_text","text":"MOCK_PLAN_OK"}}

data: {"type":"response.output_item.done","output_index":0,"item":{"id":"msg_mock","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"MOCK_PLAN_OK","annotations":[]}]}}

data: {"type":"response.completed","response":{"id":"resp_mock","object":"response","created_at":1764800000,"status":"completed","model":"gpt-6.2-sol","output":[{"id":"msg_mock","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"MOCK_PLAN_OK","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}

`

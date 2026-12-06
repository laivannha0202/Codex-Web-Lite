package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/gateway"
)

func TestClaudeCandidatesConsiderLaterAbsolutePATHEntries(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Gateway")
	old := filepath.Join(root, "Old install")
	native := filepath.Join(root, "Native install")
	t.Setenv("PATH", strings.Join([]string{old, ".", "relative", native, old}, string(os.PathListSeparator)))
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("ProgramFiles", "")
	c := &claudeInstallation{dir: dir}
	want := []string{
		filepath.Join(dir, "claude-bin", "claude.exe"),
		filepath.Join(old, "claude.exe"),
		filepath.Join(native, "claude.exe"),
	}
	if home, err := os.UserHomeDir(); err == nil {
		want = append(want, filepath.Join(home, ".local", "bin", "claude.exe"))
	}
	if got := c.candidates(); !slices.Equal(got, want) {
		t.Fatalf("candidates = %v; want %v", got, want)
	}
	c.override = filepath.Join(native, "custom.exe")
	if got := c.candidates(); !slices.Equal(got, []string{c.override}) {
		t.Fatalf("explicit Claude Code override unexpectedly searched PATH: %v", got)
	}
}

func TestClaudeDownloadChecksStableManifest(t *testing.T) {
	const binary = "native binary fixture"
	for _, good := range []bool{true, false} {
		t.Run(fmt.Sprint(good), func(t *testing.T) {
			manifest := &http.ServeMux{}
			manifest.HandleFunc("/stable", func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, "2.1.336") })
			manifest.HandleFunc("/2.1.336/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
				digest := sha256.Sum256([]byte(binary))
				if !good {
					digest[0] ^= 1
				}
				_, _ = fmt.Fprintf(w, `{"platforms":{"win32-x64":{"checksum":"%x"}}}`, digest)
			})
			manifest.HandleFunc("/2.1.336/win32-x64/claude.exe", func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, binary) })
			server := httptest.NewServer(manifest)
			defer server.Close()
			path := filepath.Join(t.TempDir(), "claude.exe")
			version, err := downloadClaude(t.Context(), server.Client(), server.URL, path)
			if good && (err != nil || version != "2.1.336") || !good && (err == nil || !strings.Contains(err.Error(), "SHA-256")) {
				t.Fatalf("installer verification: version=%q err=%v", version, err)
			}
		})
	}
}

func TestManagedClaudeProfileUsesLocalMessages(t *testing.T) {
	bin := os.Getenv("GATEWAY_CLAUDE_BIN")
	if bin == "" {
		t.Skip("set GATEWAY_CLAUDE_BIN to a signed Windows Claude Code executable")
	}
	root, profile := t.TempDir(), t.TempDir()
	if _, err := checkClaudeBinary(t.Context(), profile, bin); err != nil {
		t.Fatal(err)
	}
	var received atomic.Int32
	var unsafe atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = fmt.Fprintf(w, `{"data":[{"type":"model","id":%q,"display_name":"Fixture","created_at":"2026-12-06T00:00:00Z"}],"has_more":false}`, gateway.Route)
		case "/v1/messages":
			received.Add(1)
			var request struct {
				Model  string
				Tools  []json.RawMessage
				Stream bool
			}
			if json.NewDecoder(r.Body).Decode(&request) != nil || request.Model != gateway.Route || len(request.Tools) != 0 || r.Header.Get("X-API-Key") != "fixture-loopback-key" {
				unsafe.Store(true)
			}
			const message = `{"id":"msg_fixture","type":"message","role":"assistant","model":"chatgpt-web-manual","content":[],"stop_reason":null,"usage":{"input_tokens":8,"output_tokens":0}}`
			if !request.Stream {
				_, _ = fmt.Fprint(w, strings.Replace(strings.Replace(message, `"content":[]`, `"content":[{"type":"text","text":"V8_MANAGED_FIXTURE"}]`, 1), `"stop_reason":null`, `"stop_reason":"end_turn"`, 1))
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":"+message+"}\n\n",
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"V8_MANAGED_FIXTURE\"}}\n\n",
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n",
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":4}}\n\n",
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(managedClaudeArgs(), "--print", "Return the fixture marker.")...)
	cmd.Dir = root
	cmd.Env = projectClaudeEnv(server.URL, "fixture-loopback-key", profile)
	out, err := cmd.CombinedOutput()
	if err != nil || received.Load() == 0 || unsafe.Load() || !bytes.Contains(out, []byte("V8_MANAGED_FIXTURE")) {
		t.Fatalf("real Claude Code did not complete fixture: err=%v messages=%d invalid=%v output=%s", err, received.Load(), unsafe.Load(), out)
	}
}

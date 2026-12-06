package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

func TestTerminalProjectLease(t *testing.T) {
	var err error
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(nil)
	s, err := NewWeb(ts.Listener.Addr().String(), fixtureBootstrapKey, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.OpenState(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	client := ProjectClient{
		Prepare: func(context.Context, bool) (string, error) { return "fixture", nil },
		Start: func(context.Context, string, string, string) error {
			t.Error("a terminal lease must not spawn a second Claude process from the dashboard")
			return nil
		},
	}
	stop := s.EnableProjects(t.Context(), client)
	defer stop()
	s.projects.ready = func(context.Context) error { return nil }
	ts.Config.Handler = s.Handler()
	ts.Start()
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	post := func(key, origin string) *http.Response {
		t.Helper()
		body, _ := json.Marshal(struct{ Path string }{root})
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/native/project-session", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+key)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		res, err := ts.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	require := func(res *http.Response, code int) {
		t.Helper()
		defer res.Body.Close()
		if res.StatusCode != code {
			t.Fatalf("HTTP %d, want %d", res.StatusCode, code)
		}
	}
	require(post("not-the-instance-proof", ""), http.StatusUnauthorized)
	require(post(fixtureBootstrapKey, ts.URL), http.StatusUnauthorized)
	open := func(mode string) (terminalProjectLease, *http.Response) {
		t.Helper()
		res := post(fixtureBootstrapKey, "")
		t.Cleanup(func() { _ = res.Body.Close() })
		var lease terminalProjectLease
		if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&lease) != nil || lease.Root != root || lease.Mode != mode || !strings.HasPrefix(lease.Key, "gw_") {
			t.Fatalf("invalid terminal lease (HTTP %d)", res.StatusCode)
		}
		return lease, res
	}
	keyStatus := func(key string) int {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+key)
		res, err := ts.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	first, stream := open(config.PolicyAutonomous)
	if keyStatus(first.Key) != http.StatusOK {
		t.Fatal("project key denied during terminal lease")
	}
	require(post(fixtureBootstrapKey, ""), http.StatusConflict)
	stream.Body.Close()
	for {
		s.mu.Lock()
		remaining := len(s.projects.sessions)
		s.mu.Unlock()
		if remaining == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("disconnect did not retire the terminal lease")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if keyStatus(first.Key) != http.StatusUnauthorized {
		t.Fatal("old project key still authorized after terminal disconnect")
	}
	s.mu.Lock()
	s.settings.ProjectMode = config.PolicyReadOnly
	s.mu.Unlock()
	second, stream := open(config.PolicyReadOnly)
	if second.Key == first.Key {
		t.Fatal("reopening the terminal reused its project key")
	}
	s.mu.Lock()
	for _, session := range s.projects.sessions {
		s.stopProjectLocked(session)
	}
	s.mu.Unlock()
	if _, err := io.Copy(io.Discard, stream.Body); err != nil || keyStatus(second.Key) != http.StatusUnauthorized {
		t.Fatalf("Dashboard stop did not close the terminal lease and retire its key: %v", err)
	}
}

func TestTerminalProjectLeaseFailsBeforeExposingKey(t *testing.T) {
	s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.OpenState(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	stop := s.EnableProjects(t.Context(), ProjectClient{
		Prepare: func(context.Context, bool) (string, error) { return "fixture", nil },
	})
	defer stop()
	s.projects.ready = func(context.Context) error { return errors.New("fixture tunnel unavailable") }
	body, _ := json.Marshal(struct{ Path string }{t.TempDir()})
	req := httptest.NewRequest(http.MethodPost, s.origin+"/native/project-session", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+fixtureBootstrapKey)
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "fixture tunnel unavailable") || strings.Contains(res.Body.String(), "gw_") {
		t.Fatalf("unexpected terminal lease failure (HTTP %d)", res.Code)
	}
}

func TestTerminalProjectKeepsSubdirectoryAndInheritsDiagnosticsLimits(t *testing.T) {
	s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.OpenState(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	stop := s.EnableProjects(t.Context(), ProjectClient{
		Prepare: func(context.Context, bool) (string, error) { return "fixture", nil },
	})
	defer stop()
	s.projects.ready = func(context.Context) error { return nil }
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(parent, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.changeExecution("save", defaultHarnessWorkspace, parent, config.PolicyReadOnly); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenProject(child); err == nil {
		t.Fatal("Dashboard project unexpectedly accepted an overlapping root")
	}
	terminal := &terminalProject{ready: make(chan terminalProjectLease), done: make(chan error, 1)}
	session, err := s.admitProject(child, false, terminal)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case lease := <-terminal.ready:
		if !sameProjectPath(lease.Root, child) || lease.Mode != config.PolicyReadOnly || session.workspace.write || session.workspace.runner != nil {
			t.Fatal("terminal lease widened its root or its inherited permissions")
		}
	case <-ctx.Done():
		t.Fatal("terminal lease did not open")
	}
	if err := s.changeExecution("revoke", defaultHarnessWorkspace, "", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-terminal.done:
	case <-ctx.Done():
		t.Fatal("changing the parent policy did not retire the active child lease")
	}
}

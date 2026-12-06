package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

func TestOpenProjectsKeepIndependentKeysTurnsAndRecentState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	projectA, projectB := t.TempDir(), t.TempDir()
	projectA, err := filepath.EvalSymlinks(projectA)
	if err != nil {
		t.Fatal(err)
	}
	projectB, err = filepath.EvalSymlinks(projectB)
	if err != nil {
		t.Fatal(err)
	}
	start := func() *Server {
		t.Helper()
		s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.OpenState(dir); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	type launch struct{ Root, Key string }
	launched := make(chan launch, 2)
	client := ProjectClient{
		Prepare: func(context.Context, bool) (string, error) { return "fixture", nil },
		Start: func(ctx context.Context, root, _, key string) error {
			launched <- launch{root, key}
			<-ctx.Done()
			return ctx.Err()
		},
		Pick: func(context.Context) (string, error) { return projectA, nil },
	}
	stop := s.EnableProjects(t.Context(), client)
	defer stop()
	s.projects.ready = func(context.Context) error { return nil }
	cookie := fixtureAdminCookie(t, s)
	if res := form(t, s, "/admin/project", cookie, url.Values{"action": {"settings"}, "mode": {config.PolicyAutonomous}}, s.origin); res.Code != http.StatusSeeOther {
		t.Fatalf("saving project policy returned %d", res.Code)
	}
	if res := form(t, s, "/admin/project", cookie, url.Values{"action": {"pick"}, "path": {projectB}}, s.origin); res.Code != http.StatusSeeOther {
		t.Fatalf("Open Project returned %d", res.Code)
	}
	nativeReq := func(key, origin string, want int) {
		t.Helper()
		payload, _ := json.Marshal(struct{ Path string }{projectB})
		req := httptest.NewRequest(http.MethodPost, s.origin+"/native/project", strings.NewReader(string(payload)))
		req.Header.Set("Authorization", "Bearer "+key)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("native open returned %d, want %d", res.Code, want)
		}
	}
	nativeReq("wrong", "", http.StatusUnauthorized)
	nativeReq(s.bootstrapKey, s.origin, http.StatusUnauthorized)
	nativeReq(s.bootstrapKey, "", http.StatusAccepted)
	keys := make(map[string]string)
	for range 2 {
		select {
		case started := <-launched:
			keys[started.Root] = started.Key
		case <-time.After(5 * time.Second):
			t.Fatal("project client did not launch")
		}
	}
	if keys[projectA] == "" || keys[projectB] == "" || keys[projectA] == keys[projectB] {
		t.Fatal("project keys and terminal working directories were not isolated")
	}
	if err := s.OpenProject(projectA); err == nil {
		t.Fatal("duplicate project started another client")
	}
	turns := make(chan *manualTurn, 2)
	finished := make(chan int, 2)
	handle := s.authorize(func(w http.ResponseWriter, r *http.Request) {
		turn, err := s.manual.Open(r.Context(), InferenceRequest{Model: Route})
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		defer turn.Close()
		turns <- turn.(*manualTurn)
		_ = turn.Run(r.Context(), func(InferenceEvent) error { return nil })
	})
	for _, key := range keys {
		go func() {
			req := httptest.NewRequest(http.MethodPost, s.origin+"/v1/messages", nil)
			req.Header.Set("X-API-Key", key)
			reply := httptest.NewRecorder()
			handle(reply, req)
			finished <- reply.Code
		}()
	}
	broker := &readHarness{provider: s.manual}
	var handles []string
	for range 2 {
		select {
		case turn := <-turns:
			capability := turn.task.capability
			bound, ok := broker.Bind(t.Context(), capability)
			if !ok || keys[bound.Root] == "" || !bound.Trusted || !bound.Policy.Write {
				t.Fatal("turn lost the operator's project scope or policy")
			}
			ws, err := bound.OpenWorkspace(bound.Policy)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ws.WriteFile(bound.Context, "fixture.txt", filepath.Base(bound.Root), true, false); err != nil {
				_ = ws.Close()
				t.Fatal(err)
			}
			if _, err := ws.ReadFile("../fixture.txt", 0, 0); err == nil {
				_ = ws.Close()
				t.Fatal("workspace allowed traversal")
			}
			_ = ws.Close()
			handles = append(handles, capability)
		case <-time.After(5 * time.Second):
			t.Fatal("project turn did not open")
		}
	}
	if res := form(t, s, "/admin/execution", cookie, url.Values{"action": {"stop-all"}}, s.origin); res.Code != http.StatusSeeOther {
		t.Fatalf("Stop All Tasks returned %d", res.Code)
	}
	for _, capability := range handles {
		if _, ok := broker.Bind(t.Context(), capability); ok {
			t.Fatal("retired turn is still usable")
		}
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("project request did not cancel")
		}
	}
	stop()
	for root, key := range keys {
		body, err := os.ReadFile(filepath.Join(root, "fixture.txt"))
		if err != nil || string(body) != filepath.Base(root) {
			t.Fatal("project writes became mixed")
		}
		req := httptest.NewRequest(http.MethodGet, s.origin+"/v1/models", nil)
		req.Header.Set("X-API-Key", key)
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Fatal("closed project key is still usable")
		}
	}
	restored := start()
	if restored.settings.ProjectMode != config.PolicyAutonomous || len(restored.settings.RecentProjects) != 2 || len(restored.keys) != 0 {
		t.Fatal("restart did not retain recent project metadata and discard the keys")
	}
	stopRestored := restored.EnableProjects(t.Context(), client)
	defer stopRestored()
	restored.projects.ready = func(context.Context) error { return nil }
	recent := restored.settings.RecentProjects[0]
	if err := restored.openRecentProject(recent.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case opened := <-launched:
		if opened.Root != recent.Path || opened.Key == keys[recent.Path] {
			t.Fatal("recent project did not get a fresh key for its recorded directory")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recent project did not reopen")
	}
}

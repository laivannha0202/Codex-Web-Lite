package gateway

import (
	"context"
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

func TestDashboardRestoresAndRevokesTrustedWorkspace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gateway")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	project, err := os.MkdirTemp(cwd, "execution-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(project) })
	start := func() (*Server, func()) {
		t.Helper()
		s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.OpenState(dir); err != nil {
			t.Fatal(err)
		}
		closeTunnel, err := s.ConfigureSecureTunnel(t.Context(), dir, "")
		if err != nil {
			t.Fatal(err)
		}
		return s, closeTunnel
	}
	s, closeTunnel := start()
	cookie := fixtureAdminCookie(t, s)
	values := url.Values{"action": {"save"}, "workspace": {"default"}, "path": {project}, "mode": {config.PolicyAutonomous}}
	if got := form(t, s, "/admin/execution", cookie, values, "https://foreign.example"); got.Code != http.StatusForbidden {
		t.Fatalf("cross-origin policy change: HTTP %d", got.Code)
	}
	if got := form(t, s, "/admin/execution", cookie, values, s.origin); got.Code != http.StatusSeeOther {
		t.Fatalf("saving trusted workspace: HTTP %d", got.Code)
	}
	scope := s.harnessRoots[defaultHarnessWorkspace].scope
	closeTunnel()
	s, closeTunnel = start()
	defer closeTunnel()
	root := s.harnessRoots[defaultHarnessWorkspace]
	if s.blockedWeb() || root.scope != scope {
		t.Fatal("workspace binding did not survive restart")
	}
	if _, allowed := s.clientWorkspace(apiKey{}); allowed {
		t.Fatal("a pre-enrollment unbound key gained access to the new workspace")
	}
	newTurn := func() (*manualTurn, func() bool) {
		t.Helper()
		ctx := context.WithValue(t.Context(), harnessWorkspaceKey{}, root)
		turn, err := s.provider.Open(ctx, InferenceRequest{Model: Route})
		if err != nil {
			t.Fatal(err)
		}
		manual := turn.(*manualTurn)
		h := readHarness{provider: s.manual}
		return manual, func() bool {
			bound, ok := h.Bind(ctx, manual.task.capability)
			return ok && bound.Trusted && bound.Policy.Write
		}
	}
	turn, authorized := newTurn()
	defer turn.Close()
	if !authorized() {
		t.Fatal("restored workspace did not authorize the turn")
	}
	cookie = fixtureAdminCookie(t, s)
	live := httptest.NewRequest("GET", s.origin+"/admin/live", nil)
	live.AddCookie(cookie)
	reply := httptest.NewRecorder()
	s.Handler().ServeHTTP(reply, live)
	if reply.Code != 200 || !strings.Contains(reply.Body.String(), "http-equiv=\"refresh\"") || strings.Contains(reply.Body.String(), turn.task.capability) {
		t.Fatal("Dashboard activity did not update safely")
	}
	if got := form(t, s, "/admin/execution", cookie, url.Values{"action": {"stop-all"}}, s.origin); got.Code != http.StatusSeeOther || authorized() {
		t.Fatal("Stop All Tasks did not retire the current capability")
	}
	next, authorized := newTurn()
	defer next.Close()
	if !authorized() {
		t.Fatal("Stop All Tasks disabled future turns")
	}
	revoke := url.Values{"action": {"revoke"}, "workspace": {"default"}}
	if got := form(t, s, "/admin/execution", cookie, revoke, s.origin); got.Code != http.StatusSeeOther || authorized() || !s.blockedWeb() {
		t.Fatal("workspace revocation did not close access and invalidate the current turn")
	}
	if got := form(t, s, "/admin/execution", cookie, values, s.origin); got.Code != http.StatusSeeOther {
		t.Fatalf("readmitting the fixture: HTTP %d", got.Code)
	}
	if _, allowed := s.clientWorkspace(apiKey{Workspace: defaultHarnessWorkspace, WorkspaceScope: scope}); allowed {
		t.Fatal("readmitting the same path reactivated an old client key")
	}
}

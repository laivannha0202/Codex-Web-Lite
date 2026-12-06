package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestWebProfileRequiresDashboardSessionAndCSRF(t *testing.T) {
	s, base, admin, _ := fixture(t, time.Second)
	launched := 0
	s.SetWebProfile(func() error { launched++; return nil })
	if got := form(t, s, "/admin/web", nil, url.Values{}, base); got.Code != 401 {
		t.Fatalf("unauthenticated launch returned HTTP %d", got.Code)
	}
	for _, origin := range []string{"", "https://other.invalid"} {
		if got := form(t, s, "/admin/web", admin, url.Values{}, origin); got.Code != 403 {
			t.Fatalf("launch without same-origin form returned HTTP %d", got.Code)
		}
	}
	if got := form(t, s, "/admin/web", admin, url.Values{}, base); got.Code != 303 || launched != 1 {
		t.Fatal("the authorized Dashboard did not open the profile exactly once")
	}
	s.SetWebProfile(func() error { return errors.New("local launch detail") })
	got := form(t, s, "/admin/web", admin, url.Values{}, base)
	if got.Code != 503 || strings.Contains(got.Body.String(), "local launch detail") || strings.Contains(got.Body.String(), `href="https://chatgpt.com/"`) {
		t.Fatal("profile launch failure did not remain local to the configured browser")
	}
}

func TestDefaultWebRouteRequiresAuthorizationAndHasNoFallback(t *testing.T) {
	s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	cookie := fixtureAdminCookie(t, s)
	opened := false
	s.SetWebProfile(func() error { opened = true; return nil })
	if got := form(t, s, "/admin/web", cookie, url.Values{}, s.origin); got.Code != http.StatusSeeOther || !opened {
		t.Fatalf("fixture could not open the dedicated browser profile: HTTP %d", got.Code)
	}
	issued := form(t, s, "/admin/keys", cookie, url.Values{"action": {"create"}}, s.origin)
	key := regexp.MustCompile(`gw_[a-f0-9]{64}`).FindString(issued.Body.String())
	if issued.Code != http.StatusCreated || key == "" {
		t.Fatalf("create key returned %d", issued.Code)
	}
	if got := form(t, s, "/admin/plan", cookie, url.Values{"action": {"add"}}, s.origin); got.Code != http.StatusNotFound {
		t.Fatalf("web route exposed the SIWC action: HTTP %d", got.Code)
	}
	for _, test := range []struct {
		method, path, key, body, expected string
		status                            int
	}{
		{"GET", "/health", "", "", `"provider":"chatgpt_web"`, 200},
		{"GET", "/ready", "", "", automaticWebBlocked, 503},
		{"GET", "/v1/models", key, "", `"data":[]`, 200},
		{"POST", "/v1/messages", "", `{}`, "INVALID_API_KEY", 401},
		{"POST", "/v1/messages", key, `{"model":"chatgpt-web-manual","stream":true}`, automaticWebBlocked, 503},
		{"POST", "/v1/messages/count_tokens", key, `{}`, automaticWebBlocked, 503},
		{"POST", "/v1/responses", key, `{}`, automaticWebBlocked, 503},
		{"POST", "/v1/chat/completions", key, `{}`, automaticWebBlocked, 503},
	} {
		t.Run(test.method+test.path+test.expected, func(t *testing.T) {
			r := request(t.Context(), test.method, s.origin+test.path, test.key, test.body)
			r.Header.Set("Anthropic-Version", "2023-06-01")
			out := httptest.NewRecorder()
			s.Handler().ServeHTTP(out, r)
			if out.Code != test.status || !strings.Contains(out.Body.String(), test.expected) || !json.Valid(out.Body.Bytes()) {
				t.Fatalf("expected HTTP %d with %q, got %d: %s", test.status, test.expected, out.Code, out.Body.String())
			}
		})
	}
}

package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDesktopBootstrapBoundaries(t *testing.T) {
	const host = "127.0.0.1:8787"
	s, err := New(host, fixtureBootstrapKey, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	ticket := DesktopBootstrapURL(host, fixtureBootstrapKey)
	get := func(method, target string, change func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, nil)
		if change != nil {
			change(req)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	assertDenied := func(rec *httptest.ResponseRecorder, status int) {
		t.Helper()
		if rec.Code != status || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("expected denial %d without a cookie, got %d", status, rec.Code)
		}
	}

	root := "http://" + host
	if rec := get("GET", root+"/", nil); strings.Contains(rec.Body.String(), `type="password"`) ||
		strings.Contains(rec.Body.String(), `id="keys"`) || len(rec.Result().Cookies()) != 0 {
		t.Fatal("unauthenticated landing must not expose Dashboard controls or a login form")
	}
	assertDenied(get("GET", root+"/admin/bootstrap", nil), 401)
	assertDenied(get("GET", ticket+"00", nil), 401)
	assertDenied(get("HEAD", ticket, nil), 405)
	assertDenied(get("GET", ticket, func(r *http.Request) { r.Host = "foreign.test" }), 403)
	assertDenied(get("GET", ticket, func(r *http.Request) { r.Header.Set("Origin", "http://foreign.test") }), 403)
	assertDenied(get("GET", ticket, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }), 403)
	assertDenied(get("GET", ticket, func(r *http.Request) { r.Header.Set("Sec-Purpose", "prefetch") }), 403)
	claims := strconv.FormatInt(time.Now().Add(-time.Second).Unix(), 10) + "." + token()
	assertDenied(get("GET", root+"/admin/bootstrap?ticket="+claims+"."+signAdminTicket(host, fixtureBootstrapKey, claims), nil), 401)
	assertDenied(get("GET", DesktopBootstrapURL(host, strings.Repeat("x", 32)), nil), 401)

	rec := get("GET", ticket, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "none") })
	cookies := rec.Result().Cookies()
	if rec.Code != 303 || rec.Header().Get("Location") != "/" || rec.Header().Get("Referrer-Policy") != "no-referrer" ||
		rec.Header().Get("Cache-Control") != "no-store" || len(cookies) != 1 {
		t.Fatalf("expected clean redirect with one cookie, got %d", rec.Code)
	}
	cookie := cookies[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" {
		t.Fatal("invalid Dashboard cookie attributes")
	}
	assertDenied(get("GET", ticket, nil), 401)
	reopen := get("GET", DesktopBootstrapURL(host, fixtureBootstrapKey), func(r *http.Request) { r.AddCookie(cookie) })
	if reopen.Code != 303 || len(reopen.Result().Cookies()) != 0 {
		t.Fatal("opening Dashboard in an existing session should retain its cookie")
	}
	action := url.Values{"action": {"create"}}
	assertDenied(form(t, s, "/admin/keys", cookie, action, ""), 403)
	assertDenied(form(t, s, "/admin/keys", cookie, action, "http://foreign.test"), 403)
	assertDenied(form(t, s, "/admin/keys", nil, action, root), 401)
	assertDenied(get("GET", root+"/v1/models", func(r *http.Request) { r.AddCookie(cookie) }), 401)
}

func TestDashboardPostRequiresOriginSessionAndCSRF(t *testing.T) {
	s, err := New("127.0.0.1:53761", fixtureBootstrapKey, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	stopped := 0
	s.SetShutdown(func() { stopped++ })
	h := s.Handler()
	cookie := fixtureAdminCookie(t, s)
	get := httptest.NewRequest("GET", s.origin+"/", nil)
	get.AddCookie(cookie)
	dashboard := httptest.NewRecorder()
	h.ServeHTTP(dashboard, get)
	csrf := regexp.MustCompile(`name="csrf" value="[a-f0-9]{64}"`).FindString(dashboard.Body.String())
	csrf = strings.TrimSuffix(strings.TrimPrefix(csrf, `name="csrf" value="`), `"`)
	if csrf == "" || csrf == cookie.Value || dashboard.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal("Dashboard should render a separate CSRF token and use same-origin referrers")
	}

	for _, tc := range []struct {
		name, site, body, query string
		origins                 []string
		cookie                  *http.Cookie
		want                    int
	}{
		{name: "canonical", origins: []string{s.origin}, body: csrf, cookie: cookie, want: 202},
		{name: "null same-origin", origins: []string{"null"}, site: "same-origin", body: csrf, cookie: cookie, want: 202},
		{name: "absent same-origin", site: "same-origin", body: csrf, cookie: cookie, want: 202},
		{name: "null without fetch metadata", origins: []string{"null"}, body: csrf, cookie: cookie, want: 403},
		{name: "absent without fetch metadata", body: csrf, cookie: cookie, want: 403},
		{name: "other port", origins: []string{"http://127.0.0.1:53762"}, site: "same-origin", body: csrf, cookie: cookie, want: 403},
		{name: "forged by same-site port", origins: []string{"null"}, site: "same-site", body: csrf, cookie: cookie, want: 403},
		{name: "cross-site metadata", origins: []string{s.origin}, site: "cross-site", body: csrf, cookie: cookie, want: 403},
		{name: "multiple origin values", origins: []string{s.origin, "null"}, body: csrf, cookie: cookie, want: 403},
		{name: "wrong token", origins: []string{s.origin}, body: cookie.Value, cookie: cookie, want: 403},
		{name: "missing token with null", origins: []string{"null"}, site: "same-origin", cookie: cookie, want: 403},
		{name: "query token only", origins: []string{s.origin}, query: "?csrf=" + csrf, cookie: cookie, want: 403},
		{name: "missing session", origins: []string{s.origin}, body: csrf, want: 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"action": {"stop"}}
			if tc.body != "" {
				form.Set("csrf", tc.body)
			}
			r := httptest.NewRequest("POST", s.origin+"/admin/stop"+tc.query, strings.NewReader(form.Encode()))
			for _, origin := range tc.origins {
				r.Header.Add("Origin", origin)
			}
			if tc.site != "" {
				r.Header.Set("Sec-Fetch-Site", tc.site)
			}
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tc.cookie != nil {
				r.AddCookie(tc.cookie)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d", w.Code, tc.want)
			}
		})
	}
	if stopped != 3 {
		t.Fatalf("stop ran %d times, want 3", stopped)
	}

	getPlan := httptest.NewRecorder()
	h.ServeHTTP(getPlan, httptest.NewRequest("GET", s.origin+"/admin/plan", nil))
	if getPlan.Code != 405 || getPlan.Header().Get("Allow") != "POST" {
		t.Fatal("navigation GET must not start OAuth")
	}
}

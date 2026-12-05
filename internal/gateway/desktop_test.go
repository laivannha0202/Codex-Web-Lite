package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/url"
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

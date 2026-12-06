package gateway

import "net/http"

func (s *Server) adminDiagnostic(r *http.Request, decision string) {
	if s.diagnostics == nil {
		return
	}
	switch r.URL.Path {
	case "/", "/admin/bootstrap", "/admin/plan", "/admin/web", "/admin/logout", "/admin/stop", "/admin/keys", "/admin/tasks", "/admin/models", "/admin/mcp":
	default:
		return
	}
	method := "other"
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodOptions:
		method = r.Method
	}
	origin := "other"
	origins := r.Header.Values("Origin")
	switch {
	case len(origins) == 0:
		origin = "absent"
	case len(origins) > 1:
		origin = "multiple"
	case origins[0] == "null":
		origin = "null"
	case origins[0] == s.origin:
		origin = "canonical"
	}
	site := "other"
	switch r.Header.Get("Sec-Fetch-Site") {
	case "":
		site = "absent"
	case "same-origin", "same-site", "cross-site", "none":
		site = r.Header.Get("Sec-Fetch-Site")
	}
	_, cookieErr := r.Cookie(adminCookie)
	s.diagnostics.Info("dashboard request", "method", method, "route", r.URL.Path,
		"listener", s.host, "host_match", s.matchesHost(r.Host), "origin", origin,
		"fetch_site", site, "referer_present", r.Referer() != "", "admin_cookie_present", cookieErr == nil,
		"decision", decision)
}

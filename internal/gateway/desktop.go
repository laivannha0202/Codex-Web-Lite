package gateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	bootstrapTTL = time.Minute
	maxTickets   = 128
	adminCookie  = "gateway_admin"
)

// DesktopBootstrapURL is for the local launcher after it verifies instance
// ownership. The URL conveys only one short-lived, single-use capability.
func DesktopBootstrapURL(host, key string) string {
	claims := strconv.FormatInt(time.Now().Add(bootstrapTTL).Unix(), 10) + "." + token()
	return "http://" + host + "/admin/bootstrap?ticket=" + claims + "." + signAdminTicket(host, key, claims)
}

func signAdminTicket(host, key, claims string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(mac, "gateway-admin-bootstrap-v1\x00"+host+"\x00"+claims)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) bootstrapAdmin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	// A ticket is delivered by a desktop navigation. Cross-origin navigations
	// and speculative fetches must not establish or consume the session.
	site := r.Header.Get("Sec-Fetch-Site")
	if (site != "" && site != "none" && site != "same-origin") ||
		strings.Contains(r.Header.Get("Sec-Purpose"), "prefetch") ||
		strings.Contains(r.Header.Get("Purpose"), "prefetch") {
		http.Error(w, "desktop navigation required", http.StatusForbidden)
		return
	}
	expiry, rest, ok := strings.Cut(r.URL.Query().Get("ticket"), ".")
	nonce, signature, signed := strings.Cut(rest, ".")
	expires, err := strconv.ParseInt(expiry, 10, 64)
	now := time.Now()
	if !ok || !signed || err != nil || len(nonce) != 64 ||
		expires <= now.Unix() || expires > now.Add(bootstrapTTL).Unix() ||
		!hmac.Equal([]byte(signature), []byte(signAdminTicket(s.host, s.bootstrapKey, expiry+"."+nonce))) {
		http.Error(w, "Open GPT-Web-Gateway.exe again to open the Dashboard.", http.StatusUnauthorized)
		return
	}

	s.mu.Lock()
	for used, until := range s.usedTickets {
		if until <= now.Unix() {
			delete(s.usedTickets, used)
		}
	}
	if _, used := s.usedTickets[nonce]; used || len(s.usedTickets) >= maxTickets {
		s.mu.Unlock()
		http.Error(w, "Open GPT-Web-Gateway.exe again to open the Dashboard.", http.StatusUnauthorized)
		return
	}
	s.usedTickets[nonce] = expires
	if !s.validAdminLocked(r, now) {
		s.session = token()
		s.sessionExpiry = now.Add(8 * time.Hour)
		http.SetCookie(w, &http.Cookie{Name: adminCookie, Path: "/", HttpOnly: true,
			SameSite: http.SameSiteStrictMode, Value: s.session, Expires: s.sessionExpiry})
	}
	s.mu.Unlock()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) validAdminLocked(r *http.Request, now time.Time) bool {
	cookie, err := r.Cookie(adminCookie)
	return err == nil && now.Before(s.sessionExpiry) && hmac.Equal([]byte(cookie.Value), []byte(s.session))
}

func (s *Server) adminCSRF(session string) string {
	mac := hmac.New(sha256.New, []byte(s.bootstrapKey))
	_, _ = io.WriteString(mac, "gateway-admin-csrf-v1\x00"+s.origin+"\x00"+session)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) logoutAdmin(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	s.mu.Lock()
	if s.validAdminLocked(r, time.Now()) {
		s.session, s.sessionExpiry = "", time.Time{}
	}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

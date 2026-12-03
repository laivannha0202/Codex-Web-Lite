package chatgptplan

import (
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestCallbackHandler(t *testing.T) {
	out := make(chan url.Values, 1)
	h := callbackHandler("127.0.0.1:1234", "abc", out)
	for _, tc := range []struct {
		u    string
		want int
	}{
		{"http://localhost:1234/auth/callback?state=abc", 404},
		{"http://127.0.0.1:1234/wrong?state=abc", 404},
		{"http://127.0.0.1:1234/auth/callback?state=bad", 400},
		{"http://127.0.0.1:1234/auth/callback?state=abc&state=bad", 400},
		{"http://127.0.0.1:1234/auth/callback?state=abc&code=canary", 200},
		{"http://127.0.0.1:1234/auth/callback?state=abc&code=again", 409},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", tc.u, nil))
		if w.Code != tc.want {
			t.Fatalf("got %d want %d", w.Code, tc.want)
		}
	}
	q := <-out
	if q.Get("code") != "canary" {
		t.Fatal("wrong callback")
	}
}

func TestCallbackSecurityHeaders(t *testing.T) {
	h := callbackHandler("127.0.0.1:1234", "abc", make(chan url.Values, 1))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:1234/auth/callback?state=abc&code=x", nil))
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing callback security headers")
	}
}

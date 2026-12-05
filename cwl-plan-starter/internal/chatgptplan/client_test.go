package chatgptplan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func grant() Grant { return Grant{"test-canary-token", DirectScope, time.Now().Add(time.Hour)} }
func fake(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	c, e := newClient(s.URL, grant())
	if e != nil {
		t.Fatal(e)
	}
	return c
}

const models = `{"models":[{"slug":"model-a","display_name":"A","visibility":"list"},{"slug":"hidden","visibility":"hide"},{"slug":"model-b","display_name":"B","visibility":"list"},{"slug":"model-a","visibility":"list"}]}`

func TestGrant(t *testing.T) {
	g := grant()
	g.Scope = "openid"
	if g.Check() == nil {
		t.Fatal("missing scope accepted")
	}
	g = grant()
	g.ExpiresAt = time.Now().Add(-time.Second)
	if g.Check() == nil {
		t.Fatal("expired accepted")
	}
	g = grant()
	g.AccessToken = "x\ny"
	if g.Check() == nil {
		t.Fatal("invalid token accepted")
	}
}
func TestModelsAndStream(t *testing.T) {
	requests := 0
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-canary-token" {
			t.Error("wrong bearer")
		}
		switch r.URL.Path {
		case "/models":
			fmt.Fprint(w, models)
		case "/responses":
			requests++
			var m map[string]any
			if e := json.NewDecoder(r.Body).Decode(&m); e != nil {
				t.Error(e)
			}
			if m["model"] != "model-a" || m["store"] != false || m["stream"] != true || m["previous_response_id"] != nil || m["multi_agent"] != nil {
				t.Error("invalid payload", m)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\" world\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		default:
			t.Error("unexpected request", r.URL.Path)
			w.WriteHeader(404)
		}
	})
	m, e := c.Models(context.Background())
	if e != nil || len(m) != 2 || m[0].Slug != "model-a" || m[1].Slug != "model-b" {
		t.Fatalf("%v %v", m, e)
	}
	var out string
	r := TextRequest{Model: "model-a", Input: []Message{{"user", "test"}}}
	e = c.StreamText(context.Background(), r, func(s string) error { out += s; return nil })
	if e != nil || out != "hello world" || requests != 1 {
		t.Fatalf("%q %v %d", out, e, requests)
	}
	r.Model = "hidden"
	if c.StreamText(context.Background(), r, func(string) error { return nil }) == nil || requests != 1 {
		t.Fatal("unlisted model sent")
	}
}
func TestRateLimitNoFallback(t *testing.T) {
	calls := 0
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("x-request-id", "req_test")
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":{"code":"subscription_sharing_usage_limit_exceeded","message":"test-canary-token"}}`)
	})
	_, e := c.Models(context.Background())
	var ae *APIError
	if !errors.As(e, &ae) || ae.Status != 429 || ae.Code != "subscription_sharing_usage_limit_exceeded" || ae.RequestID != "req_test" || calls != 1 || strings.Contains(e.Error(), "test-canary-token") {
		t.Fatalf("bad error %v", e)
	}
}
func TestStreamFailure(t *testing.T) {
	cases := []string{"", "data: [DONE]\n\n", "data: {\"type\":\"response.incomplete\"}\n\n", "data: {\"type\":\"response.failed\"}\n\n", "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"failed\"}}\n\n", "data: {bad\n\n"}
	for _, s := range cases {
		if readSSE(strings.NewReader(s), func(string) error { return nil }) == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	if e := readSSE(strings.NewReader("data: {\"type\":\"response.completed\",\r\ndata: \"response\":{\"status\":\"completed\"}}\r\n\r\n"), func(string) error { return nil }); e != nil {
		t.Fatal(e)
	}
}
func TestCancelDelta(t *testing.T) {
	sentinel := io.ErrClosedPipe
	if e := readSSE(strings.NewReader("data: {\"type\":\"response.output_text.delta\",\"delta\":\"a\"}\n\n"), func(string) error { return sentinel }); !errors.Is(e, sentinel) {
		t.Fatal(e)
	}
}
func TestNoRedirect(t *testing.T) {
	calls := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer target.Close()
	c := fake(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) })
	if _, e := c.Models(context.Background()); e == nil || calls != 0 {
		t.Fatalf("redirect followed %v %d", e, calls)
	}
}
func TestChildEnv(t *testing.T) {
	got := childEnv([]string{"PATH=/bin", "access_token=old", "REFRESH_TOKEN=secret", "CWL_LOCAL_TOKEN=secret", "OPENAI_API_KEY=secret", "HOME=/home/x"}, "new")
	want := []string{"PATH=/bin", "HOME=/home/x", "ACCESS_TOKEN=new"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	a := strings.Join(AppServerArgs(), " ")
	if !strings.Contains(a, "https://api.openai.com/v1") || !strings.Contains(a, `supports_websockets=false`) || strings.Contains(a, "danger-full-access") {
		t.Fatal(a)
	}
}

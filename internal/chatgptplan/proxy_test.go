package chatgptplan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const loopbackToken = "0123456789abcdef0123456789abcdef"

func proxyFixture(t *testing.T) (*Store, string, *Proxy) {
	t.Helper()
	st := testStore(t)
	acct, err := st.Save(profileFor("user@example.com", time.Now().Add(time.Hour)), "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewProxy(loopbackToken, st, acct.Label)
	if err != nil {
		t.Fatal(err)
	}
	return st, acct.Label, p
}

func TestProxyHealthAndAuth(t *testing.T) {
	_, _, p := proxyFixture(t)
	srv := httptest.NewServer(p.Handler())
	defer srv.Close()
	res, err := http.Get(srv.URL + "/health")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("health: %v %d", err, res.StatusCode)
	}
	var health map[string]any
	_ = json.NewDecoder(res.Body).Decode(&health)
	res.Body.Close()
	if health["backend"] != "chatgpt-plan" || health["plan_enabled"] != true {
		t.Fatalf("health: %v", health)
	}
	if health["instance"] != TokenID(loopbackToken) || TokenID("another-token") == TokenID(loopbackToken) {
		t.Fatalf("health does not identify the loopback bearer: %v", health)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/v1/models", nil)
	res, err = http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 401 {
		t.Fatalf("unauthenticated models: %v %d", err, res.StatusCode)
	}
	res.Body.Close()
}

func TestProxyModelsAndStream(t *testing.T) {
	st, label, p := proxyFixture(t)
	st.Refresh = func(context.Context, Profile) (Profile, error) {
		t.Fatal("fresh grant must not refresh")
		return Profile{}, nil
	}
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer access-1" {
			t.Error("wrong upstream bearer")
		}
		switch r.URL.Path {
		case "/models":
			fmt.Fprint(w, modelsJSON)
		case "/responses":
			body, _ := io.ReadAll(r.Body)
			var doc map[string]any
			_ = json.Unmarshal(body, &doc)
			if doc["model"] != "model-a" || doc["store"] != false || doc["stream"] != true {
				t.Errorf("invalid forwarded body: %s", body)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	p.Upstream = upstream.URL
	p.HTTP = upstream.Client()
	srv := httptest.NewServer(p.Handler())
	defer srv.Close()

	res := proxyDo(t, "GET", srv.URL+"/v1/models", nil)
	var list struct {
		Object string `json:"object"`
		Data   []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil || list.Object != "list" || len(list.Data) != 2 || list.Data[0].ID != "model-a" {
		t.Fatalf("models: %+v %v", list, err)
	}
	res.Body.Close()

	body := []byte(`{"model":"model-a","input":[{"role":"user","content":"hi"}],"store":true,"stream":false}`)
	res = proxyDo(t, "POST", srv.URL+"/v1/responses", body)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("stream: %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	stream, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(stream), "response.completed") || !strings.Contains(string(stream), "hello") {
		t.Fatalf("stream body: %s", stream)
	}
	if calls.Load() < 2 {
		t.Fatalf("upstream calls: %d", calls.Load())
	}
	if label == "" {
		t.Fatal("fixture lost the label")
	}
}

func TestProxyRejectsUnknownModelAndPreviousResponse(t *testing.T) {
	_, _, p := proxyFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			fmt.Fprint(w, modelsJSON)
			return
		}
		t.Error("responses must not be forwarded")
	}))
	defer upstream.Close()
	p.Upstream = upstream.URL
	p.HTTP = upstream.Client()
	srv := httptest.NewServer(p.Handler())
	defer srv.Close()

	res := proxyDo(t, "POST", srv.URL+"/v1/responses", []byte(`{"model":"hidden","input":[]}`))
	if res.StatusCode != 400 {
		t.Fatalf("unknown model status %d", res.StatusCode)
	}
	res.Body.Close()
	res = proxyDo(t, "POST", srv.URL+"/v1/responses", []byte(`{"model":"model-a","previous_response_id":"x","input":[]}`))
	if res.StatusCode != 400 {
		t.Fatalf("previous_response_id status %d", res.StatusCode)
	}
	res.Body.Close()
}

func TestProxyRefreshesOnceOn401(t *testing.T) {
	st, label, p := proxyFixture(t)
	var version atomic.Int32
	version.Store(1)
	st.Refresh = func(_ context.Context, old Profile) (Profile, error) {
		old.Grant = Grant{AccessToken: "access-2", Scope: DirectScope, ExpiresAt: time.Now().Add(time.Hour)}
		old.RefreshToken = "refresh-2"
		return old, nil
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			fmt.Fprint(w, modelsJSON)
		case "/responses":
			if r.Header.Get("Authorization") == "Bearer access-1" {
				version.Store(2)
				w.WriteHeader(401)
				fmt.Fprint(w, `{"error":{"code":"token_expired"}}`)
				return
			}
			if r.Header.Get("Authorization") != "Bearer access-2" {
				t.Errorf("retry used %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		}
	}))
	defer upstream.Close()
	p.Upstream = upstream.URL
	p.HTTP = upstream.Client()
	srv := httptest.NewServer(p.Handler())
	defer srv.Close()
	res := proxyDo(t, "POST", srv.URL+"/v1/responses", []byte(`{"model":"model-a","input":[]}`))
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), "response.completed") || version.Load() != 2 {
		t.Fatalf("refresh retry: %d %s version=%d", res.StatusCode, body, version.Load())
	}
	saved, _ := st.Profile(label)
	if saved.Grant.AccessToken != "access-2" || saved.RefreshToken != "refresh-2" {
		t.Fatalf("refreshed profile not saved: %+v", saved)
	}
}

func proxyDo(t *testing.T, method, url string, body []byte) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+loopbackToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

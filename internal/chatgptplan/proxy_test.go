package chatgptplan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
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
	req, _ = http.NewRequest("GET", srv.URL+"/v1/models", nil)
	req.Header.Set("Authorization", loopbackToken)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("authorization without Bearer scheme: %d", res.StatusCode)
	}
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

func TestProxyStreamTermination(t *testing.T) {
	const delta = "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n"
	const failure = "data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":\"rate_limit_exceeded\"}}}\n\n"
	const complete = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"
	for _, tc := range []struct {
		name, stream, want, absent string
		status                     int
	}{
		{"empty", "", "upstream_unavailable", "data:", 502},
		{"truncated frame", delta + strings.TrimSuffix(complete, "\n"), "stream_interrupted", "response.completed", 200},
		{"sentinel", delta + "data: [DONE]\n\n", "stream_interrupted", "[DONE]", 200},
		{"invalid terminal", delta + strings.Replace(complete, `"status":"completed"`, `"status":"failed"`, 1), "stream_interrupted", "response.completed", 200},
		{"upstream failure", delta + failure + complete, failure, "response.completed", 200},
		{"upstream completion", delta + complete + failure, complete, "response.failed", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, p := proxyFixture(t)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/models" {
					fmt.Fprint(w, modelsJSON)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, tc.stream)
			}))
			defer upstream.Close()
			p.Upstream, p.HTTP = upstream.URL, upstream.Client()
			req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"model-a"}`))
			req.Header.Set("Authorization", "Bearer "+loopbackToken)
			rec := httptest.NewRecorder()
			p.Handler().ServeHTTP(rec, req)
			got := rec.Body.String()
			if rec.Code != tc.status || !strings.Contains(got, tc.want) || strings.Contains(got, tc.absent) {
				t.Fatalf("status %d, body %q", rec.Code, got)
			}
		})
	}
}

func TestProxyPreservesRefusalsAndRejectsExpiredCatalog(t *testing.T) {
	_, _, p := proxyFixture(t)
	var modelStatus, responses atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			if status := modelStatus.Load(); status != 0 {
				w.WriteHeader(int(status))
				fmt.Fprint(w, `{"error":{"code":"entitlement_revoked"}}`)
				return
			}
			fmt.Fprint(w, modelsJSON)
			return
		}
		responses.Add(1)
		w.Header().Set("X-Request-ID", "req_fixture")
		w.Header().Set("Retry-After", "14")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"code":"usage_limit","param":"model","message":"user content and access-1"}}`)
	}))
	defer upstream.Close()
	p.Upstream, p.HTTP = upstream.URL, upstream.Client()

	send := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"model-a"}`))
		req.Header.Set("Authorization", "Bearer "+loopbackToken)
		rec := httptest.NewRecorder()
		p.Handler().ServeHTTP(rec, req)
		return rec
	}
	first := send()
	if first.Code != 429 || first.Header().Get("X-Request-ID") != "req_fixture" || first.Header().Get("Retry-After") != "14" ||
		!strings.Contains(first.Body.String(), `"code":"usage_limit"`) ||
		!strings.Contains(first.Body.String(), `"param":"model"`) ||
		strings.Contains(first.Body.String(), "access-1") {
		t.Fatalf("refusal: %d %s", first.Code, first.Body.String())
	}
	p.mu.Lock()
	p.at = time.Now().Add(-6 * time.Minute)
	p.mu.Unlock()
	modelStatus.Store(http.StatusForbidden)
	second := send()
	if second.Code != 403 || !strings.Contains(second.Body.String(), "entitlement_revoked") || responses.Load() != 1 {
		t.Fatalf("expired catalog accepted: %d %s, upstream turns %d", second.Code, second.Body.String(), responses.Load())
	}
}

func TestProxyReleasesTurnSlotOnCancellation(t *testing.T) {
	_, _, p := proxyFixture(t)
	p.MaxConcurrent = 1
	started := make(chan struct{})
	stopped := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			fmt.Fprint(w, modelsJSON)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer upstream.Close()
	p.Upstream, p.HTTP = upstream.URL, upstream.Client()
	h := p.Handler()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request := func(ctx context.Context) *http.Request {
		req := httptest.NewRequestWithContext(ctx, "POST", "/v1/responses", strings.NewReader(`{"model":"model-a"}`))
		req.Header.Set("Authorization", "Bearer "+loopbackToken)
		return req
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(httptest.NewRecorder(), request(ctx))
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first turn never reached upstream")
	}
	busy := httptest.NewRecorder()
	h.ServeHTTP(busy, request(ctx))
	if busy.Code != 503 || !strings.Contains(busy.Body.String(), "proxy_busy") {
		t.Fatalf("second turn passed concurrency limit: %d %s", busy.Code, busy.Body.String())
	}
	cancel()
	for _, ch := range []chan struct{}{stopped, done} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("cancel did not stop the turn")
		}
	}
	free := httptest.NewRecorder()
	invalid := httptest.NewRequest("POST", "/v1/responses", strings.NewReader("{}"))
	invalid.Header.Set("Authorization", "Bearer "+loopbackToken)
	h.ServeHTTP(free, invalid)
	if free.Code != 400 {
		t.Fatalf("slot was not released: %d", free.Code)
	}
}

// TestPlanProxyLocalLatency measures two loopback HTTP hops and terminal SSE
// processing for a warm catalog. The fixture performs no inference.
func TestPlanProxyLocalLatency(t *testing.T) {
	if os.Getenv("CWL_BENCH") != "1" {
		t.Skip("set CWL_BENCH=1 to measure the Plan fixture")
	}
	_, _, p := proxyFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			fmt.Fprint(w, modelsJSON)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, mockResponsesSSE)
	}))
	defer upstream.Close()
	p.Upstream, p.HTTP = upstream.URL, upstream.Client()
	server := httptest.NewServer(p.Handler())
	defer server.Close()
	measure := func() time.Duration {
		t.Helper()
		start := time.Now()
		res := proxyDo(t, "POST", server.URL+"/v1/responses", []byte(`{"model":"model-a","input":"fixture"}`))
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || !bytes.Contains(body, []byte("response.completed")) {
			t.Fatalf("fixture turn: status %d, error %v", res.StatusCode, err)
		}
		return time.Since(start)
	}
	_ = measure()
	samples := make([]time.Duration, 100)
	for i := range samples {
		samples[i] = measure()
	}
	slices.Sort(samples)
	t.Logf("Plan fixture: n=%d p50=%v p95=%v max=%v", len(samples), samples[49], samples[94], samples[99])
}

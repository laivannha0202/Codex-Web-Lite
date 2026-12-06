package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestRuntimeOwnsInstanceOnLoopback(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gateway")
	opened := make(chan string, 2)
	browser := func(target string) error {
		opened <- target
		return nil
	}
	options := runtimeOptions{address: "127.0.0.1:0", dataDir: dir, provider: defaultProvider, timeout: time.Second, browser: browser}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, options) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Gateway shutdown: %v", err)
			}
		case <-time.After(6 * time.Second):
			t.Error("Gateway failed to stop")
		}
	})
	base, err := runningInstance(ctx, dir)
	if err != nil || base == "http://"+options.address {
		t.Fatalf("instance proof: %q %v", base, err)
	}
	headless := options
	headless.browser = nil
	if err := run(ctx, headless); !errors.Is(err, errInstanceRunning) {
		t.Fatalf("second runtime did not refuse ownership: %v", err)
	}
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	res, err := client.Get(base + "/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("Gateway health: %d", res.StatusCode)
	}
	checkOpenedDashboard := func() {
		t.Helper()
		var target string
		select {
		case target = <-opened:
		case <-time.After(4 * time.Second):
			t.Fatal("launcher did not open Dashboard")
		}
		// Keep the ticket out of test diagnostics, including errors from Do.
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			t.Fatal("launcher produced an invalid URL")
		}
		noRedirect := *client
		noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		res, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal("bootstrap request failed")
		}
		res.Body.Close()
		cookies := res.Cookies()
		if res.StatusCode != 303 || res.Header.Get("Location") != "/" || len(cookies) != 1 {
			t.Fatalf("bootstrap returned %d", res.StatusCode)
		}
		req, _ = http.NewRequestWithContext(ctx, http.MethodGet, base+"/", nil)
		req.AddCookie(cookies[0])
		res, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if err != nil || res.StatusCode != 200 || !bytes.Contains(body, []byte(`action="/admin/web"`)) ||
			!bytes.Contains(body, []byte("AUTOMATIC_WEB_BACKEND_BLOCKED")) ||
			bytes.Contains(body, []byte(`action="/admin/plan"`)) ||
			!bytes.Contains(body, []byte(`name="runtime_key" type="password"`)) {
			t.Fatal("browser did not reach the authenticated Dashboard")
		}
	}
	checkOpenedDashboard()
	if err := run(ctx, options); err != nil {
		t.Fatal(err)
	}
	checkOpenedDashboard()
}

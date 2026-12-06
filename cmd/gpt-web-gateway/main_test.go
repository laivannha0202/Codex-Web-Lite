package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestSelectClaudeLaunchUsesExplicitClientOptions(t *testing.T) {
	t.Setenv("GATEWAY_CLIENT_KEY", "inherited-key-fixture")
	project := filepath.Join(t.TempDir(), "Dự án thử")
	for _, tc := range []struct {
		name                              string
		claude                            bool
		project, workspace, model, resume string
		want                              claudeLaunch
		wantError                         bool
	}{
		{name: "dashboard", want: claudeLaunch{}},
		{name: "folder drop", project: project, want: claudeLaunch{project: project}},
		{name: "terminal working directory", claude: true, want: claudeLaunch{project: "."}},
		{name: "terminal selected workspace", claude: true, workspace: project, want: claudeLaunch{project: project}},
		{name: "legacy explicit model", claude: true, model: "manual", want: claudeLaunch{legacy: true}},
		{name: "legacy resume", claude: true, model: "manual", resume: "session", want: claudeLaunch{legacy: true}},
		{name: "ambiguous project and legacy model", claude: true, project: project, model: "manual", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := selectClaudeLaunch(tc.claude, tc.project, tc.workspace, tc.model, tc.resume)
			if (err != nil) != tc.wantError || got != tc.want {
				t.Fatalf("selectClaudeLaunch = %+v, %v; want %+v, error=%v", got, err, tc.want, tc.wantError)
			}
		})
	}
}

func TestRuntimeRecoversFromOccupiedDefaultPort(t *testing.T) {
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = occupied.Close() })
	options := runtimeOptions{
		address: occupied.Addr().String(), dataDir: t.TempDir(), provider: defaultProvider, timeout: time.Second,
	}
	if err := run(t.Context(), options); err == nil {
		t.Fatal("Gateway unexpectedly bound the explicitly occupied port")
	}
	options.fallbackPort = true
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
	base, err := runningInstance(ctx, options.dataDir)
	if err != nil || base == "http://"+options.address {
		t.Fatalf("Gateway did not prove ownership on a fallback loopback port: %q %v", base, err)
	}
}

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

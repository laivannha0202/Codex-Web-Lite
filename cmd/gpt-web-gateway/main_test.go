package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestRuntimeOwnsInstanceOnLoopback(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	dir := filepath.Join(t.TempDir(), "gateway")
	options := runtimeOptions{address: addr, dataDir: dir, provider: "plan", password: "test-password-exclusive-instance", timeout: time.Second}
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
	if err != nil || base != "http://"+addr {
		t.Fatalf("instance proof: %q %v", base, err)
	}
	if err := run(ctx, options); !errors.Is(err, errInstanceRunning) {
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
}

package chatgptplan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPlanRuntimeKeepsConcurrentLeases(t *testing.T) {
	st := testStore(t)
	account, err := st.Save(profileFor("runtime@example.com", time.Now().Add(time.Hour)), "")
	if err != nil {
		t.Fatal(err)
	}
	reached := make(chan struct{}, 2)
	proceed := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			fmt.Fprint(w, `{"models":[{"slug":"gpt-6.2-sol","visibility":"list"}]}`)
		case "/responses":
			select {
			case <-proceed:
			default:
				reached <- struct{}{}
				select {
				case <-proceed:
				case <-r.Context().Done():
					return
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, mockResponsesSSE)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	proxy, err := NewProxy(loopbackToken, st, account.Label)
	if err != nil {
		t.Fatal(err)
	}
	proxy.Upstream, proxy.HTTP = upstream.URL, upstream.Client()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if _, err := AcquireRuntime(ctx, addr, loopbackToken, account); !errors.Is(err, ErrRuntimeAbsent) {
		t.Fatalf("free port did not report an absent runtime: %v", err)
	}
	const idle = 800 * time.Millisecond
	done := make(chan error, 1)
	go func() { done <- proxy.ServeRuntime(ctx, addr, account, idle) }()
	type result struct {
		lease *RuntimeLease
		err   error
	}
	sessions := make(chan result, 2)
	for range 2 {
		go func() {
			for {
				lease, err := AcquireRuntime(ctx, addr, loopbackToken, account)
				if !errors.Is(err, ErrRuntimeAbsent) {
					sessions <- result{lease, err}
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
	}
	first, second := <-sessions, <-sessions
	if first.err != nil || second.err != nil {
		t.Fatalf("lease acquisition: %v, %v", first.err, second.err)
	}
	defer first.lease.Release()
	defer second.lease.Release()
	wrong := account
	wrong.Subject = "different-account"
	if lease, err := AcquireRuntime(ctx, addr, loopbackToken, wrong); err == nil {
		lease.Release()
		t.Fatal("runtime accepted a different registration")
	}
	other, err := NewProxy(loopbackToken, st, account.Label)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.ServeRuntime(ctx, addr, account, idle); err == nil {
		t.Fatal("two runtime workers owned the same Windows port")
	}
	turn := func(lease *RuntimeLease) error {
		req, err := http.NewRequestWithContext(lease.Context, http.MethodPost, "http://"+addr+"/v1/responses",
			strings.NewReader(`{"model":"gpt-6.2-sol","input":[]}`))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+loopbackToken)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			return err
		}
		if res.StatusCode != 200 || !strings.Contains(string(body), "response.completed") {
			return fmt.Errorf("mock turn failed: HTTP %d %s", res.StatusCode, body)
		}
		return nil
	}
	turnA, turnB := make(chan error, 1), make(chan error, 1)
	go func() { turnA <- turn(first.lease) }()
	go func() { turnB <- turn(second.lease) }()
	for range 2 {
		select {
		case <-reached:
		case <-ctx.Done():
			t.Fatal("two mock turns did not run concurrently")
		}
	}
	close(proceed)
	if err := errors.Join(<-turnA, <-turnB); err != nil {
		t.Fatal(err)
	}
	first.lease.Release()
	select {
	case err := <-done:
		t.Fatalf("runtime stopped while session B was active: %v", err)
	case <-time.After(2 * idle):
	}
	if err := turn(second.lease); err != nil {
		t.Fatalf("session B lost its provider: %v", err)
	}
	second.lease.Release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * idle):
		t.Fatal("runtime did not shut down on idle after both sessions closed")
	}
}

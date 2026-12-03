package chatgptplan

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func revocationServer(t *testing.T, failures int32) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": srv.URL, "revocation_endpoint": srv.URL + "/revoke"})
	})
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("token") != "refresh" || r.Form.Get("token_type_hint") != "refresh_token" || r.Form.Get("client_id") != "oaiapp_test" {
			t.Error("invalid revocation form")
		}
		if n <= failures {
			w.WriteHeader(503)
			fmt.Fprint(w, "unavailable")
			return
		}
		w.WriteHeader(200)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestRevokeRetriesAndSucceeds(t *testing.T) {
	old := revocationBackoff
	revocationBackoff = time.Millisecond
	defer func() { revocationBackoff = old }()
	srv, calls := revocationServer(t, 2)
	p := Profile{Registration: Registration{ClientID: "oaiapp_test", Subject: "sub"}, RefreshToken: "refresh"}
	if err := revoke(context.Background(), p, srv.URL, srv.Client()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestRevokeRefusesBadEndpointMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": "https://other.example", "revocation_endpoint": "https://other.example/revoke"})
	}))
	defer srv.Close()
	p := Profile{Registration: Registration{ClientID: "oaiapp_test"}, RefreshToken: "refresh"}
	if err := revoke(context.Background(), p, srv.URL, srv.Client()); err == nil {
		t.Fatal("issuer mismatch accepted")
	}
}

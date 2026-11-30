package events

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// TestSubscribeVerifiesSignsAndDelivers is the one end-to-end check of the
// documented flow: hidden challenge → signed subscription → signed task.ready
// with a real event id, no duplicate on republish, and unsubscribe stopping it.
func TestSubscribeVerifiesSignsAndDelivers(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	var challenge string
	got := make(chan Event, 4)
	sigOK := false

	// The callback is on loopback; production refuses that. This test pins the
	// signing and challenge behaviour, so it overrides the transport check.
	dst := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := new(strings.Builder)
		_, _ = io.Copy(body, r.Body)
		raw := []byte(body.String())
		gotID := r.Header.Get("webhook-id")
		ts := r.Header.Get("webhook-timestamp")
		mac := hmac.New(sha256.New, []byte("0123456789abcdef0123456789abcdef"))
		mac.Write([]byte(gotID + "." + ts + "."))
		mac.Write(raw)
		want := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
		sigOK = hmac.Equal([]byte(want), []byte(r.Header.Get("webhook-signature")))

		var probe struct {
			Type      string `json:"type"`
			Challenge string `json:"challenge"`
		}
		if json.Unmarshal(raw, &probe) == nil && probe.Type == "verification" {
			challenge = probe.Challenge
			_ = json.NewEncoder(w).Encode(map[string]string{"challenge": probe.Challenge})
			return
		}
		var ev Event
		_ = json.Unmarshal(raw, &ev)
		got <- ev
		w.WriteHeader(http.StatusAccepted)
	}))
	defer dst.Close()

	t.Setenv("CWL_HOME", t.TempDir())
	store, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(t.TempDir(), store, nil)
	if err != nil {
		t.Fatal(err)
	}

	srv.client.Transport = dst.Client().Transport

	params, _ := json.Marshal(SubscribeParams{Name: TaskReady,
		Arguments: json.RawMessage(`{"workspace":"D:\\Code"}`),
		Delivery:  Delivery{Mode: "webhook", URL: dst.URL, Secret: "whsec_" + key}})
	out, err := srv.ServeMCP(context.Background(), "events/subscribe", params)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	res := out.(Result)
	if res.ID == "" || res.RefreshBefore == "" {
		t.Fatalf("subscribe result = %+v", res)
	}
	if challenge == "" {
		t.Fatal("no verification challenge was sent")
	}
	if !sigOK {
		t.Fatal("verification request was not signed with the subscription secret")
	}

	// A task in another workspace is filtered out before delivery.
	if n := srv.Publish("evt_other", TaskReady, map[string]string{"task_id": "t2", "workspace": `C:\Elsewhere`}); n != 0 {
		t.Fatalf("filter ignored: published to %d", n)
	}
	if n := srv.Publish("evt_1", TaskReady, map[string]string{"task_id": "t1", "workspace": `D:\Code`}); n != 1 {
		t.Fatalf("published to %d subscriptions, want 1", n)
	}
	if n := srv.Publish("evt_1", TaskReady, map[string]string{"task_id": "t1"}); n != 0 {
		t.Fatal("republishing one event id delivered twice")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Run(ctx)
	ev := <-got
	if ev.EventID != "evt_1" || ev.Name != TaskReady || !sigOK {
		t.Fatalf("delivered %+v signed=%v", ev, sigOK)
	}
	var data map[string]string
	if err := json.Unmarshal(ev.Data, &data); err != nil || data["task_id"] != "t1" {
		t.Fatalf("event data = %s", ev.Data)
	}
	if !strings.Contains(string(ev.Data), `"workspace":"D:\\Code"`) {
		t.Fatalf("event data lost the workspace: %s", ev.Data)
	}

	if err := srv.Unsubscribe(res.ID); err != nil {
		t.Fatalf("unsubscribe: %v", err)
	}
	if n := srv.Publish("evt_2", TaskReady, map[string]string{"task_id": "t2", "workspace": `D:\Code`}); n != 0 {
		t.Fatal("unsubscribed delivery still queued")
	}
}

// TestDiscoveryAdvertisesEvents pins the capability splice that makes ChatGPT
// discover the events surface at all.
func TestDiscoveryAdvertisesEvents(t *testing.T) {
	body := []byte(`{"jsonrpc":"2.0","id":1,"result":{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}}}}`)
	out := string(addEventsCapability(body))
	if !strings.Contains(out, `"events":{}`) || !strings.Contains(out, `"tools":{}`) {
		t.Fatalf("capabilities = %s", out)
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("splice produced invalid JSON: %s", out)
	}
}

// TestPublicAddressRefusesLocalDestinations is the SSRF floor.
func TestPublicAddressRefusesLocalDestinations(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "192.168.1.1", "::1", "100.64.0.1"} {
		ip := mustAddr(t, raw)
		if publicAddress(ip) {
			t.Errorf("%s accepted as a callback destination", raw)
		}
	}
	if !publicAddress(mustAddr(t, "93.184.216.34")) {
		t.Error("a public address was refused")
	}
	if _, err := checkURL("http://example.com/hook"); err == nil {
		t.Error("plain http callback accepted")
	}
}

func mustAddr(t *testing.T, raw string) netip.Addr {
	t.Helper()
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		t.Fatal(err)
	}
	return ip
}

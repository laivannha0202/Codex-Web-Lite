package rpc

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// shortWriter accepts only the first n bytes of every frame, standing in for a
// pipe that closes mid-write.
type shortWriter struct {
	mu   sync.Mutex
	n    int
	seen []byte
}

func (w *shortWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(p) <= w.n {
		w.seen = append(w.seen, p...)
		return len(p), nil
	}
	w.seen = append(w.seen, p[:w.n]...)
	return w.n, nil
}

// TestShortWriteRetiresConnection covers a partial write: the frame is not
// silently truncated on a stream that keeps accepting, and the connection is
// retired so no later call queues behind it.
func TestShortWriteRetiresConnection(t *testing.T) {
	w := &shortWriter{n: 4}
	c := NewConn(strings.NewReader(""), w, nil)
	defer c.Close()
	if err := c.Notify("x", map[string]string{"p": strings.Repeat("a", 64)}); err == nil {
		t.Fatal("a short write was reported as success")
	}
	select {
	case <-c.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("connection stayed open after a short write")
	}
	if _, err := c.Call(context.Background(), "later", nil); err == nil {
		t.Fatal("a call on a broken sink did not fail fast")
	}
}

// TestResponseToCancelledCallIsAnswered covers a response arriving after its
// caller gave up: the frame carries an id, so it must be answered rather than
// echoed back as a request.
func TestResponseToCancelledCallIsAnswered(t *testing.T) {
	p := newPipePair()
	defer p.close()
	c := NewConn(p.clientRead, p.clientWrite, &recorder{})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Call(ctx, "cancelled", nil); err == nil {
		t.Fatal("expected the call to be cancelled")
	}
	req := p.nextRequest(t)
	id := req["id"].(float64)
	p.server(`{"id":` + jsonNum(id) + `,"result":{"late":true}}` + "\n")
	reply := p.awaitFrame(t, id)
	if _, ok := reply["error"].(map[string]any); !ok {
		t.Fatalf("late response was not answered: %v", reply)
	}
	// The reader must still be usable afterwards.
	if err := c.Notify("still/here", nil); err != nil {
		t.Fatalf("notify after a late response: %v", err)
	}
}

// awaitID waits for the frame whose id has the given string form, which covers
// both the numeric and the quoted spelling of one id.
func awaitID(t *testing.T, p *pipePair, want string) map[string]any {
	t.Helper()
	for range 8 {
		m := p.nextRequest(t)
		var got string
		switch v := m["id"].(type) {
		case float64:
			got = strconv.FormatFloat(v, 'f', -1, 64)
		case string:
			got = v
		}
		if got == want {
			return m
		}
	}
	t.Fatalf("no frame with id %q", want)
	return nil
}

// TestStringAndIntIDShareIdentity covers protocol canonicalization: "7" and 7 are
// one request identity, so the handler runs once and one answer is replayed.
func TestStringAndIntIDShareIdentity(t *testing.T) {
	p := newPipePair()
	defer p.close()
	var calls int
	var mu sync.Mutex
	h := handlerFuncs{
		request: func(_ context.Context, _ Message, reply func(any, *Error)) {
			mu.Lock()
			calls++
			mu.Unlock()
			reply(map[string]string{"decision": "accept"}, nil)
		},
		notify: func(string, json.RawMessage) {},
	}
	c := NewConn(p.clientRead, p.clientWrite, h)
	p.server(`{"id":"7","method":"x/y","params":{}}` + "\n")
	first := awaitID(t, p, "7")
	// The retransmission is answered from the memo: same reply, same followup.
	waitFor(t, func() bool { return !c.memoInUse("7") }, "answer to settle")
	p.server(`{"id":7,"method":"x/y","params":{}}` + "\n")
	second := awaitID(t, p, "7")
	if first["followup"] != second["followup"] {
		t.Fatalf("replayed answer differs: %v then %v", first, second)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("handler ran %d times for one canonical id", calls)
	}
}

// TestResponseHookIsScopedToItsRequest covers a hook bound to one call: it must
// observe that call's result and no other.
func TestResponseHookIsScopedToItsRequest(t *testing.T) {
	p := newPipePair()
	defer p.close()
	c := NewConn(p.clientRead, p.clientWrite, &recorder{})
	var mu sync.Mutex
	var seen []string
	done := make(chan error, 2)
	go func() {
		_, err := c.CallOpt(context.Background(), "hooked", nil, WithResponseHook(func(res json.RawMessage) {
			mu.Lock()
			seen = append(seen, string(res))
			mu.Unlock()
		}))
		done <- err
	}()
	go func() {
		_, err := c.Call(context.Background(), "plain", nil)
		done <- err
	}()
	ids := map[string]float64{}
	for range 2 {
		m := p.nextRequest(t)
		ids[m["method"].(string)] = m["id"].(float64)
	}
	p.server(`{"id":` + jsonNum(ids["plain"]) + `,"result":{"v":"plain"}}` + "\n")
	p.server(`{"id":` + jsonNum(ids["hooked"]) + `,"result":{"v":"hooked"}}` + "\n")
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("call: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("call did not return")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0] != `{"v":"hooked"}` {
		t.Fatalf("hook saw %v, want only its own request's result", seen)
	}
}

// stallHandler blocks inside Notify, standing in for a handler that tries to
// wait for a consumer from the protocol reader.
type stallHandler struct{ block chan struct{} }

func (h stallHandler) Request(context.Context, Message, func(any, *Error)) {}
func (h stallHandler) Notify(string, json.RawMessage)                      { <-h.block }

// TestStalledNotifyRetiresConnection covers a handler that blocks the reader
// past the read timeout: the connection is retired explicitly instead of
// silently dropping every frame behind it.
func TestStalledNotifyRetiresConnection(t *testing.T) {
	p := newPipePair()
	defer p.close()
	block := make(chan struct{})
	defer close(block)
	c := NewConn(p.clientRead, p.clientWrite, stallHandler{block: block})
	c.SetReadTimeout(150 * time.Millisecond)
	p.server(`{"method":"item/agentMessage/delta","params":{}}` + "\n")
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a stalled handler held the connection open")
	}
}

// TestReplayWindowKeepsActiveIDs covers the replay bound: ids still executing
// are never evicted, so a retransmitted approval in flight is not re-executed.
func TestReplayWindowKeepsActiveIDs(t *testing.T) {
	p := newPipePair()
	defer p.close()
	var mu sync.Mutex
	block := make(chan struct{})
	var owned int
	h := handlerFuncs{
		request: func(_ context.Context, m Message, _ func(any, *Error)) {
			if m.Method != "x/y" {
				return // filler ids answer with the unsupported-method error
			}
			mu.Lock()
			owned++
			mu.Unlock()
			<-block
		},
		notify: func(string, json.RawMessage) {},
	}
	_ = NewConn(p.clientRead, p.clientWrite, h)
	defer close(block)
	p.server(`{"id":1,"method":"x/y","params":{}}` + "\n")
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return owned == 1
	}, "first request to start")
	// Fill the memo with known-answered ids, which must not evict id 1.
	for i := 2; i <= ReplayWindow+8; i++ {
		p.server(`{"id":` + itoa(i) + `,"method":"nope/x","params":{}}` + "\n")
	}
	p.server(`{"id":1,"method":"x/y","params":{}}` + "\n")
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if owned != 1 {
		t.Fatalf("an in-flight id was evicted and re-executed (%d executions)", owned)
	}
}

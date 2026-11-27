package rpc

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// TestReaderKeepsRunningWhileHandlerBlocks is the regression for the defect
// where a server request awaiting terminal input stalled the protocol reader:
// notifications behind it were never decoded and the turn appeared to hang.
func TestReaderKeepsRunningWhileHandlerBlocks(t *testing.T) {
	p := newPipePair()
	defer p.close()
	block := make(chan struct{})
	release := sync.OnceFunc(func() { close(block) })
	defer release()
	var mu sync.Mutex
	var notes []string
	h := handlerFuncs{
		request: func(_ context.Context, _ Message, reply func(any, *Error)) {
			<-block // stands in for a human at an approval prompt
			reply(map[string]string{"decision": "decline"}, nil)
		},
		notify: func(method string, _ json.RawMessage) {
			mu.Lock()
			notes = append(notes, method)
			mu.Unlock()
		},
	}
	_ = NewConn(p.clientRead, p.clientWrite, h)
	p.server(`{"id":1,"method":"item/commandExecution/requestApproval","params":{}}` + "\n")
	p.server(`{"method":"item/agentMessage/delta","params":{"delta":"while-waiting"}}` + "\n")

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		saw := len(notes) > 0 && notes[0] == "item/agentMessage/delta"
		mu.Unlock()
		if saw {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("notification behind a blocked server request was never decoded")
		}
		time.Sleep(2 * time.Millisecond)
	}
	release()
}

// TestDuplicateServerRequestAnsweredOnce covers duplicate ids: the second frame
// must be refused explicitly, not executed twice.
func TestDuplicateServerRequestAnsweredOnce(t *testing.T) {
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
	_ = NewConn(p.clientRead, p.clientWrite, h)
	req := `{"id":42,"method":"x/y","params":{}}`
	p.server(req + "\n")
	first := p.awaitFrame(t, 42)
	if _, ok := first["result"].(map[string]any); !ok {
		t.Fatalf("first reply = %v", first)
	}
	p.server(req + "\n")
	second := p.awaitFrame(t, 42)
	// A retransmitted id is answered from the memo: the same reply, never a
	// contradictory one, and the handler still ran once.
	if _, ok := second["result"].(map[string]any); !ok || second["followup"] != first["followup"] {
		t.Fatalf("replayed reply = %v, first = %v", second, first)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("handler ran %d times for one request id", calls)
	}
}

// TestSaturatedRequestWorkersRefused covers queue overflow: extra requests are
// answered with the overload code instead of stalling the reader.
func TestSaturatedRequestWorkersRefused(t *testing.T) {
	p := newPipePair()
	defer p.close()
	block := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(block) })
	h := handlerFuncs{
		request: func(_ context.Context, _ Message, reply func(any, *Error)) {
			<-block
			reply(nil, nil)
		},
		notify: func(string, json.RawMessage) {},
	}
	_ = NewConn(p.clientRead, p.clientWrite, h)
	// Workers plus queue capacity stay accepted; the next frames are refused.
	total := defaultRequestWorkers*2 + 2
	for i := 1; i <= total; i++ {
		p.server(`{"id":` + itoa(i) + `,"method":"x/y","params":{}}` + "\n")
	}
	deadline := time.Now().Add(5 * time.Second)
	overloaded := 0
	answered := 0
	for answered < total {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d requests answered (overloaded %d)", answered, total, overloaded)
		}
		var frame map[string]any
		select {
		case frame = <-p.reqCh:
		case <-time.After(100 * time.Millisecond):
			continue
		}
		if frame == nil {
			t.Fatal("server read side closed")
		}
		answered++
		if e, ok := frame["error"].(map[string]any); ok && e["code"].(float64) == ErrOverloaded {
			overloaded++
			// Refusals prove the bound; release the held requests so the
			// accepted ones can answer and the reader can finish.
			once.Do(func() { close(block) })
		}
	}
	if overloaded == 0 {
		t.Fatal("saturated worker set never applied backpressure")
	}
}

// TestPendingLimitBoundsMemory covers the pending table bound.
func TestPendingLimitBoundsMemory(t *testing.T) {
	p := newPipePair()
	defer p.close()
	c := NewConn(p.clientRead, p.clientWrite, nil)
	c.SetMaxPending(1)
	go func() { _, _ = c.Call(context.Background(), "slow/one", nil) }()
	// Give the first call time to register.
	deadline := time.Now().Add(2 * time.Second)
	for c.pendingCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	_, err := c.Call(context.Background(), "second", nil)
	if err == nil {
		t.Fatal("second pending call was accepted past the limit")
	}
}

// TestLateDuplicateResponseIgnored covers a second response for one id: the
// waiter must already be gone and the frame dropped without a panic.
func TestLateDuplicateResponseIgnored(t *testing.T) {
	p := newPipePair()
	defer p.close()
	c := NewConn(p.clientRead, p.clientWrite, nil)
	res := make(chan error, 1)
	go func() {
		_, err := c.Call(context.Background(), "one", nil)
		res <- err
	}()
	req := p.nextRequest(t)
	id := req["id"].(float64)
	p.server(`{"id":` + itoa(int(id)) + `,"result":{}}` + "\n")
	p.server(`{"id":` + itoa(int(id)) + `,"result":{}}` + "\n")
	select {
	case err := <-res:
		if err != nil {
			t.Fatalf("call = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call did not return")
	}
	// The reader must still be alive and usable.
	p.server(`{"method":"still/here","params":{}}` + "\n")
}

// TestHandlerPanicStillAnswers covers a panicking handler: the server must get a
// response, otherwise the turn blocks forever.
func TestHandlerPanicStillAnswers(t *testing.T) {
	p := newPipePair()
	defer p.close()
	h := handlerFuncs{
		request: func(context.Context, Message, func(any, *Error)) { panic("boom") },
		notify:  func(string, json.RawMessage) {},
	}
	_ = NewConn(p.clientRead, p.clientWrite, h)
	p.server(`{"id":5,"method":"x/y","params":{}}` + "\n")
	reply := p.awaitFrame(t, 5)
	if _, ok := reply["error"].(map[string]any); !ok {
		t.Fatalf("panicking handler left the request unanswered: %v", reply)
	}
}

type handlerFuncs struct {
	request func(context.Context, Message, func(any, *Error))
	notify  func(string, json.RawMessage)
}

func (h handlerFuncs) Request(ctx context.Context, m Message, reply func(any, *Error)) {
	h.request(ctx, m, reply)
}

func (h handlerFuncs) Notify(method string, params json.RawMessage) { h.notify(method, params) }

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// memoInUse reports whether an answered id is still executing.
func (c *Conn) memoInUse(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.memo[key]
	return e != nil && e.inUse
}

// pendingCount is a test-only view of the pending table.
func (c *Conn) pendingCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

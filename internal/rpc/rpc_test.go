package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// pipePair is a real duplex stream: clientRead/clientWrite are the client end,
// server writes into serverWrite and reads client frames from reqCh.
type pipePair struct {
	clientRead  *io.PipeReader
	clientWrite *io.PipeWriter
	serverWrite *io.PipeWriter
	serverRead  *io.PipeReader
	reqCh       chan map[string]any
}

func newPipePair() *pipePair {
	srvToCliR, srvToCliW := io.Pipe()
	cliToSrvR, cliToSrvW := io.Pipe()
	p := &pipePair{
		clientRead:  srvToCliR,
		clientWrite: cliToSrvW,
		serverWrite: srvToCliW,
		serverRead:  cliToSrvR,
		reqCh:       make(chan map[string]any, 16),
	}
	go func() {
		br := bufio.NewReader(p.serverRead)
		for {
			line, err := br.ReadString('\n')
			if line != "" {
				var m map[string]any
				if json.Unmarshal([]byte(line), &m) == nil {
					p.reqCh <- m
				}
			}
			if err != nil {
				close(p.reqCh)
				return
			}
		}
	}()
	return p
}

// server writes one frame to the client.
func (p *pipePair) server(s string) {
	go p.serverWrite.Write([]byte(s))
}

// nextRequest blocks for the next frame the client sent.
func (p *pipePair) nextRequest(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m, ok := <-p.reqCh:
		if !ok {
			t.Fatal("client stream closed")
		}
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for client frame")
		return nil
	}
}

func (p *pipePair) close() {
	p.serverWrite.Close()
	p.clientWrite.Close()
}

type recorder struct {
	mu    sync.Mutex
	reqs  []Message
	notes []string
}

func (r *recorder) Request(_ context.Context, m Message, reply func(any, *Error)) {
	r.mu.Lock()
	r.reqs = append(r.reqs, m)
	r.mu.Unlock()
	reply(map[string]string{"decision": "decline"}, nil)
}

func (r *recorder) Notify(method string, params json.RawMessage) {
	r.mu.Lock()
	r.notes = append(r.notes, method)
	r.mu.Unlock()
}

func (r *recorder) saw(method string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range r.notes {
		if n == method {
			return true
		}
	}
	return false
}

// awaitFrame waits for the client frame that answers id.
func (p *pipePair) awaitFrame(t *testing.T, wantID float64) map[string]any {
	t.Helper()
	for range 8 {
		m := p.nextRequest(t)
		if id, ok := m["id"].(float64); ok && id == wantID {
			return m
		}
	}
	t.Fatalf("no frame with id %v", wantID)
	return nil
}

func waitFor(t *testing.T, cond func() bool, why string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", why)
}

// TestCallAndResponse covers the request round trip, including that the client
// frame carries method and id.
func TestCallAndResponse(t *testing.T) {
	p := newPipePair()
	defer p.close()
	c := NewConn(p.clientRead, p.clientWrite, &recorder{})
	go func() {
		m := p.nextRequest(t)
		id := m["id"].(float64)
		p.server(`{"id":` + jsonNum(id) + `,"result":{"ok":true}}` + "\n")
	}()
	raw, err := c.Call(context.Background(), "thread/start", map[string]any{"model": "m"})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if string(raw) != `{"ok":true}` {
		t.Fatalf("result = %s", raw)
	}
}

// TestPartialUTF8AndCoalescedFrames covers a frame split across writes
// mid-rune, and two frames delivered in one write.
func TestPartialUTF8AndCoalescedFrames(t *testing.T) {
	p := newPipePair()
	defer p.close()
	rec := &recorder{}
	_ = NewConn(p.clientRead, p.clientWrite, rec)
	payload := `{"method":"item/agentMessage/delta","params":{"delta":"hé→✓","n":1}}` + "\n" +
		`{"method":"turn/completed","params":{"turn":{"status":"completed"}}}` + "\n"
	go func() {
		cut := strings.Index(payload, "hé") + 2 // splits inside the é bytes
		p.serverWrite.Write([]byte(payload[:cut]))
		p.serverWrite.Write([]byte(payload[cut:]))
	}()
	waitFor(t, func() bool { return rec.saw("turn/completed") }, "both notifications")
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.notes) < 2 || rec.notes[0] != "item/agentMessage/delta" {
		t.Fatalf("order = %v", rec.notes)
	}
}

// TestOutOfOrderResponses verifies responses are matched by id, not arrival.
func TestOutOfOrderResponses(t *testing.T) {
	p := newPipePair()
	defer p.close()
	c := NewConn(p.clientRead, p.clientWrite, &recorder{})
	results := make(chan string, 2)
	for _, method := range []string{"a", "b"} {
		go func() {
			raw, err := c.Call(context.Background(), method, nil)
			if err != nil {
				results <- "err:" + err.Error()
				return
			}
			results <- method + ":" + string(raw)
		}()
	}
	ids := map[string]float64{}
	for range 2 {
		m := p.nextRequest(t)
		ids[m["method"].(string)] = m["id"].(float64)
	}
	p.server(`{"id":` + jsonNum(ids["b"]) + `,"result":{"v":"b"}}` + "\n")
	p.server(`{"id":` + jsonNum(ids["a"]) + `,"result":{"v":"a"}}` + "\n")
	got := map[string]bool{}
	for range 2 {
		select {
		case s := <-results:
			got[s] = true
		case <-time.After(3 * time.Second):
			t.Fatal("timeout")
		}
	}
	if !got[`a:{"v":"a"}`] || !got[`b:{"v":"b"}`] {
		t.Fatalf("results = %v", got)
	}
}

// TestServerRequestReply covers the answered server request path.
func TestServerRequestReply(t *testing.T) {
	p := newPipePair()
	defer p.close()
	rec := &recorder{}
	_ = NewConn(p.clientRead, p.clientWrite, rec)
	p.server(`{"id":7,"method":"item/commandExecution/requestApproval","params":{"itemId":"i"}}` + "\n")
	reply := p.awaitFrame(t, 7)
	res, ok := reply["result"].(map[string]any)
	if !ok || res["decision"] != "decline" {
		t.Fatalf("reply = %v", reply)
	}
}

// TestUnknownServerRequestRefused covers fail-closed handling of a new method
// when no handler is installed.
func TestUnknownServerRequestRefused(t *testing.T) {
	p := newPipePair()
	defer p.close()
	_ = NewConn(p.clientRead, p.clientWrite, nil)
	p.server(`{"id":9,"method":"brand/new","params":{}}` + "\n")
	reply := p.awaitFrame(t, 9)
	errObj, ok := reply["error"].(map[string]any)
	if !ok || errObj["code"].(float64) != -32601 {
		t.Fatalf("reply = %v", reply)
	}
}

// TestMalformedFrameDoesNotKillStream covers a corrupt line followed by a valid
// frame.
func TestMalformedFrameDoesNotKillStream(t *testing.T) {
	p := newPipePair()
	defer p.close()
	rec := &recorder{}
	_ = NewConn(p.clientRead, p.clientWrite, rec)
	p.server(`{"id":1,"result":{broken}` + "\n")
	p.server(`{"method":"turn/completed","params":{}}` + "\n")
	waitFor(t, func() bool { return rec.saw("turn/completed") }, "valid frame after malformed one")
	if !rec.saw("cwl/parseError") {
		t.Fatal("malformed frame was not reported")
	}
}

// TestEOFailsPendingCalls covers process death mid-request.
func TestEOFailsPendingCalls(t *testing.T) {
	srvR, srvW := io.Pipe()
	c := NewConn(srvR, io.Discard, nil)
	errCh := make(chan error, 1)
	go func() {
		_, err := c.Call(context.Background(), "initialize", nil)
		errCh <- err
	}()
	srvW.Close()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected error after EOF")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pending call not failed on EOF")
	}
}

// TestContextCancellation covers bounded waits on a silent server.
func TestContextCancellation(t *testing.T) {
	srvR, srvW := io.Pipe()
	defer srvW.Close()
	c := NewConn(srvR, io.Discard, &recorder{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := c.Call(ctx, "never", nil); err == nil {
		t.Fatal("expected timeout")
	}
}

// TestOversizedWriteRejected covers the outbound frame bound.
func TestOversizedWriteRejected(t *testing.T) {
	c := NewConn(strings.NewReader(""), io.Discard, nil)
	huge := strings.Repeat("x", MaxLineBytes+1)
	if err := c.Notify("x", map[string]string{"p": huge}); err == nil {
		t.Fatal("expected size rejection")
	}
}

func jsonNum(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}

// FuzzInboundFrames ensures arbitrary bytes never panic or wedge the reader.
func FuzzInboundFrames(f *testing.F) {
	for _, seed := range []string{
		``, `{}`, `{"id":1}`, `{"method":"x","params":null}`,
		`{"id":"str-id","result":{}}`, `{"id":1e400,"result":{}}`,
		"{\"id\":1}\n{\"id\":2}\n", `{"method":"\u0000"}`, `{"error":{"code":-1}}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		c := NewConn(strings.NewReader(string(data)), io.Discard, &recorder{})
		select {
		case <-c.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("reader did not terminate")
		}
	})
}

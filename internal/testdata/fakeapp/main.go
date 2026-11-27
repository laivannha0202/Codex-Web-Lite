// Command fakeapp is a deterministic stand-in for the official Codex
// app-server. It exists only for tests: it is built by the test binary and is
// never a runtime path of cwl.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"sync"
)

// preBurstCount is how many pre-response events the burst modes emit.
const preBurstCount = 5000

type frame struct {
	ID     *int            `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func main() {
	// The real app-server owns its own interrupt handling; this stand-in must
	// survive console control events so it can answer turn/interrupt.
	ignoreCtrlC()
	mode := os.Getenv("FAKE_MODE")
	enc := newEncoder(bufio.NewWriter(os.Stdout))
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 4096), 1<<20)

	threadID := "thr_fake"
	if v := os.Getenv("FAKE_THREAD_ID"); v != "" {
		threadID = v
	}
	turnID := "turn_fake"
	if v := os.Getenv("FAKE_TURN_ID"); v != "" {
		turnID = v
	}
	for in.Scan() {
		line := in.Bytes()
		var msg frame
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		// A frame with an id and no method is a reply to one of our requests.
		if msg.Method == "" && msg.ID != nil {
			handleReply(enc, mode, line)
			continue
		}
		switch msg.Method {
		case "initialize":
			enc.send(map[string]any{"id": *msg.ID, "result": map[string]any{"userAgent": "fakeapp/0"}})
		case "initialized":
		case "thread/start":
			enc.send(map[string]any{"id": *msg.ID, "result": map[string]any{
				"thread": map[string]any{"id": threadID, "modelProvider": "openai_chatgpt_plan"},
			}})
			enc.send(map[string]any{"method": "thread/started", "params": map[string]any{
				"thread": map[string]any{"id": threadID},
			}})
		case "thread/resume":
			enc.send(map[string]any{"id": *msg.ID, "result": map[string]any{
				"thread": map[string]any{"id": threadID},
			}})
		case "model/list":
			enc.send(map[string]any{"id": *msg.ID, "result": map[string]any{
				"data": []map[string]any{{"id": "gpt-fake", "model": "gpt-fake", "displayName": "GPT Fake"}},
			}})
		case "turn/start":
			// The delta is emitted *before* the response, which is what the real
			// server does: the client stages it by exact identity and replays it
			// only once this response confirms that turn.
			if mode == "early" {
				enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
					"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "early ",
				}})
			}
			enc.send(map[string]any{"id": *msg.ID, "result": map[string]any{
				"threadId": threadID,
				"turn":     map[string]any{"id": turnID, "status": "inProgress"},
			}})
			enc.send(map[string]any{"method": "turn/started", "params": map[string]any{
				"threadId": threadID,
				"turn":     map[string]any{"id": turnID, "status": "inProgress", "items": []any{}},
			}})
			// "slow" and "interrupt-ignored" leave the turn open so the test
			// can interrupt it.
			if mode != "slow" && mode != "interrupt-ignored" {
				runTurn(enc, mode, threadID, turnID)
			}
		case "turn/interrupt":
			enc.send(map[string]any{"id": *msg.ID, "result": map[string]any{}})
			if mode == "interrupt-ignored" {
				break // a wedged server: no authoritative status ever arrives
			}
			enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
				"threadId": threadID,
				"turn":     map[string]any{"id": turnID, "status": "interrupted"},
			}})
		default:
			if msg.ID != nil {
				enc.send(map[string]any{"id": *msg.ID, "error": map[string]any{
					"code": -32601, "message": "unknown method " + msg.Method,
				}})
			}
		}
	}
}

func runTurn(enc *encoder, mode, threadID, turnID string) {
	complete := func(status string, turnErr map[string]any) {
		turn := map[string]any{"id": turnID, "status": status}
		if turnErr != nil {
			turn["error"] = turnErr
		}
		enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": threadID, "turn": turn}})
	}
	switch mode {
	case "fail":
		complete("failed", map[string]any{"message": "subscription_sharing_usage_limit_exceeded"})
	case "approval":
		enc.send(map[string]any{"method": "item/started", "params": map[string]any{
			"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"id": "item_cmd", "type": "commandExecution",
				"command": "rm -rf build", "cwd": "/tmp/proj", "status": "inProgress"},
		}})
		enc.send(map[string]any{"id": 9000, "method": "item/commandExecution/requestApproval",
			"params": map[string]any{
				"itemId": "item_cmd", "threadId": threadID, "turnId": turnID,
				"command": "rm -rf build", "cwd": "/tmp/proj",
				"availableDecisions": []string{"accept", "decline", "cancel"},
			}})
	case "unknown-request":
		// Completion happens in handleReply: the test times out if the client
		// never answers, which is exactly what must not happen.
		enc.send(map[string]any{"id": 9001, "method": "totally/newMethod", "params": map[string]any{"x": 1}})
	case "refresh":
		enc.send(map[string]any{"id": 9002, "method": "account/chatgptAuthTokens/refresh",
			"params": map[string]any{"reason": "unauthorized", "previousAccountId": "acct-x"}})
	case "burst":
		for i := 0; i < 4000; i++ {
			enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
				"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "x",
			}})
		}
		for i := 0; i < 500; i++ {
			enc.send(map[string]any{"method": "item/commandExecution/outputDelta", "params": map[string]any{
				"threadId": threadID, "turnId": turnID, "itemId": "c1", "delta": "y",
			}})
		}
		complete("completed", nil)
	case "stale":
		// A turn this client never started, and a foreign thread: both must be
		// dropped instead of bleeding into this turn's transcript.
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": "turn_other", "itemId": "m9", "delta": "STALE-TURN",
		}})
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": "thr_other", "turnId": turnID, "itemId": "m9", "delta": "STALE-THREAD",
		}})
		enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
			"threadId": threadID,
			"turn":     map[string]any{"id": "turn_other", "status": "failed"},
		}})
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "fresh",
		}})
		complete("completed", nil)
	case "stale-late":
		// Deliberately emitted from a turn/tool callback after the start
		// response: same thread, a turn this client never started.
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": "turn_other", "itemId": "m9", "delta": "STALE-TURN",
		}})
		enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
			"threadId": threadID,
			"turn":     map[string]any{"id": "turn_other", "status": "failed"},
		}})
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "fresh",
		}})
		complete("completed", nil)
	case "reasoning-burst":
		for i := 0; i < 2000; i++ {
			enc.send(map[string]any{"method": "item/reasoning/summaryTextDelta", "params": map[string]any{
				"threadId": threadID, "turnId": turnID, "itemId": "r1", "summaryIndex": 0, "delta": "think",
			}})
		}
		complete("completed", nil)
	case "double":
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "once",
		}})
		complete("completed", nil)
		complete("failed", map[string]any{"message": "a second terminal must be ignored"})
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "LATE",
		}})
	case "early":
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "after",
		}})
		complete("completed", nil)
	case "foreign-pre":
		// Same thread, a turn this client never started: its completion lands
		// before this client's own turn/start response. Nothing about it may be
		// adopted as this turn's identity or terminal status.
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": "turn_foreign", "itemId": "m9", "delta": "FOREIGN",
		}})
		enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
			"threadId": threadID,
			"turn":     map[string]any{"id": "turn_foreign", "status": "failed"},
		}})
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "own",
		}})
		complete("completed", nil)
	case "pre-burst":
		// Thousands of events for this turn arrive before its start response.
		// They must be staged within budget, replayed in order, and the turn
		// must still end with one authoritative status.
		for range preBurstCount {
			enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
				"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "z",
			}})
		}
		complete("completed", nil)
	case "approval-foreign":
		// An approval for a turn this client does not own must be refused
		// without ever reaching the operator.
		enc.send(map[string]any{"id": 9100, "method": "item/commandExecution/requestApproval",
			"params": map[string]any{
				"itemId": "item_x", "threadId": threadID, "turnId": "turn_elsewhere",
				"command": "rm -rf /", "cwd": "/",
			}})
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "done",
		}})
		complete("completed", nil)
	case "eof":
		os.Exit(0)
	case "badjson":
		fmt.Fprint(os.Stdout, "{\"id\":1,\"result\":{broken}\n")
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "after-bad-frame",
		}})
		complete("completed", nil)
	default:
		enc.send(map[string]any{"method": "item/started", "params": map[string]any{
			"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"id": "m1", "type": "agentMessage"},
		}})
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "Hello ",
		}})
		enc.send(map[string]any{"method": "item/reasoning/summaryTextDelta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "r1", "summaryIndex": 0, "delta": "thinking",
		}})
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "world",
		}})
		enc.send(map[string]any{"method": "item/completed", "params": map[string]any{
			"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"id": "m1", "type": "agentMessage", "text": "Hello world"},
		}})
		complete("completed", nil)
	}
}

// handleReply answers the client's replies to our own server->client requests.
func handleReply(enc *encoder, mode string, line []byte) {
	var reply struct {
		Result struct {
			Decision    string `json:"decision"`
			AccessToken string `json:"accessToken"`
		} `json:"result"`
		Error *rpcError `json:"error"`
	}
	_ = json.Unmarshal(line, &reply)
	const threadID, turnID = "thr_fake", "turn_fake"
	switch mode {
	case "approval":
		status := "declined"
		if reply.Result.Decision == "accept" || reply.Result.Decision == "acceptForSession" {
			status = "completed"
		}
		enc.send(map[string]any{"method": "item/completed", "params": map[string]any{
			"threadId": threadID, "turnId": turnID,
			"item": map[string]any{"id": "item_cmd", "type": "commandExecution",
				"command": "rm -rf build", "cwd": "/tmp/proj", "status": status},
		}})
		enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
			"threadId": threadID, "turn": map[string]any{"id": turnID, "status": "completed"},
		}})
	case "refresh":
		if reply.Error != nil || reply.Result.AccessToken == "" {
			enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
				"threadId": threadID,
				"turn":     map[string]any{"id": turnID, "status": "failed", "error": map[string]any{"message": "refresh failed"}},
			}})
			return
		}
		enc.send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{
			"threadId": threadID, "turnId": turnID, "itemId": "m1", "delta": "refreshed",
		}})
		enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
			"threadId": threadID, "turn": map[string]any{"id": turnID, "status": "completed"},
		}})
	case "unknown-request":
		// Whatever the client answered, the turn must terminate.
		enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
			"threadId": threadID, "turn": map[string]any{"id": turnID, "status": "completed"},
		}})
	}
}

type encoder struct {
	mu *sync.Mutex
	w  *bufio.Writer
}

func newEncoder(w *bufio.Writer) *encoder { return &encoder{mu: &sync.Mutex{}, w: w} }

func (e *encoder) send(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	e.mu.Lock()
	e.w.Write(b)
	e.w.WriteByte('\n')
	e.w.Flush()
	e.mu.Unlock()
}

// ignoreCtrlC keeps the stand-in alive through console control events so an
// interrupt has to travel the real protocol path.
func ignoreCtrlC() {
	ch := make(chan os.Signal, 4)
	signal.Notify(ch, os.Interrupt)
	go func() {
		for range ch {
		}
	}()
}

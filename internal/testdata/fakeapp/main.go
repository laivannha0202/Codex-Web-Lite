// Command fakeapp is a deterministic stand-in for the official Codex
// app-server. It exists only for tests: it is built by the test binary and is
// never a runtime path of cwl.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sync"
)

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
	mode := os.Getenv("FAKE_MODE")
	enc := newEncoder(bufio.NewWriter(os.Stdout))
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 4096), 1<<20)

	const threadID = "thr_fake"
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
			const turnID = "turn_fake"
			enc.send(map[string]any{"id": *msg.ID, "result": map[string]any{
				"turn": map[string]any{"id": turnID, "status": "inProgress"},
			}})
			enc.send(map[string]any{"method": "turn/started", "params": map[string]any{
				"threadId": threadID,
				"turn":     map[string]any{"id": turnID, "status": "inProgress", "items": []any{}},
			}})
			// "slow" leaves the turn open so the test can interrupt it.
			if mode != "slow" {
				runTurn(enc, mode, threadID, turnID)
			}
		case "turn/interrupt":
			enc.send(map[string]any{"id": *msg.ID, "result": map[string]any{}})
			enc.send(map[string]any{"method": "turn/completed", "params": map[string]any{
				"threadId": threadID,
				"turn":     map[string]any{"id": "turn_fake", "status": "interrupted"},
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

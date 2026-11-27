package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// FuzzReadLine pins the framing invariant: arbitrary bytes never panic and
// never yield a frame longer than the limit.
func FuzzReadLine(f *testing.F) {
	for _, seed := range []string{
		"{\"id\":1}\n",
		"{}\n\n",
		"{\"method\":\"x\",\"params\":{\"a\":[1,2,3]}}\n",
		"{\"result\":{\"s\":\"\r\n\"}}\r\n",
		strings.Repeat("a", 4096) + "\n",
		"{\"id\":1,\"result\":{broken}\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		br := bufio.NewReaderSize(strings.NewReader(s), 64)
		for {
			line, err := readLine(br)
			if len(line) > MaxLineBytes {
				t.Fatalf("frame of %d bytes exceeds %d", len(line), MaxLineBytes)
			}
			if bytes.ContainsRune(line, '\n') {
				t.Fatalf("frame still carries its delimiter: %q", line)
			}
			if err != nil {
				return
			}
		}
	})
}

// FuzzDispatch feeds arbitrary payloads through decoding to prove a malformed
// frame cannot panic the reader loop.
func FuzzDispatch(f *testing.F) {
	for _, seed := range []string{
		`{"id":1,"result":{}}`,
		`{"id":null,"method":"item/agentMessage/delta","params":{"delta":"hi"}}`,
		`{"method":"turn/completed","params":{"turn":{"id":"t","status":"completed"}}}`,
		`{}`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		h := &nopHandler{}
		c := &Conn{handler: h, pending: map[int64]*pendingCall{}, done: make(chan struct{}), w: &writeMux{w: io.Discard}}
		c.handleLine([]byte(s))
	})
}

type nopHandler struct{}

func (nopHandler) Notify(string, json.RawMessage)                      {}
func (nopHandler) Request(context.Context, Message, func(any, *Error)) {}

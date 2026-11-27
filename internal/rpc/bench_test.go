package rpc

import (
	"bufio"
	"bytes"
	"io"
	"testing"
)

// frame is a realistic app-server notification: the hot path under load.
const frame = `{"method":"item/agentMessage/delta","params":{"threadId":"th_0f2b","turnId":"tn_9c1d","itemId":"it_44a1","delta":"Implementing the retry policy now so the transport recovers without losing the turn."}}` + "\n"

// BenchmarkReadLine measures steady-state framing: one reused bufio.Reader over
// a buffer holding many frames, so the reader's own buffer is not re-created.
func BenchmarkReadLine(b *testing.B) {
	const frames = 4096
	blob := bytes.Repeat([]byte(frame), frames)
	br := bufio.NewReaderSize(bytes.NewReader(blob), 64<<10)
	b.SetBytes(int64(len(frame)))
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		if i == frames {
			br.Reset(bytes.NewReader(blob))
			i = 0
		}
		if _, err := readLine(br); err != nil {
			b.Fatal(err)
		}
		i++
	}
}

func BenchmarkHandleLine(b *testing.B) {
	c := &Conn{handler: nopHandler{}, pending: map[int64]*pendingCall{}, done: make(chan struct{}), w: &writeMux{w: io.Discard}}
	line := []byte(frame[:len(frame)-1])
	b.SetBytes(int64(len(line)))
	b.ReportAllocs()
	for b.Loop() {
		c.handleLine(line)
	}
}

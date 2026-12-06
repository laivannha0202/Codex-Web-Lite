package approval

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTest builds an engine whose answers are written to a pipe by the test.
func newTest(t *testing.T) (*Engine, *io.PipeWriter, *bytes.Buffer) {
	t.Helper()
	pr, pw := io.Pipe()
	out := &bytes.Buffer{}
	e := New(pr, out)
	t.Cleanup(func() { e.Close(); pw.Close() })
	return e, pw, out
}

// submit queues one request with a generous window.
func submit(t *testing.T, e *Engine, id string) {
	t.Helper()
	if err := e.Submit(Request{ID: id, Tool: "write_file", Risk: "medium", Workspace: "C:/ws", Detail: "a.txt", TTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
}

func say(t *testing.T, pw *io.PipeWriter, line string) {
	t.Helper()
	if _, err := pw.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
}

// wait polls until id reports want; the answer arrives on another goroutine.
func wait(t *testing.T, e *Engine, id string, want Decision) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if d := e.Poll(id); d == want {
			return
		} else if d != Pending {
			t.Fatalf("%s: got %v, want %v", id, d, want)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: still pending, want %v", id, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestApproveIsSingleUse(t *testing.T) {
	e, pw, _ := newTest(t)
	submit(t, e, "aaaaaa000001")
	say(t, pw, "y aaaaaa000001")
	wait(t, e, "aaaaaa000001", Approved)
	if d := e.Poll("aaaaaa000001"); d != Unknown {
		t.Fatalf("replay: %v, want unknown", d)
	}
}

func TestListingDoesNotConsumeDecision(t *testing.T) {
	e := NewSilent()
	t.Cleanup(e.Close)
	const id = "aaaaaa000002"
	submit(t, e, id)
	if !e.Decide(id, Approved) || len(e.List()) != 0 {
		t.Fatal("a decided request still appears on the Dashboard")
	}
	if decision := e.Poll(id); decision != Approved {
		t.Fatalf("listing consumed the waiting tool's decision: %v", decision)
	}
}

func TestDeny(t *testing.T) {
	e, pw, out := newTest(t)
	submit(t, e, "bbbbbb000001")
	if !strings.Contains(out.String(), "bbbbbb000001") || !strings.Contains(out.String(), "a.txt") {
		t.Fatalf("prompt did not show the request:\n%s", out.String())
	}
	say(t, pw, "n bbbbbb999999") // unknown key: ignored
	if d := e.Poll("bbbbbb000001"); d != Pending {
		t.Fatalf("answer for another id was applied: %v", d)
	}
	say(t, pw, "no bbbbbb000001")
	wait(t, e, "bbbbbb000001", Denied)
}

func TestExpiryWithoutAnswer(t *testing.T) {
	e, _, _ := newTest(t)
	now := time.Now()
	e.clock = func() time.Time { return now }
	submit(t, e, "cccccc000001")
	now = now.Add(time.Hour) // past the submit window
	if d := e.Poll("cccccc000001"); d != Expired {
		t.Fatalf("expiry: %v", d)
	}
}

func TestWithdrawBlocksLateApproval(t *testing.T) {
	e, pw, _ := newTest(t)
	submit(t, e, "dddddd000001")
	e.Withdraw("dddddd000001")
	say(t, pw, "y ddddddd000001")
	if d := e.Poll("dddddd000001"); d != Unknown {
		t.Fatalf("withdrawn request was approved: %v", d)
	}
}

func TestDuplicateIDRefused(t *testing.T) {
	e, _, _ := newTest(t)
	submit(t, e, "eeeeee000001")
	if err := e.Submit(Request{ID: "eeeeee000001", Tool: "run_command"}); err == nil {
		t.Fatal("duplicate request id accepted")
	}
}

func TestListShowsPendingOnly(t *testing.T) {
	e, pw, _ := newTest(t)
	submit(t, e, "ffffff000001")
	submit(t, e, "ffffff000002")
	say(t, pw, "y ffffff000002")
	wait(t, e, "ffffff000002", Approved)
	list := e.List()
	if len(list) != 1 || list[0].ID != "ffffff000001" {
		t.Fatalf("list: %+v", list)
	}
}

func TestConcurrentRequestsEachNeedOwnAnswer(t *testing.T) {
	e, pw, _ := newTest(t)
	var wg sync.WaitGroup
	for _, id := range []string{"111111000001", "111111000002", "111111000003"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_ = e.Submit(Request{ID: id, Tool: "run_command", TTL: time.Minute})
		}(id)
	}
	wg.Wait()
	if n := len(e.List()); n != 3 {
		t.Fatalf("pending: %d, want 3", n)
	}
	say(t, pw, "y 111111000002")
	wait(t, e, "111111000002", Approved)
	if d := e.Poll("111111000001"); d != Pending {
		t.Fatalf("unrelated request was answered: %v", d)
	}
}

func TestCloseExpiresOutstanding(t *testing.T) {
	e, _, _ := newTest(t)
	submit(t, e, "222222000001")
	e.Close()
	if err := e.Submit(Request{ID: "222222000002"}); err == nil {
		t.Fatal("submit after close accepted")
	}
	if d := e.Poll("222222000001"); d != Unknown {
		t.Fatalf("close: %v", d)
	}
}

func TestDigestBindsArguments(t *testing.T) {
	a := Digest("write_file", "a.txt", "one")
	if a == Digest("write_file", "a.txt", "two") {
		t.Fatal("content is not bound into the digest")
	}
	if a == Digest("write_file", "b.txt", "one") {
		t.Fatal("path is not bound into the digest")
	}
	if Digest("x", 1) != Digest("x", 1) {
		t.Fatal("digest is not deterministic")
	}
}

package approval

import (
	"sync"
	"time"
)

// Hub sends each decision to everyone waiting on it. Without it a request
// shown on the dashboard could only be answered on the console that printed
// it, so the two channels would disagree about what is still pending.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[int]chan Decision
	next int
}

// NewHub returns a hub with no listeners.
func NewHub() *Hub { return &Hub{subs: map[string]map[int]chan Decision{}} }

// Watch returns the channel that will receive the decision for id, and the
// function that stops watching. The channel is buffered, so a decision is never
// lost to a caller that has not read it yet.
func (h *Hub) Watch(id string) (<-chan Decision, func()) {
	ch := make(chan Decision, 1)
	if h == nil {
		return ch, func() {}
	}
	h.mu.Lock()
	h.next++
	n := h.next
	if h.subs[id] == nil {
		h.subs[id] = map[int]chan Decision{}
	}
	h.subs[id][n] = ch
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if set, ok := h.subs[id]; ok {
			delete(set, n)
			if len(set) == 0 {
				delete(h.subs, id)
			}
		}
		h.mu.Unlock()
	}
}

// Publish delivers a decision to every watcher of id. It is a no-op for ids
// nobody watches, so a decision for an expired local request is harmless.
func (h *Hub) Publish(id string, d Decision) {
	if h == nil {
		return
	}
	h.mu.Lock()
	chans := make([]chan Decision, 0, len(h.subs[id]))
	for _, ch := range h.subs[id] {
		chans = append(chans, ch)
	}
	delete(h.subs, id)
	h.mu.Unlock()
	for _, ch := range chans {
		select {
		case ch <- d:
		default: // buffered once; a second decision is not this request's
		}
	}
}

// bound is how long a caller waits for a decision from any other channel
// before re-reading the engine. It keeps a hung watcher from pinning the call
// past its window.
const bound = 2 * time.Second

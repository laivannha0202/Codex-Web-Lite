package localapi

import (
	"encoding/json"
	"sync"
)

// Store keeps the Codex conversation as this provider last rendered it, so a
// later request that carries only a delta (`previous_response_id` plus the new
// messages) still becomes a complete paste instead of a fragment. It is one
// bounded map per provider process, keyed by the response id Codex was given;
// nothing durable, no credential, no transcript on disk.
//
// What it cannot do is invent turns cwl never saw: a Codex session that starts a
// fresh thread has no prior entry, and the request's own input is then the
// whole context. That is the honest limit of a backend that does no inference.
type Store struct {
	mu    sync.Mutex
	byID  map[string]*history
	order []string
}

// history is one stored conversation: the items as received, oldest first.
type history struct {
	items   []json.RawMessage
	bytes   int
	session string
}

const (
	// storeMax is the number of conversations kept; a burst of threads must not
	// grow without bound.
	storeMax = 64
	// chainMax bounds one conversation's kept items, and storeMaxBytes its text,
	// so a long thread cannot make every later paste grow past PromptMaxBytes.
	chainMax      = 400
	storeMaxBytes = 8 << 20
)

// NewStore starts an empty store.
func NewStore() *Store { return &Store{byID: map[string]*history{}} }

// Record saves the context this response was produced from under its id, for a
// later `previous_response_id`.
func (s *Store) Record(id string, items []map[string]any, session string) {
	if s == nil || id == "" {
		return
	}
	h := &history{session: session}
	for _, it := range items {
		b, err := json.Marshal(it)
		if err != nil {
			continue
		}
		h.items = append(h.items, b)
		h.bytes += len(b)
	}
	// Oldest first out, until both bounds hold.
	for len(h.items) > chainMax || h.bytes > storeMaxBytes {
		if len(h.items) == 0 {
			break
		}
		h.bytes -= len(h.items[0])
		h.items = h.items[1:]
	}
	s.mu.Lock()
	if s.byID == nil {
		s.byID = map[string]*history{}
	}
	defer s.mu.Unlock()
	if _, ok := s.byID[id]; !ok {
		s.order = append(s.order, id)
		if len(s.order) > storeMax {
			delete(s.byID, s.order[0])
			s.order = s.order[1:]
		}
	}
	s.byID[id] = h
}

// Previous returns the conversation a `previous_response_id` names, as items the
// prompt renderer already understands.
func (s *Store) Previous(id string) ([]map[string]any, bool) {
	if s == nil || id == "" {
		return nil, false
	}
	s.mu.Lock()
	if s.byID == nil {
		s.byID = map[string]*history{}
	}
	defer s.mu.Unlock()
	h := s.byID[id]
	if h == nil {
		return nil, false
	}
	out := make([]map[string]any, 0, len(h.items))
	for _, b := range h.items {
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			out = append(out, m)
		}
	}
	return out, true
}

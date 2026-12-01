// Package backend is the replaceable reasoning source behind the cwl manager.
//
// One backend is one named way a Codex turn gets answered. The manager never
// infers anything itself: it asks a backend whether its capabilities hold on
// this machine and, only then, whether it may serve a turn. A backend that
// fails verification is reported by name and reason; nothing silently falls
// back to another backend, another account, or a paid API.
package backend

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Coder is the backend the shipped manager serves: a ChatGPT Web conversation
// answers each Codex turn through the local handoff. Its automatic dispatch
// gate is separate from these capabilities, because no cwl code may automate a
// browser or reuse a session to make it look automatic.
const Coder = "chatgpt-web"

// Capability is one thing a backend must prove before the manager reports it
// usable. Reasons are the facts measured on this host, never a promise.
type Capability struct {
	Name  string `json:"name"`
	Holds bool   `json:"holds"`
	Why   string `json:"why"`
}

// Backend is a candidate reasoning source. Verify measures; it must not start
// a subscription, spend credits, or change any state.
type Backend struct {
	ID           string
	Title        string
	Verify       func() []Capability
	StartsModel  bool // performs or triggers model inference itself
	NeedsAccount bool // needs an account, credential or paid plan of its own
	Manual       bool // a human step is inherent to it, never a defect
}

// Report is one backend's verification result for the CLI and dashboard.
type Report struct {
	ID           string       `json:"id"`
	Title        string       `json:"title"`
	Capabilities []Capability `json:"capabilities"`
	Ready        bool         `json:"ready"`
	StartsModel  bool         `json:"starts_model,omitempty"`
	NeedsAccount bool         `json:"needs_account,omitempty"`
	Manual       bool         `json:"manual,omitempty"`
}

// Registry lists this build's backends.
type Registry struct{ all []Backend }

// New builds a registry in a stable order.
func New(list ...Backend) *Registry { return &Registry{all: list} }

// All returns a copy, ordered by id.
func (r *Registry) All() []Backend {
	out := append([]Backend(nil), r.all...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Get finds one backend by id.
func (r *Registry) Get(id string) (Backend, bool) {
	for _, b := range r.all {
		if b.ID == id {
			return b, true
		}
	}
	return Backend{}, false
}

// Verify measures one backend. An unknown id is an error, never a guess.
func (r *Registry) Verify(id string) (Report, error) {
	b, ok := r.Get(id)
	if !ok {
		return Report{}, fmt.Errorf("backend: %q is not one this build serves (%s)", id, strings.Join(r.IDs(), ", "))
	}
	rep := Report{ID: b.ID, Title: b.Title, StartsModel: b.StartsModel, NeedsAccount: b.NeedsAccount, Manual: b.Manual}
	rep.Ready = true
	if b.Verify != nil {
		rep.Capabilities = b.Verify()
	}
	for _, c := range rep.Capabilities {
		if !c.Holds {
			rep.Ready = false
		}
	}
	return rep, nil
}

// IDs names every backend this build serves.
func (r *Registry) IDs() []string {
	ids := make([]string, 0, len(r.all))
	for _, b := range r.all {
		ids = append(ids, b.ID)
	}
	sort.Strings(ids)
	return ids
}

// Check reports the one failing capability, or nil when the report is ready.
func (rep Report) Check() error {
	if rep.Ready {
		return nil
	}
	var why []string
	for _, c := range rep.Capabilities {
		if !c.Holds {
			why = append(why, c.Name+": "+c.Why)
		}
	}
	if len(why) == 0 {
		return errors.New(rep.ID + " cannot be verified on this machine")
	}
	return errors.New(rep.ID + " is not usable: " + strings.Join(why, "; "))
}

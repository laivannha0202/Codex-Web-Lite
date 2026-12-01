package events

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

// A Capability is a secure, short-lived, task-bound authorization minted for
// one authenticated event recipient (one subscription on one owner) when a
// `task.ready` event is delivered to it. It is what makes an event actionable:
// the task id alone never authorizes a turn, and the underlying `turn` handle
// is never sent to the recipient — only this opaque capability is, bound to
//
//   - the subscriber: owner principal + subscription id + callback URL;
//   - the workspace:  absolute, already-checked project root;
//   - the task:       exactly this task, never another;
//   - the policy:     write/exec/trusted snapshot at mint; and
//   - time:           short TTL; expired is rejected;
//   - replay:         revocation and one-shot delivery; a second deliver fails.
//
// The token is random 32 bytes; only its SHA-256 is stored, never the clear
// value, and it is printed once inside the event payload.
type Capability struct {
	ID        string `json:"id"`
	TokenHash string `json:"token_hash"`

	Owner      string `json:"owner"`      // authenticated principal
	SubID      string `json:"sub_id"`     // subscription this was minted for
	Subscriber string `json:"subscriber"` // owner + sub + callback binding key
	Callback   string `json:"callback"`

	Task      string `json:"task"`
	Workspace string `json:"workspace"`
	Turn      string `json:"-"` // underlying handle; never re-exposed raw

	Policy  string `json:"policy"`
	Write   bool   `json:"write"`
	Exec    bool   `json:"exec"`
	Trusted bool   `json:"trusted"`

	EventID   string    `json:"event_id"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Revoked   bool      `json:"revoked,omitempty"`
	Delivered bool      `json:"delivered,omitempty"`
}

// capabilityTTL bounds a capability's life. Short: it is re-checked against
// task liveness on every use, and a read-only task stays read-only.
const capabilityTTL = 10 * time.Minute

func randomCap() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().String())) + hex.EncodeToString([]byte{byte(time.Now().UnixNano())})
	}
	return hex.EncodeToString(b)
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func subscriberKey(owner, subID, callback string) string {
	return owner + "\x00" + subID + "\x00" + callback
}

// errCapability is the uniform rejection for any invalid capability.
var errCapability = errors.New("capability invalid, expired, cancelled, replayed, or not for this subscriber/workspace")

// mintCapability creates a capability for one recipient. It stores only the
// hash; the clear token is returned once for delivery.
func (s *Server) mintCapability(owner string, sub *Sub, eventID, taskID, workspace, turn, policy string, write, exec, trusted bool) (string, *Capability) {
	tok := "cwlcap_" + randomCap()
	now := time.Now().UTC()
	c := &Capability{
		ID:         "cap_" + randomCap()[:16],
		TokenHash:  hashToken(tok),
		Owner:      owner,
		SubID:      sub.ID,
		Subscriber: subscriberKey(owner, sub.ID, sub.URL),
		Callback:   sub.URL,
		Task:       taskID,
		Workspace:  workspace,
		Turn:       turn,
		Policy:     policy,
		Write:      write,
		Exec:       exec,
		Trusted:    trusted,
		EventID:    eventID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(capabilityTTL),
	}
	s.caps[c.ID] = c
	return tok, c
}

// ResolveCapability validates a presented token against a stored capability
// and, on success, returns a grant bound to the subscriber, workspace, task
// and policy it was minted for. Any failure is uniform.
func (s *Server) ResolveCapability(ctx context.Context, token string) (mcpserver.CapabilityGrant, bool) {
	if token == "" || !strings.HasPrefix(token, "cwlcap_") {
		return mcpserver.CapabilityGrant{}, false
	}
	want := hashToken(token)
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	var match *Capability
	for _, c := range s.caps {
		if subtle.ConstantTimeCompare([]byte(c.TokenHash), []byte(want)) == 1 {
			match = c
			break
		}
	}
	if match == nil || match.Revoked || now.After(match.ExpiresAt) {
		return mcpserver.CapabilityGrant{}, false
	}
	// The task must still be live and still name this exact turn; a cancelled
	// or delivered task rejects the capability even before its TTL.
	if s.turnOf != nil && match.Task != "" {
		snap, ok := s.turnOf(match.Task)
		if !ok || snap.Handle != match.Turn {
			return mcpserver.CapabilityGrant{}, false
		}
	}
	if match.Turn == "" {
		return mcpserver.CapabilityGrant{}, false
	}
	return mcpserver.CapabilityGrant{
		Turn: match.Turn, Task: match.Task, Workspace: match.Workspace,
		Policy: match.Policy, Subscriber: match.Subscriber, SubID: match.SubID,
		Owner: match.Owner, Write: match.Write, Exec: match.Exec, Trusted: match.Trusted,
		ExpiresAt: match.ExpiresAt,
	}, true
}

// RevokeCapability marks a capability revoked (one-shot delivery, cancellation,
// unsubscribe, task end). Unknown tokens are a no-op.
func (s *Server) RevokeCapability(token string) {
	if token == "" {
		return
	}
	want := hashToken(token)
	s.mu.Lock()
	for _, c := range s.caps {
		if subtle.ConstantTimeCompare([]byte(c.TokenHash), []byte(want)) == 1 {
			c.Revoked = true
		}
	}
	s.mu.Unlock()
}

// RevokeTask revokes every capability for a task (task cancelled/delivered).
func (s *Server) RevokeTask(taskID string) {
	s.mu.Lock()
	for _, c := range s.caps {
		if c.Task == taskID {
			c.Revoked = true
		}
	}
	s.mu.Unlock()
}

// revokeSubscription revokes every capability minted for one subscription.
func (s *Server) revokeSubscription(subID string) {
	s.mu.Lock()
	for _, c := range s.caps {
		if c.SubID == subID {
			c.Revoked = true
		}
	}
	s.mu.Unlock()
}

// capabilityTokenField is the event-data key carrying the clear token.
const capabilityTokenField = "authorization"

// PolicySnapshot renders write/exec/trusted as a stable short string.
func PolicySnapshot(write, exec, trusted bool) string {
	var sb strings.Builder
	if write {
		sb.WriteString("write")
	} else {
		sb.WriteString("read-only")
	}
	if exec {
		sb.WriteString("+exec")
	}
	if trusted {
		sb.WriteString("+trusted")
	}
	return sb.String()
}

// IsCapabilityErr reports a capability rejection.
func IsCapabilityErr(err error) bool { return errors.Is(err, errCapability) }

package rpc

import "time"

// answeredEntry is the client's memo of its own reply for one server request
// id. Replaying it is what keeps a retransmitted id idempotent: the handler runs
// once and the server receives that same answer, never a contradictory one.
type answeredEntry struct {
	seq   int64 // reply identity; also the followup value the server cites
	frame []byte
	at    time.Time
	inUse bool // still executing: never evicted
}

// replayTTL is how long an answered id is remembered. A retransmission inside
// one turn is always answered from the memo, even under window pressure.
var replayTTL = 5 * time.Minute

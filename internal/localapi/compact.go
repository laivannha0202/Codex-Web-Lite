package localapi

import (
	"encoding/json"

	"strings"
)

// Codex asks for context compaction two ways: a trailing `compaction_trigger`
// item, or `request_kind: compaction` in its turn metadata. Both mean "produce
// a checkpoint summary"; neither means "answer the user".
const compactTaskText = `--- context checkpoint ---
Ignore the request to continue the task. Produce a CONTEXT CHECKPOINT COMPACTION summary for another
model that will resume this work: what was done and decided, constraints and preferences, what
remains and the next steps, and any data needed to continue. Be structured and concise. Reply with
the summary only; it becomes the retained history when this thread is compacted.`

// compactRetainedChars budgets the user messages replayed after compaction,
// matching Codex's 20k-token retained-message budget at 4 chars/token.
const compactRetainedChars = 20_000 * 4

// isCompactionRequest reports whether this Responses body is Codex's compaction
// call rather than a task turn.
func isCompactionRequest(in request, items []map[string]any) bool {
	if len(items) > 0 {
		if typ, _ := items[len(items)-1]["type"].(string); typ == "compaction_trigger" {
			return true
		}
	}
	meta := in.ClientMetadata
	if meta == nil {
		return false
	}
	raw, ok := meta["x-codex-turn-metadata"]
	if !ok {
		return false
	}
	var text string
	switch v := raw.(type) {
	case string:
		text = v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		text = string(b)
	}
	var turn struct {
		Kind string `json:"request_kind"`
	}
	return json.Unmarshal([]byte(text), &turn) == nil && turn.Kind == "compaction"
}

// compactOutput rebuilds the history Codex installs after compaction: the recent
// real user messages, then one message carrying the summary. Anything but user
// messages (tool calls, our own rendered summaries) belongs to the old thread and
// would re-inflate the context this call exists to shrink.
func compactOutput(items []map[string]any, summary string) []map[string]any {
	return append(retainedUserMessages(items), map[string]any{
		"type":    "message",
		"role":    "user",
		"content": []map[string]any{{"type": "input_text", "text": summary}},
	})
}

// retainedUserMessages keeps the newest user messages within the budget,
// preserving their order and only their text parts: image bytes are not history
// this backend can replay.
func retainedUserMessages(items []map[string]any) []map[string]any {
	var kept []map[string]any
	budget := compactRetainedChars
	for i := len(items) - 1; i >= 0 && budget > 0; i-- {
		it := items[i]
		typ, _ := it["type"].(string)
		if typ != "" && typ != "message" {
			continue
		}
		if role, _ := it["role"].(string); role != "user" {
			continue
		}
		text := itemText(it)
		if strings.HasPrefix(strings.TrimSpace(text), summaryPrefix[:24]) {
			continue
		}
		if text == "" || len(text) > budget {
			continue
		}
		budget -= len(text)
		kept = append(kept, map[string]any{
			"type": "message", "role": "user",
			"content": []map[string]any{{"type": "input_text", "text": text}},
		})
	}
	// Collected newest first; history reads oldest first.
	for l, r := 0, len(kept)-1; l < r; l, r = l+1, r-1 {
		kept[l], kept[r] = kept[r], kept[l]
	}
	return kept
}

// inputItems parses the request's `input` array without rendering it, so the
// compaction trigger can be read before the prompt exists.
func inputItems(in request) []map[string]any {
	if len(in.Input) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(in.Input, &s) == nil {
		return nil
	}
	var items []map[string]any
	if json.Unmarshal(in.Input, &items) != nil {
		return nil
	}
	return items
}

package localapi

import (
	"encoding/base64"
	"strings"
)

// Codex replays a compacted thread as a `compaction` item whose summary lives in
// `encrypted_content`. A remote summary is encrypted by OpenAI and unreadable
// here; a summary this bridge produced earlier is a `ocx1:` base64 envelope and
// is readable. Naming which one it is beats handing the conversation a blob it
// cannot use, and beats silently dropping the thread's only memory.
const (
	compactionPrefix = "ocx1:"
	// summaryPrefix frames a replayed summary exactly as codex-rs does.
	summaryPrefix = "Another language model started to solve this problem and produced a summary of its thinking process. You also have access to the state of the tools that were used by that language model. Use this to build on the work that has already been done and avoid duplicating work. Here is the summary produced by the other language model, use the information in this summary to assist with your own analysis:"
	// opaqueCompactionNote stands in for a summary only another backend can read.
	opaqueCompactionNote = "[earlier conversation was compacted; the summary is stored in a format this model cannot read]"
)

// compactionText renders a compaction item as text the Web conversation can use.
func compactionText(encrypted string) string {
	if len(encrypted) > len(compactionPrefix) && encrypted[:len(compactionPrefix)] == compactionPrefix {
		if raw, err := base64.StdEncoding.DecodeString(encrypted[len(compactionPrefix):]); err == nil {
			return summaryPrefix + "\n\n" + string(raw)
		}
	}
	return opaqueCompactionNote
}

// isCompactionItem reports the three item types Codex uses to replay a summary.
func isCompactionItem(typ string) bool {
	return typ == "compaction" || typ == "compaction_summary" || typ == "context_compaction"
}

// inlineImageLimit is what a turn will carry as an attachment: a single small
// image, inline, so the paste stays a paste. Bigger or remote images are named
// instead of silently dropped.
const inlineImageLimit = 1 << 20

// inlineImageOK reports whether a data-URL image is small enough to carry and
// is really an image, rather than a file dressed as one.
func inlineImageOK(u string) bool {
	if len(u) > inlineImageLimit || !strings.HasPrefix(u, "data:image/") {
		return false
	}
	_, b64, ok := strings.Cut(u, ";base64,")
	if !ok || b64 == "" {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.SplitN(b64, ",", 2)[0])
	if err != nil || len(raw) < 8 {
		return false
	}
	// The decoded head must be a real image signature: PNG, JPEG, GIF, WEBP.
	sig := raw[:8]
	return strings.HasPrefix(string(sig), "\x89PNG") || strings.HasPrefix(string(sig), "\xff\xd8") ||
		strings.HasPrefix(string(sig), "GIF8") || string(sig[0:4]) == "RIFF"
}

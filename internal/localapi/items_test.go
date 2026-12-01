package localapi

import (
	"encoding/base64"
	"strings"
	"testing"
)

// A small real PNG rides the turn; anything that is not a small inline image is
// named instead, so a paste never claims to carry bytes it dropped.
func TestImagesRideTheTurnOnlyWhenCarryable(t *testing.T) {
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nrest of the image"))
	turn := map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "input_text", "text": "look"},
		map[string]any{"type": "input_image", "image_url": png},
		map[string]any{"type": "input_image", "image_url": "https://example.test/a.png"},
		map[string]any{"type": "input_file", "filename": "spec.pdf"},
	}}
	got := itemText(turn)
	if !strings.Contains(got, png) {
		t.Errorf("the inline image was dropped: %q", got)
	}
	if strings.Contains(got, "example.test") {
		t.Errorf("a remote image was copied as if it were carried: %q", got)
	}
	if !strings.Contains(got, "spec.pdf") {
		t.Errorf("the attached file is not named: %q", got)
	}
	if n := strings.Count(got, "not copied") + strings.Count(got, "does not copy"); n != 2 {
		t.Errorf("statement count = %d, want one per non-carried attachment: %q", n, got)
	}
}

// A compaction request is recognised from either wire shape Codex uses, so its
// answer is installed as history instead of returned as a task answer.
func TestCompactionRequestIsRecognisedFromBothShapes(t *testing.T) {
	if !isCompactionRequest(request{}, []map[string]any{{"type": "compaction_trigger"}}) {
		t.Error("a trailing compaction_trigger was not recognised")
	}
	in := request{ClientMetadata: map[string]any{"x-codex-turn-metadata": `{"request_kind":"compaction"}`}}
	if !isCompactionRequest(in, nil) {
		t.Error("request_kind=compaction in turn metadata was not recognised")
	}
	if isCompactionRequest(request{}, nil) {
		t.Error("an ordinary turn was treated as compaction")
	}
}

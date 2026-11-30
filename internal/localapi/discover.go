// Package localapi is the Codex Web Lite model provider: a loopback-only,
// bearer-protected Responses endpoint that Codex CLI/App can select as a model
// (alias cwl-web). It has no inference of its own: every turn becomes a task
// handoff to a real ChatGPT Web conversation the operator drives, and the
// ChatGPT answer comes back into the same Codex task.
//
// What it never does: call an inference API, extract a browser session or a
// Codex credential, use a new provider, or run a different model. With no
// handoff claimed inside the window the turn fails and says why.
package localapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BackendName is the one reasoning source: the operator's ChatGPT Web
// conversation, driven by hand.
const BackendName = "chatgpt-web"

// Slugs are the only model rows this provider advertises. They are not
// inference aliases: they name the Web conversation the turn is handed to.
const (
	SlugWeb       = "cwl-web"
	SlugWebThinks = "cwl-web-thinks"
)

// Entry is one advertised model row.
type Entry struct {
	Slug    string `json:"slug"`
	Display string `json:"display"`
	Model   string `json:"model"`
	Backend string `json:"backend"`
	Context int    `json:"context,omitempty"`
}

// Catalog is what this provider advertises: fixed rows, nothing cached.
type Catalog struct {
	Backend   string    `json:"backend"`
	Entries   []Entry   `json:"entries"`
	FetchedAt time.Time `json:"fetched_at"`
}

// Models lists the advertised slugs.
func (c Catalog) Models() []string {
	out := make([]string, 0, len(c.Entries))
	for _, e := range c.Entries {
		out = append(out, e.Slug)
	}
	return out
}

// Resolve maps a requested model to the advertised row. An unknown name is an
// error, never a quiet substitution.
func (c Catalog) Resolve(want string) (Entry, error) {
	if len(c.Entries) == 0 {
		return Entry{}, errors.New("no model row is advertised")
	}
	for _, e := range c.Entries {
		if e.Slug == want {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("model %q is not advertised (available: %s)", want, strings.Join(c.Models(), ", "))
}

// WebCatalog is the fixed, truthful catalog: two rows, one real reasoning
// source (the operator's Web conversation), no degraded state to hide.
func WebCatalog() Catalog {
	return Catalog{Backend: BackendName, FetchedAt: time.Now(), Entries: []Entry{
		{Slug: SlugWeb, Display: "ChatGPT Web (handoff)", Model: SlugWeb, Backend: BackendName},
		{Slug: SlugWebThinks, Display: "ChatGPT Web · Think (handoff)", Model: SlugWebThinks, Backend: BackendName},
	}}
}

// CatalogJSON renders the Codex model-catalog file (config key
// `model_catalog_json`). The entry needs `model_messages.instructions_template`
// — Codex's own harness instructions — which the installer copies from the
// installed Codex binary; fallback is a short truthful template so a catalog
// is never missing the field.
func CatalogJSON(template string, entries []Entry, context int) ([]byte, error) {
	if strings.TrimSpace(template) == "" {
		template = fallbackTemplate
	}
	models := make([]map[string]any, 0, len(entries))
	for i, e := range entries {
		entry := map[string]any{
			"slug":                              e.Slug,
			"display_name":                      e.Display,
			"description":                       "Reasoning happens in your ChatGPT Web conversation; cwl only hands the task over",
			"default_reasoning_level":           "medium",
			"supported_reasoning_levels":        effortLevels(),
			"shell_type":                        "unified_exec",
			"visibility":                        "list",
			"supported_in_api":                  true,
			"priority":                          i,
			"input_modalities":                  []string{"text"},
			"supports_reasoning_effort_updates": true,
			"use_responses_lite":                false,
			"tool_mode":                         "default",
			"support_verbosity":                 false,
			"apply_patch_tool_type":             "freeform",
			"truncation_policy":                 map[string]any{"mode": "tokens", "limit": 10000},
			"experimental_supported_tools":      []string{},
			"model_messages":                    map[string]string{"instructions_template": template},
		}
		// A context window is written only when it is a real number the Web
		// side also reports; the turn conversation is the operator's own, so no
		// budget is invented here.
		if ctx := firstNonZero(e.Context, context); ctx > 0 {
			entry["context_window"], entry["max_context_window"] = ctx, ctx
		}
		models = append(models, entry)
	}
	return json.MarshalIndent(map[string]any{"models": models}, "", "  ")
}

// MergeNative keeps the models Codex already knows visible when cwl's catalog
// replaces the source list: setting model_catalog_json points Codex at one file,
// so without this the operator would lose every native model from /model. Rows
// whose slug cwl already advertises are skipped, and a missing or unreadable
// cache simply yields the cwl rows — never an invented model.
func MergeNative(own []byte, nativePath string) []byte {
	var doc struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(own, &doc) != nil {
		return own
	}
	seen := map[string]bool{}
	for _, raw := range doc.Models {
		var slug struct {
			Slug string `json:"slug"`
		}
		if json.Unmarshal(raw, &slug) == nil && slug.Slug != "" {
			seen[slug.Slug] = true
		}
	}
	native, err := os.ReadFile(nativePath)
	if err != nil {
		return own
	}
	var cache struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(native, &cache) != nil {
		return own
	}
	for _, raw := range cache.Models {
		var slug struct {
			Slug string `json:"slug"`
		}
		if json.Unmarshal(raw, &slug) != nil || slug.Slug == "" || seen[slug.Slug] {
			continue
		}
		seen[slug.Slug] = true
		doc.Models = append(doc.Models, raw)
	}
	out, err := json.MarshalIndent(map[string]any{"models": doc.Models}, "", "  ")
	if err != nil {
		return own
	}
	return out
}

// NativeCache is where Codex 0.172 keeps the model list it fetched for this
// account; it is read, never written.
func NativeCache(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, "models_cache.json")
}

// effortLevels advertises the reasoning efforts the Web conversation offers;
// the choice is made in the Web UI, and cwl records what Codex asked for.
func effortLevels() []map[string]string {
	return []map[string]string{
		{"effort": "low", "description": "shorter answers"},
		{"effort": "medium", "description": "balanced"},
		{"effort": "high", "description": "think longer"},
	}
}

func firstNonZero(v ...int) int {
	for _, n := range v {
		if n > 0 {
			return n
		}
	}
	return 0
}

// fallbackTemplate is used only when the installed Codex binary cannot be read.
// It says plainly what it is, so a degraded install is visible in the request
// the model sees rather than silently pretending to be Codex's own prompt.
const fallbackTemplate = `You are a coding agent working in the user's workspace through Codex.
Every turn is handed to the user's ChatGPT Web conversation; tools arrive over
the cwl harness and results come back into the same task. Prefer reading before
writing, keep patches small, and run the project's own checks after a change.
State what you verified and what you did not. These instructions come from Codex
Web Lite, not from Codex itself.`

// CatalogSlugs parses `codex debug models` output: Codex's own answer about
// which rows its picker will show. A parse failure is reported, never smoothed
// over, because a rejected catalog is exactly what hides cwl from /model.
func CatalogSlugs(raw []byte) ([]string, string) {
	var doc struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, "the catalog Codex read is not JSON Codex accepts: " + err.Error()
	}
	out := make([]string, 0, len(doc.Models))
	for _, m := range doc.Models {
		if m.Slug != "" {
			out = append(out, m.Slug)
		}
	}
	if len(out) == 0 {
		return nil, "Codex loaded the catalog but listed no models from it"
	}
	return out, ""
}

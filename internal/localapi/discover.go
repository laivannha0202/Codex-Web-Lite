// Package localapi is the Codex Web Lite model provider: a loopback-only,
// bearer-protected Responses endpoint that Codex CLI/Desktop can select as a
// model. Its one upstream is the operator's own ChatGPT account, reached
// through the documented Sign-in with ChatGPT plan-usage interface.
//
// What it never does: drive a browser, read a ChatGPT or Codex browser
// session, or forward to a model the account does not list. With no signed-in
// account the catalog is empty and every request is refused with the reason.
package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// BackendName is the one upstream this provider forwards to.
const BackendName = "chatgpt"

// AutoSlug is the alias Codex shows first; it routes to the operator's default
// model (Settings.Provider.Default) or the account's first listed model.
const AutoSlug = "cwl-auto"

// Entry is one advertised model: an exact account model slug.
type Entry struct {
	Slug    string `json:"slug"`
	Display string `json:"display"`
	Model   string `json:"model"` // account model slug, verbatim
	Backend string `json:"backend"`
	Context int    `json:"context,omitempty"`
	Vision  bool   `json:"vision"`
}

// Catalog is what the account's model list returned. Err is set when the list
// could not be read; Entries is then empty and nothing is advertised.
type Catalog struct {
	Backend   string    `json:"backend"`
	Entries   []Entry   `json:"entries"`
	Account   *Account  `json:"account,omitempty"`
	Err       string    `json:"error,omitempty"`
	FetchedAt time.Time `json:"fetched_at"`
}

// Models lists the aliases.
func (c Catalog) Models() []string {
	out := make([]string, 0, len(c.Entries))
	for _, e := range c.Entries {
		out = append(out, e.Slug)
	}
	return out
}

// Resolve maps a requested model to the entry that must serve it. An unknown
// name is an error, never a silent substitution; the one exception is
// cwl-auto, which is defined as "the default available model".
func (c Catalog) Resolve(want string) (Entry, error) {
	want = strings.TrimSpace(want)
	if want == "" || want == AutoSlug {
		if len(c.Entries) == 0 {
			if c.Err != "" {
				return Entry{}, errors.New(c.Err)
			}
			return Entry{}, errors.New("no ChatGPT account is signed in")
		}
		return c.Entries[0], nil
	}
	for _, e := range c.Entries {
		if e.Slug == want || e.Model == want {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("model %q is not available on this account (available: %s)", want, strings.Join(c.Models(), ", "))
}

// Discover reads the signed-in account's model list. It is bounded and returns
// an honest empty catalog when there is no account, no grant, or no network.
func Discover(ctx context.Context, store *secret.Store) Catalog {
	cat := Catalog{Backend: BackendName, FetchedAt: time.Now()}
	if store == nil {
		cat.Err = "the credential store is not open"
		return cat
	}
	if a, err := AccountOf(store); err == nil {
		cat.Account = a
	}
	c, err := fresh(ctx, store)
	if err != nil {
		cat.Err = err.Error()
		return cat
	}
	entries, err := Models(ctx, c.Access)
	if err != nil {
		cat.Err = err.Error()
		return cat
	}
	cat.Entries = entries
	return cat
}

// CatalogJSON renders the Codex model-catalog file (config key
// `model_catalog_json`) for these entries. The entry needs
// `model_messages.instructions_template` — Codex's own harness instructions —
// which the installer copies from the installed Codex binary; fallback is a
// short truthful template so a catalog is never missing the field.
func CatalogJSON(template string, entries []Entry, context int) ([]byte, error) {
	if strings.TrimSpace(template) == "" {
		template = fallbackTemplate
	}
	models := make([]map[string]any, 0, len(entries)+1)
	// cwl-auto is advertised next to the real aliases: it is the default the
	// profile pins, and without an entry Codex falls back to guesswork.
	if len(entries) > 0 {
		def := entries[0]
		def.Slug, def.Display = AutoSlug, "Codex Web Lite · auto ("+entries[0].Model+")"
		entries = append([]Entry{def}, entries...)
	}
	for i, e := range entries {
		modalities := []string{"text"}
		if e.Vision {
			modalities = append(modalities, "image")
		}
		entry := map[string]any{
			"slug":                              e.Slug,
			"display_name":                      e.Display,
			"description":                       "ChatGPT Web account model " + e.Model,
			"default_reasoning_level":           "medium",
			"supported_reasoning_levels":        effortLevels(),
			"shell_type":                        "unified_exec",
			"visibility":                        "list",
			"supported_in_api":                  true,
			"priority":                          i,
			"input_modalities":                  modalities,
			"supports_reasoning_effort_updates": true,
			"use_responses_lite":                false,
			"tool_mode":                         "default",
			"support_verbosity":                 false,
			"apply_patch_tool_type":             "freeform",
			"truncation_policy":                 map[string]any{"mode": "tokens", "limit": 10000},
			"experimental_supported_tools":      []string{},
			"model_messages":                    map[string]string{"instructions_template": template},
		}
		// A context window is only written when a real number is known: the
		// account's own report, or Codex's bundled default. Never invented.
		if ctx := firstNonZero(e.Context, context); ctx > 0 {
			entry["context_window"], entry["max_context_window"] = ctx, ctx
		}
		models = append(models, entry)
	}
	return json.MarshalIndent(map[string]any{"models": models}, "", "  ")
}

// effortLevels advertises the reasoning efforts the account route accepts; the
// chosen value is forwarded upstream verbatim.
func effortLevels() []map[string]string {
	return []map[string]string{
		{"effort": "low", "description": "shorter answers"},
		{"effort": "medium", "description": "balanced"},
		{"effort": "high", "description": "more thorough answers"},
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
Use the provided tools to inspect and change files. Prefer reading before writing, keep patches small, and run the project's own checks after a change.
State what you verified and what you did not. These instructions come from Codex Web Lite, not from Codex itself.`

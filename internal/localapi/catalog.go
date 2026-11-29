package localapi

import (
	"encoding/json"
	"strings"
)

// CatalogJSON renders the Codex model-catalog file (config key
// `model_catalog_json`) for these entries. The entry needs
// `model_messages.instructions_template` — Codex's own harness instructions —
// which the installer copies from the installed Codex binary; fallback is a
// short truthful template so a catalog is never missing the field.
func CatalogJSON(template string, entries []Entry, context int) ([]byte, error) {
	if strings.TrimSpace(template) == "" {
		template = fallbackTemplate
	}
	if context <= 0 {
		context = 8192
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
		ctxLen := e.Context
		if ctxLen <= 0 {
			ctxLen = context
		}
		models = append(models, map[string]any{
			"slug":                    e.Slug,
			"display_name":            e.Display,
			"description":             "Served locally by " + e.Backend + " model " + e.Model,
			"default_reasoning_level": "medium",
			"supported_reasoning_levels": []map[string]string{
				{"effort": "low", "description": "shorter answers"},
				{"effort": "medium", "description": "balanced"},
				{"effort": "high", "description": "more thorough answers"},
			},
			"shell_type":                        "unified_exec",
			"visibility":                        "list",
			"supported_in_api":                  true,
			"priority":                          i,
			"context_window":                    ctxLen,
			"max_context_window":                ctxLen,
			"input_modalities":                  modalities,
			"supports_reasoning_effort_updates": true,
			"use_responses_lite":                false,
			"tool_mode":                         "default",
			"support_verbosity":                 false,
			"apply_patch_tool_type":             "freeform",
			"truncation_policy":                 map[string]any{"mode": "tokens", "limit": 10000},
			"experimental_supported_tools":      []string{},
			"model_messages":                    map[string]string{"instructions_template": template},
		})
	}
	return json.MarshalIndent(map[string]any{"models": models}, "", "  ")
}

// fallbackTemplate is used only when the installed Codex binary cannot be read.
// It says plainly what it is, so a degraded install is visible in the request
// the model sees rather than silently pretending to be Codex's own prompt.
const fallbackTemplate = `You are a coding agent working in the user's workspace through Codex.
Use the provided tools to inspect and change files. Prefer reading before writing, keep patches small, and run the project's own checks after a change.
State what you verified and what you did not. These instructions come from Codex Web Lite, not from Codex itself.`

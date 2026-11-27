package session

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// APIBase is the public Responses base URL for plan and API-key modes.
const APIBase = "https://api.openai.com/v1"

// ModelCatalog calls GET /v1/models with the same bearer token used for
// inference and returns entries with visibility "list" in server order. This is
// the account-aware catalog; the app-server catalog is a bundled fallback.
func ModelCatalog(ctx context.Context, baseURL, token string) ([]CatalogModel, error) {
	if baseURL == "" {
		baseURL = APIBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(baseURL, "/")+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("models: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("models: read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("models: HTTP %d: %s", resp.StatusCode, apiErrorDetail(body))
	}
	var out struct {
		Models []CatalogModel `json:"models"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("models: parse: %w", err)
	}
	visible := out.Models[:0]
	for _, m := range out.Models {
		if m.Visibility == "list" {
			visible = append(visible, m)
		}
	}
	return visible, nil
}

// CatalogModel is one /v1/models entry.
type CatalogModel struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
}

// apiErrorDetail prefers the structured error object, then the direct-admission
// {"detail": ...} shape, then the raw body, redacted by the caller.
func apiErrorDetail(body []byte) string {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Param   string `json:"param"`
		} `json:"error"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(body, &e) == nil {
		if e.Error.Code != "" || e.Error.Message != "" {
			s := e.Error.Code
			if e.Error.Message != "" {
				if s != "" {
					s += ": "
				}
				s += e.Error.Message
			}
			if e.Error.Param != "" {
				s += " (param: " + e.Error.Param + ")"
			}
			return s
		}
		if e.Detail != "" {
			return e.Detail
		}
	}
	if len(body) > 400 {
		body = body[:400]
	}
	return string(body)
}

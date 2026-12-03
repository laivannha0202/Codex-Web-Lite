package chatgptplan

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

// API is the documented resource and Responses base URL.
const API = "https://api.openai.com/v1"

// DirectScope is the scope that permits inference against the user's ChatGPT
// plan. Without it a sign-in is still valid, but no turn may be sent.
const DirectScope = "chatgpt.tokens.use.direct"

// Grant is one validated OAuth access grant. Never log or serialize it outside
// the protected account record.
type Grant struct {
	AccessToken string    `json:"access_token"`
	Scope       string    `json:"scope"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Check refuses an empty, malformed, expired or under-scoped grant.
func (g Grant) Check() error {
	if strings.TrimSpace(g.AccessToken) == "" || strings.ContainsAny(g.AccessToken, " \t\r\n") {
		return errors.New("no valid OAuth access token")
	}
	if !g.ExpiresAt.IsZero() && !time.Now().Before(g.ExpiresAt) {
		return errors.New("OAuth access token expired; sign in again")
	}
	if !hasDirectScope(g.Scope) {
		return errors.New("ChatGPT plan usage is not authorized; sign in again and approve plan access")
	}
	return nil
}

// Client is the text smoke client. The Codex launcher and proxy share the same
// documented endpoints but manage grants through the account store.
type Client struct {
	base  string
	hc    *http.Client
	grant Grant
}

// New builds a client for one validated grant.
func New(g Grant) (*Client, error) { return newClient(API, g) }

// newClient keeps the endpoint override private to package tests.
func newClient(base string, g Grant) (*Client, error) {
	if err := g.Check(); err != nil {
		return nil, err
	}
	return &Client{base: base, grant: g, hc: &http.Client{
		Transport: &http.Transport{
			ResponseHeaderTimeout: 45 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			IdleConnTimeout:       60 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// APIError preserves only a bounded machine code, parameter and request ID.
// The response body is never copied into an error, because it could echo
// account text or a credential.
type APIError struct {
	Status                 int
	Code, Param, RequestID string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("ChatGPT plan request failed (HTTP %d, code %q, parameter %q, request ID %q)", e.Status, e.Code, e.Param, e.RequestID)
}

func safe(s string) string {
	if len(s) > 160 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.-[]", r)) {
			return ""
		}
	}
	return s
}

func (c *Client) request(ctx context.Context, method, path string, body io.Reader, stream bool) (*http.Response, error) {
	if err := c.grant.Check(); err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, errors.New("could not construct request")
	}
	r.Header.Set("Authorization", "Bearer "+c.grant.AccessToken)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if stream {
		r.Header.Set("Accept", "text/event-stream")
	}
	res, err := c.hc.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("ChatGPT plan transport failed")
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return res, nil
	}
	defer res.Body.Close()
	var msg struct {
		Error struct {
			Code  string `json:"code"`
			Param string `json:"param"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&msg)
	return nil, &APIError{Status: res.StatusCode, Code: safe(msg.Error.Code), Param: safe(msg.Error.Param), RequestID: safe(res.Header.Get("x-request-id"))}
}

// Model is one account-scoped model row from /models.
type Model struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
}

// Models returns only entries intended for display, in the server's order.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	res, err := c.request(ctx, http.MethodGet, "/models", nil, false)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return decodeModels(res.Body)
}

func decodeModels(r io.Reader) ([]Model, error) {
	var catalog struct {
		Models []Model `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 8<<20)).Decode(&catalog); err != nil {
		return nil, errors.New("invalid account model catalog")
	}
	if catalog.Models == nil {
		return nil, errors.New("account model catalog missing models")
	}
	var out []Model
	seen := map[string]bool{}
	for _, m := range catalog.Models {
		if m.Visibility == "list" && strings.TrimSpace(m.Slug) != "" && !seen[m.Slug] {
			seen[m.Slug] = true
			out = append(out, m)
		}
	}
	return out, nil
}

// Message is restricted to text. Local tools and subagents run through native
// Codex, not through this smoke client.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// TextRequest is one text-only Responses turn.
type TextRequest struct {
	Model        string
	Instructions string
	Input        []Message
}

// StreamText verifies the model against the current account catalog, then uses
// the documented Responses endpoint with store=false and stream=true. Success
// requires response.completed. A failed or partial stream is never retried
// here.
func (c *Client) StreamText(ctx context.Context, r TextRequest, onDelta func(string) error) error {
	if r.Model == "" || len(r.Input) == 0 || onDelta == nil {
		return errors.New("model, input and delta handler required")
	}
	for _, m := range r.Input {
		if m.Role != "user" && m.Role != "assistant" && m.Role != "developer" {
			return errors.New("unsupported input role")
		}
	}
	models, err := c.Models(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, m := range models {
		if m.Slug == r.Model {
			found = true
			break
		}
	}
	if !found {
		return errors.New("model not listed for the authorized account")
	}
	payload := struct {
		Model        string    `json:"model"`
		Instructions string    `json:"instructions,omitempty"`
		Input        []Message `json:"input"`
		Store        bool      `json:"store"`
		Stream       bool      `json:"stream"`
	}{r.Model, r.Instructions, r.Input, false, true}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	res, err := c.request(ctx, http.MethodPost, "/responses", bytes.NewReader(b), true)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if media != "text/event-stream" {
		return errors.New("expected a Responses SSE stream")
	}
	return readSSE(res.Body, onDelta)
}

func readSSE(r io.Reader, onDelta func(string) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 8<<20)
	var data []string
	size := 0
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			if len(data) == 0 {
				continue
			}
			raw := strings.Join(data, "\n")
			data = nil
			size = 0
			if raw == "[DONE]" {
				return errors.New("stream ended before response.completed")
			}
			var ev struct {
				Type     string `json:"type"`
				Delta    string `json:"delta"`
				Response struct {
					Status string `json:"status"`
					Error  struct {
						Code string `json:"code"`
					} `json:"error"`
				} `json:"response"`
			}
			if err := json.Unmarshal([]byte(raw), &ev); err != nil {
				return errors.New("invalid Responses event")
			}
			switch ev.Type {
			case "response.output_text.delta":
				if err := onDelta(ev.Delta); err != nil {
					return err
				}
			case "response.completed":
				if ev.Response.Status != "completed" {
					return errors.New("terminal response did not report completed status")
				}
				return nil
			case "response.failed", "response.incomplete", "error":
				return fmt.Errorf("Responses terminal failure (%s, code %q)", ev.Type, safe(ev.Response.Error.Code))
			}
		} else if strings.HasPrefix(line, "data:") {
			v := strings.TrimPrefix(line[5:], " ")
			size += len(v) + 1
			if size > 8<<20 {
				return errors.New("Responses event too large")
			}
			data = append(data, v)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("Responses stream interrupted: %w", err)
	}
	return errors.New("stream closed without response.completed")
}

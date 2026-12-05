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
	RetryAfter             string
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
	return nil, readAPIError(res, c.grant.AccessToken)
}

func readAPIError(res *http.Response, credentials ...string) *APIError {
	var msg struct {
		Error struct {
			Code  string `json:"code"`
			Param string `json:"param"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&msg)
	field := func(value string) string {
		for _, secret := range credentials {
			if secret != "" && strings.Contains(value, secret) {
				return ""
			}
		}
		return safe(value)
	}
	retry := res.Header.Get("Retry-After")
	if _, err := http.ParseTime(retry); err != nil {
		if strings.Trim(retry, "0123456789") != "" || len(retry) > 10 {
			retry = ""
		}
	}
	return &APIError{Status: res.StatusCode, Code: field(msg.Error.Code), Param: field(msg.Error.Param), RequestID: field(res.Header.Get("x-request-id")), RetryAfter: retry}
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

type ResponseEvent struct {
	Type     string       `json:"type"`
	Delta    string       `json:"delta"`
	Code     string       `json:"code"`
	ItemID   string       `json:"item_id"`
	Item     ResponseItem `json:"item"`
	Response struct {
		Status string `json:"status"`
		Usage  *Usage `json:"usage"`
		Error  struct {
			Code string `json:"code"`
		} `json:"error"`
	} `json:"response"`
}

type responseEvent = ResponseEvent

func (e responseEvent) terminal() bool {
	switch e.Type {
	case "response.completed", "response.failed", "response.incomplete", "response.cancelled", "error":
		return true
	}
	return false
}

func readSSE(r io.Reader, onDelta func(string) error) error {
	return scanResponseStream(r, func(_ []byte, ev responseEvent) error {
		switch ev.Type {
		case "response.output_text.delta":
			return onDelta(ev.Delta)
		case "response.failed", "response.incomplete", "response.cancelled", "error":
			return fmt.Errorf("Responses terminal failure (%s, code %q)", ev.Type, safe(firstNonEmpty(ev.Code, ev.Response.Error.Code)))
		}
		return nil
	})
}

// Dispatch complete frames only. Keep SSE fields and event ordering intact
// while bounding frame memory and requiring a real terminal event.
func scanResponseStream(r io.Reader, handle func([]byte, responseEvent) error) error {
	const maxFrame = 8 << 20
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), maxFrame)
	var frame, data bytes.Buffer
	for sc.Scan() {
		line := sc.Text()
		if frame.Len()+len(line)+1 > maxFrame {
			return errors.New("Responses event too large")
		}
		frame.WriteString(line)
		frame.WriteByte('\n')
		if line == "" {
			var ev responseEvent
			if data.Len() > 0 {
				raw := bytes.TrimSpace(data.Bytes())
				if bytes.Equal(raw, []byte("[DONE]")) {
					return errors.New("stream ended before response.completed")
				}
				if json.Unmarshal(raw, &ev) != nil || ev.Type == "" {
					return errors.New("invalid Responses event")
				}
				if ev.Type == "response.completed" && ev.Response.Status != "completed" {
					return errors.New("terminal response did not report completed status")
				}
			}
			if err := handle(frame.Bytes(), ev); err != nil {
				return err
			}
			if ev.terminal() {
				return nil
			}
			frame.Reset()
			data.Reset()
		} else if strings.HasPrefix(line, "data:") {
			data.WriteString(strings.TrimPrefix(line[5:], " "))
			data.WriteByte('\n')
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("Responses stream interrupted: %w", err)
	}
	return errors.New("stream closed without response.completed")
}

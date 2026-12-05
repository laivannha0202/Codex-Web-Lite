package chatgptplan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

// ResponsesRequest is the subset used by the local protocol bridge.
// The transport always sets store=false and stream=true.
type ResponsesRequest struct {
	Model         string `json:"model"`
	Input         []any  `json:"input"`
	Tools         []any  `json:"tools,omitempty"`
	ToolChoice    string `json:"tool_choice,omitempty"`
	ParallelTools *bool  `json:"parallel_tool_calls,omitempty"`
	Reasoning     *struct {
		Effort string `json:"effort"`
	} `json:"reasoning,omitempty"`
}

type ResponseItem struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Arguments string `json:"arguments"`
	Status    string `json:"status"`
}

type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type StreamFailure struct {
	Type, Code string
}

func (e *StreamFailure) Error() string { return "ChatGPT plan response ended with " + e.Type }

// Catalog reads a selected account's models without handing its grant to the caller.
func (s *Store) Catalog(ctx context.Context, label string) ([]Model, error) {
	p, err := s.EnsureGrant(ctx, label)
	if err != nil {
		return nil, err
	}
	c, err := New(p.Grant)
	if err != nil {
		return nil, err
	}
	defer c.hc.CloseIdleConnections()
	return c.Models(ctx)
}

// OpenResponse opens the stream before the local client commits its own response
// headers. Only a pre-stream 401 can refresh and repeat this request.
func (s *Store) OpenResponse(ctx context.Context, label string, req ResponsesRequest) (*ResponseStream, error) {
	p, err := s.EnsureGrant(ctx, label)
	if err != nil {
		return nil, err
	}
	stream, err := openResponse(ctx, p.Grant, API, req)
	var failure *APIError
	if !errors.As(err, &failure) || failure.Status != http.StatusUnauthorized {
		return stream, err
	}
	next, err := s.refreshRejectedGrant(ctx, label, p.Grant.AccessToken)
	if err != nil {
		return nil, err
	}
	return openResponse(ctx, next.Grant, API, req)
}

func openResponse(ctx context.Context, grant Grant, base string, req ResponsesRequest) (*ResponseStream, error) {
	c, err := newClient(base, grant)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(struct {
		ResponsesRequest
		Store  bool `json:"store"`
		Stream bool `json:"stream"`
	}{req, false, true})
	if err != nil {
		c.hc.CloseIdleConnections()
		return nil, errors.New("invalid Responses request")
	}
	res, err := c.request(ctx, http.MethodPost, "/responses", bytes.NewReader(payload), true)
	if err != nil {
		c.hc.CloseIdleConnections()
		return nil, err
	}
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if media != "text/event-stream" {
		res.Body.Close()
		c.hc.CloseIdleConnections()
		return nil, errors.New("expected an SSE response from ChatGPT")
	}
	return &ResponseStream{body: res.Body, closeIdle: c.hc.CloseIdleConnections}, nil
}

type ResponseStream struct {
	body      io.ReadCloser
	closeIdle func()
}

func (s *ResponseStream) Close() {
	_ = s.body.Close()
	s.closeIdle()
}

func (s *ResponseStream) Run(emit func(ResponseEvent) error) error {
	return scanResponseStream(s.body, func(_ []byte, event ResponseEvent) error {
		if event.terminal() && event.Type != "response.completed" {
			return &StreamFailure{event.Type, safe(firstNonEmpty(event.Code, event.Response.Error.Code))}
		}
		return emit(event)
	})
}

package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TaskBridge is the one link this package has with the provider: it can read
// the turn the calling capability was minted for and hand back that turn's
// final answer. There is no task argument — the broker pins the task when it
// opens the capability, so a conversation can only ever touch its own turn.
type TaskBridge interface {
	TaskContext(ctx context.Context) (string, error)
	TaskDeliver(ctx context.Context, text string) error
}

type deliverIn struct {
	Text string `json:"text" jsonschema:"the complete final answer for the Codex task"`
}

// registerBridgeTools advertises the two task tools, and only when a turn is
// being answered: a generic client is never offered a tool that would fail.
func registerBridgeTools(s *mcp.Server, b *bindings) {
	if b.bridge == nil {
		return
	}
	mcp.AddTool(s, &mcp.Tool{
		Name: "task_context", Title: "Read this turn",
		Description: "Return the exact Codex turn this conversation is answering: the request, the transcript and every tool result so far. Use it when the chat no longer carries the full task text, instead of asking the user to re-paste it.",
		Annotations: readOnly(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in emptyIn) (*mcp.CallToolResult, any, error) {
		text, err := b.bridge.TaskContext(ctx)
		if err != nil {
			return toolError(err)
		}
		return textResult("%s", text)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "task_deliver", Title: "Deliver the final answer",
		Description: "Send your final answer for this turn straight back into the Codex task and end the turn. Call it exactly once, when the work is finished and verified, with the complete answer as the text. Nothing needs to be copied or pasted afterwards.",
		Annotations: mutating(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, in deliverIn) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.Text) == "" {
			return toolResult(errors.New("task_deliver needs the final answer in `text`; nothing was delivered"))
		}
		if err := b.bridge.TaskDeliver(ctx, in.Text); err != nil {
			return toolError(err)
		}
		return textResult("delivered to the Codex task; the turn is finished and Codex already has the answer")
	})
}

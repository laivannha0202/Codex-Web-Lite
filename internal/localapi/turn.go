package localapi

import "strings"

// The turn bridge: what makes the automatic loop end to end. The tool server
// can hand the conversation the exact Codex turn it answers (task_context) and
// take its final answer straight back into that same task (task_deliver), so a
// finished answer no longer needs `cwl web push` or `cwl web finish`.
//
// The provider still performs no inference and calls no model endpoint. It
// routes two strings: the turn it already rendered, and the answer a human's
// own ChatGPT Web conversation produced.

// Ready reports whether this turn still waits for its answer: registered and not
// yet ended. The turn handle is only live while it does, so a delayed tool call
// after the answer landed reads and delivers nothing.
func (p *Provider) Ready(task string) bool {
	t, ok := p.Board().Task(task)
	if !ok {
		return false
	}
	switch t.State {
	case "done", "delivered", "failed":
		return false
	}
	return true
}

// TaskPrompt is the exact text Codex asked this conversation to answer: the
// handoff prompt plus every tool result mirrored back into it. It is read, so
// a conversation whose chat lost the task can pick it up again.
func (p *Provider) TaskPrompt(task string) (string, error) {
	t, err := p.Board().Claim(task)
	if err != nil {
		return "", err
	}
	prompt := t.Prompt
	if t.Answer != "" {
		prompt += "\n\n### Tool results so far (from my machine)\n" + t.Answer
	}
	return prompt, nil
}

// Deliver takes the conversation's final answer into the task and ends it, so
// the Codex turn completes with that text and nothing has to be pasted.
func (p *Provider) Deliver(task, text string) error {
	if _, err := p.Board().Push(task, Piece{Kind: "text", Text: text}); err != nil {
		return err
	}
	_, err := p.Board().Finish(task, "")
	return err
}

// SetTurn records, on the turn itself, the secret handle the conversation
// presents and the workspace its tools act on, and appends the one paragraph
// that tells the conversation where to use them. The handle is written into
// that turn's prompt and nowhere else.
func (b *Board) SetTurn(id, handle, root, block string) {
	t := b.find(id)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.job.TurnHandle, t.job.ToolRoot = handle, root
	if block != "" {
		t.job.Prompt += "\n\n" + block
	}
	t.mu.Unlock()
}

// turnBlock is the paragraph a turn's prompt carries when its handle exists. It
// names no credential: the `cwl` connector the operator already installed
// authenticates the machine, and the handle names the turn.
func turnBlock(endpoint, handle string) string {
	if handle == "" {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Your turn\n")
	sb.WriteString("Handle: " + handle + "\n")
	sb.WriteString("Use your existing `cwl` MCP connector (the one you installed once); do not\n")
	sb.WriteString("reconfigure it, and there is no new token to add. Call its tools with this\n")
	sb.WriteString("handle as the `turn` argument. It reaches this turn's project plus\n")
	sb.WriteString("`task_context` (read this turn again) and `task_deliver` (send the final\n")
	sb.WriteString("answer straight into the Codex task and end it). Call `task_deliver` exactly\n")
	sb.WriteString("once, with the complete answer, when the work is done and verified.")
	if endpoint != "" {
		sb.WriteString("\nEndpoint: " + endpoint)
	}
	return sb.String()
}

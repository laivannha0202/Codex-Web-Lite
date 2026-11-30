package localapi

// The turn bridge: what makes the automatic loop end to end. The tool server
// can hand the conversation the exact Codex turn it answers (task_context) and
// take its final answer straight back into that same task (task_deliver), so a
// finished answer no longer needs `cwl web push` or `cwl web finish`.
//
// The provider still performs no inference and calls no model endpoint. It
// routes two strings: the turn it already rendered, and the answer a human's
// own ChatGPT Web conversation produced.

// Ready reports whether this turn still waits for its answer: registered and not
// yet ended. The turn capability is only live while it does, so a delayed tool
// call after the answer landed reads and delivers nothing.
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

// SetCapability records, on the turn itself, the token the conversation presents
// and the workspace its tools act on, and appends the one paragraph that tells
// the conversation where to use them. The token is written into that turn's
// prompt and nowhere else, so the bearer never leaves the task it belongs to and
// no tool argument can name another.
func (b *Board) SetCapability(id, token, root, block string) {
	t := b.find(id)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.job.ToolToken, t.job.ToolRoot = token, root
	if block != "" {
		t.job.Prompt += "\n\n" + block
	}
	t.mu.Unlock()
}

// toolsBlock is the paragraph a turn's prompt carries when its capability exists.
func toolsBlock(endpoint, token string) string {
	if endpoint == "" || token == "" {
		return ""
	}
	return "## Your own tools (this turn only)\n" +
		"MCP endpoint: " + endpoint + "\n" +
		"Bearer: " + token + "\n" +
		"It serves the workspace tools for this turn's project, plus `task_context`\n" +
		"(read this turn again) and `task_deliver` (send the final answer straight\n" +
		"into the Codex task and end it). Call `task_deliver` exactly once, with the\n" +
		"complete answer, when the work is done and verified."
}

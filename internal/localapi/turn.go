package localapi

// The turn bridge: what makes the automatic loop end to end. The tool server
// can hand the conversation the exact Codex turn it answers (task_context) and
// take its final answer straight back into that same task (task_deliver), so a
// finished answer no longer needs `cwl web push` or `cwl web finish`.
//
// The provider still performs no inference and calls no model endpoint. It
// routes two strings: the turn it already rendered, and the answer a human's
// own ChatGPT Web conversation produced.

// Bridge is the half the harness broker calls back into. Set by whoever owns
// both the provider and the broker (internal/app); nil serves the manual
// handoff unchanged.
type Bridge interface {
	// Arm records the task the conversation's tool calls belong to.
	Arm(task string)
	// Disarm forgets the armed turn once it delivered or ended.
	Disarm()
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

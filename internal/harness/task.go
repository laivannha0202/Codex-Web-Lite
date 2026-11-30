package harness

import (
	"context"
	"errors"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

// TurnSource is the provider's side of one turn: the exact text Codex asked
// this conversation to answer, and the delivery of that task's final answer
// back into the same Codex turn.
type TurnSource interface {
	TaskPrompt(task string) (string, error)
	Deliver(task, text string) error
}

// Arm records the task the current provider turn waits on, so the tool server
// can offer that turn's task tools. One provider turn at a time; the tunnel is
// stateless and carries no conversation identity of its own.
//
// ponytail: a task tool call that arrives after a new turn was armed answers
// the newer turn. Upgrade path: pin by the connector's conversation id when the
// tunnel forwards one.
func (b *Broker) Arm(task string) {
	b.pMu.Lock()
	b.armed = task
	b.pMu.Unlock()
}

// Disarm forgets the armed turn once it has ended or delivered.
func (b *Broker) Disarm() {
	b.pMu.Lock()
	b.armed = ""
	b.pMu.Unlock()
}

func (b *Broker) armedTask() string {
	b.pMu.Lock()
	defer b.pMu.Unlock()
	return b.armed
}

// Bridge is what the tool server calls for task_context and task_deliver, or
// nil when no turn is waiting. The task comes from the provider, never from a
// tool argument, so a conversation can only read and finish the turn it
// already belongs to.
func (b *Broker) Bridge() mcpserver.TaskBridge {
	if b.tasks == nil || b.armedTask() == "" {
		return nil
	}
	return turn{source: b.tasks, broker: b}
}

// turn answers for the armed task.
type turn struct {
	source TurnSource
	broker *Broker
}

func (t turn) TaskContext(context.Context) (string, error) {
	task := t.broker.armedTask()
	if task == "" {
		return "", errors.New("no Codex turn is waiting; nothing to read")
	}
	return t.source.TaskPrompt(task)
}

func (t turn) TaskDeliver(_ context.Context, text string) error {
	task := t.broker.armedTask()
	if task == "" {
		return errors.New("no Codex turn is waiting; the answer was not delivered")
	}
	return t.source.Deliver(task, text)
}

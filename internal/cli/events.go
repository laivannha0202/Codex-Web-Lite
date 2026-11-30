package cli

// `cwl events` is the operator's view of MCP Events: what this provider
// advertises, which subscriptions are stored, and the one paragraph to paste
// into a ChatGPT Work chat so the subscription exists at all.
//
// It performs no inference and never contacts ChatGPT: subscribing is done by
// the chat itself over the provider's own authenticated MCP endpoint.

import (
	"context"
	"fmt"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/events"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

const usageEvents = `cwl events — automatic task dispatch through MCP Events

cwl events show       advertised event, stored subscriptions, and the one-time
                      subscription instruction to paste into a Work chat
cwl events list       stored subscriptions as JSON
cwl events remove <id>  revoke one subscription

The subscription is granted once, inside ChatGPT: open a Work chat (or a dot)
and paste the instruction "cwl events show" prints. cwl then announces every
waiting Codex task as task.ready and the chat starts it with no paste.
`

func runEvents(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 || args[0] == "show" {
		return eventsShow(ctx, env)
	}
	switch args[0] {
	case "list":
		return eventsList(env)
	case "remove", "unsubscribe":
		if len(args) < 2 {
			fmt.Fprintln(env.Stderr, "cwl events remove: a subscription id is required (see `cwl events list`)")
			return 2
		}
		return eventsRemove(env, args[1])
	default:
		fmt.Fprint(env.Stderr, usageEvents)
		return 2
	}
}

// eventsStore opens the durable store the provider uses, so the CLI answers the
// same way whether or not the provider runs.
func eventsStore() (*events.Server, *app.Manager, error) {
	mgr, err := app.New(app.Options{NoSeed: true})
	if err != nil {
		return nil, nil, err
	}
	store, err := secret.Open()
	if err != nil {
		return nil, nil, err
	}
	srv, err := events.New(mgr.Paths().Root, store, nil)
	return srv, mgr, err
}

func eventsShow(_ context.Context, env Env) int {
	srv, _, err := eventsStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl events: %s\n", oneLine(err))
		return 1
	}
	subs := srv.Subscriptions()
	fmt.Fprintf(env.Stdout, "MCP Events  %s\nendpoint     %s (the connector you already installed)\n\n", events.Spec, eventsEndpoint(env))
	fmt.Fprintf(env.Stdout, "event        %s — a Codex task is waiting for this conversation\n", events.TaskReady)
	fmt.Fprintf(env.Stdout, "subscriptions %d\n", len(subs))
	for _, s := range subs {
		fmt.Fprintf(env.Stdout, "  %s  %s  expires %s\n", s.ID, s.URL, s.ExpiresAt.Format(time.RFC3339))
	}
	if len(subs) > 0 {
		fmt.Fprintln(env.Stdout, "\nStored subscriptions are resumed on every restart; nothing to redo.")
		return 0
	}
	fmt.Fprintln(env.Stdout, `
One-time setup (inside ChatGPT, once per chat):
  1. Open a ChatGPT Work chat (or a dot) with the `+"`cwl`"+` connector enabled.
  2. Paste this instruction:

     Subscribe to the `+events.TaskReady+` event of my cwl MCP server for
     every project, then for each event read the task with task_context, do the
     work with the connector's tools, verify it, and return the result with
     task_deliver. Do not ask me to paste anything.

  3. Leave that chat subscribed. Every new Codex task is announced there and
     its answer returns into the same Codex session automatically.`)
	return 0
}

// eventsEndpoint is the loopback MCP URL the connector reaches.
func eventsEndpoint(env Env) string {
	mgr, err := app.New(app.Options{NoSeed: true})
	if err != nil || mgr == nil {
		return "http://127.0.0.1:8767/mcp"
	}
	defer mgr.Close()
	_ = env
	return mgr.MCPURL()
}

func eventsList(env Env) int {
	srv, _, err := eventsStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl events: %s\n", oneLine(err))
		return 1
	}
	subs := srv.Subscriptions()
	if len(subs) == 0 {
		fmt.Fprintln(env.Stdout, "no subscription is stored; run `cwl events show`")
		return 0
	}
	for _, s := range subs {
		fmt.Fprintf(env.Stdout, "%s\t%s\t%s\n", s.ID, s.URL, s.ExpiresAt.Format(time.RFC3339))
	}
	return 0
}

func eventsRemove(env Env, id string) int {
	srv, _, err := eventsStore()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl events: %s\n", oneLine(err))
		return 1
	}
	if err := srv.Unsubscribe(id); err != nil {
		fmt.Fprintf(env.Stderr, "cwl events: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(env.Stdout, "revoked %s\n", id)
	return 0
}

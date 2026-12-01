package app

import (
	"context"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/events"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

// startEvents opens the MCP Events store for this run and starts delivery.
//
// The store is the only durable part: a subscription the operator granted once
// survives every provider restart, so a restart does not mean re-subscribing in
// ChatGPT. A store failure is reported and the manual handoff stays available;
// it never stops the provider.
func (m *Manager) startEvents(ctx context.Context, r *providerRun, prov *localapi.Provider) {
	srv, err := events.New(m.paths.Root, m.secrets, func(s string) { m.logf("%s", localapi.Redact(s)) })
	if err != nil {
		m.logf("events: subscription store: %s", localapi.Redact(err.Error()))
		return
	}
	m.mu.Lock()
	r.events = srv
	m.mu.Unlock()
	// The recipient of task.ready gets this task's own handle: the task id
	// names the task, the handle authorizes reading it and delivering its
	// answer. The provider path mints it before the event is published.
	srv.SetPrincipal(func(ctx context.Context) string { return mcpserver.PrincipalFromContext(ctx) })
	srv.GrantFrom(func(taskID string) (events.TurnSnapshot, bool) {
		t, ok := prov.Board().Task(taskID)
		if !ok || t.TurnHandle == "" || !prov.Ready(taskID) {
			// A task id names work; only a live task's own bound handle
			// authorizes it. A cancelled, delivered or expired task grants nothing.
			return events.TurnSnapshot{}, false
		}
		return events.TurnSnapshot{Handle: t.TurnHandle, Workspace: t.Workspace}, true
	})
	prov.Publisher = func(taskID, workspace string) int {
		return srv.Publish("evt_"+taskID, events.TaskReady, map[string]any{
			"task_id": taskID, "workspace": workspace, "state": "QUEUED",
			"created_at": time.Now().UTC().Format(time.RFC3339),
		})
	}
	go srv.Run(ctx)
	n := len(srv.Subscriptions())
	if n == 0 {
		m.logf("events: no subscription yet; the operator subscribes once from a Work chat (see `cwl events show`)")
		return
	}
	m.logf("events: %d stored subscription(s) resumed; waiting tasks are announced automatically", n)
}

// EventsInfo is what the dashboard and the CLI show about event delivery.
type EventsInfo struct {
	Active        bool         `json:"active"`
	Subscriptions []events.Sub `json:"subscriptions,omitempty"`
	Spec          string       `json:"spec,omitempty"`
	// Observed is what the host actually sent this endpoint: discovery,
	// subscription attempts and their codes. It is the difference between
	// "we advertise Events" and "ChatGPT found them".
	Observed []events.Diagnostic `json:"observed,omitempty"`
	// Off reports that the operator has the MCP Events path off: a stored
	// subscription is then dormant and no turn is announced automatically.
	Off bool `json:"off,omitempty"`
}

// EventsState reports the subscription store of the running provider.
func (m *Manager) EventsState() EventsInfo {
	m.mu.Lock()
	r := m.provider
	m.mu.Unlock()
	if r == nil || r.events == nil {
		// The store is durable, so it answers even with the provider stopped:
		// the page must not claim "manual only" while a subscription exists.
		srv, err := events.New(m.paths.Root, m.secrets, nil)
		if err != nil {
			return EventsInfo{}
		}
		subs := srv.Subscriptions()
		// Active means "a turn is announced automatically". With the path off, a
		// stored subscription is inert, so the page says that instead of
		// promising an automatic route nothing runs.
		off := !m.SettingsQuiet().Provider.Events
		return EventsInfo{Active: len(subs) > 0 && !off, Subscriptions: subs, Spec: events.Spec, Off: off}
	}
	subs := r.events.Subscriptions()
	return EventsInfo{Active: len(subs) > 0 && !r.eventsOff, Subscriptions: subs, Spec: events.Spec, Observed: r.events.Diagnostics(), Off: r.eventsOff}
}

// Unsubscribe revokes one stored subscription (dashboard/CLI).
func (m *Manager) Unsubscribe(id string) error {
	m.mu.Lock()
	r := m.provider
	m.mu.Unlock()
	if r == nil || r.events == nil {
		return errNoEvents
	}
	if err := r.events.Unsubscribe(id); err != nil {
		return err
	}
	m.syncEventsOptIn(len(r.events.Subscriptions()) > 0)
	return nil
}

// syncEventsOptIn keeps the saved opt-in equal to what the store holds, so a
// revoke made from a CLI or a dashboard in another process cannot leave the
// setting saying events are on when no subscription exists.
func (m *Manager) syncEventsOptIn(active bool) {
	st := m.SettingsQuiet()
	if st.Provider.Events == active {
		return
	}
	st.Provider.Events = active
	if err := config.SaveSettings(m.paths, st); err != nil {
		m.logf("settings: %v", err)
	}
}

var errNoEvents = errStr("the provider is not running, so there is no subscription store")

type errStr string

func (e errStr) Error() string { return string(e) }

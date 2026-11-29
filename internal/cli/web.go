package cli

// `cwl web` drives the ChatGPT Web handoff from a terminal: list the turns
// Codex is waiting on, read one paste-ready prompt, hand the conversation's
// answer back, and end or cancel a turn.
//
// It is a thin client of the loopback control plane, authenticated with the
// provider bearer from the OS keystore. It performs no inference and never
// touches a browser.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

const usageWeb = `cwl web — hand Codex turns to your own ChatGPT Web conversation

cwl web status                   the running provider's own report
cwl web tasks                    list turns waiting for an answer, oldest first
cwl web claim <id>               print the paste-ready prompt for one turn
cwl web push <id> --text "..."   hand the conversation's answer back
cwl web push <id> --file a.txt   same, from a file (an answer is usually long)
cwl web push <id> --json '{"kind":"tool_call","tool":{"call_id":"c1","name":"read_file","arguments":{"path":"go.mod"}}}'
cwl web finish <id> [--reason]   finish a turn that has no more text to send
cwl web cancel <id> [--reason]   end a turn with a failure Codex will report

cwl web harness acquire <task-id>          mint a tool capability for one task
cwl web harness invoke <capability> <tool> --json '{"path":"go.mod"}'
cwl web harness pending <capability>       side effects waiting for your answer
cwl web harness allow|deny <capability> <approval-id>
cwl web harness release <capability>

Every command uses the operator bearer from the OS keystore. The model bearer
Codex holds cannot reach these routes, and no key is ever read from a URL.
`

// webStatus prints the provider's own report: the same bytes the dashboard
// reads, so the two can never describe different states.
func webStatus(ctx context.Context, c *webClient, env Env) int {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, code, err := c.do(ctx, http.MethodGet, "/status", nil)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl web: %s\n", oneLine(err))
		return 1
	}
	if code != http.StatusOK {
		fmt.Fprintf(env.Stderr, "cwl web: HTTP %d %s\n", code, string(raw))
		return 1
	}
	var st localapi.StatusReport
	if err := json.Unmarshal(raw, &st); err != nil {
		fmt.Fprintf(env.Stderr, "cwl web: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(env.Stdout, "provider  %s  up %ds\n", st.Addr, st.UptimeS)
	fmt.Fprintf(env.Stdout, "harness   %s\n", onOff(st.Harness))
	fmt.Fprintf(env.Stdout, "policy    %s\n", valueOr(st.Policy, "not set"))
	fmt.Fprintf(env.Stdout, "write     %s\nexec      %s\n", onOff(st.Write), onOff(st.Exec))
	for _, r := range st.Roots {
		fmt.Fprintf(env.Stdout, "root      %s\n", r)
	}
	fmt.Fprintf(env.Stdout, "tasks     %d\n", len(st.Tasks))
	fmt.Fprintf(env.Stdout, "inference %s\n", st.Inference)
	return 0
}

// webClient is the control-plane client.
type webClient struct {
	base  string
	token string
	http  *http.Client
}

func runWeb(ctx context.Context, env Env, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, usageWeb)
		return 2
	}
	c, err := newWebClient()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl web: %s\n", oneLine(err))
		return 1
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch args[0] {
	case "status":
		return webStatus(ctx, c, env)
	case "tasks":
		return webTasks(ctx, env, c)
	case "claim":
		if len(args) < 2 {
			fmt.Fprintln(env.Stderr, "cwl web claim: a task id is required (see `cwl web tasks`)")
			return 2
		}
		return webClaim(ctx, env, c, args[1])
	case "push":
		return webPush(ctx, env, c, args[1:])
	case "finish":
		if len(args) < 2 {
			fmt.Fprintln(env.Stderr, "cwl web finish: a task id is required")
			return 2
		}
		return webFinish(ctx, env, c, args[1], args[2:])
	case "cancel":
		if len(args) < 2 {
			fmt.Fprintln(env.Stderr, "cwl web cancel: a task id is required")
			return 2
		}
		return webFinish(ctx, env, c, args[1], append([]string{"--reason"}, args[2:]...))
	case "harness":
		return webHarness(ctx, env, c, args[1:])
	default:
		fmt.Fprintf(env.Stderr, "cwl web: unknown subcommand %q\n\n"+usageWeb, args[0])
		return 2
	}
}

func newWebClient() (*webClient, error) {
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		return nil, err
	}
	defer mgr.Close()
	// The control bearer, not the model bearer: cwl web reads prompts and writes
	// answers, which the half Codex holds must never be able to do.
	tok, err := mgr.ControlToken()
	if err != nil {
		return nil, err
	}
	return &webClient{
		base:  "http://" + mgr.ProviderAddr(),
		token: tok,
		http:  &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (c *webClient) do(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		rdr = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("the provider is not answering on %s; start it with `cwl provider` or in the dashboard: %w", c.base, err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	return out, res.StatusCode, err
}

func webTasks(ctx context.Context, env Env, c *webClient) int {
	raw, code, err := c.do(ctx, http.MethodGet, "/control/tasks", nil)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl web tasks: %s\n", oneLine(err))
		return 1
	}
	if code != http.StatusOK {
		fmt.Fprintf(env.Stderr, "cwl web tasks: %s\n", apiError(raw))
		return 1
	}
	var out struct {
		Tasks []localapi.Task `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		fmt.Fprintf(env.Stderr, "cwl web tasks: unreadable answer: %s\n", oneLine(err))
		return 1
	}
	if len(out.Tasks) == 0 {
		fmt.Fprintln(env.Stdout, "no turn is waiting; Codex has not asked this provider for anything yet")
		return 0
	}
	for _, t := range out.Tasks {
		fmt.Fprintf(env.Stdout, "%s  %-9s %-10s %s\n", t.ID, t.State, age(t.CreatedAt), t.Excerpt)
	}
	return 0
}

func webClaim(ctx context.Context, env Env, c *webClient, id string) int {
	raw, code, err := c.do(ctx, http.MethodGet, "/control/claim?id="+id, nil)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl web claim: %s\n", oneLine(err))
		return 1
	}
	if code != http.StatusOK {
		fmt.Fprintf(env.Stderr, "cwl web claim: %s\n", apiError(raw))
		return 1
	}
	var out struct {
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		fmt.Fprintf(env.Stderr, "cwl web claim: unreadable answer: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(env.Stdout, "%s\n", out.Prompt)
	return 0
}

func webPush(ctx context.Context, env Env, c *webClient, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(env.Stderr, "cwl web push: a task id is required")
		return 2
	}
	id := args[0]
	fs := flag.NewFlagSet("web push", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	text := fs.String("text", "", "the conversation's answer as plain text")
	file := fs.String("file", "", "a file holding the answer")
	js := fs.String("json", "", "the conversation's structured answer (text, tool_call or the envelope)")
	if ok, code := parse(fs, env, args[1:]); !ok {
		return code
	}
	body := map[string]any{"id": id}
	switch {
	case *js != "":
		body["turn"] = json.RawMessage(*js)
	case *file != "":
		b, err := os.ReadFile(*file)
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl web push: %s\n", oneLine(err))
			return 1
		}
		if !json.Valid(b) {
			body["text"] = string(b)
		} else {
			body["turn"] = json.RawMessage(b)
		}
	case *text != "":
		body["text"] = *text
	default:
		fmt.Fprintln(env.Stderr, "cwl web push: send --text, --file or --json")
		return 2
	}
	raw, code, err := c.do(ctx, http.MethodPost, "/control/push", body)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl web push: %s\n", oneLine(err))
		return 1
	}
	if code != http.StatusOK {
		fmt.Fprintf(env.Stderr, "cwl web push: %s\n", apiError(raw))
		return 1
	}
	var out struct {
		Accepted string        `json:"accepted"`
		Task     localapi.Task `json:"task"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		fmt.Fprintf(env.Stderr, "cwl web push: unreadable answer: %s\n", oneLine(err))
		return 1
	}
	fmt.Fprintf(env.Stdout, "accepted %s; task %s is %s (%d tool call(s) queued)\n", out.Accepted, out.Task.ID, out.Task.State, out.Task.Tools)
	return 0
}

func webFinish(ctx context.Context, env Env, c *webClient, id string, args []string) int {
	fs := flag.NewFlagSet("web finish", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	reason := fs.String("reason", "", "why the turn ends (required when no answer was sent)")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	raw, code, err := c.do(ctx, http.MethodPost, "/control/finish", map[string]any{"id": id, "reason": *reason})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl web finish: %s\n", oneLine(err))
		return 1
	}
	if code != http.StatusOK {
		fmt.Fprintf(env.Stderr, "cwl web finish: %s\n", apiError(raw))
		return 1
	}
	var out struct {
		Task localapi.Task `json:"task"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		fmt.Fprintf(env.Stderr, "cwl web finish: unreadable answer: %s\n", oneLine(err))
		return 1
	}
	if out.Task.State != "done" {
		fmt.Fprintf(env.Stderr, "task %s ended as %s: Codex will report: %s\n", out.Task.ID, out.Task.State, out.Task.Answer)
		return 1
	}
	fmt.Fprintf(env.Stdout, "task %s delivered to Codex\n", out.Task.ID)
	return 0
}

// webHarness drives the Full Harness broker: it lets the Web conversation act
// through the same native tools a local client gets, with every write and
// command answered here.
func webHarness(ctx context.Context, env Env, c *webClient, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, usageWeb)
		return 2
	}
	verb := args[0]
	rest := args[1:]
	need := func(n int) bool {
		if len(rest) < n {
			fmt.Fprintf(env.Stderr, "cwl web harness %s: %d argument(s) required\n", verb, n)
			return false
		}
		return true
	}
	switch verb {
	case "acquire":
		if !need(1) {
			return 2
		}
		raw, code, err := c.do(ctx, http.MethodPost, "/harness/acquire", map[string]any{"task": rest[0]})
		if err != nil || code != http.StatusOK {
			return harnessErr(env, verb, raw, err)
		}
		var g localapi.Grant
		if err := json.Unmarshal(raw, &g); err != nil {
			fmt.Fprintf(env.Stderr, "cwl web harness acquire: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "capability %s\nworkspace %s\nwrite %v  exec %v  expires %s\ntools %d\n",
			g.Capability, g.Workspace, g.Write, g.Exec, g.ExpiresAt.Format(time.RFC3339), len(g.Tools))
		return 0
	case "invoke":
		if !need(2) {
			return 2
		}
		fs := flag.NewFlagSet("web harness invoke", flag.ContinueOnError)
		fs.SetOutput(env.Stderr)
		js := fs.String("json", "{}", "tool arguments as JSON")
		if ok, code := parse(fs, env, rest[2:]); !ok {
			return code
		}
		var args map[string]any
		if err := json.Unmarshal([]byte(*js), &args); err != nil {
			fmt.Fprintf(env.Stderr, "cwl web harness invoke: --json: %s\n", oneLine(err))
			return 2
		}
		raw, code, err := c.do(ctx, http.MethodPost, "/harness/invoke", map[string]any{
			"capability": rest[0], "tool": rest[1], "arguments": args,
		})
		if err != nil || code != http.StatusOK {
			return harnessErr(env, verb, raw, err)
		}
		var res localapi.ToolResult
		if err := json.Unmarshal(raw, &res); err != nil {
			fmt.Fprintf(env.Stderr, "cwl web harness invoke: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprint(env.Stdout, res.Output)
		if res.Output != "" && !strings.HasSuffix(res.Output, "\n") {
			fmt.Fprintln(env.Stdout)
		}
		if res.Error {
			return 1
		}
		return 0
	case "pending":
		if !need(1) {
			return 2
		}
		raw, code, err := c.do(ctx, http.MethodGet, "/harness/approvals?capability="+rest[0], nil)
		if err != nil || code != http.StatusOK {
			return harnessErr(env, verb, raw, err)
		}
		var out struct {
			Pending []map[string]any `json:"pending"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			fmt.Fprintf(env.Stderr, "cwl web harness pending: %s\n", oneLine(err))
			return 1
		}
		if len(out.Pending) == 0 {
			fmt.Fprintln(env.Stdout, "nothing is waiting for you")
			return 0
		}
		for _, p := range out.Pending {
			fmt.Fprintf(env.Stdout, "%v  %v  %v\n", p["ID"], p["Tool"], p["Detail"])
		}
		return 0
	case "allow", "deny":
		if !need(2) {
			return 2
		}
		raw, code, err := c.do(ctx, http.MethodPost, "/harness/approval", map[string]any{
			"capability": rest[0], "id": rest[1], "allow": verb == "allow",
		})
		if err != nil || code != http.StatusOK {
			return harnessErr(env, verb, raw, err)
		}
		fmt.Fprintf(env.Stdout, "%sed %s\n", verb, rest[1])
		return 0
	case "release":
		if !need(1) {
			return 2
		}
		raw, code, err := c.do(ctx, http.MethodPost, "/harness/release", map[string]any{"capability": rest[0]})
		if err != nil || code != http.StatusOK {
			return harnessErr(env, verb, raw, err)
		}
		fmt.Fprintln(env.Stdout, "released")
		return 0
	default:
		fmt.Fprintf(env.Stderr, "cwl web harness: unknown verb %q\n\n"+usageWeb, verb)
		return 2
	}
}

func harnessErr(env Env, verb string, raw []byte, err error) int {
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl web harness %s: %s\n", verb, oneLine(err))
		return 1
	}
	fmt.Fprintf(env.Stderr, "cwl web harness %s: %s\n", verb, apiError(raw))
	return 1
}

// apiError pulls the message out of a control-plane error envelope.
func apiError(raw []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func age(t time.Time) string {
	d := time.Since(t).Round(time.Second)
	if d < time.Minute {
		return d.String() + " ago"
	}
	return fmt.Sprintf("%dm ago", int(d.Minutes()))
}

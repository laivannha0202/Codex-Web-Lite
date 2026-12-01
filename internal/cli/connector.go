package cli

// `cwl connector` answers one question without a Codex turn: what does the
// ChatGPT connector actually reach right now, and is it the connector this
// runtime serves? It authenticates with this machine's own bearer, reads the
// live tool catalog and the events catalog, and reports the tunnel the runtime
// forwards through.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/events"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

const usageConnector = `cwl connector — read-only diagnostic of the ChatGPT connector

cwl connector        tools, events and tunnel the connector reaches right now
cwl connector --json same report as JSON

It performs no inference, needs no Codex turn, and prints no secret: only the
machine bearer, held 0600 in the cwl state dir, is used to ask this runtime.
`

func runConnector(ctx context.Context, env Env, args []string) int {
	asJSON := false
	for _, a := range args {
		switch a {
		case "--json", "-json":
			asJSON = true
		case "-h", "--help", "help":
			fmt.Fprint(env.Stdout, usageConnector)
			return 0
		default:
			fmt.Fprint(env.Stderr, usageConnector)
			return 2
		}
	}
	mgr, err := app.New(app.Options{Version: Version})
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl connector: %s\n", oneLine(err))
		return 1
	}
	defer mgr.Close()

	tok, err := mgr.MCPToken()
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl connector: %s\n", oneLine(err))
		return 1
	}
	url := mgr.MCPURL()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	rep := connectorReport{Endpoint: url, Catalog: mcpserver.ToolCatalogVersion}
	names, err := liveTools(ctx, url, tok)
	if err != nil {
		rep.Error = oneLine(err)
	} else {
		rep.Tools = names
	}
	rep.Events = liveEvents(ctx, url, tok)
	rep.Observed = mgr.Provider(ctx).Events.Observed
	rep.Tunnel = runningTunnel(mgr)
	if conn, ok := activeConnection(mgr); ok {
		rep.TunnelID = conn.TunnelID
	}
	if asJSON {
		_ = json.NewEncoder(env.Stdout).Encode(rep)
	} else {
		printConnector(env, rep)
	}
	if rep.Error != "" {
		return 1
	}
	return 0
}

type connectorReport struct {
	Endpoint string   `json:"endpoint"`
	Tools    []string `json:"tools,omitempty"`
	Catalog  string   `json:"catalog"`
	Events   string   `json:"events"`
	Tunnel   string   `json:"tunnel"`
	TunnelID string   `json:"tunnel_id,omitempty"`
	Error    string   `json:"error,omitempty"`
	// Observed is what the provider itself saw the host ask: the evidence
	// behind "ChatGPT found the Events surface" or the reason it did not.
	Observed []events.Diagnostic `json:"observed,omitempty"`
}

// liveTools lists the tool catalog over the same authenticated endpoint the
// connector uses. Listing needs no turn: it is the discovery the host performs.
func liveTools(ctx context.Context, url, token string) ([]string, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "cwl-connector", Version: Version}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url,
		HTTPClient: &http.Client{Transport: bearerRT(token)}}, nil)
	if err != nil {
		return nil, fmt.Errorf("the tool endpoint is not answering at %s (%v); start `cwl provider` or `cwl`", url, err)
	}
	defer sess.Close()
	var names []string
	for t, err := range sess.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		names = append(names, t.Name)
	}
	return names, nil
}

// liveEvents asks events/list over the same session-less POST the host uses.
func liveEvents(ctx context.Context, url, token string) string {
	body := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"events/list","params":{}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, body)
	if err != nil {
		return "unreachable"
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "unreachable"
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Sprintf("HTTP %d", res.StatusCode)
	}
	buf := make([]byte, 1<<16)
	n, _ := res.Body.Read(buf)
	if strings.Contains(string(buf[:n]), `"`+events.TaskReady+`"`) {
		return "task.ready advertised"
	}
	return "no task.ready in the answer"
}

// runningTunnel says whether the tunnel the plugin points at is alive.
func runningTunnel(mgr *app.Manager) string {
	st := mgr.Provider(context.Background())
	if !st.Running {
		return "provider stopped"
	}
	if st.Tunnel == "" {
		return "no tunnel forwarding"
	}
	if st.TunnelDetail != "" {
		return st.Tunnel + " (" + st.TunnelDetail + ")"
	}
	return st.Tunnel
}

func activeConnection(mgr *app.Manager) (config.Connection, bool) {
	cfg := mgr.SettingsQuiet()
	if len(cfg.Connections) == 0 {
		return config.Connection{}, false
	}
	if c, ok := cfg.Connection(cfg.Active); ok {
		return c, true
	}
	return cfg.Connections[0], true
}

// bearerRT adds this machine's bearer to every request, so the diagnostic asks
// through the same gate the host does.
type bearerRT string

func (t bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(t))
	return http.DefaultTransport.RoundTrip(r)
}

func printConnector(env Env, r connectorReport) {
	fmt.Fprintf(env.Stdout, "endpoint   %s\n", r.Endpoint)
	if r.Error != "" {
		fmt.Fprintf(env.Stdout, "status     NOT REACHABLE: %s\n", r.Error)
	} else {
		fmt.Fprintf(env.Stdout, "tools      %d\n", len(r.Tools))
		for _, n := range r.Tools {
			fmt.Fprintf(env.Stdout, "             %s\n", n)
		}
	}
	fmt.Fprintf(env.Stdout, "events     %s\n", r.Events)
	for _, d := range r.Observed {
		code := ""
		if d.Code != 0 {
			code = fmt.Sprintf(" error %d", d.Code)
		}
		fmt.Fprintf(env.Stdout, "             %s x%d%s\n", d.Method, d.Count, code)
	}
	fmt.Fprintf(env.Stdout, "tunnel     %s\n", r.Tunnel)
	if r.TunnelID != "" {
		fmt.Fprintf(env.Stdout, "tunnel id  %s\n", r.TunnelID)
	}
	fmt.Fprintln(env.Stdout, "\nThe plugin's catalog is cached by ChatGPT: after a tool or event change,")
	fmt.Fprintln(env.Stdout, "rescan the plugin on its page so the Chat sees the same list.")
}

package gateway

import (
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

type toolActivity struct {
	Name, Status string
	At           time.Time
}

func (s *Server) observeTools(source mcpserver.TurnSource, tunnelOnly bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.(*mcp.CallToolRequest)
			viaTunnel, _ := ctx.Value(tunnelIngress{}).(bool)
			track := method == "tools/call" && ok && call.Params != nil && (!tunnelOnly || viaTunnel)
			if track {
				var args fixtureCallArgs
				if call.Params.Name != "connector_status" {
					track = json.Unmarshal(call.Params.Arguments, &args) == nil && args.Turn != ""
					if track {
						_, track = source.Bind(ctx, args.Turn)
					}
				}
			}
			result, err := next(ctx, method, req)
			if reply, ok := result.(*mcp.CallToolResult); track && ok && err == nil {
				// Log only names from the registered catalog, never arguments,
				// paths, output, bearer tokens or model-supplied text.
				switch call.Params.Name {
				case "connector_status", "workspace_status", "session_status", "list_files",
					"glob_files", "read_file", "search_files", "inspect_symbols", "read_agents_instructions",
					"git_status", "git_diff", "inspect_patch", "create_file", "write_file",
					"apply_patch", "run_command", "run_build", "run_tests", "task_context", "task_deliver":
					status := "Đã trả kết quả"
					if reply.IsError {
						status = "Bị từ chối hoặc lỗi"
					}
					s.mu.Lock()
					if len(s.toolActivity) == 20 {
						s.toolActivity = slices.Delete(s.toolActivity, 0, 1)
					}
					s.toolActivity = append(s.toolActivity, toolActivity{call.Params.Name, status, time.Now()})
					s.mu.Unlock()
				}
			}
			return result, err
		}
	}
}

func (s *Server) adminLive(w http.ResponseWriter, r *http.Request) {
	session := s.adminSession(r)
	if session == "" {
		http.Error(w, "Dashboard session required", http.StatusUnauthorized)
		return
	}
	view := struct {
		CSRF      string
		Active    int
		Secure    *secureTunnelView
		Tools     []toolActivity
		Approvals []approval.Request
	}{CSRF: s.adminCSRF(session)}
	if s.manual != nil {
		s.manual.mu.Lock()
		view.Active = len(s.manual.tasks)
		s.manual.mu.Unlock()
	}
	if s.secure != nil {
		view.Secure = s.secure.view()
	}
	if s.harnessApprovals != nil {
		view.Approvals = s.harnessApprovals.List()
	}
	s.mu.Lock()
	view.Tools = slices.Clone(s.toolActivity)
	s.mu.Unlock()
	slices.Reverse(view.Tools)
	panelHeaders(w)
	_ = livePage.Execute(w, view)
}

var livePage = template.Must(template.New("live").Parse(`<!doctype html><html lang="vi"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="refresh" content="{{if .Approvals}}10{{else}}3{{end}}">
<title>Gateway Activity</title><style>
:root{color-scheme:light dark;font:1rem system-ui}body{margin:.5rem}
dl{display:grid;grid-template-columns:max-content 1fr;gap:.35rem .65rem}dd{margin:0}
pre{white-space:pre-wrap;overflow-wrap:anywhere}button{font:inherit}li{margin:.2rem 0}
</style></head><body>
<dl><dt>Active tasks</dt><dd>{{.Active}}{{if .Active}} · <a href="/#tasks" target="_parent">Mở handoff</a>{{end}}</dd>
{{with .Secure}}
<dt>Auto reconnect</dt><dd>{{if .Settings.Restore}}Bật{{else}}Tắt{{end}}</dd>
<dt>Tunnel</dt><dd>{{if .Connected}}Đã kết nối và polling{{else if .Running}}{{.Health.State}}{{else}}Đã ngắt{{end}}</dd>
<dt>MCP</dt><dd>{{if .MCPReady}}Loopback sẵn sàng{{else}}Chưa sẵn sàng{{end}}</dd>
{{end}}</dl>
{{if .Approvals}}<h3>Phê duyệt thao tác workspace</h3>
{{range .Approvals}}<form method="post" action="/admin/harness/approval">
<input type="hidden" name="csrf" value="{{$.CSRF}}">
<input type="hidden" name="panel" value="live">
<input name="id" type="hidden" value="{{.ID}}">
<p><code>{{.Tool}}</code> · {{.Workspace}} · {{.Detail}}</p><pre>{{.Preview}}</pre>
<button name="action" value="deny">Từ chối</button> <button name="action" value="allow">Cho phép lần này</button>
</form>{{end}}{{end}}
<ul>{{range .Tools}}<li>{{.At.Format "15:04:05"}} · <code>{{.Name}}</code> · {{.Status}}</li>{{else}}<li>Chưa có lượt gọi công cụ.</li>{{end}}</ul>
</body></html>`))

func (s *Server) adminHandoffs(w http.ResponseWriter, r *http.Request) {
	if s.adminSession(r) == "" || s.manual == nil || s.projects == nil && !s.manual.Capabilities().GatewayHarness {
		http.Error(w, "An authenticated workspace handoff is required", http.StatusForbidden)
		return
	}
	s.manual.mu.Lock()
	type handoffRow struct{ ID, Path, Prompt string }
	tasks := make([]handoffRow, 0, len(s.manual.tasks))
	for _, t := range s.manual.tasks {
		row := handoffRow{ID: t.ID, Prompt: t.Prompt}
		if t.workspace.root != nil {
			row.Path = t.workspace.root.Root
		}
		tasks = append(tasks, row)
	}
	s.manual.mu.Unlock()
	slices.SortFunc(tasks, func(a, b handoffRow) int { return strings.Compare(a.ID, b.ID) })
	panelHeaders(w)
	_ = handoffPage.Execute(w, tasks)
}

func panelHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'self'; base-uri 'none'")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

var handoffPage = template.Must(template.New("handoffs").Parse(`<!doctype html><html lang="vi"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="refresh" content="{{if .}}30{{else}}3{{end}}">
<title>Gateway Handoff</title><style>
:root{color-scheme:light dark;font:1rem system-ui}body{margin:.4rem}
textarea{display:block;box-sizing:border-box;width:100%;margin:.4rem 0 .8rem}
</style></head><body>
{{range .}}<label>Prompt · {{if .Path}}<strong>{{.Path}}</strong> · {{end}}<code>{{.ID}}</code><textarea rows="8" readonly>{{.Prompt}}</textarea></label>
{{else}}<p>Chưa có yêu cầu.</p>{{end}}
</body></html>`))

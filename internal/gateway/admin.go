package gateway

import (
	"crypto/sha256"
	"crypto/subtle"
	"html/template"
	"maps"
	"net/http"
	"sort"
	"strings"
	"time"
)

var page = template.Must(template.New("admin").Parse(`<!doctype html>
<html lang="vi"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>GPT Web Gateway</title><style>
:root{color-scheme:light dark;font:1rem system-ui;--canvas:light-dark(#f3f5f7,#111720);--line:light-dark(#c6ced8,#394759);--accent:light-dark(#15478e,#99c5ff)}
body{max-width:88rem;margin:0 auto;padding:1rem 2rem 3rem;background:var(--canvas)}
header{border-bottom:1px solid var(--line);margin-bottom:1.5rem}h1,h2{line-height:1.2}h1{font-size:1.6rem}h2{font-size:1.25rem}
.layout{display:grid;grid-template-columns:13rem minmax(0,1fr);gap:2rem}
nav{position:sticky;top:1rem;align-self:start}nav a{display:block;color:var(--accent);padding:.5rem .75rem;text-decoration:none;border-radius:.4rem}nav a:hover,nav a:focus-visible{background:Canvas;text-decoration:underline}
section,.login{border:1px solid var(--line);border-radius:.75rem;padding:1.15rem 1.4rem;margin:0 0 1.25rem;background:Canvas}
label,textarea{display:block;margin:.6rem 0}textarea{width:100%;box-sizing:border-box;font:.9rem monospace}
button,input{font:inherit;padding:.4rem .65rem;border:1px solid var(--line);border-radius:.35rem}button{cursor:pointer}
form{margin:.6rem 0}code,dd{overflow-wrap:anywhere}dd{margin-left:0;margin-bottom:.6rem}
table{text-align:left;border-collapse:collapse;width:100%}td,th{padding:.4rem;border-bottom:1px solid var(--line)}
.login{max-width:30rem}@media(max-width:48rem){body{padding:1rem}.layout{display:block}nav{position:static;display:flex;flex-wrap:wrap;margin-bottom:1rem}}
</style></head><body><header><h1>GPT Web Gateway</h1></header>
{{if .Authorized}}
<div class="layout"><nav aria-label="Quản trị">
<a href="#overview">Tổng quan</a><a href="#models">Models</a><a href="#keys">API Keys</a>
{{if .Plan}}<a href="#accounts">Tài khoản ChatGPT</a>{{end}}
{{if .Manual}}<a href="#tasks">Handoff</a>{{end}}<a href="#mcp">MCP</a>
<a href="#activity">Hoạt động</a><a href="#integration">Claude Code</a>
<form method="post" action="/admin/login"><button name="action" value="logout">Đăng xuất</button></form>
</nav><main>
<section id="overview"><h2>Tổng quan</h2>
<dl><dt>Provider</dt><dd><code>{{.Capabilities.Mode}}</code></dd>
<dt>Quyền inference</dt><dd>{{.Capabilities.Authorization}}</dd>
<dt>Thực thi tool</dt><dd>{{if .Capabilities.GatewayReadHarness}}Gateway Read Harness qua MCP{{else}}Claude Code Native Harness{{end}}</dd>
<dt>Nhận thêm yêu cầu</dt><dd>{{if .Ready}}Có{{else}}Chưa sẵn sàng{{end}}</dd>
<dt>Token count</dt><dd>{{.Capabilities.TokenCounting}}</dd></dl>
{{if .CanStop}}<form method="post" action="/admin/stop"><button name="action" value="stop">Thoát Gateway</button>
{{if .CanRestart}}<button name="action" value="restart">Khởi động lại</button>{{end}}</form>{{end}}</section>
{{if .Plan}}<section id="accounts"><h2>Tài khoản ChatGPT</h2>
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
<form method="post" action="/admin/plan"><button name="action" value="add">Đăng nhập với ChatGPT</button></form>
{{range .Plan.Accounts}}<form method="post" action="/admin/plan">
<input type="hidden" name="account" value="{{.Label}}">
<p>{{.Label}} {{if .PlanEnabled}}· Đã cấp scope Plan{{end}}</p>
<button name="action" value="catalog">Tải model của tài khoản này</button>
<button name="action" value="login">Cấp quyền lại</button>
<button name="action" value="logout">Thu hồi và đăng xuất</button>
</form>{{end}}
{{if .Plan.Models}}<form method="post" action="/admin/plan">
<label>Model của {{.Plan.Account}} <select name="model" required><option value="">Chọn model</option>
{{range .Plan.Models}}<option value="{{.ID}}">{{.Name}} · {{.ID}}</option>{{end}}</select></label>
<p>Kiểm tra gửi một yêu cầu suy luận qua quyền của gói đã cấp. SIWC Preview đặt giới hạn đầu ra ở provider.</p>
<button name="action" value="verify">Dùng gói ChatGPT để xác minh model</button>
</form>{{end}}</section>{{end}}
<section id="models"><h2>Models</h2>
{{range .Models}}<p>{{.Name}} · <code>{{.ID}}</code></p>{{else}}<p>Provider chưa có model.</p>{{end}}
{{if .Models}}<form method="post" action="/admin/models">
<label>Alias <input name="id" maxlength="64" required></label>
<label>Model đích <select name="target">{{range .Models}}<option value="{{.ID}}">{{.ID}}</option>{{end}}</select></label>
<button name="action" value="save">Lưu alias</button></form>{{end}}
{{range $id,$target := .Aliases}}<form method="post" action="/admin/models"><code>{{$id}}</code> → <code>{{$target}}</code>
<input name="id" type="hidden" value="{{$id}}"><button name="action" value="remove">Xóa alias</button></form>{{end}}
</section>
<section id="integration"><h2>Claude Code</h2>
<label>Base URL<input readonly type="text" value="{{.Base}}"></label>
<label>Model Name<input readonly type="text" value="{{.Route}}"></label>
<details><summary>Cấu hình PowerShell</summary>
<textarea readonly rows="5">$env:ANTHROPIC_BASE_URL = '{{.Base}}'
$env:ANTHROPIC_MODEL = {{.PowerShellModel}}
$env:ANTHROPIC_AUTH_TOKEN = Read-Host 'API key của Gateway' -MaskInput
$env:MAX_THINKING_TOKENS = '0'
$env:CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS = '1'
$env:ANTHROPIC_CUSTOM_MODEL_OPTION = $env:ANTHROPIC_MODEL
claude --model $env:ANTHROPIC_MODEL</textarea></details>
<details><summary>Cấu hình Bash</summary>
<textarea readonly rows="5">export ANTHROPIC_BASE_URL='{{.Base}}'
export ANTHROPIC_MODEL={{.BashModel}}
read -rs -p 'API key của Gateway: ' ANTHROPIC_AUTH_TOKEN
export ANTHROPIC_AUTH_TOKEN MAX_THINKING_TOKENS=0 CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1
export ANTHROPIC_CUSTOM_MODEL_OPTION="$ANTHROPIC_MODEL"
claude --model "$ANTHROPIC_MODEL"</textarea></details>
</section>
<section id="keys"><h2>API Keys</h2>
{{if .Key}}<label>API key mới
<input type="text" value="{{.Key}}" size="52" readonly autocomplete="off"></label>
<p>Lưu khóa ngay. Khóa chỉ hiện một lần.</p>{{end}}
<form method="post" action="/admin/keys"><label>Tên khóa <input name="name" maxlength="80"></label><button name="action" value="create">Tạo API key</button></form>
{{range .Keys}}<form method="post" action="/admin/keys"><input type="hidden" name="id" value="{{.ID}}">
<code>{{.ID}}</code>{{if .Account}} · {{.Account}}{{end}} <label>Tên khóa <input name="name" value="{{.Name}}" maxlength="80"></label>
<button name="action" value="rename">Đổi tên</button> <button name="action" value="rotate">Thay khóa</button>
<button name="action" value="revoke">Thu hồi</button></form>{{end}}
</section>
{{if .Manual}}<section id="tasks"><h2>Yêu cầu đang chờ</h2>
<p>Sao chép prompt vào cuộc trò chuyện ChatGPT của bạn. Dán lại mảng JSON nhận được vào đúng yêu cầu.</p>
<form method="get" action="/"><button>Làm mới danh sách</button></form>
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
{{range .Tasks}}<form method="post" action="/admin/tasks">
<input type="hidden" name="id" value="{{.ID}}">
<label>Prompt · <code>{{.ID}}</code><textarea rows="8" readonly>{{.Prompt}}</textarea></label>
<label>Phản hồi JSON<textarea name="reply" rows="4"></textarea></label>
<button name="action" value="deliver">Gửi về client</button> <button name="action" value="cancel">Hủy yêu cầu</button>
</form>{{else}}<p>Chưa có yêu cầu.</p>{{end}}
</section>{{end}}
<section id="mcp"><h2>MCP</h2>
{{if .Capabilities.GatewayReadHarness}}<p>Gateway Read Harness · <code>{{.Base}}/mcp</code></p>{{end}}
<form action="/admin/mcp" method="post"><label>Endpoint loopback <input name="endpoint" value="{{.MCPURL}}" placeholder="http://127.0.0.1:8765/mcp"></label>
<button name="action" value="save">Lưu endpoint</button></form>
{{if .MCP}}<form action="/admin/mcp" method="post"><button>Kiểm tra danh sách công cụ</button></form>
{{if .MCPChecked}}<p>{{.MCPStatus}}</p>{{range .Tools}}<p><code>{{.Name}}</code>{{if .ReadOnlyHint}} · read-only hint{{end}}</p>{{end}}{{end}}
{{else}}<p>Chưa cấu hình MCP.</p>{{end}}</section>
<section id="activity"><h2>Hoạt động</h2>
<h3>Yêu cầu gần đây</h3><table><thead><tr><th>Model</th><th>Trạng thái</th><th>Bắt đầu</th></tr></thead><tbody>
{{range .History}}<tr><td>{{.Model}}</td><td>{{.Status}}</td><td>{{.Started.Format "2006-01-02 15:04:05 MST"}}</td></tr>{{else}}<tr><td colspan="3">Chưa có yêu cầu.</td></tr>{{end}}</tbody></table>
<h3>Thay đổi API key</h3><table><thead><tr><th>Key ID</th><th>Thao tác</th><th>Thời gian</th></tr></thead><tbody>
{{range .Audit}}<tr><td><code>{{.ID}}</code></td><td>{{.Action}}</td><td>{{.At.Format "2006-01-02 15:04:05 MST"}}</td></tr>{{else}}<tr><td colspan="3">Chưa có thay đổi.</td></tr>{{end}}</tbody></table>
</section></main></div>
{{else}}
<form class="login" method="post" action="/admin/login"><label>Mật khẩu quản trị
<input type="password" name="password" required autocomplete="current-password"></label><button>Đăng nhập</button></form>
{{end}}</body></html>`))

type adminPage struct {
	Authorized                              bool
	Base, Route, Key, Error                 string
	PowerShellModel, BashModel              string
	Keys                                    []apiKey
	Tasks                                   []*task
	Capabilities                            ProviderCapabilities
	Models                                  []Model
	Plan                                    *planAdminView
	Manual, Ready, MCP, MCPChecked, CanStop bool
	CanRestart                              bool
	MCPStatus                               string
	MCPURL                                  string
	Aliases                                 map[string]string
	Tools                                   []MCPTool
	Audit                                   []activity
	History                                 []taskRecord
}

func (s *Server) isAdmin(r *http.Request) bool {
	cookie, err := r.Cookie("gateway_admin")
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.sessionExpiry) && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(s.session)) == 1
}

func (s *Server) renderAdmin(w http.ResponseWriter, signedIn bool, status int, key, detail string) {
	s.renderAdminView(w, status, adminPage{Authorized: signedIn, Key: key, Error: detail})
}

func (s *Server) renderAdminView(w http.ResponseWriter, status int, view adminPage) {
	view.Base = "http://" + s.host
	if view.Authorized {
		view.Capabilities, view.Models = s.provider.Capabilities(), s.provider.Models()
		if plan, ok := s.provider.(*PlanProvider); ok {
			view.Plan = plan.adminView()
		}
		if len(view.Models) != 0 {
			view.Route = view.Models[0].ID
		}
		view.PowerShellModel = "'" + strings.ReplaceAll(view.Route, "'", "''") + "'"
		view.BashModel = "'" + strings.ReplaceAll(view.Route, "'", "'\\''") + "'"
		view.Manual, view.CanStop = s.manual != nil, s.stop != nil
		view.CanRestart = s.restart != nil
		s.mu.Lock()
		view.MCP, view.MCPURL = s.mcp != nil, s.settings.MCPURL
		view.Aliases = maps.Clone(s.settings.Aliases)
		for _, id := range s.keys {
			view.Keys = append(view.Keys, id)
		}
		view.Ready = s.hasClientKeyLocked() && !s.stateFault && view.Capabilities.Ready
		for i := len(s.history) - 1; i >= 0 && len(view.History) < 20; i-- {
			view.History = append(view.History, s.history[i])
		}
		for i := len(s.audit) - 1; i >= 0 && len(view.Audit) < 20; i-- {
			view.Audit = append(view.Audit, s.audit[i])
		}
		s.mu.Unlock()
		if s.manual != nil {
			s.manual.mu.Lock()
			for _, pending := range s.manual.tasks {
				view.Tasks = append(view.Tasks, pending)
			}
			s.manual.mu.Unlock()
		}
		sort.Slice(view.Keys, func(i, j int) bool { return view.Keys[i].ID < view.Keys[j].ID })
		sort.Slice(view.Tasks, func(i, j int) bool { return view.Tasks[i].ID < view.Tasks[j].ID })
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = page.Execute(w, view)
}

func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	s.renderAdmin(w, s.isAdmin(r), http.StatusOK, "", "")
}

func (s *Server) adminMCP(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	if r.PostForm.Get("action") == "save" {
		if err := s.ConfigureMCP(strings.TrimSpace(r.PostForm.Get("endpoint"))); err != nil {
			s.renderAdminView(w, 400, adminPage{Authorized: true, MCPChecked: true, MCPStatus: "Endpoint không hợp lệ hoặc không lưu được cấu hình."})
			return
		}
		http.Redirect(w, r, "/#mcp", http.StatusSeeOther)
		return
	}
	s.mu.Lock()
	manager := s.mcp
	s.mu.Unlock()
	if manager == nil {
		http.NotFound(w, r)
		return
	}
	list, err := manager.List(r.Context())
	view := adminPage{Authorized: true, MCPChecked: true, Tools: list, MCPStatus: "Đã nhận danh sách tool."}
	if err != nil {
		view.MCPStatus = "Không lấy được danh sách tool từ endpoint đã cấu hình."
	}
	s.renderAdminView(w, 200, view)
}

func (s *Server) adminModels(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	action := r.PostForm.Get("action")
	if (action != "save" && action != "remove") ||
		s.changeAlias(action, r.PostForm.Get("id"), r.PostForm.Get("target")) != nil {
		http.Error(w, "could not save model alias", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/#models", http.StatusSeeOther)
}

func (s *Server) adminStop(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	if s.stop == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.PostForm.Get("action") == "restart" && s.restart != nil {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("Gateway đang khởi động lại."))
		s.restart()
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte("Gateway đang dừng."))
	s.stop()
}

func parseForm(w http.ResponseWriter, r *http.Request, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid or oversized form", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r, 4096) {
		return
	}
	cookie := &http.Cookie{Name: "gateway_admin", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode}
	if r.PostForm.Get("action") == "logout" {
		if s.isAdmin(r) {
			s.mu.Lock()
			if current, err := r.Cookie("gateway_admin"); err == nil && s.session == current.Value {
				s.session, s.sessionExpiry = "", time.Time{}
			}
			s.mu.Unlock()
		}
		cookie.MaxAge = -1
	} else {
		candidate := sha256.Sum256([]byte(r.PostForm.Get("password")))
		if subtle.ConstantTimeCompare(candidate[:], s.adminHash[:]) != 1 {
			http.Error(w, "invalid admin credential", http.StatusUnauthorized)
			return
		}
		cookie.Value = token()
		cookie.Expires = time.Now().Add(8 * time.Hour)
		s.mu.Lock()
		s.session, s.sessionExpiry = cookie.Value, cookie.Expires
		s.mu.Unlock()
	}
	http.SetCookie(w, cookie)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) adminForm(w http.ResponseWriter, r *http.Request, limit int64) bool {
	if !s.isAdmin(r) {
		http.Error(w, "admin login required", http.StatusUnauthorized)
		return false
	}
	return parseForm(w, r, limit)
}

func (s *Server) adminKeys(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	action := r.PostForm.Get("action")
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if len(name) > 80 || (action == "rename" && name == "") {
		http.Error(w, "invalid key name", http.StatusBadRequest)
		return
	}
	switch action {
	case "create", "rotate", "rename", "revoke":
	default:
		http.Error(w, "invalid key action", http.StatusBadRequest)
		return
	}
	key, err := s.mutateKey(action, r.PostForm.Get("id"), name)
	if err != nil {
		failure := providerError(err)
		http.Error(w, failure.Detail, failure.Status)
		return
	}
	if key != "" {
		s.renderAdmin(w, true, http.StatusCreated, key, "")
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) adminTasks(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 3*maxBody) {
		return
	}
	if s.manual == nil {
		http.NotFound(w, r)
		return
	}
	s.manual.mu.Lock()
	t := s.manual.tasks[r.PostForm.Get("id")]
	s.manual.mu.Unlock()
	if t == nil {
		http.Error(w, "request is no longer waiting", http.StatusConflict)
		return
	}
	var result handoffResult
	switch r.PostForm.Get("action") {
	case "cancel":
		result.err = &inferenceError{503, "HANDOFF_CANCELLED", "The operator cancelled the manual handoff."}
	case "deliver":
		reply := r.PostForm.Get("reply")
		if len(reply) > maxBody || decode(strings.NewReader(reply), &result.blocks) != nil {
			s.renderAdmin(w, true, http.StatusBadRequest, "", "Phản hồi phải là một mảng JSON hợp lệ.")
			return
		}
		if err := t.request.validateReply(result.blocks); err != nil {
			s.renderAdmin(w, true, http.StatusBadRequest, "", err.Error())
			return
		}
		for i := range result.blocks {
			if result.blocks[i].Type == "tool_use" {
				result.blocks[i].ID = "toolu_" + token()
			}
		}
	default:
		http.Error(w, "invalid task action", http.StatusBadRequest)
		return
	}
	if !s.manual.complete(t, result) {
		http.Error(w, "request is no longer waiting", http.StatusConflict)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

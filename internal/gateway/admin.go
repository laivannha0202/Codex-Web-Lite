package gateway

import (
	"crypto/hmac"
	"html/template"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
)

var page = template.Must(template.New("admin").Parse(`{{define "csrf"}}<input type="hidden" name="csrf" value="{{.}}">{{end}}<!doctype html>
<html lang="vi"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .Authorized}}Dashboard · {{end}}GPT Web Gateway</title><style>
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
.project-layout{max-width:64rem;margin:auto}.project-nav{position:static;display:flex;gap:.5rem;flex-wrap:wrap;margin:0 0 1rem}
.project-heading{display:flex;align-items:center;justify-content:space-between;gap:.75rem;flex-wrap:wrap}
.primary{background:var(--accent);color:light-dark(white,#102840);font-weight:650}.project-panel{width:100%;min-height:28rem;border:0}
.advanced:not(:target):not(:has(:target)):not(.opened){display:none}summary{cursor:pointer;font-weight:650}
</style></head><body><header><h1>GPT Web Gateway</h1></header>
{{if .Authorized}}
{{if .Projects}}
<main class="project-layout">
<nav class="project-nav" aria-label="Gateway"><a href="#projects">Dự án</a><a href="#tasks">Tác vụ</a><a href="#activity">Hoạt động</a><a href="#settings">Diagnostics</a></nav>
<section id="projects">
<div class="project-heading"><h2>Dự án</h2><form method="post" action="/admin/project">{{template "csrf" .CSRF}}<button class="primary" name="action" value="pick">Open Project</button></form></div>
{{if .ProjectError}}<p role="alert">{{.ProjectError}}</p>{{end}}
<p>{{if eq .ProjectMode "autonomous"}}Open Project mặc định dùng <strong>Full Autonomous</strong> để đọc, sửa và chạy công cụ trong phạm vi thư mục bạn chọn. Shell, build và test chỉ chạy khi có Windows AppContainer. Hạn chế đã lưu cho thư mục vẫn áp dụng.{{else}}Open Project chỉ dùng thư mục bạn chọn. Chế độ đã lưu cho phiên mới là <strong>{{if eq .ProjectMode "manual"}}Manual Approval{{else}}Read Only{{end}}</strong>.{{end}}</p>
<dl><dt>ChatGPT Web</dt><dd><code>AUTOMATIC_WEB_BACKEND_BLOCKED</code> · Web handoff thủ công. Gateway không kiểm tra phiên đăng nhập ChatGPT.</dd></dl>
{{if .WebProfile}}<form method="post" action="/admin/web">{{template "csrf" .CSRF}}<button>Mở ChatGPT Web</button></form>{{end}}
<form method="post" action="/admin/execution">{{template "csrf" .CSRF}}<button name="action" value="stop-all">Stop All Tasks</button></form>
<iframe class="project-panel" title="Claude Code, Recent Projects và trạng thái tunnel" src="/admin/projects/live"></iframe>
</section>
<section id="activity"><h2>Hoạt động</h2><iframe class="project-panel" title="Hoạt động Gateway" src="/admin/live"></iframe></section>
<section id="tasks"><h2>Web handoff thủ công</h2><iframe class="project-panel" title="Web handoff đang chờ" src="/admin/handoffs"></iframe></section>
<div id="settings" class="advanced{{if or .Key .Error .SecureError .WebError .ExecutionError}} opened{{end}}">
<section><h2>Diagnostics</h2><form method="post" action="/admin/project">{{template "csrf" .CSRF}}{{template "executionMode" .ProjectMode}}
<p>Chỉ đổi khi cần hạn chế các phiên mở sau. Full Autonomous cho phép ghi và chạy lệnh qua AppContainer trong phạm vi đã chọn.</p>
<button name="action" value="settings">Lưu policy</button></form>
<form method="post" action="/admin/project">{{template "csrf" .CSRF}}
<button name="action" value="enable-explorer">Thêm menu Explorer</button> <button name="action" value="disable-explorer">Gỡ menu Explorer</button></form>
<nav class="project-nav" aria-label="Diagnostics"><a href="#secure-tunnel">Secure Tunnel</a><a href="#mcp">MCP</a><a href="#keys">Local API Keys</a><a href="#execution">Workspace</a><a href="#integration">Claude Code</a></nav></section>
{{else}}
<div class="layout"><nav aria-label="Quản trị">
<a href="#overview">Tổng quan</a><a href="#models">Models</a><a href="#keys">API Keys</a>
<a href="#chatgpt-web">ChatGPT Web</a>
{{if .ExecutionEnabled}}<a href="#execution">Execution Mode</a>{{end}}
{{if .Plan}}<a href="#accounts">Tài khoản ChatGPT</a>{{end}}
{{if .Manual}}<a href="#tasks">Handoff</a>{{end}}<a href="#mcp">MCP</a>{{if .Secure}}<a href="#secure-tunnel">MCP &amp; Secure Tunnel</a>{{end}}
<a href="#activity">Hoạt động</a><a href="#integration">Claude Code</a>
<form method="post" action="/admin/logout">{{template "csrf" .CSRF}}<button>Đóng phiên Dashboard</button></form>
</nav><main>
{{end}}
<section id="overview"><h2>Tổng quan</h2>
<dl><dt>Provider</dt><dd><code>{{.Capabilities.Mode}}</code></dd>
<dt>Quyền inference</dt><dd>{{.Capabilities.Authorization}}</dd>
<dt>Thực thi tool</dt><dd>{{if .Capabilities.GatewayHarness}}Gateway Workspace Harness qua MCP{{else if .Capabilities.GatewayReadHarness}}Gateway Read Harness qua MCP{{else if .Route}}Claude Code Native Harness{{else}}Chưa khả dụng{{end}}</dd>
<dt>Nhận thêm yêu cầu</dt><dd>{{if .Ready}}Có{{else}}Chưa sẵn sàng{{end}}</dd>
<dt>Token count</dt><dd>{{.Capabilities.TokenCounting}}</dd></dl>
{{if .CanStop}}<form method="post" action="/admin/stop">{{template "csrf" .CSRF}}<button name="action" value="stop">Thoát Gateway</button>
{{if .CanRestart}}<button name="action" value="restart">Khởi động lại</button>{{end}}</form>{{end}}</section>
<section id="chatgpt-web"><h2>ChatGPT Web</h2>
{{if .WebProfile}}
<form method="post" action="/admin/web">{{template "csrf" .CSRF}}<button>Mở ChatGPT Web trong hồ sơ riêng</button></form>
<p>Đăng nhập hoặc chọn <strong>Đăng xuất</strong> trong menu tài khoản của ChatGPT. Xem trạng thái tài khoản trực tiếp trong Edge, nơi giữ phiên cho hồ sơ này.</p>
{{if .WebError}}<p role="alert">{{.WebError}}</p>{{end}}
{{else}}
<p><a href="https://chatgpt.com/" target="_blank" rel="noopener noreferrer">Đăng nhập ChatGPT Web</a></p>
<p>Đăng nhập, đổi tài khoản và đăng xuất trong ChatGPT. Phiên đăng nhập do hồ sơ trình duyệt quản lý.</p>
{{end}}
{{if .WebBlocked}}<p><code>{{.Capabilities.Authorization}}</code> · Chưa có tích hợp được cấp quyền để gửi yêu cầu suy luận tự động.</p>{{end}}
</section>
{{if .ExecutionEnabled}}<section id="execution"><h2>Execution Mode</h2>
{{if .ExecutionError}}<p role="alert">{{.ExecutionError}}</p>{{end}}
{{range .Execution}}
<form method="post" action="/admin/execution">{{template "csrf" $.CSRF}}
<input type="hidden" name="workspace" value="{{.Name}}">
<p><strong>{{.Name}}</strong> · <code>{{.Path}}</code>{{if eq .Mode "autonomous"}} · Trusted Workspace{{end}}</p>
<p>Sandbox {{if .Exec}}Windows AppContainer{{if .Go}} · Go build/test ngoại tuyến{{end}}{{else}}· Shell, build và test tắt{{end}}</p>
{{template "executionMode" .Mode}}
<button name="action" value="save">Lưu quyền workspace</button>
<button name="action" value="revoke">Thu hồi quyền workspace</button>
</form>
{{else}}{{if .CanAdmitWorkspace}}
<form method="post" action="/admin/execution">{{template "csrf" .CSRF}}
<input type="hidden" name="workspace" value="default">
<label>Workspace <input name="path" maxlength="2048" placeholder="D:\Projects\example" required></label>
{{template "executionMode" "read-only"}}
<button name="action" value="save">Cấp quyền workspace</button>
</form>
{{end}}{{end}}
<form method="post" action="/admin/execution">{{template "csrf" .CSRF}}
<button name="action" value="stop-all">Stop All Tasks</button></form>
</section>{{end}}
{{if .Plan}}<section id="accounts"><h2>Tài khoản ChatGPT</h2>
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
<form method="post" action="/admin/plan">{{template "csrf" .CSRF}}<button name="action" value="add">Cấp quyền ChatGPT Plan (SIWC)</button></form>
{{range .Plan.Accounts}}<form method="post" action="/admin/plan">{{template "csrf" $.CSRF}}
<input type="hidden" name="account" value="{{.Label}}">
<p>{{.Label}} {{if .PlanEnabled}}· Đã cấp scope Plan{{end}}</p>
<button name="action" value="catalog">Tải model của tài khoản này</button>
<button name="action" value="login">Cấp quyền lại</button>
<button name="action" value="logout">Thu hồi và đăng xuất</button>
</form>{{end}}
{{if .Plan.Models}}<form method="post" action="/admin/plan">{{template "csrf" .CSRF}}
<label>Model của {{.Plan.Account}} <select name="model" required><option value="">Chọn model</option>
{{range .Plan.Models}}<option value="{{.ID}}">{{.Name}} · {{.ID}}</option>{{end}}</select></label>
<p>Kiểm tra gửi một yêu cầu suy luận qua quyền của gói đã cấp. SIWC Preview đặt giới hạn đầu ra ở provider.</p>
<button name="action" value="verify">Dùng gói ChatGPT để xác minh model</button>
</form>{{end}}</section>{{end}}
<section id="models"><h2>Models</h2>
{{range .Models}}<p>{{.Name}} · <code>{{.ID}}</code></p>{{else}}<p>Provider chưa có model.</p>{{end}}
{{if .Models}}<form method="post" action="/admin/models">{{template "csrf" .CSRF}}
<label>Alias <input name="id" maxlength="64" required></label>
<label>Model đích <select name="target">{{range .Models}}<option value="{{.ID}}">{{.ID}}</option>{{end}}</select></label>
<button name="action" value="save">Lưu alias</button></form>{{end}}
{{range $id,$target := .Aliases}}<form method="post" action="/admin/models">{{template "csrf" $.CSRF}}<code>{{$id}}</code> → <code>{{$target}}</code>
<input name="id" type="hidden" value="{{$id}}"><button name="action" value="remove">Xóa alias</button></form>{{end}}
</section>
<section id="integration"><h2>Claude Code</h2>
<label>Base URL<input readonly type="text" value="{{.Base}}"></label>
{{if .Route}}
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
{{else}}<p>Chưa có model khả dụng cho Claude Code trên tuyến này.</p>{{end}}
</section>
<section id="keys"><h2>API Keys</h2>
{{if .Key}}<label>API key mới
<input type="text" value="{{.Key}}" size="52" readonly autocomplete="off"></label>
<p>Lưu khóa ngay. Khóa chỉ hiện một lần.</p>{{end}}
<form method="post" action="/admin/keys">{{template "csrf" .CSRF}}<label>Tên khóa <input name="name" maxlength="80"></label>
{{if .Workspaces}}<label>Workspace <select name="workspace"><option value="default">default</option>
{{range .Workspaces}}{{if ne . "default"}}<option value="{{.}}">{{.}}</option>{{end}}{{end}}</select></label>{{end}}
<button name="action" value="create">Tạo API key</button></form>
{{range .Keys}}<form method="post" action="/admin/keys">{{template "csrf" $.CSRF}}<input type="hidden" name="id" value="{{.ID}}">
<code>{{.ID}}</code>{{if .Account}} · {{.Account}}{{end}}{{if .Workspace}} · Workspace <code>{{.Workspace}}</code>{{end}} <label>Tên khóa <input name="name" value="{{.Name}}" maxlength="80"></label>
<button name="action" value="rename">Đổi tên</button> <button name="action" value="rotate">Thay khóa</button>
<button name="action" value="revoke">Thu hồi</button></form>{{end}}
</section>
{{if .Manual}}<section id="{{if .Projects}}manual-diagnostics{{else}}tasks{{end}}"><h2>Yêu cầu đang chờ</h2>
<p>Sao chép toàn bộ prompt vào cuộc trò chuyện ChatGPT của bạn. {{if .Capabilities.GatewayHarness}}ChatGPT chuyển kết quả trực tiếp qua <code>task_deliver</code>.{{else}}Dán lại mảng JSON nhận được vào đúng yêu cầu.{{end}}</p>
{{if .Capabilities.GatewayHarness}}
<iframe title="Prompt cho yêu cầu đang chờ" src="/admin/handoffs" style="width:100%;height:15rem;border:0"></iframe>
<details><summary>Thao tác handoff thủ công</summary>
{{end}}
<form method="get" action="/"><button>Làm mới danh sách</button></form>
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
{{range .Tasks}}<form method="post" action="/admin/tasks">{{template "csrf" $.CSRF}}
<input type="hidden" name="id" value="{{.ID}}">
<label>Prompt · <code>{{.ID}}</code><textarea rows="8" readonly>{{.Prompt}}</textarea></label>
<label>Phản hồi JSON<textarea name="reply" rows="4"></textarea></label>
<button name="action" value="deliver">Gửi về client</button> <button name="action" value="cancel">Hủy yêu cầu</button>
</form>{{else}}<p>Chưa có yêu cầu.</p>{{end}}
{{if .Capabilities.GatewayHarness}}</details>{{end}}</section>{{end}}
<section id="mcp"><h2>MCP</h2>
{{if .Capabilities.GatewayReadHarness}}<p>Gateway Read Harness · <code>{{.Base}}/mcp</code></p>{{end}}
{{if .Capabilities.GatewayHarness}}<p>Gateway Workspace Harness · {{if .LocalHarness}}<code>{{.Base}}/mcp</code>{{else}}<a href="#secure-tunnel">Secure Tunnel</a>{{end}}</p>{{end}}
{{if .CommandWorkspaces}}<p>Lệnh AppContainer yêu cầu phê duyệt từng lần. Lệnh chạy trên bản sao tạm, không ghi kết quả về workspace.</p>
<p>Shell Windows{{if .CommandGo}} · Go build và test ngoại tuyến{{end}} · {{range .CommandWorkspaces}}<code>{{.}}</code> {{end}}</p>{{end}}
{{if .Approvals}}<noscript>
<h3>Phê duyệt thao tác workspace</h3>
{{range .Approvals}}<form method="post" action="/admin/harness/approval">{{template "csrf" $.CSRF}}
<input name="id" type="hidden" value="{{.ID}}">
<p><code>{{.Tool}}</code> · {{.Workspace}} · {{.Detail}}</p><pre style="white-space:pre-wrap;overflow-wrap:anywhere">{{.Preview}}</pre>
<button name="action" value="deny">Từ chối</button> <button name="action" value="allow">Cho phép lần này</button></form>
{{end}}</noscript>{{end}}
<form action="/admin/mcp" method="post">{{template "csrf" .CSRF}}
<label>Tên server <input name="name" maxlength="64" required></label>
<label>Endpoint loopback <input name="endpoint" placeholder="http://127.0.0.1:8765/mcp" required></label>
<button name="action" value="save">Lưu server</button></form>
{{range $name, $server := .MCPServers}}<form action="/admin/mcp" method="post">{{template "csrf" $.CSRF}}
<input name="name" type="hidden" value="{{$name}}">
<p><code>{{$name}}</code> · <code>{{$server.URL}}</code> · {{if $server.Enabled}}Đã bật{{else}}Đã tắt{{end}}</p>
{{if $server.Enabled}}<button name="action" value="inspect">Kiểm tra công cụ</button> <button name="action" value="disable">Tắt</button>{{else}}<button name="action" value="enable">Bật</button>{{end}}
<button name="action" value="remove">Gỡ cấu hình</button></form>
{{else}}<p>Chưa cấu hình MCP.</p>{{end}}
{{if .MCPStatus}}<p role="status">{{.MCPStatus}}</p>{{end}}
{{range .Tools}}<details><summary><code>{{.Name}}</code>{{if .ReadOnlyHint}} · read-only hint{{end}}</summary><pre style="white-space:pre-wrap;overflow-wrap:anywhere">{{.Schema}}</pre></details>{{end}}
</section>
{{if .Secure}}{{$t := .Secure}}
<section id="secure-tunnel"><h2>MCP &amp; Secure Tunnel</h2>
{{if .SecureError}}<p role="alert">{{.SecureError}}</p>{{end}}
{{if $t.Notice}}<p role="alert">{{$t.Notice}}</p>{{end}}
<dl>
<dt>Gateway</dt><dd>Đang chạy</dd>
<dt>ChatGPT Web Login</dt><dd>{{if $t.Live}}Đã đối chiếu qua lượt gọi plugin trong phiên kiểm thử{{else}}Kiểm tra trong hồ sơ Edge riêng{{end}}</dd>
<dt>Secure Tunnel Connected</dt><dd>{{if $t.Closing}}Đang ngắt{{else if $t.Connected}}Đã kết nối và polling{{else if $t.Running}}{{$t.Health.State}}{{else}}Đã ngắt{{end}}</dd>
<dt>Plugin Discovery</dt><dd>{{if $t.PluginDiscovery}}Gateway đã trả catalog qua tunnel · {{$t.DiscoveredAt.UTC.Format "2006-01-02 15:04:05 UTC"}}{{else}}Chưa ghi nhận yêu cầu catalog qua tunnel. Plugin có thể đang dùng catalog đã lưu.{{end}}</dd>
<dt>MCP Full Harness Connected</dt><dd>{{if $t.FullHarness}}Gateway đã trả kết quả đọc fixture qua tunnel trong phiên này{{else}}Chờ kết quả đọc fixture qua tunnel{{end}}</dd>
<dt>Live Tool Verified</dt><dd>{{if $t.Live}}PASS-LIVE · read_file{{if not $t.FixtureActive}} · lượt đã hết hiệu lực{{end}}{{else}}Chờ người vận hành đối chiếu dòng ChatGPT trả về{{end}}</dd>
<dt>Claude Code Connected</dt><dd>{{if .ClaudeSeen}}Gateway đã nhận yêu cầu Claude Code có xác thực{{else}}Chưa nhận yêu cầu Claude Code trong phiên Gateway này{{end}}</dd>
<dt>Automatic Web Inference</dt><dd><code>AUTOMATIC_WEB_BACKEND_BLOCKED</code></dd>
<dt>Golden Live</dt><dd>BLOCKED · luồng inference Web tự động</dd>
</dl>
<form action="/admin/secure-tunnel" method="post" autocomplete="off">{{template "csrf" .CSRF}}
<fieldset {{if or $t.Running $t.Installing}}disabled{{end}}>
<legend>Cấu hình OpenAI</legend>
<label>Tunnel ID <input name="tunnel_id" value="{{$t.Settings.ID}}" maxlength="44" placeholder="tunnel_…" required></label>
<label>Plugin Name <input name="plugin" value="{{$t.Settings.Plugin}}" maxlength="100" required></label>
<label>Platform Organization ID <input name="organization" value="{{$t.Settings.Organization}}" maxlength="100" placeholder="org-…"></label>
<label>ChatGPT Workspace <input name="workspace" value="{{$t.Settings.Workspace}}" maxlength="100"></label>
<label>Runtime API Key <input name="runtime_key" type="password" autocomplete="new-password" spellcheck="false" maxlength="1024" placeholder="{{if $t.Credential}}Đã lưu trong Windows DPAPI{{else}}Nhập key của tunnel hiện có{{end}}"></label>
<label><input name="restore" type="checkbox" {{if $t.Settings.Restore}}checked{{end}}> Tự khôi phục kết nối khi mở Gateway</label>
<button name="action" value="connect">Connect Harness</button>
<button name="action" value="install" formnovalidate>Tải và xác minh tunnel-client</button>
</fieldset></form>
{{if $t.Installing}}<p role="status">Đang tải và xác minh SHA-256.</p>{{end}}
<form action="/admin/secure-tunnel" method="post">{{template "csrf" .CSRF}}
<button name="action" value="disconnect" {{if and (not $t.Running) (not $t.Settings.Restore)}}disabled{{end}}>Disconnect Harness</button>
<label>Execution Mode cho fixture <select name="fixture_mode">
<option value="manual" {{if eq $t.FixtureMode "manual"}}selected{{end}}>Manual Approval</option>
<option value="read-only" {{if eq $t.FixtureMode "read-only"}}selected{{end}}>Read Only</option>
<option value="autonomous" {{if eq $t.FixtureMode "autonomous"}}selected{{end}}>Full Autonomous — Trusted Workspace</option>
</select></label>
<button name="action" value="verify" {{if or (not $t.Endpoint) $t.Closing $t.Verifying}}disabled{{end}}>Verify Runtime</button>
<a href="/#secure-tunnel">Làm mới trạng thái</a>
</form>
<dl>
<dt>MCP Endpoint</dt><dd>{{if $t.Endpoint}}<code>{{$t.Endpoint}}</code>{{else}}Chưa mở{{end}}</dd>
<dt>Tunnel Health</dt><dd>Liveness {{if $t.Health.HealthOK}}PASS{{else}}chưa đạt{{end}} · Readiness {{if $t.Health.ReadyOK}}PASS{{else}}chưa đạt{{end}} · Active polling {{if $t.Health.Polled}}PASS{{else}}chưa ghi nhận{{end}}{{if $t.Health.Detail}} · {{$t.Health.Detail}}{{end}}</dd>
<dt>Tunnels Read + Use</dt><dd>Read {{if eq $t.ReadCode 200}}PASS{{else if $t.ReadCode}}HTTP {{$t.ReadCode}}{{else if $t.ReadChecked}}không tới được OpenAI{{else}}chưa kiểm tra{{end}} · Use {{if $t.Health.Polled}}PASS{{else}}chờ poll thành công{{end}}</dd>
<dt>MCP Health</dt><dd>{{if $t.MCPReady}}PASS · loopback đã trả tool inventory{{else}}Chưa sẵn sàng{{end}}</dd>
<dt>Cấu hình plugin dự kiến</dt><dd>{{if $t.Settings.ID}}{{$t.Settings.Plugin}} · Connection <code>Tunnel</code> · Tunnel ID <code>{{$t.Settings.ID}}</code> · Authorization <code>None</code>{{else}}Chưa lưu Tunnel ID{{end}}</dd>
<dt>Đối chiếu cấu hình ChatGPT</dt><dd>{{if $t.PluginMatch}}Người vận hành đã đối chiếu plugin, association và danh sách/schema công cụ{{else}}Đối chiếu cấu hình trên với plugin hiện có, rồi so danh sách và trường đầu vào với <a href="#secure-tool-inventory">Tool Inventory</a>. Nếu catalog đã lưu bị lệch, dùng Refresh trên plugin.{{end}}{{if $t.Settings.Workspace}} · {{$t.Settings.Workspace}}{{end}}{{if $t.ManualTurns}} · Handoff dùng workspace được gán theo lượt{{end}}</dd>
<dt>Permission policy</dt><dd>Quyền theo <a href="#execution">Execution Mode</a> của workspace gắn với lượt. Lệnh chạy trong AppContainer trên bản sao riêng.</dd>
</dl>
{{if $t.HasFixture}}
<h3>Live MCP Test</h3>
{{if $t.FixtureActive}}
<ol><li>Mở ChatGPT Web trong hồ sơ Edge riêng và chọn plugin <strong>{{$t.Settings.Plugin}}</strong> trong workspace đã cấu hình.</li>
<li>Dán prompt này vào lượt chat, kiểm tra kết quả công cụ rồi dán dòng ChatGPT trả về vào form đối chiếu bên dưới.</li></ol>
<textarea aria-label="Prompt kiểm thử MCP" rows="4" readonly>{{$t.Prompt}}</textarea>
{{if $t.Live}}
<p>Gọi từng công cụ với cùng <code>turn</code> và chọn lại plugin cho mỗi tin nhắn cần gọi MCP. Thử <code>workspace_status</code>, <code>list_files</code>, <code>search_files</code> với <code>pattern: before</code> và <code>git_status</code>{{if not $t.FixtureGit}} (Git chưa được khởi tạo trong fixture){{end}}.</p>
<p>Dùng <code>write_file</code> với <code>create_only: true</code> để tạo <code>live-note.txt</code> chứa <code>mcp ok</code>. Dùng <code>apply_patch</code> với <code>apply: true</code> để đổi dòng <code>before</code> thành <code>after</code> trong <code>patch-target.txt</code>.</p>
<p>Dùng <code>create_file</code> để tạo <code>live-create.txt</code> chứa <code>mcp created</code>.</p>
<p>{{if $t.FixtureExec}}Dùng <code>run_command</code> với <code>echo MCP fixture</code>.{{else}}AppContainer chưa khả dụng cho fixture.{{end}}
{{if $t.FixtureGo}} Dùng <code>run_build</code> với <code>go build ./...</code> và <code>run_tests</code> với <code>go test ./...</code>.{{else}} Các công cụ build/test fixture cần Go root tin cậy.{{end}}</p>
{{end}}
<form method="post" action="/admin/secure-tunnel">{{template "csrf" .CSRF}}
<input name="fixture_id" type="hidden" value="{{$t.FixtureID}}">
{{if not $t.Live}}<label>Dòng ChatGPT trả về <input name="marker" maxlength="64" autocomplete="off" required></label>{{end}}
<label><input name="reviewed" type="checkbox" required> Tôi đã đối chiếu kết quả trong cuộc chat dùng plugin này.</label>
{{if not $t.PluginMatch}}<label><input name="plugin_match" type="checkbox"> Tôi đã đối chiếu cấu hình Tunnel, association của workspace và Tool Inventory với plugin hiện có.</label>{{end}}
{{else}}<p>Mã lượt kiểm thử đã hết hiệu lực. Chọn Verify Runtime để tạo lượt mới trên cùng kết nối.</p>{{end}}
<table><thead><tr><th>Tool</th><th>Kết quả</th><th>Đã đối chiếu trong ChatGPT</th></tr></thead><tbody>
{{range $t.Tools}}<tr><td><code>{{.Name}}</code></td><td>{{.State}}</td><td>{{if and $t.FixtureActive $t.Live .Observed (not .Confirmed) (ne .Name "read_file")}}<input aria-label="Xác nhận {{.Name}}" type="checkbox" name="called" value="{{.Name}}">{{end}}</td></tr>{{end}}
</tbody></table>
{{if $t.FixtureActive}}
<button name="action" value="confirm">Đối chiếu lượt gọi ChatGPT</button>
</form>{{end}}{{end}}
<h3 id="secure-tool-inventory">Tool Inventory</h3>
{{range $t.Inventory}}<details><summary><code>{{.Name}}</code>{{if .ReadOnlyHint}} · read-only hint{{end}}</summary><pre style="white-space:pre-wrap;overflow-wrap:anywhere">{{.Schema}}</pre></details>
{{else}}<p>Chưa có inventory từ Gateway MCP.</p>{{end}}
<h3>Connection Logs</h3>
{{if $t.Logs}}<ul>{{range $t.Logs}}<li>{{.}}</li>{{end}}</ul>{{else}}<p>Chưa có sự kiện kết nối.</p>{{end}}
</section>{{end}}
<section id="{{if .Projects}}activity-diagnostics{{else}}activity{{end}}"><h2>Hoạt động</h2>
{{if or .Secure .LocalHarness}}<iframe title="Trạng thái và hoạt động Gateway" src="/admin/live" style="width:100%;height:22rem;border:0"></iframe>{{end}}
<h3>Yêu cầu gần đây</h3><table><thead><tr><th>Model</th><th>Trạng thái</th><th>Bắt đầu</th></tr></thead><tbody>
{{range .History}}<tr><td>{{.Model}}{{if .Class}} · {{.Class}}{{end}}{{if .Compaction}} ({{.Compaction}}){{end}}</td><td>{{.Status}}</td><td>{{.Started.Format "2006-01-02 15:04:05 MST"}}</td></tr>{{else}}<tr><td colspan="3">Chưa có yêu cầu.</td></tr>{{end}}</tbody></table>
<h3>Thay đổi API key</h3><table><thead><tr><th>Key ID</th><th>Thao tác</th><th>Thời gian</th></tr></thead><tbody>
{{range .Audit}}<tr><td><code>{{.ID}}</code></td><td>{{.Action}}</td><td>{{.At.Format "2006-01-02 15:04:05 MST"}}</td></tr>{{else}}<tr><td colspan="3">Chưa có thay đổi.</td></tr>{{end}}</tbody></table>
</section>{{if .Projects}}</div></main>{{else}}</main></div>{{end}}
{{else}}
<section class="login"><p>Mở GPT-Web-Gateway.exe để vào Dashboard.</p></section>
{{end}}</body></html>
{{define "executionMode"}}<label>Execution Mode <select name="mode">
<option value="read-only" {{if eq . "read-only"}}selected{{end}}>Read Only</option>
<option value="manual" {{if eq . "manual"}}selected{{end}}>Manual Approval</option>
<option value="autonomous" {{if eq . "autonomous"}}selected{{end}}>Full Autonomous — Trusted Workspace</option>
</select></label>{{end}}`))

type executionRow struct {
	Name, Path, Mode string
	Exec, Go         bool
}

type adminPage struct {
	Authorized                                        bool
	CSRF                                              string
	Base, Route, Key, Error                           string
	PowerShellModel, BashModel                        string
	Keys                                              []apiKey
	Tasks                                             []*task
	Capabilities                                      ProviderCapabilities
	Models                                            []Model
	Plan                                              *planAdminView
	WebBlocked                                        bool
	WebProfile                                        bool
	WebError                                          string
	Manual, Ready, CanStop                            bool
	CanRestart                                        bool
	Approvals                                         []approval.Request
	Execution                                         []executionRow
	ExecutionEnabled, CanAdmitWorkspace, LocalHarness bool
	ExecutionError                                    string
	MCPStatus                                         string
	MCPServers                                        map[string]mcpEndpoint
	Aliases                                           map[string]string
	Workspaces                                        []string
	CommandWorkspaces                                 []string
	CommandGo                                         bool
	Tools                                             []MCPTool
	Audit                                             []activity
	History                                           []taskRecord
	Secure                                            *secureTunnelView
	SecureError                                       string
	ClaudeSeen                                        bool
	Projects                                          bool
	ProjectMode, ProjectError                         string
}

func (s *Server) adminSession(r *http.Request) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.validAdminLocked(r, time.Now()) {
		return s.session
	}
	return ""
}

func (s *Server) renderAdmin(w http.ResponseWriter, r *http.Request, status int, key, detail string) {
	s.renderAdminView(w, r, status, adminPage{Key: key, Error: detail})
}

func (s *Server) renderAdminView(w http.ResponseWriter, r *http.Request, status int, view adminPage) {
	view.Base = s.origin
	session := s.adminSession(r)
	view.Authorized = session != ""
	if view.Authorized {
		view.CSRF = s.adminCSRF(session)
		// Send the canonical Origin on form POSTs without sending Referer to
		// other origins. Bootstrap and OAuth callback keep no-referrer.
		w.Header().Set("Referrer-Policy", "same-origin")
		view.Capabilities, view.Models = s.provider.Capabilities(), s.provider.Models()
		view.WebBlocked = s.blockedWeb()
		view.WebProfile = s.openWebProfile != nil
		if plan, ok := s.provider.(*PlanProvider); ok {
			view.Plan = plan.adminView()
		}
		if len(view.Models) != 0 {
			view.Route = view.Models[0].ID
		}
		view.PowerShellModel = "'" + strings.ReplaceAll(view.Route, "'", "''") + "'"
		view.BashModel = "'" + strings.ReplaceAll(view.Route, "'", "'\\''") + "'"
		view.Manual, view.CanStop = s.manual != nil && !view.WebBlocked, s.stop != nil
		view.LocalHarness = s.harness != nil
		view.CanRestart = s.restart != nil
		view.ClaudeSeen = s.claudeSeen.Load()
		if s.secure != nil {
			view.Secure = s.secure.view()
		}
		if s.harnessApprovals != nil {
			view.Approvals = s.harnessApprovals.List()
		}
		s.mu.Lock()
		view.Projects, view.ProjectMode = s.projects != nil, s.projectModeLocked()
		view.MCPServers = maps.Clone(s.settings.MCPServers)
		view.Aliases = maps.Clone(s.settings.Aliases)
		view.Workspaces = slices.Sorted(maps.Keys(s.harnessRoots))
		view.CanAdmitWorkspace = s.manual != nil && s.manual.workspaceRequired && s.secure != nil
		view.ExecutionEnabled = view.CanAdmitWorkspace || len(view.Workspaces) != 0
		if view.ExecutionError == "" {
			view.ExecutionError = s.executionFault
		}
		for _, name := range view.Workspaces {
			root := s.harnessRoots[name]
			root.mode = "manual"
			if grant := s.settings.Execution[name]; grant.Scope == root.scope {
				root = grant.apply(root)
			}
			row := executionRow{Name: name, Path: root.root.Root, Mode: root.mode}
			if runner := root.runner; runner != nil {
				row.Exec, row.Go = true, runner.SupportsGo()
			}
			view.Execution = append(view.Execution, row)
			if runner := root.runner; runner != nil && root.mode == "manual" {
				view.CommandWorkspaces = append(view.CommandWorkspaces, name)
				view.CommandGo = runner.SupportsGo()
			}
		}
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
	s.renderAdmin(w, r, http.StatusOK, "", "")
}

func (s *Server) adminMCP(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if name == "" {
		name = defaultMCPServer
	}
	action := r.PostForm.Get("action")
	if action != "inspect" && action != "" {
		endpoint := strings.TrimSpace(r.PostForm.Get("endpoint"))
		if action == "save" && endpoint == "" && r.PostForm.Get("name") == "" {
			action = "remove"
		}
		if err := s.changeMCP(action, name, endpoint); err != nil {
			s.renderAdminView(w, r, 400, adminPage{MCPStatus: "Không lưu được cấu hình MCP. Kiểm tra tên, endpoint loopback và giới hạn số server."})
			return
		}
		http.Redirect(w, r, "/#mcp", http.StatusSeeOther)
		return
	}
	s.mu.Lock()
	manager := s.mcp[name]
	s.mu.Unlock()
	if manager == nil {
		s.renderAdminView(w, r, http.StatusNotFound, adminPage{MCPStatus: "Server MCP chưa được bật."})
		return
	}
	list, err := manager.List(r.Context())
	view := adminPage{Tools: list, MCPStatus: "Đã nhận danh sách công cụ từ " + name + "."}
	if err != nil {
		view.MCPStatus = "Không lấy được danh sách tool từ endpoint đã cấu hình."
	}
	s.renderAdminView(w, r, 200, view)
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

func (s *Server) adminHarnessApproval(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	if s.harnessApprovals == nil {
		http.NotFound(w, r)
		return
	}
	decision := approval.Denied
	switch r.PostForm.Get("action") {
	case "allow":
		decision = approval.Approved
	case "deny":
	default:
		http.Error(w, "invalid approval action", http.StatusBadRequest)
		return
	}
	if !s.harnessApprovals.Decide(r.PostForm.Get("id"), decision) {
		http.Error(w, "approval is no longer waiting", http.StatusConflict)
		return
	}
	if r.PostForm.Get("panel") == "live" {
		http.Redirect(w, r, "/admin/live", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/#mcp", http.StatusSeeOther)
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

func (s *Server) adminForm(w http.ResponseWriter, r *http.Request, limit int64) bool {
	session := s.adminSession(r)
	if session == "" {
		s.adminDiagnostic(r, "admin_session_denied")
		http.Error(w, "Open GPT-Web-Gateway.exe to open the Dashboard.", http.StatusUnauthorized)
		return false
	}
	if !parseForm(w, r, limit) {
		return false
	}
	csrf := r.PostForm["csrf"]
	if len(csrf) != 1 || !hmac.Equal([]byte(csrf[0]), []byte(s.adminCSRF(session))) {
		s.adminDiagnostic(r, "csrf_denied")
		http.Error(w, "Invalid Dashboard form. Reload the Dashboard and try again.", http.StatusForbidden)
		return false
	}
	s.adminDiagnostic(r, "admin_form_ok")
	return true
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
	key, err := s.mutateKey(action, r.PostForm.Get("id"), name, r.PostForm.Get("workspace"))
	if err != nil {
		failure := providerError(err)
		http.Error(w, failure.Detail, failure.Status)
		return
	}
	if key != "" {
		s.renderAdmin(w, r, http.StatusCreated, key, "")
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
			s.renderAdmin(w, r, http.StatusBadRequest, "", "Phản hồi phải là một mảng JSON hợp lệ.")
			return
		}
		if err := t.request.validateReply(result.blocks); err != nil {
			s.renderAdmin(w, r, http.StatusBadRequest, "", err.Error())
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

package gateway

import (
	"crypto/sha256"
	"crypto/subtle"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"
)

var page = template.Must(template.New("admin").Parse(`<!doctype html>
<html lang="vi"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>GPT Web Gateway</title><style>
:root{color-scheme:light dark;font:1rem system-ui}body{max-width:64rem;margin:2rem auto;padding:0 1rem}
section{border:1px solid GrayText;border-radius:.6rem;padding:1rem;margin:1rem 0}h1,h2{line-height:1.2}
label,textarea{display:block;margin:.6rem 0}textarea{width:100%;box-sizing:border-box;font: .9rem monospace}
button,input{font:inherit;padding:.35rem .6rem}form{margin:.6rem 0}code{overflow-wrap:anywhere}
</style></head><body><h1>GPT Web Gateway</h1>
{{if .Authorized}}
<p>Chế độ thủ công · <code>AUTOMATIC_WEB_BACKEND_BLOCKED</code></p>
<section><h2>Kết nối client</h2><dl><dt>Base URL</dt><dd><code>{{.Base}}</code></dd>
<dt>Model Name</dt><dd><code>{{.Route}}</code> · định danh tuyến thủ công</dd></dl>
{{if .Key}}<label>API key mới
<input type="text" value="{{.Key}}" size="52" readonly autocomplete="off"></label>
<p>Lưu khóa ngay. Khóa chỉ hiện một lần.</p>{{end}}
<form method="post" action="/admin/keys"><button name="action" value="create">Tạo API key</button></form>
{{range .Keys}}<form method="post" action="/admin/keys"><input type="hidden" name="id" value="{{.}}">
<code>{{.}}</code> <button name="action" value="revoke">Thu hồi</button></form>{{end}}
</section>
<section><h2>Yêu cầu đang chờ</h2>
<p>Sao chép prompt vào cuộc trò chuyện ChatGPT của bạn. Dán lại mảng JSON nhận được vào đúng yêu cầu.</p>
<form method="get" action="/"><button>Làm mới danh sách</button></form>
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
{{range .Tasks}}<form method="post" action="/admin/tasks">
<input type="hidden" name="id" value="{{.ID}}">
<label>Prompt · <code>{{.ID}}</code><textarea rows="8" readonly>{{.Prompt}}</textarea></label>
<label>Phản hồi JSON<textarea name="reply" rows="4"></textarea></label>
<button name="action" value="deliver">Gửi về client</button> <button name="action" value="cancel">Hủy yêu cầu</button>
</form>{{else}}<p>Chưa có yêu cầu.</p>{{end}}
</section>
<form method="post" action="/admin/login"><button name="action" value="logout">Đăng xuất</button></form>
{{else}}
<form method="post" action="/admin/login"><label>Mật khẩu quản trị
<input type="password" name="password" required autocomplete="current-password"></label><button>Đăng nhập</button></form>
{{end}}</body></html>`))

type adminPage struct {
	Authorized              bool
	Base, Route, Key, Error string
	Keys                    []string
	Tasks                   []*task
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
	view := adminPage{Authorized: signedIn, Base: "http://" + s.host, Route: Route, Key: key, Error: detail}
	if signedIn {
		s.mu.Lock()
		for _, id := range s.keys {
			view.Keys = append(view.Keys, id)
		}
		for _, pending := range s.tasks {
			view.Tasks = append(view.Tasks, pending)
		}
		s.mu.Unlock()
		sort.Strings(view.Keys)
		sort.Slice(view.Tasks, func(i, j int) bool { return view.Tasks[i].ID < view.Tasks[j].ID })
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = page.Execute(w, view)
}

func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	s.renderAdmin(w, s.isAdmin(r), http.StatusOK, "", "")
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
	switch r.PostForm.Get("action") {
	case "create":
		s.mu.Lock()
		if len(s.keys) >= maxKeys {
			s.mu.Unlock()
			http.Error(w, "key limit reached", http.StatusConflict)
			return
		}
		key := "gw_" + token()
		s.keys[sha256.Sum256([]byte(key))] = "key_" + token()[:12]
		s.mu.Unlock()
		s.renderAdmin(w, true, http.StatusCreated, key, "")
	case "revoke":
		s.mu.Lock()
		for hash, id := range s.keys {
			if id == r.PostForm.Get("id") {
				delete(s.keys, hash)
				break
			}
		}
		s.mu.Unlock()
		http.Redirect(w, r, "/", http.StatusSeeOther)
	default:
		http.Error(w, "invalid key action", http.StatusBadRequest)
	}
}

func (s *Server) adminTasks(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 3*maxBody) {
		return
	}
	s.mu.Lock()
	t := s.tasks[r.PostForm.Get("id")]
	s.mu.Unlock()
	if t == nil {
		http.Error(w, "request is no longer waiting", http.StatusConflict)
		return
	}
	var result handoffResult
	switch r.PostForm.Get("action") {
	case "cancel":
		result.err = "HANDOFF_CANCELLED"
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
	if !s.complete(t, result) {
		http.Error(w, "request is no longer waiting", http.StatusConflict)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

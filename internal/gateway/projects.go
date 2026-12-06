package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"html/template"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

const maxRecentProjects = 12

type recentProject struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type projectSession struct {
	workspace harnessWorkspace
	ctx       context.Context
	cancel    context.CancelFunc
}

// ProjectClient is injected by the Windows launcher. The Start key is an
// ephemeral loopback credential and is scoped to one running project session.
type ProjectClient struct {
	Prepare  func(context.Context, bool) (string, error)
	Start    func(ctx context.Context, root, base, key string) error
	Pick     func(context.Context) (string, error)
	Explorer func(string) error
}

type projectRuntime struct {
	ctx                   context.Context
	client                ProjectClient
	ready                 func(context.Context) error
	wg                    sync.WaitGroup
	sessions              map[string]*projectSession
	keys                  map[[32]byte]*projectSession
	status                map[string]string
	version, installation string
	picking               bool
}

func (s *Server) EnableProjects(ctx context.Context, client ProjectClient) func() {
	if s.manual == nil || !s.manual.workspaceRequired {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &projectRuntime{ctx: ctx, client: client, ready: s.waitProjectTunnel,
		sessions: make(map[string]*projectSession), keys: make(map[[32]byte]*projectSession),
		status: make(map[string]string), installation: "Đang kiểm tra"}
	s.projects = p
	p.wg.Go(func() { s.prepareProjectClient(ctx, false) })
	return func() {
		s.mu.Lock()
		cancel()
		s.mu.Unlock()
		p.wg.Wait()
	}
}

func validateRecentProjects(recent []recentProject, mode string) error {
	if len(recent) > maxRecentProjects || mode != "" && !validMode(mode) {
		return errors.New("invalid saved project settings")
	}
	ids := make(map[string]bool)
	for _, entry := range recent {
		if !config.ValidName(entry.ID) || ids[entry.ID] || !filepath.IsAbs(entry.Path) || len(entry.Path) > 2048 {
			return errors.New("invalid saved project")
		}
		ids[entry.ID] = true
	}
	return nil
}

func (s *Server) prepareProjectClient(ctx context.Context, install bool) error {
	p := s.projects
	version, err := p.client.Prepare(ctx, install)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !install && p.version != "" && err != nil {
		return err
	}
	p.version = version
	p.installation = "Sẵn sàng"
	if err != nil {
		p.installation = err.Error()
	}
	return err
}

func (s *Server) waitProjectTunnel(ctx context.Context) error {
	if s.secure == nil {
		return errors.New("Secure Tunnel chưa được cấu hình.")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		view := s.secure.view()
		if view.Connected && view.MCPReady {
			return nil
		}
		if !view.Installing && (!view.Running || view.Closing) {
			return errors.New("Secure Tunnel chưa kết nối. Kiểm tra Secure Tunnel trong Settings.")
		}
		select {
		case <-ctx.Done():
			return errors.New("Secure Tunnel chưa sẵn sàng cho Web handoff.")
		case <-tick.C:
		}
	}
}

func (s *Server) projectModeLocked() string {
	if mode := s.settings.ProjectMode; mode != "" {
		return mode
	}
	return config.PolicyReadOnly
}

// OpenProject takes an operator-selected directory from the picker or native
// launcher. The selected directory is the exact boundary even inside a Git repo.
func (s *Server) OpenProject(path string) error {
	return s.openProject(path, false)
}

func (s *Server) openProject(path string, recent bool) error {
	if s.projects == nil {
		return errors.New("Open Project requires the Gateway Web route.")
	}
	root, err := s.openDashboardWorkspace(path)
	if err != nil {
		return err
	}
	if recent && (!within(root.root.Root, path) || !within(path, root.root.Root)) {
		_ = root.root.Close()
		return errors.New("Thư mục dự án đã thay đổi. Hãy chọn lại bằng Open Project.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.scheduleProjectLocked(root); err != nil {
		_ = root.root.Close()
		return err
	}
	return nil
}

func (s *Server) scheduleProjectLocked(root harnessWorkspace) error {
	p := s.projects
	if p.ctx.Err() != nil {
		return errors.New("Gateway đang dừng.")
	}
	path := root.root.Root
	for _, session := range p.sessions {
		other := session.workspace.root.Root
		if within(path, other) || within(other, path) {
			return errors.New("Thư mục này trùng hoặc nằm trong phạm vi của một dự án đang mở.")
		}
	}
	for _, existing := range s.harnessRoots {
		other := existing.root.Root
		if !(within(path, other) && within(other, path)) && (within(path, other) || within(other, path)) {
			return errors.New("Thư mục này chồng lấn với workspace đã cấp quyền trong Diagnostics.")
		}
	}
	if len(p.sessions) >= maxTasks {
		return errors.New("Đã đạt giới hạn phiên dự án đang mở.")
	}
	entry := recentProject{ID: "project_" + token()[:32], Path: path}
	next := s.settings
	next.RecentProjects = slices.DeleteFunc(slices.Clone(next.RecentProjects), func(other recentProject) bool {
		if within(path, other.Path) && within(other.Path, path) {
			entry.ID = other.ID
			return true
		}
		return false
	})
	next.RecentProjects = append([]recentProject{entry}, next.RecentProjects...)
	if len(next.RecentProjects) > maxRecentProjects {
		i := len(next.RecentProjects) - 1
		for p.sessions[next.RecentProjects[i].ID] != nil {
			i--
		}
		next.RecentProjects = slices.Delete(next.RecentProjects, i, i+1)
	}
	if err := s.changeSettings(next); err != nil {
		return errors.New("Không lưu được danh sách dự án gần đây.")
	}
	for id := range p.status {
		if !slices.ContainsFunc(next.RecentProjects, func(other recentProject) bool { return other.ID == id }) {
			delete(p.status, id)
		}
	}
	root.scope = token()
	root.mode = s.projectModeLocked()
	if root.mode == config.PolicyReadOnly {
		root.write, root.runner = false, nil
	}
	ctx, cancel := context.WithCancel(p.ctx)
	session := &projectSession{workspace: root, ctx: ctx, cancel: cancel}
	p.sessions[entry.ID] = session
	p.status[entry.ID] = "Đang chuẩn bị Claude Code"
	p.wg.Go(func() { s.runProject(entry.ID, session) })
	return nil
}

func (s *Server) runProject(id string, session *projectSession) {
	p := s.projects
	var err error
	var digest [32]byte
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(p.keys, digest)
		delete(p.sessions, id)
		s.manual.mu.Lock()
		delete(s.manual.projects, session.workspace.scope)
		s.manual.cancelLocked(session.workspace.scope)
		s.manual.mu.Unlock()
		p.status[id] = "Đã đóng phiên"
		if err != nil && session.ctx.Err() == nil {
			p.status[id] = err.Error()
		}
		session.cancel()
		_ = session.workspace.root.Close()
	}()
	if err = s.prepareProjectClient(session.ctx, true); err != nil {
		return
	}
	s.mu.Lock()
	p.status[id] = "Đang kiểm tra Secure Tunnel"
	s.mu.Unlock()
	if err = p.ready(session.ctx); err != nil {
		return
	}
	s.mu.Lock()
	if session.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	secret := "gw_" + token()
	digest = sha256.Sum256([]byte(secret))
	p.keys[digest] = session
	s.manual.mu.Lock()
	if s.manual.projects == nil {
		s.manual.projects = make(map[string]bool)
	}
	s.manual.projects[session.workspace.scope] = true
	s.manual.mu.Unlock()
	p.status[id] = "Đang chạy Claude Code · " + session.workspace.mode
	s.mu.Unlock()
	err = p.client.Start(session.ctx, session.workspace.root.Root, s.origin, secret)
}

// NativeProjectRequest is deliberately separate from the browser picker. A
// local launcher must prove instance ownership and use its runtime credential.
func (s *Server) nativeProjectRequest(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.bootstrapKey)) {
		http.Error(w, "local launcher credential required", http.StatusUnauthorized)
		return
	}
	var input struct{ Path string }
	if err := decode(http.MaxBytesReader(w, r.Body, 8192), &input); err != nil {
		http.Error(w, "invalid project request", http.StatusBadRequest)
		return
	}
	if err := s.OpenProject(input.Path); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) adminProject(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	if s.projects == nil {
		http.NotFound(w, r)
		return
	}
	var err error
	switch r.PostForm.Get("action") {
	case "pick":
		err = s.pickProject(r.Context())
	case "recent":
		err = s.openRecentProject(r.PostForm.Get("project"))
	case "settings":
		mode := r.PostForm.Get("mode")
		if !validMode(mode) {
			err = errors.New("Execution Mode không hợp lệ.")
			break
		}
		s.mu.Lock()
		next := s.settings
		next.ProjectMode = mode
		err = s.changeSettings(next)
		s.mu.Unlock()
	case "enable-explorer", "disable-explorer":
		err = s.projects.client.Explorer(strings.TrimSuffix(r.PostForm.Get("action"), "-explorer"))
	default:
		http.Error(w, "invalid project action", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.renderAdminView(w, r, http.StatusConflict, adminPage{ProjectError: err.Error()})
		return
	}
	http.Redirect(w, r, "/#projects", http.StatusSeeOther)
}

func (s *Server) pickProject(ctx context.Context) error {
	s.mu.Lock()
	if s.projects.picking {
		s.mu.Unlock()
		return errors.New("Hộp thoại chọn thư mục đang mở.")
	}
	s.projects.picking = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.projects.picking = false
		s.mu.Unlock()
	}()
	path, err := s.projects.client.Pick(ctx)
	if err != nil || path == "" {
		return err
	}
	return s.OpenProject(path)
}

func (s *Server) openRecentProject(id string) error {
	s.mu.Lock()
	index := slices.IndexFunc(s.settings.RecentProjects, func(entry recentProject) bool { return entry.ID == id })
	if index < 0 {
		s.mu.Unlock()
		return errors.New("Dự án không còn trong danh sách gần đây.")
	}
	path := s.settings.RecentProjects[index].Path
	s.mu.Unlock()
	return s.openProject(path, true)
}

func (s *Server) adminProjectLive(w http.ResponseWriter, r *http.Request) {
	session := s.adminSession(r)
	if session == "" || s.projects == nil {
		http.Error(w, "Dashboard session required", http.StatusUnauthorized)
		return
	}
	type row struct {
		recentProject
		Active bool
		Status string
	}
	view := struct {
		CSRF, Version, Installation string
		Recent                      []row
		Secure                      *secureTunnelView
	}{CSRF: s.adminCSRF(session)}
	if s.secure != nil {
		view.Secure = s.secure.view()
	}
	s.mu.Lock()
	p := s.projects
	view.Version, view.Installation = p.version, p.installation
	for _, entry := range s.settings.RecentProjects {
		view.Recent = append(view.Recent, row{entry, p.sessions[entry.ID] != nil, p.status[entry.ID]})
	}
	s.mu.Unlock()
	panelHeaders(w)
	_ = projectsPage.Execute(w, view)
}

var projectsPage = template.Must(template.New("projects").Parse(`<!doctype html><html lang="vi"><head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="refresh" content="5"><title>Recent Projects</title><style>
:root{color-scheme:light dark;font:1rem system-ui}body{margin:0}dt{font-weight:650}dd{margin:0 0 .4rem}
ul{padding:0;list-style:none}li{border-block-start:1px solid GrayText;padding:.75rem 0;overflow-wrap:anywhere}
form{margin-block:.35rem}button{font:inherit;cursor:pointer} p{margin:.35rem 0}
</style></head><body>
<dl><dt>Claude Code</dt><dd>{{.Installation}}{{if .Version}} · {{.Version}}{{end}}</dd>
<dt>Secure Tunnel</dt><dd>{{if .Secure}}{{if .Secure.Connected}}Đã kết nối và polling{{else if .Secure.Running}}Đang kết nối{{else}}Đã ngắt{{end}}{{else}}Chưa cấu hình{{end}}</dd>
<dt>Full Harness</dt><dd>{{if .Secure}}{{if .Secure.FullHarness}}Đã có biên nhận đọc qua ChatGPT{{else if .Secure.MCPReady}}MCP loopback sẵn sàng · chờ xác minh live{{else}}Chưa sẵn sàng{{end}}{{else}}Chưa sẵn sàng{{end}}</dd></dl>
<h2>Recent Projects</h2><ul>{{range .Recent}}<li><strong>{{.Path}}</strong>{{if .Status}}<p>{{.Status}}</p>{{end}}
{{if not .Active}}<form method="post" action="/admin/project" target="_parent">
<input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="project" value="{{.ID}}">
<button name="action" value="recent">Launch Claude Code</button></form>{{end}}</li>{{else}}<li>Chưa mở dự án nào.</li>{{end}}</ul>
</body></html>`))

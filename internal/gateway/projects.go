package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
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
	terminal  *terminalProject
}

type terminalProject struct {
	ready chan terminalProjectLease
	done  chan error
}

type terminalProjectLease struct {
	Root, Key, Mode string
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
	waitCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		view := s.secure.view()
		if view.Connected && view.MCPReady {
			if s.secure.checkProjectMCP(waitCtx) {
				return nil
			}
		}
		if !view.Installing && (!view.Running || view.Closing) {
			if view.Notice != "" {
				return errors.New(view.Notice)
			}
			return errors.New("Secure Tunnel chưa kết nối. Kiểm tra trạng thái trong Diagnostics.")
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if view.Connected {
				return errors.New("Gateway MCP chưa xác minh được công cụ task_context và task_deliver qua loopback.")
			}
			return errors.New("Secure Tunnel chưa xác nhận được liveness, readiness và polling cho Web handoff.")
		case <-tick.C:
		}
	}
}

func (s *Server) projectModeLocked() string {
	if mode := s.settings.ProjectMode; mode != "" {
		return mode
	}
	return config.PolicyAutonomous
}

// Keep earlier write/exec limits without reusing the grant's scope. A terminal
// working directory below a Diagnostics root inherits that root's limits.
func (s *Server) projectWorkspaceLocked(root harnessWorkspace, terminal bool) harnessWorkspace {
	mode := s.projectModeLocked()
	for name, existing := range s.harnessRoots {
		if existing.root == nil || !projectPolicyCovers(existing.root.Root, root.root.Root, terminal) {
			continue
		}
		root.write = root.write && existing.write
		if existing.runner == nil {
			root.runner = nil
		}
		if grant := s.settings.Execution[name]; existing.scope == grant.Scope && validMode(grant.Mode) {
			root = grant.apply(root)
		} else {
			// A root passed through explicit launcher flags is manual unless a
			// matching grant says otherwise. Reopening it must not widen it.
			root.mode = config.PolicyManual
		}
		break
	}
	// A path-based Dashboard policy is still a restriction if restoring its
	// workspace at startup failed but this directory is accessible now.
	if grant := s.settings.Execution[defaultHarnessWorkspace]; root.mode == "" && grant.Path != "" &&
		projectPolicyCovers(grant.Path, root.root.Root, terminal) {
		root = grant.apply(root)
	}
	switch {
	case mode == config.PolicyReadOnly || root.mode == config.PolicyReadOnly:
		root.mode, root.write, root.runner = config.PolicyReadOnly, false, nil
	case mode == config.PolicyManual || root.mode == config.PolicyManual:
		root.mode = config.PolicyManual
	default:
		root.mode = config.PolicyAutonomous
	}
	root.scope = token()
	return root
}

func sameProjectPath(a, b string) bool { return within(a, b) && within(b, a) }

func projectPolicyCovers(policy, path string, terminal bool) bool {
	return within(policy, path) && (terminal || within(path, policy))
}

// OpenProject takes an operator-selected directory from the picker or native
// launcher. The selected directory is the exact boundary even inside a Git repo.
func (s *Server) OpenProject(path string) error {
	return s.openProject(path, false)
}

func (s *Server) openProject(path string, recent bool) error {
	_, err := s.admitProject(path, recent, nil)
	return err
}

func (s *Server) admitProject(path string, recent bool, terminal *terminalProject) (*projectSession, error) {
	if s.projects == nil {
		return nil, errors.New("Open Project requires the Gateway Web route.")
	}
	root, err := s.openDashboardWorkspace(path)
	if err != nil {
		return nil, err
	}
	if (recent || terminal != nil) && !sameProjectPath(root.root.Root, path) {
		_ = root.root.Close()
		return nil, errors.New("Thư mục dự án đã thay đổi. Hãy chọn lại bằng Open Project.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session, err := s.scheduleProjectLocked(root, terminal)
	if err != nil {
		_ = root.root.Close()
	}
	return session, err
}

func (s *Server) scheduleProjectLocked(root harnessWorkspace, terminal *terminalProject) (*projectSession, error) {
	p := s.projects
	if p.ctx.Err() != nil {
		return nil, errors.New("Gateway đang dừng.")
	}
	path := root.root.Root
	for _, session := range p.sessions {
		other := session.workspace.root.Root
		if within(path, other) || within(other, path) {
			return nil, errors.New("Thư mục này trùng hoặc nằm trong phạm vi của một dự án đang mở.")
		}
	}
	for _, existing := range s.harnessRoots {
		other := existing.root.Root
		if !projectPolicyCovers(other, path, terminal != nil) && (within(path, other) || within(other, path)) {
			return nil, errors.New("Thư mục này chồng lấn với workspace đã cấp quyền trong Diagnostics.")
		}
	}
	if saved := s.settings.Execution[defaultHarnessWorkspace].Path; terminal != nil && saved != "" &&
		within(path, saved) && !sameProjectPath(path, saved) {
		return nil, errors.New("Thư mục này chứa một workspace đã có giới hạn trong Diagnostics. Chọn thư mục dự án cụ thể hơn.")
	}
	if len(p.sessions) >= maxTasks {
		return nil, errors.New("Đã đạt giới hạn phiên dự án đang mở.")
	}
	entry := recentProject{ID: "project_" + token()[:32], Path: path}
	next := s.settings
	next.RecentProjects = slices.DeleteFunc(slices.Clone(next.RecentProjects), func(other recentProject) bool {
		if sameProjectPath(path, other.Path) {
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
		return nil, errors.New("Không lưu được danh sách dự án gần đây.")
	}
	for id := range p.status {
		if !slices.ContainsFunc(next.RecentProjects, func(other recentProject) bool { return other.ID == id }) {
			delete(p.status, id)
		}
	}
	root = s.projectWorkspaceLocked(root, terminal != nil)
	ctx, cancel := context.WithCancel(p.ctx)
	session := &projectSession{workspace: root, ctx: ctx, cancel: cancel, terminal: terminal}
	p.sessions[entry.ID] = session
	p.status[entry.ID] = "Đang chuẩn bị Claude Code"
	p.wg.Go(func() { s.runProject(entry.ID, session) })
	return session, nil
}

func (s *Server) runProject(id string, session *projectSession) {
	p := s.projects
	var err error
	var digest [32]byte
	if session.terminal != nil {
		defer func() { session.terminal.done <- err }()
	}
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
	// The terminal launcher already verifies Claude Code before opening a
	// lease. Keep the Dashboard's existing install-on-demand behavior.
	if session.terminal == nil {
		if err = s.prepareProjectClient(session.ctx, true); err != nil {
			return
		}
	}
	s.mu.Lock()
	p.status[id] = "Đang kiểm tra Secure Tunnel"
	s.mu.Unlock()
	if session.terminal != nil && s.secure != nil {
		if err = s.secure.startForTerminal(session.ctx); err != nil {
			return
		}
	}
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
	if terminal := session.terminal; terminal != nil {
		select {
		case terminal.ready <- terminalProjectLease{session.workspace.root.Root, secret, session.workspace.mode}:
			<-session.ctx.Done()
		case <-session.ctx.Done():
		}
		return
	}
	err = p.client.Start(session.ctx, session.workspace.root.Root, s.origin, secret)
}

// NativeProjectRequest is deliberately separate from the browser picker. A
// local launcher must prove instance ownership and use its runtime credential.
func (s *Server) nativeProjectRequest(w http.ResponseWriter, r *http.Request) {
	path, ok := s.nativeProjectPath(w, r)
	if !ok {
		return
	}
	if err := s.OpenProject(path); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) nativeProjectPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	auth := r.Header.Values("Authorization")
	if len(r.Header.Values("Origin")) != 0 || len(auth) != 1 || !hmac.Equal([]byte(auth[0]), []byte("Bearer "+s.bootstrapKey)) {
		http.Error(w, "local launcher credential required", http.StatusUnauthorized)
		return "", false
	}
	var input struct{ Path string }
	if err := decode(http.MaxBytesReader(w, r.Body, 8192), &input); err != nil {
		http.Error(w, "invalid project request", http.StatusBadRequest)
		return "", false
	}
	return input.Path, true
}

// The authenticated loopback connection owns this project. A Dashboard stop,
// Gateway shutdown, or loss of the terminal connection retires its key and turns.
func (s *Server) nativeProjectSession(w http.ResponseWriter, r *http.Request) {
	path, ok := s.nativeProjectPath(w, r)
	if !ok {
		return
	}
	terminal := &terminalProject{ready: make(chan terminalProjectLease), done: make(chan error, 1)}
	session, err := s.admitProject(path, false, terminal)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	defer session.cancel()
	select {
	case err := <-terminal.done:
		if err == nil {
			err = errors.New("Phiên dự án đã đóng trước khi Claude Code khởi chạy.")
		}
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case <-r.Context().Done():
	case grant := <-terminal.ready:
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(grant); err != nil {
			return
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
		case <-terminal.done:
		}
	}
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
	case "stop":
		s.mu.Lock()
		if session := s.projects.sessions[r.PostForm.Get("project")]; session != nil {
			s.stopProjectLocked(session)
		}
		s.mu.Unlock()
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

func (s *Server) stopProjectLocked(session *projectSession) {
	session.cancel()
	s.manual.mu.Lock()
	s.manual.cancelLocked(session.workspace.scope)
	s.manual.mu.Unlock()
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
<form method="post" action="/admin/project" target="_parent">
<input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="project" value="{{.ID}}">
{{if .Active}}<button name="action" value="stop">Dừng dự án</button>{{else}}<button name="action" value="recent">Launch Claude Code</button>{{end}}</form></li>{{else}}<li>Chưa mở dự án nào.</li>{{end}}</ul>
</body></html>`))

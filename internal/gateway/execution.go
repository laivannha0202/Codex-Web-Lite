package gateway

import (
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// Path is present only for a workspace admitted from the Web Dashboard.
// A grant for a launch-configured workspace is limited to its original scope
// and to the write/exec capabilities available when the operator saved it.
type executionGrant struct {
	Mode  string `json:"mode"`
	Scope string `json:"scope"`
	Path  string `json:"path,omitempty"`
	Write bool   `json:"write,omitempty"`
	Exec  bool   `json:"exec,omitempty"`
}

func validMode(mode string) bool {
	return mode == config.PolicyReadOnly || mode == config.PolicyManual || mode == config.PolicyAutonomous
}

func validateExecution(grants map[string]executionGrant) error {
	if len(grants) > 8 {
		return errors.New("too many saved workspace grants")
	}
	for name, grant := range grants {
		decoded, err := hex.DecodeString(grant.Scope)
		if !config.ValidName(name) || !validMode(grant.Mode) || err != nil || len(decoded) != 32 ||
			grant.Path != "" && (name != defaultHarnessWorkspace || !filepath.IsAbs(grant.Path) || len(grant.Path) > 2048) {
			return errors.New("invalid saved workspace grant")
		}
	}
	return nil
}

func (g executionGrant) apply(w harnessWorkspace) harnessWorkspace {
	w.mode = g.Mode
	w.write = w.write && g.Write && g.Mode != config.PolicyReadOnly
	if !g.Exec || g.Mode == config.PolicyReadOnly {
		w.runner = nil
	}
	return w
}

func (s *Server) openDashboardWorkspace(path string) (harnessWorkspace, error) {
	data, err := filepath.EvalSymlinks(filepath.Dir(s.statePath))
	if err != nil {
		return harnessWorkspace{}, err
	}
	path, err = ResolveProjectPath(path, data)
	if err != nil {
		return harnessWorkspace{}, err
	}
	root, err := openHarnessRoot(HarnessRoot{Path: path, Write: true}, data, nil)
	if err != nil {
		return harnessWorkspace{}, err
	}
	if !sameProjectPath(path, root.root.Root) {
		_ = root.root.Close()
		return harnessWorkspace{}, ErrProjectFolder
	}
	root.runner = s.workspaceRunner
	return root, nil
}

var ErrProjectFolder = errors.New("Chọn thư mục dự án cục bộ tách khỏi dữ liệu Gateway, thư mục hệ thống và hồ sơ tài khoản.")

// ResolveProjectPath validates the exact directory. A subdirectory is its own
// workspace even when a project marker or Git root exists above it.
func ResolveProjectPath(path, data string) (string, error) {
	if !filepath.IsAbs(path) || len(path) > 2048 || strings.HasPrefix(path, `\\`) {
		return "", ErrProjectFolder
	}
	root, err := filepath.EvalSymlinks(path)
	if err != nil || len(root) > 2048 || !dashboardWorkspaceAllowed(root) || !localProjectVolume(root) {
		return "", ErrProjectFolder
	}
	if data != "" && (within(root, data) || within(data, root)) {
		return "", ErrProjectFolder
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", ErrProjectFolder
	}
	return root, nil
}

var localProjectVolume = func(string) bool { return true }

func dashboardWorkspaceAllowed(root string) bool {
	if root == filepath.Dir(root) || strings.HasPrefix(root, `\\`) {
		return false
	}
	for dir := root; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		switch strings.ToLower(filepath.Base(dir)) {
		case ".git", ".ssh", ".aws", ".gnupg", ".codex", ".claude", ".cwl-home", "edge-web-profile", "tunnel-secrets", "claude-sessions", "command-scratch", "appdata":
			return false
		}
	}
	home, _ := os.UserHomeDir()
	if home != "" && within(root, home) {
		return false
	}
	for _, key := range []string{"LOCALAPPDATA", "APPDATA", "SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if path := os.Getenv(key); path != "" && (within(root, path) || within(path, root)) {
			return false
		}
	}
	return true
}

// Call at startup after OpenState and after admitting any launch-configured
// roots. A saved grant can only attach to the same canonical root.
func (s *Server) restoreExecution() {
	if s.manual == nil {
		return
	}
	for name, grant := range s.settings.Execution {
		root := s.harnessRoots[name]
		if grant.Path != "" {
			if !s.manual.workspaceRequired {
				continue
			}
			var err error
			root, err = s.openDashboardWorkspace(grant.Path)
			if err != nil || root.root.Root != grant.Path {
				if root.root != nil {
					_ = root.root.Close()
				}
				s.executionFault = "Không khôi phục được thư mục workspace đã cấp quyền."
				continue
			}
			root.scope = grant.Scope
		}
		if root.root != nil && root.scope == grant.Scope {
			s.setExecutionLocked(name, root, grant)
		}
	}
}

// s.mu protects settings and the key-to-workspace map. The provider lock
// serializes policy publication and cancellation with creation of new turns.
func (s *Server) setExecutionLocked(name string, root harnessWorkspace, grant executionGrant) {
	p := s.manual
	p.mu.Lock()
	defer p.mu.Unlock()
	if old, ok := s.harnessRoots[name]; ok {
		p.cancelLocked(old.scope)
		delete(p.execution, old.scope)
		if old.root != root.root {
			_ = old.root.Close()
		}
	}
	if root.root == nil {
		delete(s.harnessRoots, name)
		p.defaultWorkspace = harnessWorkspace{}
		p.fullHarness = false
		return
	}
	if s.harnessRoots == nil {
		s.harnessRoots = make(map[string]harnessWorkspace)
	}
	if p.execution == nil {
		p.execution = make(map[string]executionGrant)
	}
	s.harnessRoots[name] = root
	p.execution[root.scope] = grant
	if name == defaultHarnessWorkspace {
		p.defaultWorkspace = root
		p.fullHarness = true
	}
}

func (s *Server) changeExecution(action, name, path, mode string) error {
	if s.manual == nil {
		return errors.New("Execution Mode chỉ khả dụng cho Web handoff.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	root := s.harnessRoots[name]
	grant := s.settings.Execution[name]
	policyPath := grant.Path
	if root.root != nil {
		policyPath = root.root.Root
	}
	newRoot := false
	switch action {
	case "save":
		if !validMode(mode) {
			return errors.New("Execution Mode không hợp lệ.")
		}
		if root.root == nil {
			if !s.manual.workspaceRequired || name != defaultHarnessWorkspace {
				return errors.New("Workspace chưa được cấu hình.")
			}
			var err error
			root, err = s.openDashboardWorkspace(path)
			if err != nil {
				return err
			}
			root.scope = token()
			grant.Path = root.root.Root
			newRoot = true
			for _, existing := range s.harnessRoots {
				if within(root.root.Root, existing.root.Root) || within(existing.root.Root, root.root.Root) {
					_ = root.root.Close()
					return errors.New("Workspace chồng lấn với một workspace đã cấu hình.")
				}
			}
			if s.projects != nil {
				for _, session := range s.projects.sessions {
					path, other := root.root.Root, session.workspace.root.Root
					if !sameProjectPath(path, other) && (within(path, other) || within(other, path)) {
						_ = root.root.Close()
						return errors.New("Workspace chồng lấn với một dự án đang mở.")
					}
				}
			}
		}
		grant.Mode, grant.Scope, grant.Write, grant.Exec = mode, root.scope, root.write, root.runner != nil
	case "revoke":
		switch {
		case grant.Path != "" && s.manual.workspaceRequired:
			root, grant = harnessWorkspace{}, executionGrant{}
		case root.root != nil:
			grant = executionGrant{Mode: config.PolicyReadOnly, Scope: root.scope}
		default:
			return errors.New("Workspace chưa được cấu hình.")
		}
	default:
		return errors.New("Thao tác workspace không hợp lệ.")
	}
	next := s.settings
	next.Execution = maps.Clone(next.Execution)
	if next.Execution == nil {
		next.Execution = make(map[string]executionGrant)
	}
	if grant.Mode == "" {
		delete(next.Execution, name)
	} else {
		next.Execution[name] = grant
	}
	if err := s.changeSettings(next); err != nil {
		if newRoot {
			_ = root.root.Close()
		}
		return errors.New("Không lưu được Execution Mode.")
	}
	s.setExecutionLocked(name, root, grant)
	// Retire projects that inherited this policy before they can use stale
	// capabilities. Terminal projects can inherit from an ancestor directory.
	if s.projects != nil {
		if policyPath == "" && root.root != nil {
			policyPath = root.root.Root
		}
		for _, session := range s.projects.sessions {
			if policyPath != "" && projectPolicyCovers(policyPath, session.workspace.root.Root, session.terminal != nil) {
				s.stopProjectLocked(session)
			}
		}
	}
	s.executionFault = ""
	return nil
}

func (s *Server) adminExecution(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 8192) {
		return
	}
	action := r.PostForm.Get("action")
	if action == "stop-all" {
		s.mu.Lock()
		if s.projects != nil {
			for _, session := range s.projects.sessions {
				session.cancel()
			}
		}
		if s.manual != nil {
			s.manual.mu.Lock()
			s.manual.cancelLocked("")
			s.manual.mu.Unlock()
		}
		s.mu.Unlock()
		if s.secure != nil {
			s.secure.mu.Lock()
			if run := s.secure.run; run != nil {
				run.fixtureEpoch++
				if run.fixture != nil {
					run.fixture.cancel()
				}
			}
			s.secure.mu.Unlock()
		}
	} else if err := s.changeExecution(action, r.PostForm.Get("workspace"), strings.TrimSpace(r.PostForm.Get("path")), r.PostForm.Get("mode")); err != nil {
		s.renderAdminView(w, r, http.StatusConflict, adminPage{ExecutionError: err.Error()})
		return
	}
	target := "/#execution"
	if action == "stop-all" && s.projects != nil {
		target = "/#projects"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

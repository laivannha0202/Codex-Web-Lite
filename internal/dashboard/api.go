package dashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// sessionInfo tells the page whether this install is set up yet.
func (s *Server) sessionInfo(w http.ResponseWriter, r *http.Request) {
	st, err := s.mgr.Settings()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"csrf":      s.csrf,
		"version":   s.opt.Version,
		"first_run": !st.SetupDone || s.opt.FirstRun,
		"page":      s.opt.Page,
		"secrets":   s.mgr.Secrets(),
	})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mgr.Status())
}

func (s *Server) approvals(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mgr.Pending())
}

func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mgr.Logs())
}

func (s *Server) tools(w http.ResponseWriter, r *http.Request) {
	list, err := s.mgr.Tools(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// settingsView is the configuration with each connection's key status, never
// the key itself.
func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	st, err := s.mgr.Settings()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	keys := map[string]bool{}
	if store, err := secret.Open(); err == nil {
		for _, c := range st.Connections {
			keys[c.Name] = store.Has(c.Name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": st,
		"keys":     keys,
		"path":     s.mgr.SettingsPath(),
	})
}

// saveSettings updates the dashboard listener, the default connection and the
// two operator opt-ins. Everything else is edited through its own endpoint.
func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Addr   string `json:"addr"`
		Active string `json:"active"`
		Exec   bool   `json:"exec"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	st, ok := s.load(w)
	if !ok {
		return
	}
	if in.Addr != "" {
		if !config.ValidLoopbackAddr(in.Addr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the dashboard address must be loopback, e.g. 127.0.0.1:8788"})
			return
		}
		st.Dashboard.Addr = in.Addr
	}
	if in.Active != "" {
		if _, ok := st.Connection(in.Active); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no such connection"})
			return
		}
	}
	st.Active = in.Active
	st.Dashboard.Exec = in.Exec
	if err := config.SaveSettings(s.mgr.Paths(), st); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	s.mgr.Log("saved settings (dashboard address takes effect on the next start)")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// saveConnection creates or replaces one named connection. It never accepts an
// API key: that goes to saveKey, straight into the keystore.
func (s *Server) saveConnection(w http.ResponseWriter, r *http.Request) {
	var in config.Connection
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	var msg string
	switch {
	case !config.ValidName(in.Name):
		msg = "the name must start with a letter or digit and hold only letters, digits, - and _"
	case !config.ValidTunnelID(in.TunnelID):
		msg = "that tunnel id does not look like tunnel_ followed by 32 hex characters"
	case in.Addr != "" && !config.ValidLoopbackAddr(in.Addr):
		msg = "the MCP address must be loopback, e.g. 127.0.0.1:8765"
	case in.Health != "" && !config.ValidLoopbackAddr(in.Health):
		msg = "the health address must be loopback, e.g. 127.0.0.1:8790"
	}
	if msg != "" {
		badRequest(w, msg)
		return
	}
	st, ok := s.load(w)
	if !ok {
		return
	}
	ws, ok := st.WorkspaceByName(in.Workspace)
	if !ok {
		badRequest(w, "choose a saved workspace first")
		return
	}
	if fi, err := os.Stat(ws.Path); err != nil || !fi.IsDir() {
		badRequest(w, "the workspace directory no longer exists: "+ws.Path)
		return
	}
	st.Upsert(in)
	st.SetupDone = true
	if err := config.SaveSettings(s.mgr.Paths(), st); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	s.mgr.Log("saved connection " + in.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) deleteConnection(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	if s.mgr.Status().State != app.Stopped && s.mgr.Status().Connection == in.Name {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "stop the connection before deleting it"})
		return
	}
	st, ok := s.load(w)
	if !ok {
		return
	}
	st.Remove(in.Name)
	if err := config.SaveSettings(s.mgr.Paths(), st); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	if store, err := secret.Open(); err == nil {
		_ = store.Delete(in.Name)
	}
	s.mgr.Log("deleted connection " + in.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// saveKey stores a runtime API key in the OS keystore. The response says only
// whether one is now present.
func (s *Server) saveKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	st, ok := s.load(w)
	if !ok {
		return
	}
	if _, found := st.Connection(in.Name); !found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "save the connection before its key"})
		return
	}
	store, err := secret.Open()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	if in.Key == "" {
		if err := store.Delete(in.Name); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
			return
		}
		s.mgr.Log("removed saved key for " + in.Name)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "saved": false})
		return
	}
	if err := store.Set(in.Name, in.Key); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	s.mgr.Log("saved key for " + in.Name + " in the " + store.Backend() + " keystore")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "saved": true})
}

// saveWorkspace saves one project directory. "create" makes a missing
// directory (nothing else under it is ever touched); without it a path must
// already be an existing directory. The path is stored absolute.
func (s *Server) saveWorkspace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Create bool   `json:"create"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !config.ValidName(in.Name) {
		badRequest(w, "the name must start with a letter or digit and hold only letters, digits, - and _")
		return
	}
	if in.Path == "" || !filepath.IsAbs(in.Path) {
		badRequest(w, "the path must be absolute, e.g. C:\\Users\\you\\project")
		return
	}
	if in.Create {
		if err := os.MkdirAll(in.Path, 0o700); err != nil {
			badRequest(w, errText(err))
			return
		}
	}
	fi, err := os.Stat(in.Path)
	if err != nil || !fi.IsDir() {
		badRequest(w, "that directory does not exist; tick \"create it\" to make it")
		return
	}
	st, ok := s.load(w)
	if !ok {
		return
	}
	st.UpsertWorkspace(config.Workspace{Name: in.Name, Path: filepath.Clean(in.Path)})
	if err := config.SaveSettings(s.mgr.Paths(), st); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	s.mgr.Log("saved workspace " + in.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// deleteWorkspace forgets one saved directory. The project files are never
// deleted: only the saved name goes away, and connections that used it are
// left pointing nowhere rather than at the wrong project.
func (s *Server) deleteWorkspace(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	st, ok := s.load(w)
	if !ok {
		return
	}
	for _, c := range st.Connections {
		if c.Workspace == in.Name && s.mgr.Status().Connection == c.Name && s.mgr.Status().State != app.Stopped {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "stop the running connection before removing its workspace"})
			return
		}
	}
	st.RemoveWorkspace(in.Name)
	if err := config.SaveSettings(s.mgr.Paths(), st); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	s.mgr.Log("removed workspace " + in.Name + " (project files untouched)")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string `json:"name"`
		Workspace string `json:"workspace"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	if err := s.mgr.StartWith(r.Context(), in.Name, in.Workspace); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.Stop(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// restart is the operator's explicit restart; reconnect is the same action
// with a bounded wait, so the answer says what the tunnel actually did.
func (s *Server) restart(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.Restart(r.Context()); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) reconnect(w http.ResponseWriter, r *http.Request) {
	st, err := s.mgr.Reconnect(r.Context())
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": errText(err), "status": st})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// decide is the human approval: "once" runs the operation, "deny" refuses it.
func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	if !s.mgr.Decide(in.ID, in.Approve) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "that request is no longer pending"})
		return
	}
	word := "denied"
	if in.Approve {
		word = "allowed once"
	}
	s.mgr.Log(word + " approval " + in.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// diagnostics is the operator's self-check page content: no secret, no
// workspace content, just facts an installer needs.
func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request) {
	st, err := s.mgr.Settings()
	var settingsErr string
	if err != nil {
		settingsErr = errText(err)
	}
	keys := map[string]bool{}
	if store, err := secret.Open(); err == nil {
		for _, c := range st.Connections {
			keys[c.Name] = store.Has(c.Name)
		}
	}
	status := s.mgr.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":       s.opt.Version,
		"go":            runtime.Version(),
		"os":            runtime.GOOS + "/" + runtime.GOARCH,
		"state_dir":     s.mgr.Paths().Root,
		"settings":      s.mgr.SettingsPath(),
		"settings_err":  settingsErr,
		"secrets":       s.mgr.Secrets(),
		"has_key":       keys,
		"dashboard":     s.addr,
		"uptime_s":      int(time.Since(s.started).Seconds()),
		"mcp_url":       status.MCPURL,
		"tunnel_state":  status.Tunnel,
		"tunnel_detail": status.Detail,
		"state":         status.State,
		"pending":       len(s.mgr.Pending()),
		"tool_count":    toolCount(r, s),
		"deps":          s.mgr.Deps(r.Context(), st.Dashboard.Exec),
	})
}

// badRequest answers one refused input as a one-line message.
func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

// toolCount lists the registry size without failing the page when probing is
// unavailable.
func toolCount(r *http.Request, s *Server) int {
	list, err := s.mgr.Tools(r.Context())
	if err != nil {
		return -1
	}
	return len(list)
}

// stream is the event channel the page subscribes to: status plus pending
// approvals, once a second. One connection, no polling storm.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	if !s.authed(r) {
		http.Error(w, "not signed in", http.StatusUnauthorized)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	enc := json.NewEncoder(w)
	send := func() bool {
		// One frame per event so the page can repaint the runtime, the provider
		// and the log pane independently (the previous single frame named
		// "state" was never what app.js listened for).
		frames := []struct {
			name string
			data any
		}{
			{"status", s.mgr.Status()},
			{"provider", s.mgr.Provider(r.Context())},
			{"logs", s.mgr.Logs()},
		}
		for _, f := range frames {
			if _, err := fmt.Fprintf(w, "event: %s\ndata: ", f.name); err != nil {
				return false
			}
			if err := enc.Encode(f.data); err != nil {
				return false
			}
			if _, err := fmt.Fprint(w, "\n"); err != nil {
				return false
			}
		}
		fl.Flush()
		return true
	}
	if !send() {
		return
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !send() {
				return
			}
		}
	}
}

// load reads settings, answering the request itself on failure.
func (s *Server) load(w http.ResponseWriter) (config.Settings, bool) {
	st, err := s.mgr.Settings()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return config.Settings{}, false
	}
	return st, true
}

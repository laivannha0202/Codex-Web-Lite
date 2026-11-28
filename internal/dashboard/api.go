package dashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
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
		"first_run": len(st.Connections) == 0,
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

// saveSettings updates the dashboard listener address and the active
// connection. Everything else is edited through its own endpoint.
func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Addr   string `json:"addr"`
		Active string `json:"active"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	st, err := s.mgr.Settings()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	if in.Addr != "" {
		st.Dashboard.Addr = in.Addr
	}
	if _, ok := st.Connection(in.Active); !ok && in.Active != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no such connection"})
		return
	}
	st.Active = in.Active
	if err := config.SaveSettings(s.mgr.Paths(), st); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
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
	st, exists := s.load(w)
	if st.Version == 0 && !exists {
		return
	}
	if _, ok := st.WorkspaceByName(in.Workspace); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "choose a saved workspace first"})
		return
	}
	st.Upsert(in)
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

func (s *Server) saveWorkspace(w http.ResponseWriter, r *http.Request) {
	var in config.Workspace
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	fi, err := os.Stat(in.Path)
	if err != nil || !fi.IsDir() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that directory does not exist"})
		return
	}
	st, ok := s.load(w)
	if !ok {
		return
	}
	st.UpsertWorkspace(in)
	if err := config.SaveSettings(s.mgr.Paths(), st); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	s.mgr.Log("saved workspace " + in.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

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
	st.RemoveWorkspace(in.Name)
	if err := config.SaveSettings(s.mgr.Paths(), st); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	if err := s.mgr.Start(r.Context(), in.Name); err != nil {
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

func (s *Server) restart(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.Restart(r.Context()); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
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
		"tool_count":    toolCount(r, s),
	})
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
		_, err := fmt.Fprint(w, "event: state\ndata: ")
		if err != nil {
			return false
		}
		if err := enc.Encode(map[string]any{
			"status":    s.mgr.Status(),
			"approvals": s.mgr.Pending(),
			"logs":      s.mgr.Logs(),
		}); err != nil {
			return false
		}
		_, err = fmt.Fprint(w, "\n")
		fl.Flush()
		return err == nil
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

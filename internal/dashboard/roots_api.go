package dashboard

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// rootsAdd trusts one directory. It refuses a relative path, a file, or the
// filesystem root, because "trusted" must mean a project, not the whole disk.
func (s *Server) rootsAdd(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &in); err != nil {
		badRequest(w, errText(err))
		return
	}
	abs, err := filepath.Abs(strings.TrimSpace(in.Path))
	if err != nil || abs == "" {
		badRequest(w, "a trusted root must be an absolute directory")
		return
	}
	fi, err := os.Stat(abs)
	if err != nil || !fi.IsDir() {
		badRequest(w, abs+" is not a directory on this machine")
		return
	}
	if filepath.Dir(abs) == abs {
		badRequest(w, "refusing to trust a whole drive or filesystem root; choose a project directory")
		return
	}
	st := s.mgr.SettingsQuiet()
	st.Provider.Roots = append(st.Provider.Roots, abs)
	if err := s.saveProviderSettings(st.Provider); err != nil {
		badRequest(w, errText(err))
		return
	}
	s.mgr.Log("trusted root added: " + abs)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "roots": s.mgr.SettingsQuiet().Provider.Roots})
}

// rootsRemove stops trusting one directory; the session workspace stays until
// the next turn, and the refusal at the broker is immediate.
func (s *Server) rootsRemove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &in); err != nil {
		badRequest(w, errText(err))
		return
	}
	st := s.mgr.SettingsQuiet()
	kept := st.Provider.Roots[:0]
	for _, p := range st.Provider.Roots {
		if !strings.EqualFold(p, in.Path) {
			kept = append(kept, p)
		}
	}
	st.Provider.Roots = kept
	if err := s.saveProviderSettings(st.Provider); err != nil {
		badRequest(w, errText(err))
		return
	}
	s.mgr.Log("trusted root removed: " + in.Path)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "roots": s.mgr.SettingsQuiet().Provider.Roots})
}

// policySave sets the execution policy, which is the only switch that turns a
// trusted workspace from "ask every time" into "run it".
func (s *Server) policySave(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Policy string `json:"policy"`
	}
	if err := readJSON(r, &in); err != nil {
		badRequest(w, errText(err))
		return
	}
	switch in.Policy {
	case config.PolicyReadOnly, config.PolicyManual, config.PolicyAutonomous:
	default:
		badRequest(w, "policy must be read-only, manual or autonomous")
		return
	}
	p := s.mgr.SettingsQuiet().Provider
	p.Policy = in.Policy
	if err := s.saveProviderSettings(p); err != nil {
		badRequest(w, errText(err))
		return
	}
	s.mgr.Log("execution policy: " + in.Policy)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "policy": in.Policy})
}

// saveProviderSettings writes through the manager, so a running provider is
// restarted with the new policy instead of keeping the old one in memory.
func (s *Server) saveProviderSettings(p config.Provider) error {
	return s.mgr.SaveProvider(p)
}

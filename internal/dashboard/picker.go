package dashboard

import (
	"errors"
	"net/http"

	"github.com/laivannha0202/codex-web-lite/internal/folderpicker"
)

// pickFolder asks the desktop for a directory. On Windows that is the native
// shell dialog; elsewhere there is none and the page keeps the manual field.
// It is not a dependency: a missing COM or a cancelled dialog is an answer,
// not a failure of the dashboard.
func (s *Server) pickFolder(w http.ResponseWriter, r *http.Request) {
	if !s.picking.CompareAndSwap(false, true) {
		badRequest(w, "a folder dialog is already open")
		return
	}
	defer s.picking.Store(false)
	path, err := folderpicker.Pick(r.Context())
	if err != nil {
		if errors.Is(err, folderpicker.ErrUnavailable) {
			writeJSON(w, http.StatusNotImplemented, map[string]string{"error": err.Error()})
			return
		}
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}

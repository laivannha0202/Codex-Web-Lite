package dashboard

import (
	"context"
	"net/http"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"

	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// providerState is the Model Provider page content: endpoint, bearer presence,
// discovered models, Codex integration, and the exact file cwl owns.
func (s *Server) providerState(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": s.mgr.Provider(ctx),
		"profile":  s.mgr.ProfileText(),
	})
}

// providerLogin runs the documented ChatGPT sign-in. The operator approves in
// their own browser; the answer carries the account, never a token.
func (s *Server) providerLogin(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), localapi.LoginTimeout+30*time.Second)
	defer cancel()
	a, err := s.mgr.LoginChatGPT(ctx)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	cat, rerr := s.mgr.RefreshCatalog(ctx)
	out := map[string]any{"account": a, "catalog": cat}
	if rerr != nil {
		out["warning"] = errText(rerr)
	}
	writeJSON(w, http.StatusOK, out)
}

// providerLogout forgets the account and empties the model catalog.
func (s *Server) providerLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.LogoutChatGPT(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// saveProvider stores the endpoint, backend and preferred default model.
func (s *Server) saveProvider(w http.ResponseWriter, r *http.Request) {
	var in config.Provider
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	if err := s.mgr.SaveProvider(in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	s.mgr.Log("saved provider settings")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// providerStart/Stop drive the listener.
func (s *Server) providerStart(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.StartProvider(r.Context()); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) providerStop(w http.ResponseWriter, r *http.Request) {
	if err := s.mgr.StopProvider(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// providerTest proves the endpoint answers with its own bearer: unauthenticated
// must be 401 and authenticated must be 200, or the answer says why.
func (s *Server) providerTest(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	st := s.mgr.Provider(ctx)
	res := map[string]any{"url": st.BaseURL, "running": st.Running}
	if !st.Running {
		res["ok"] = false
		res["error"] = "the provider listener is not running; press Start"
		writeJSON(w, http.StatusOK, res)
		return
	}
	code, err := probeURL(ctx, st.BaseURL+"/models", "")
	res["unauthenticated"] = code
	if err != nil {
		res["error"] = errText(err)
	}
	tok, terr := s.mgr.ProviderToken()
	if terr != nil {
		res["ok"] = false
		res["error"] = errText(terr)
		writeJSON(w, http.StatusOK, res)
		return
	}
	code2, err2 := probeURL(ctx, st.BaseURL+"/models", tok)
	res["authenticated"] = code2
	res["ok"] = code2 == http.StatusOK && code == http.StatusUnauthorized
	if err2 != nil {
		res["error"] = errText(err2)
	}
	if st.Catalog.Err != "" {
		res["backend_error"] = st.Catalog.Err
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) catalogRefresh(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	cat, err := s.mgr.RefreshCatalog(ctx)
	out := map[string]any{"catalog": cat}
	if err != nil {
		out["error"] = errText(err)
		writeJSON(w, http.StatusConflict, out)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) codexInfo(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	p := s.mgr.Provider(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"codex": p.Codex, "profile_text": s.mgr.ProfileText(), "catalog_file": p.CatalogFile,
	})
}

func (s *Server) codexInstall(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	info, err := s.mgr.InstallCodex(ctx)
	out := map[string]any{"codex": info}
	if err != nil {
		out["error"] = errText(err)
		writeJSON(w, http.StatusConflict, out)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) codexRemove(w http.ResponseWriter, r *http.Request) {
	info, err := s.mgr.RemoveCodex()
	out := map[string]any{"codex": info}
	if err != nil {
		out["error"] = errText(err)
		writeJSON(w, http.StatusConflict, out)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) codexLaunch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Workspace string `json:"workspace"`
	}
	_ = readJSON(r, &in)
	dir := in.Workspace
	if dir == "" {
		st := s.mgr.SettingsQuiet()
		if len(st.Workspaces) > 0 {
			dir = st.Workspaces[0].Path
		}
	}
	cmd, err := s.mgr.LaunchCodex(dir)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ok": "started", "command": cmd})
}

func (s *Server) tokenRotate(w http.ResponseWriter, r *http.Request) {
	tok, err := s.mgr.RotateProviderToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "length": len(tok)})
}

// probeURL issues one GET with an optional bearer and returns the status code.
func probeURL(ctx context.Context, url, token string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

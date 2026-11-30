package dashboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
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

// providerTaskClaim shows the paste-ready prompt for one turn, through the
// loopback control plane with the control bearer — the same gate `cwl web
// claim` uses, so the answer path and the model path stay separate
// credentials.
//
// The page posts JSON ({id}); an older build read a query parameter, which is
// why the operator's Claim button answered "id is required". Both shapes are
// accepted here, and the body is the one the page sends.
func (s *Server) providerTaskClaim(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in)
	}
	id := in.ID
	if id == "" {
		id = r.URL.Query().Get("id")
	}
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	st := s.mgr.Provider(ctx)
	if !st.Running {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the provider listener is not running; press Start"})
		return
	}
	tok, err := s.mgr.ControlToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errText(err)})
		return
	}
	out, code, err := controlGet(ctx, st.Addr, "/control/claim?id="+url.QueryEscape(id), tok)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": errText(err)})
		return
	}
	writeJSON(w, code, out)
}

// providerTaskCancel ends one turn: the dashboard's emergency stop.
func (s *Server) providerTaskCancel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errText(err)})
		return
	}
	if in.Reason == "" {
		in.Reason = "cancelled from the dashboard"
	}
	if !s.mgr.CancelTask(in.ID, in.Reason) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "no such task"})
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
	res["backend"] = st.Catalog.Backend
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
	// No workspace is picked for the operator: an empty string means the
	// directory the dashboard itself was started from.
	cmd, err := s.mgr.LaunchCodex(r.Context(), in.Workspace)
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

// controlGet issues one authenticated GET against the loopback control plane
// and returns the decoded body with its status code.
func controlGet(ctx context.Context, addr, path, token string) (any, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	var out any
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&out); err != nil {
		return nil, res.StatusCode, err
	}
	return out, res.StatusCode, nil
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

// install is the dashboard's one repair button: copy cwl.exe to the stable
// directory, rewrite the profile and catalog, install both launchers, repair
// PATH, then report what Codex itself says about the catalog.
func (s *Server) install(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	self, err := integration.InstallSelf(s.opt.Version)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": errText(err)})
		return
	}
	_, _ = s.mgr.InstallCodex(ctx)
	g, err := s.mgr.InstallCodexGlobal(ctx)
	out := map[string]any{"self": self, "global": g}
	if err != nil {
		out["error"] = errText(err)
		writeJSON(w, http.StatusConflict, out)
		return
	}
	d, derr := s.mgr.DiagnoseCodex(ctx)
	out["diagnose"] = d
	if derr != nil {
		out["diagnose_error"] = errText(derr)
	}
	writeJSON(w, http.StatusOK, out)
}

// codexDiagnose is Codex's own answer about the profile and the catalog.
func (s *Server) codexDiagnose(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	d, err := s.mgr.DiagnoseCodex(ctx)
	out := map[string]any{"diagnose": d}
	if err != nil {
		out["error"] = errText(err)
	}
	writeJSON(w, http.StatusOK, out)
}

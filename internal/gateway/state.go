package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

type apiKey struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Created        time.Time `json:"created"`
	Account        string    `json:"plan_account,omitempty"`
	Workspace      string    `json:"workspace,omitempty"`
	WorkspaceScope string    `json:"workspace_scope,omitempty"`
}

type activity struct {
	ID     string    `json:"id"`
	Action string    `json:"action"`
	At     time.Time `json:"at"`
}

type savedState struct {
	Version  int               `json:"version"`
	Keys     map[string]apiKey `json:"keys"`
	Audit    []activity        `json:"audit,omitempty"`
	Tasks    []taskRecord      `json:"tasks,omitempty"`
	Settings gatewaySettings   `json:"settings,omitempty"`
}

type gatewaySettings struct {
	MCPURL         string                    `json:"mcp_url,omitempty"` // migrated to the default slot on load
	MCPServers     map[string]mcpEndpoint    `json:"mcp_servers,omitempty"`
	Aliases        map[string]string         `json:"model_aliases,omitempty"`
	SecureTunnel   *secureTunnelSettings     `json:"secure_tunnel,omitempty"`
	Execution      map[string]executionGrant `json:"workspace_execution,omitempty"`
	RecentProjects []recentProject           `json:"recent_projects,omitempty"`
	ProjectMode    string                    `json:"project_execution_mode,omitempty"`
}

type taskRecord struct {
	ID, Model, Status string
	Started           time.Time
	Closed            time.Time
	Class             string `json:"class,omitempty"`
	Compaction        string `json:"compaction,omitempty"`
}

// OpenState loads gateway metadata. The caller owns the directory lease for
// the lifetime of the server.
func (s *Server) OpenState(dir string) error {
	if err := config.EnsurePrivateDir(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, "gateway-state.json")
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		s.statePath = path
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxBody {
		return errors.New("gateway state must be a bounded regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	var state savedState
	decodeErr := decode(io.LimitReader(file, maxBody+1), &state)
	closeErr := file.Close()
	if closeErr != nil {
		return closeErr
	}
	if decodeErr != nil || state.Version != 1 || len(state.Keys) > maxKeys || len(state.Audit) > 256 || len(state.Tasks) > 256 {
		return errors.New("invalid gateway state")
	}
	if len(state.Settings.Aliases) > 32 {
		return errors.New("too many saved model aliases")
	}
	for id, target := range state.Settings.Aliases {
		if !config.ValidName(id) || target == "" || len(target) > 128 || id == target {
			return errors.New("invalid saved model alias")
		}
	}
	settings := state.Settings
	if settings.SecureTunnel != nil && !settings.SecureTunnel.valid() {
		return errors.New("invalid saved Secure MCP Tunnel settings")
	}
	if err := validateExecution(settings.Execution); err != nil {
		return err
	}
	if err := validateRecentProjects(settings.RecentProjects, settings.ProjectMode); err != nil {
		return err
	}
	if settings.MCPURL != "" {
		if settings.MCPServers == nil {
			settings.MCPServers = make(map[string]mcpEndpoint)
		}
		if _, exists := settings.MCPServers[defaultMCPServer]; !exists {
			settings.MCPServers[defaultMCPServer] = mcpEndpoint{URL: settings.MCPURL, Enabled: true}
		}
		settings.MCPURL = ""
	}
	if len(settings.MCPServers) > maxMCPServers {
		return errors.New("too many saved MCP servers")
	}
	managers := make(map[string]*MCPManager)
	for name, entry := range settings.MCPServers {
		if !config.ValidName(name) {
			return errors.New("invalid saved MCP server name")
		}
		manager, err := NewMCPManager(entry.URL)
		if err != nil {
			return err
		}
		if entry.Enabled {
			managers[name] = manager
		}
	}
	keys := make(map[[32]byte]apiKey, len(state.Keys))
	ids := make(map[string]bool)
	for hash, key := range state.Keys {
		var digest [32]byte
		if n, err := hex.Decode(digest[:], []byte(hash)); err != nil || n != len(digest) ||
			!config.ValidName(key.ID) || ids[key.ID] || len(key.Name) > 80 || key.Created.IsZero() ||
			key.Account != "" && !config.ValidName(key.Account) || !validWorkspaceBinding(key) {
			return errors.New("invalid gateway key metadata")
		}
		ids[key.ID] = true
		keys[digest] = key
	}
	s.statePath, s.keys, s.audit, s.history = path, keys, state.Audit, slices.Clone(state.Tasks)
	s.settings, s.mcp = settings, managers
	for i := range s.history {
		if s.history[i].Status == "Running" {
			s.history[i].Status, s.history[i].Closed = "Interrupted", time.Now().UTC()
		}
	}
	if !slices.Equal(state.Tasks, s.history) {
		return s.commit(s.keys, s.audit, s.history)
	}
	return nil
}

func validWorkspaceBinding(key apiKey) bool {
	if key.Workspace == "" {
		return key.WorkspaceScope == ""
	}
	var scope [32]byte
	n, err := hex.Decode(scope[:], []byte(key.WorkspaceScope))
	return err == nil && n == len(scope) && config.ValidName(key.Workspace) && key.Account == ""
}

// mutateKey commits the complete key change before exposing it to callers.
func (s *Server) mutateKey(action, id, name, workspaceName string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := maps.Clone(s.keys)
	var old [32]byte
	var key apiKey
	for hash, candidate := range next {
		if candidate.ID == id {
			old, key = hash, candidate
			break
		}
	}
	if action == "create" {
		if len(next) >= maxKeys {
			return "", &inferenceError{409, "KEY_LIMIT", "Key limit reached."}
		}
		if name == "" {
			name = "API key"
		}
		key = apiKey{ID: "key_" + token()[:16], Name: name, Created: time.Now().UTC()}
		if workspaceName == "" && len(s.harnessRoots) != 0 {
			workspaceName = defaultHarnessWorkspace
		}
		if workspaceName != "" {
			root, ok := s.harnessRoots[workspaceName]
			if !ok {
				return "", &inferenceError{400, "UNKNOWN_WORKSPACE", "Select a configured Gateway workspace."}
			}
			key.Workspace, key.WorkspaceScope = workspaceName, root.scope
		}
		if p, ok := s.provider.(*PlanProvider); ok {
			key.Account = p.verifiedAccount()
			if key.Account == "" {
				return "", &inferenceError{409, "MODEL_CHECK_REQUIRED", "Verify a ChatGPT Plan model before issuing a client key."}
			}
		}
	} else if key.ID == "" {
		return "", &inferenceError{404, "KEY_NOT_FOUND", "API key was not found."}
	}
	var secret string
	switch action {
	case "create", "rotate":
		if action == "rotate" {
			delete(next, old)
			key.Created = time.Now().UTC()
		}
		secret = "gw_" + token()
		next[sha256.Sum256([]byte(secret))] = key
	case "rename":
		key.Name = name
		next[old] = key
	case "revoke":
		delete(next, old)
	}
	audit := append(slices.Clone(s.audit), activity{key.ID, action, time.Now().UTC()})
	if len(audit) > 256 {
		audit = audit[len(audit)-256:]
	}
	if err := s.commit(next, audit, s.history); err != nil {
		return "", &inferenceError{500, "STATE_WRITE_FAILED", "Could not save the key change."}
	}
	return secret, nil
}

func (s *Server) commit(keys map[[32]byte]apiKey, audit []activity, history []taskRecord) error {
	if s.statePath != "" {
		state := savedState{Version: 1, Keys: make(map[string]apiKey, len(keys)), Audit: audit, Tasks: history, Settings: s.settings}
		for hash, key := range keys {
			state.Keys[hex.EncodeToString(hash[:])] = key
		}
		if err := config.WriteAtomic(s.statePath, state); err != nil {
			return err
		}
	}
	s.keys, s.audit, s.history = keys, audit, history
	return nil
}

func (s *Server) openTurn(ctx context.Context, req InferenceRequest) (Turn, error) {
	displayModel := req.Model
	req.Model = s.resolveModel(req.Model)
	if req.Model == "" {
		return nil, &inferenceError{404, "MODEL_NOT_AVAILABLE", "Select a model listed by this gateway."}
	}
	turn, err := s.provider.Open(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := s.recordTurn(turn.ID(), displayModel, "Running", req.NativeHints); err != nil {
		turn.Close()
		return nil, &inferenceError{500, "STATE_WRITE_FAILED", "Could not record the turn."}
	}
	return &trackedTurn{Turn: turn, server: s, status: "Cancelled"}, nil
}

func (s *Server) changeSettings(next gatewaySettings) error {
	old := s.settings
	s.settings = next
	if err := s.commit(s.keys, s.audit, s.history); err != nil {
		s.settings = old
		return err
	}
	return nil
}

func (s *Server) changeAlias(action, id, target string) error {
	if !config.ValidName(id) {
		return errors.New("use up to 64 letters, digits, hyphens and underscores for an alias")
	}
	models := s.provider.Models()
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.settings
	next.Aliases = maps.Clone(next.Aliases)
	if next.Aliases == nil {
		next.Aliases = make(map[string]string)
	}
	if action == "remove" {
		delete(next.Aliases, id)
		return s.changeSettings(next)
	}
	if findModel(models, target).ID == "" || findModel(models, id).ID != "" {
		return errors.New("select a provider model and an unused alias")
	}
	if len(next.Aliases) == 32 && next.Aliases[id] == "" {
		return errors.New("model alias limit reached")
	}
	next.Aliases[id] = target
	return s.changeSettings(next)
}

type trackedTurn struct {
	Turn
	server *Server
	status string
}

func (t *trackedTurn) Run(ctx context.Context, emit func(InferenceEvent) error) error {
	t.status = "Failed"
	err := t.Turn.Run(ctx, func(event InferenceEvent) error {
		err := emit(event)
		if err == nil && event.Kind == InferenceStop {
			t.status = "Completed"
		}
		return err
	})
	if err != nil {
		t.status = "Failed"
		var failure *inferenceError
		if errors.Is(ctx.Err(), context.Canceled) {
			t.status = "Cancelled"
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.status = "Timed out"
		} else if errors.As(err, &failure) && failure.Code == "HANDOFF_CANCELLED" {
			t.status = "Cancelled"
		}
	}
	return err
}

func (t *trackedTurn) Close() {
	t.Turn.Close()
	if err := t.server.recordTurn(t.ID(), "", t.status, nativeRequestHints{}); err != nil {
		t.server.mu.Lock()
		t.server.stateFault = true
		t.server.mu.Unlock()
	}
}

func (s *Server) recordTurn(id, model, status string, hints nativeRequestHints) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	history := slices.Clone(s.history)
	if status == "Running" {
		if len(history) >= 256 {
			i := slices.IndexFunc(history, func(task taskRecord) bool { return task.Status != "Running" })
			if i == -1 {
				return errors.New("task history is full")
			}
			history = slices.Delete(history, i, i+1)
		}
		history = append(history, taskRecord{ID: id, Model: model, Status: status, Started: time.Now().UTC(),
			Class: hints.Class, Compaction: hints.Compaction})
	} else {
		i := slices.IndexFunc(history, func(task taskRecord) bool { return task.ID == id && task.Status == "Running" })
		if i == -1 {
			return errors.New("task record missing")
		}
		history[i].Status, history[i].Closed = status, time.Now().UTC()
	}
	return s.commit(s.keys, s.audit, history)
}

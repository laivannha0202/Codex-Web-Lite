package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SettingsVersion is the schema this build writes. An older file is migrated
// on read; a newer one is refused, so a downgrade cannot silently drop fields
// it does not understand.
const SettingsVersion = 6

// Settings is everything the product remembers between runs except secrets.
// No field here may hold a credential: an API key lives in the OS keystore
// (internal/secret) and the MCP token in its own 0600 file.
type Settings struct {
	Version     int          `json:"version"`
	Connections []Connection `json:"connections,omitempty"`
	Workspaces  []Workspace  `json:"workspaces,omitempty"`
	Provider    Provider     `json:"provider,omitempty"`
	Active      string       `json:"active_connection,omitempty"`
	Dashboard   Dashboard    `json:"dashboard,omitempty"`
	// SetupDone marks the first-run wizard as finished, so a reload does not
	// open it again. Only a saved connection sets it.
	SetupDone bool   `json:"setup_done,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// Provider is the loopback model provider Codex selects. Its reasoning source
// is the operator's ChatGPT Web conversation; its own bearer is in the OS
// keystore. It holds no credential of its own.
type Provider struct {
	Addr     string `json:"addr,omitempty"`      // loopback, default 127.0.0.1:8766
	TimeoutS int    `json:"timeout_s,omitempty"` // wait per turn, default 900 s
	// Harness serves the Full Harness broker (native tools for the Web
	// conversation) on the same loopback listener.
	Harness bool `json:"harness,omitempty"`
	// Backend and Version name what answers Codex turns and the release that is
	// installed for it. The manager refuses to run a backend it cannot verify
	// and rolls back to the previous release without asking a question; neither
	// is ever changed silently to another provider.
	Backend string `json:"backend,omitempty"`
	Version string `json:"version,omitempty"`
	// Policy is the one execution policy, and the only switch that decides what
	// a brokered tool may do: "read-only" refuses writes and commands, "manual"
	// asks once per side effect, "autonomous" runs them inside a trusted root.
	// There is no second pair of checkboxes to disagree with it.
	Policy string `json:"policy,omitempty"`
	// Roots are the directories the operator trusts. A Codex session whose
	// directory is not under one of them gets no tools at all.
	Roots []string `json:"roots,omitempty"`
	// Autostart is the operator's consent for a login item that starts the
	// runtime; the scheduled task (or Run value) is the consent record.
	Autostart bool `json:"autostart,omitempty"`
	// CodexGlobal records an installed global `codex` launcher, whose removal
	// needs the operator's consent — never a silent replacement.
	CodexGlobal bool `json:"codex_global,omitempty"`
}

// AllowWrite and AllowExec derive the broker's permission from the one policy,
// so the dashboard cannot show "read-only" while writes still run.
func (p Provider) AllowWrite() bool { return p.Policy == PolicyAutonomous || p.Policy == PolicyManual }

// AllowExec has the same source: a policy that allows a patch allows the
// build and test command that verifies it.
func (p Provider) AllowExec() bool { return p.Policy == PolicyAutonomous || p.Policy == PolicyManual }

// Execution policies.
const (
	PolicyReadOnly   = "read-only"
	PolicyManual     = "manual"
	PolicyAutonomous = "autonomous"
)

// DefaultProvider is the shipped provider configuration.
const DefaultProvider = "127.0.0.1:8766"

// ProviderAddr is the loopback listener the provider uses.
func (p Provider) ProviderAddr() string {
	if ValidLoopbackAddr(p.Addr) {
		return p.Addr
	}
	return DefaultProvider
}

// Connection is one saved tunnel saved by name, so the operator never retypes
// an id or a key.
type Connection struct {
	Name      string `json:"name"`
	TunnelID  string `json:"tunnel_id"`
	Workspace string `json:"workspace,omitempty"` // name in Settings.Workspaces
	Write     bool   `json:"allow_write,omitempty"`
	Exec      bool   `json:"allow_exec,omitempty"`
	Addr      string `json:"addr,omitempty"`        // MCP listener, loopback only
	Health    string `json:"health_addr,omitempty"` // tunnel-client health listener
}

// Workspace is one saved project directory.
type Workspace struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Dashboard is the local UI listener and its one-time bootstrap rules.
type Dashboard struct {
	Addr string `json:"addr,omitempty"` // default 127.0.0.1:8788
	// Exec lets the dashboard spawn the tunnel client for its self-test
	// (`doctor`). Off unless the operator opts in.
	Exec bool `json:"allow_client_exec,omitempty"`
}

// SettingsPath is the versioned configuration file.
func (p Paths) SettingsPath() string { return filepath.Join(p.Root, "settings.json") }

// DefaultSettings is what a fresh install starts from.
func DefaultSettings() Settings {
	return Settings{Version: SettingsVersion, Dashboard: Dashboard{Addr: DefaultDashboardAddr}}
}

// DefaultDashboardAddr is the loopback listener a fresh install uses.
const DefaultDashboardAddr = "127.0.0.1:8788"

// LoadSettings reads settings.json, migrating an older schema and an older
// state.json on the way. A missing file is a default, not an error.
func LoadSettings(p Paths) (Settings, error) {
	path := p.SettingsPath()
	if err := checkStateFile(path); err != nil {
		return Settings{}, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		st, err := migrateLegacy(p)
		if err != nil {
			return Settings{}, err
		}
		if err := SaveSettings(p, st); err != nil {
			return Settings{}, err
		}
		return st, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("config: read settings: %w", err)
	}
	var st Settings
	if err := json.Unmarshal(b, &st); err != nil {
		return Settings{}, fmt.Errorf("config: parse settings: %w", err)
	}
	if st.Version > SettingsVersion {
		return Settings{}, fmt.Errorf("config: settings version %d is newer than this build (%d); upgrade cwl", st.Version, SettingsVersion)
	}
	if st.Version < SettingsVersion {
		st = upgrade(st)
		if err := SaveSettings(p, st); err != nil {
			return Settings{}, err
		}
	}
	st.normalize()
	return st, nil
}

// SaveSettings writes settings.json atomically at 0600.
func SaveSettings(p Paths, st Settings) error {
	st.Version = SettingsVersion
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	st.normalize()
	if err := checkStateFile(p.SettingsPath()); err != nil {
		return err
	}
	return WriteAtomic(p.SettingsPath(), st)
}

// migrateLegacy converts the pre-2.0 state.json. Those files held provider
// tokens for the removed inference path; only names survive, and the old file
// is kept beside it as .v1.bak so nothing the operator wrote is destroyed.
func migrateLegacy(p Paths) (Settings, error) {
	st := DefaultSettings()
	_, err := os.Stat(p.State)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("config: inspect legacy state: %w", err)
	}
	if err := checkStateFile(p.State); err != nil {
		return st, err
	}
	if err := os.Rename(p.State, p.State+".v1.bak"); err != nil {
		return st, fmt.Errorf("config: archive legacy state: %w", err)
	}
	return st, nil
}

// upgrade lifts an older schema in place. v5 replaced the two harness
// checkboxes with the single execution policy; v6 names the reasoning source
// and drops the MCP Events opt-in. An install whose operator had already
// allowed writes and commands keeps that ability (it becomes manual approval,
// never autonomous), and a saved policy is carried across an upgrade unchanged
// — an upgrade must not silently reset what the operator chose.
func upgrade(st Settings) Settings {
	switch {
	case st.Version < 2:
		st.Connections = nil
		fallthrough
	case st.Version < 3:
		st.Provider = Provider{}
	}
	if st.Version < 4 {
		if st.Provider.Policy == "" {
			st.Provider.Policy = PolicyManual
		}
		if len(st.Provider.Roots) == 0 {
			for _, w := range st.Workspaces {
				if w.Path != "" {
					st.Provider.Roots = append(st.Provider.Roots, w.Path)
				}
			}
		}
	}
	if st.Provider.Policy == "" {
		st.Provider.Policy = PolicyReadOnly
	}
	// v6 makes the reasoning source explicit and drops the MCP Events opt-in.
	// Every install migrates to the one backend this build serves; a saved
	// backend name is kept so a renamed id is visible instead of overwritten.
	if st.Provider.Backend == "" {
		st.Provider.Backend = BackendWeb
	}
	st.Version = SettingsVersion
	return st
}

// normalize fills defaults and drops entries that could escape their meaning:
// a named item must be addressable and a workspace must be absolute.
func (st *Settings) normalize() {
	st.Provider.Addr = st.Provider.ProviderAddr()
	st.Provider.Backend = strings.TrimSpace(st.Provider.Backend)
	if !ValidBackendName(st.Provider.Backend) {
		st.Provider.Backend = BackendWeb
	}
	switch st.Provider.Policy {
	case PolicyAutonomous, PolicyManual:
	default:
		st.Provider.Policy = PolicyReadOnly
	}
	seen := map[string]bool{}
	roots := st.Provider.Roots[:0]
	for _, r := range st.Provider.Roots {
		if abs, err := filepath.Abs(strings.TrimSpace(r)); err == nil && abs != "" && !seen[abs] {
			seen[abs] = true
			roots = append(roots, abs)
		}
	}
	st.Provider.Roots = roots
	if st.Provider.TimeoutS < 30 || st.Provider.TimeoutS > 3600 {
		st.Provider.TimeoutS = 900
	}
	if !ValidLoopbackAddr(st.Dashboard.Addr) {
		st.Dashboard.Addr = DefaultDashboardAddr
	}
	names := map[string]bool{}
	conns := st.Connections[:0]
	for _, c := range st.Connections {
		c.Name = strings.TrimSpace(c.Name)
		c.TunnelID = strings.TrimSpace(c.TunnelID)
		c.Workspace = strings.TrimSpace(c.Workspace)
		if !ValidName(c.Name) || !ValidTunnelID(c.TunnelID) || names[c.Name] {
			continue
		}
		if !ValidLoopbackAddr(c.Addr) {
			c.Addr = "127.0.0.1:8765"
		}
		if !ValidLoopbackAddr(c.Health) {
			c.Health = "127.0.0.1:8790"
		}
		names[c.Name] = true
		conns = append(conns, c)
	}
	st.Connections = conns
	spaces := map[string]bool{}
	list := st.Workspaces[:0]
	for _, w := range st.Workspaces {
		w.Name = strings.TrimSpace(w.Name)
		w.Path = strings.TrimSpace(w.Path)
		if !ValidName(w.Name) || !filepath.IsAbs(w.Path) || spaces[w.Name] {
			continue
		}
		spaces[w.Name] = true
		list = append(list, w)
	}
	st.Workspaces = list
	if st.Active != "" && !names[st.Active] {
		st.Active = ""
	}
}

// BackendWeb is the shipped reasoning source: the operator's own ChatGPT Web
// conversation, reached through the labelled handoff. No build ships a second.
const BackendWeb = "chatgpt-web"

// ValidBackendName accepts a backend id this manager can address: a short
// lowercase name. Which ids exist is decided by internal/backend at run time.
func ValidBackendName(id string) bool { return ValidName(id) }

// Connection finds a saved connection by name.
func (st Settings) Connection(name string) (Connection, bool) {
	for _, c := range st.Connections {
		if c.Name == name {
			return c, true
		}
	}
	return Connection{}, false
}

// ValidTunnelID matches the official tunnel id grammar: `tunnel_` plus 32
// lowercase hex characters. Anything else is refused before a client starts.
func ValidTunnelID(id string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(id), "tunnel_")
	if !ok || len(rest) != 32 {
		return false
	}
	for _, r := range rest {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// ValidLoopbackAddr accepts the listener shapes the dashboard and the MCP
// server allow: host:port with a loopback host and a usable port.
func ValidLoopbackAddr(addr string) bool {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// WorkspaceByName finds a saved workspace by name.
func (st Settings) WorkspaceByName(name string) (Workspace, bool) {
	for _, w := range st.Workspaces {
		if w.Name == name {
			return w, true
		}
	}
	return Workspace{}, false
}

// Upsert replaces a saved item by name, appending it when it is new.
func (st *Settings) Upsert(c Connection) {
	for i := range st.Connections {
		if st.Connections[i].Name == c.Name {
			st.Connections[i] = c
			return
		}
	}
	st.Connections = append(st.Connections, c)
}

// UpsertWorkspace replaces a saved workspace by name.
func (st *Settings) UpsertWorkspace(w Workspace) {
	for i := range st.Workspaces {
		if st.Workspaces[i].Name == w.Name {
			st.Workspaces[i] = w
			return
		}
	}
	st.Workspaces = append(st.Workspaces, w)
}

// Remove deletes a saved connection; the active one stays set only if it was
// another entry.
func (st *Settings) Remove(name string) {
	out := st.Connections[:0]
	for _, c := range st.Connections {
		if c.Name != name {
			out = append(out, c)
		}
	}
	st.Connections = out
	if st.Active == name {
		st.Active = ""
	}
}

// RemoveWorkspace deletes a saved workspace that no connection refers to.
func (st *Settings) RemoveWorkspace(name string) {
	out := st.Workspaces[:0]
	for _, w := range st.Workspaces {
		if w.Name != name {
			out = append(out, w)
		}
	}
	st.Workspaces = out
	for i := range st.Connections {
		if st.Connections[i].Workspace == name {
			st.Connections[i].Workspace = ""
		}
	}
}

// Package config resolves per-user private paths and persists the minimal
// application state atomically.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// EnvDir overrides the private state directory; used by tests and portable installs.
const EnvDir = "CWL_HOME"

// Paths is the resolved private state layout. Nothing here lives inside the
// source workspace.
type Paths struct {
	Root     string
	Host     string // host.json: stable ext_agent_host_id
	State    string // state.json: active profile, selected mode, session index
	Profiles string // profiles/<id>.json: per-registration credentials
	Lock     string
}

// Resolve returns the private paths for this user, creating Root with 0700.
func Resolve() (Paths, error) {
	root := os.Getenv(EnvDir)
	if root == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return Paths{}, fmt.Errorf("config: locate user config dir: %w", err)
		}
		root = filepath.Join(dir, "cwl")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return Paths{}, fmt.Errorf("config: resolve %q: %w", root, err)
	}
	p := Paths{
		Root:     root,
		Host:     filepath.Join(root, "host.json"),
		State:    filepath.Join(root, "state.json"),
		Profiles: filepath.Join(root, "profiles"),
		Lock:     filepath.Join(root, "state.lock"),
	}
	if err := os.MkdirAll(p.Profiles, 0o700); err != nil {
		return Paths{}, fmt.Errorf("config: create %q: %w", p.Profiles, err)
	}
	if err := secureDir(p.Root); err != nil {
		return Paths{}, err
	}
	if err := CheckPrivateDir(p.Root); err != nil {
		return Paths{}, err
	}
	return p, nil
}

// Profile describes one saved ChatGPT client registration (one account).
type Profile struct {
	ID             string   `json:"id"` // local opaque label, stable across sign-ins
	Email          string   `json:"email,omitempty"`
	Subject        string   `json:"subject"`
	Issuer         string   `json:"issuer"`
	ClientID       string   `json:"client_id"` // issued oaiapp_…, never dynamic_agent_client
	HostID         string   `json:"ext_agent_host_id"`
	IDToken        string   `json:"id_token,omitempty"`
	AccessToken    string   `json:"access_token"`
	RefreshToken   string   `json:"refresh_token,omitempty"`
	TokenType      string   `json:"token_type,omitempty"`
	ExpiresIn      int      `json:"expires_in,omitempty"`
	Scopes         []string `json:"scopes,omitempty"`
	PlanType       string   `json:"plan_type,omitempty"`
	AccountID      string   `json:"chatgpt_account_id,omitempty"`
	AccessExpiry   int64    `json:"access_expires_at,omitempty"` // unix seconds
	SavedAt        string   `json:"saved_at"`
	LastRefreshed  string   `json:"last_refreshed,omitempty"`
	PlanUsageGrant string   `json:"plan_usage,omitempty"` // "granted" or "missing"
}

// HasPlanScope reports whether the account may use its ChatGPT plan.
func (p Profile) HasPlanScope() bool {
	for _, s := range p.Scopes {
		if s == "chatgpt.tokens.use.direct" {
			return true
		}
	}
	return false
}

// Session is one native thread owned by a saved profile.
type Session struct {
	LocalID    string `json:"local_id"`
	PID        int    `json:"pid,omitempty"`
	ThreadID   string `json:"thread_id"`
	ProfileID  string `json:"profile_id"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Cwd        string `json:"cwd"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	Status     string `json:"status"` // running | completed | failed | interrupted | unknown
	TurnID     string `json:"turn_id,omitempty"`
	TurnStatus string `json:"turn_status,omitempty"`
}

// Provider modes select the inference backend. There is no automatic fallback.
const (
	ModeChatGPTPlan = "chatgpt-plan"
	ModeOpenAIAPI   = "openai-api"
)

// State is the whole of persisted app state besides credentials.
type State struct {
	ActiveProfile string    `json:"active_profile,omitempty"`
	Mode          string    `json:"mode,omitempty"`
	Model         string    `json:"model,omitempty"`
	Sessions      []Session `json:"sessions,omitempty"`
}

// LoadState reads state.json; a missing file yields zero state.
func LoadState(p Paths) (State, error) {
	var st State
	b, err := os.ReadFile(p.State)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("config: read state: %w", err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("config: parse state: %w", err)
	}
	return st, nil
}

// SaveState writes state.json atomically (temp file + rename, 0600).
func SaveState(p Paths, st State) error {
	return WriteAtomic(p.State, st)
}

// WriteAtomic marshals v as indented JSON to path via a temp file and rename.
func WriteAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("config: marshal %s: %w", filepath.Base(path), err)
	}
	return WriteFileAtomic(path, b)
}

// WriteFileAtomic replaces path with data at 0600 permissions.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("config: create temp for %s: %w", filepath.Base(path), err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("config: write %s: %w", filepath.Base(path), err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("config: sync %s: %w", filepath.Base(path), err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: close %s: %w", filepath.Base(path), err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(name, 0o600); err != nil {
			return fmt.Errorf("config: chmod %s: %w", filepath.Base(path), err)
		}
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("config: replace %s: %w", filepath.Base(path), err)
	}
	return nil
}

// Lock takes a coarse cross-process lock around state mutations. The lock is a
// file created with O_EXCL; a lock older than stale is treated as abandoned.
func Lock(p Paths) (unlock func(), err error) {
	const stale = 2 * time.Minute
	deadline := time.Now().Add(5 * time.Second)
	for {
		f, err := os.OpenFile(p.Lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { os.Remove(p.Lock) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("config: lock %s: %w", p.Lock, err)
		}
		if fi, statErr := os.Stat(p.Lock); statErr == nil && time.Since(fi.ModTime()) > stale {
			os.Remove(p.Lock)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("config: state lock busy: %s", p.Lock)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ValidProfileID accepts only the labels this program generates. Rejecting
// separators, dots and anything else keeps a stored or typed id from escaping
// the private profiles directory.
func ValidProfileID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	if id[0] == '-' || id[0] == '_' {
		return false
	}
	return true
}

// ProfilePath is the credential file for one registration.
func (p Paths) ProfilePath(id string) string {
	if !ValidProfileID(id) {
		return ""
	}
	return filepath.Join(p.Profiles, id+".json")
}

// checkStateFile refuses to read or write through a link. A credential or state
// file that is a symlink or hard link could point anywhere, including outside
// the private tree.
func checkStateFile(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("config: inspect %s: %w", filepath.Base(path), err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("config: %s is a symlink; refusing to use it", filepath.Base(path))
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("config: %s is not a regular file", filepath.Base(path))
	}
	if n, ok := hardLinkCount(path); ok && n > 1 {
		return fmt.Errorf("config: %s has %d hard links; refusing to use it", filepath.Base(path), n)
	}
	return nil
}

// LoadProfile reads one saved registration.
func LoadProfile(p Paths, id string) (Profile, error) {
	var prof Profile
	path := p.ProfilePath(id)
	if path == "" {
		return prof, fmt.Errorf("config: invalid profile id %q", id)
	}
	if err := checkStateFile(path); err != nil {
		return prof, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return prof, fmt.Errorf("config: read profile %s: %w", id, err)
	}
	if err := json.Unmarshal(b, &prof); err != nil {
		return prof, fmt.Errorf("config: parse profile %s: %w", id, err)
	}
	return prof, nil
}

// SaveProfile writes one registration atomically at 0600.
func SaveProfile(p Paths, prof Profile) error {
	path := p.ProfilePath(prof.ID)
	if path == "" {
		return fmt.Errorf("config: invalid profile id %q", prof.ID)
	}
	if err := checkStateFile(path); err != nil {
		return err
	}
	return WriteAtomic(path, prof)
}

// ListProfiles returns every saved registration, newest first.
func ListProfiles(p Paths) ([]Profile, error) {
	entries, err := os.ReadDir(p.Profiles)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("config: list profiles: %w", err)
	}
	profiles := make([]Profile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		prof, err := LoadProfile(p, strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			continue
		}
		profiles = append(profiles, prof)
	}
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].SavedAt > profiles[j].SavedAt })
	return profiles, nil
}

// DeleteProfile removes only the named registration's credentials.
func DeleteProfile(p Paths, id string) error {
	path := p.ProfilePath(id)
	if path == "" {
		return fmt.Errorf("config: invalid profile id %q", id)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("config: delete profile %s: %w", id, err)
	}
	return nil
}

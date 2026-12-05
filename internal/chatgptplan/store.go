package chatgptplan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// Account is the non-secret metadata of one registration. Tokens never appear
// here, so this type is safe for status output and the dashboard.
type Account struct {
	Label        string    `json:"label"`
	Email        string    `json:"email,omitempty"`
	Subject      string    `json:"subject"`
	ClientID     string    `json:"client_id"`
	HostID       string    `json:"ext_agent_host_id"`
	PlanEnabled  bool      `json:"plan_enabled"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	SavedAt      time.Time `json:"saved_at"`
	DefaultModel string    `json:"default_model,omitempty"`
}

type accountState struct {
	Version  int       `json:"version"`
	HostID   string    `json:"ext_agent_host_id"`
	Active   string    `json:"active,omitempty"`
	Accounts []Account `json:"accounts"`
}

// Store keeps non-secret account metadata in the private state directory and
// the complete credential record in the operating system keystore. One record
// exists per registration; nothing is shared between accounts.
type Store struct {
	dir     string
	secrets *secret.Store
	// Refresh is the network operation; tests replace it. Production uses the
	// documented refresh grant with the saved issued client ID.
	Refresh func(context.Context, Profile) (Profile, error)
	mu      sync.Mutex
}

func (s *Store) refresh(ctx context.Context, p Profile) (Profile, error) {
	if s.Refresh != nil {
		return s.Refresh(ctx, p)
	}
	return Refresh(ctx, p)
}

// OpenStore opens (and creates) the plan directory inside CWL_HOME.
func OpenStore() (*Store, error) {
	paths, err := config.Resolve()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(paths.Root, "plan")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("plan: create %q: %w", dir, err)
	}
	if err := config.CheckPrivateDir(dir); err != nil {
		return nil, err
	}
	sec, err := secret.Open()
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir, secrets: sec}, nil
}

// OpenStoreAt is the test seam: a private directory and an already opened
// keystore.
func OpenStoreAt(dir string, sec *secret.Store) (*Store, error) {
	if dir == "" || sec == nil {
		return nil, errors.New("plan: store directory and keystore required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir, secrets: sec}, nil
}

// Dir is the private plan directory.
func (s *Store) Dir() string { return s.dir }

func (s *Store) statePath() string { return filepath.Join(s.dir, "accounts.json") }

func (s *Store) load() (accountState, error) {
	var st accountState
	b, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return accountState{Version: 1, Accounts: []Account{}}, nil
	}
	if err != nil {
		return st, fmt.Errorf("plan: read accounts: %w", err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, errors.New("plan: account metadata is not valid JSON")
	}
	if st.Version > 1 {
		return st, errors.New("plan: account metadata was written by a newer cwl")
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Accounts == nil {
		st.Accounts = []Account{}
	}
	return st, nil
}

func (s *Store) save(st accountState) error {
	st.Version = 1
	if st.Accounts == nil {
		st.Accounts = []Account{}
	}
	sort.Slice(st.Accounts, func(i, j int) bool { return st.Accounts[i].Label < st.Accounts[j].Label })
	return config.WriteAtomic(s.statePath(), st)
}

// lock serializes mutations and refresh across processes. The lock is inside
// the plan directory, so two cwl processes sharing CWL_HOME cannot rotate a
// refresh token twice.
func (s *Store) lock() (func(), error) {
	return config.Lock(config.Paths{Root: s.dir, Lock: filepath.Join(s.dir, "plan.lock")})
}

// HostID returns this host's stable opaque identifier, generating it once.
func (s *Store) HostID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return "", err
	}
	if st.HostID != "" {
		return st.HostID, nil
	}
	unlock, err := s.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	st, err = s.load()
	if err != nil {
		return "", err
	}
	if st.HostID != "" {
		return st.HostID, nil
	}
	id, err := NewHostID()
	if err != nil {
		return "", err
	}
	st.HostID = id
	if err := s.save(st); err != nil {
		return "", err
	}
	return id, nil
}

// Accounts lists saved registrations in stable label order.
func (s *Store) Accounts() ([]Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return nil, err
	}
	out := append([]Account(nil), st.Accounts...)
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out, nil
}

// Account finds one registration by label.
func (s *Store) Account(label string) (Account, bool, error) {
	accounts, err := s.Accounts()
	if err != nil {
		return Account{}, false, err
	}
	for _, a := range accounts {
		if a.Label == label {
			return a, true, nil
		}
	}
	return Account{}, false, nil
}

// Active returns the selected registration, or the only one when the selection
// is absent. No account is invented.
func (s *Store) Active() (Account, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return Account{}, false, err
	}
	if st.Active != "" {
		for _, a := range st.Accounts {
			if a.Label == st.Active {
				return a, true, nil
			}
		}
	}
	if len(st.Accounts) == 1 {
		return st.Accounts[0], true, nil
	}
	return Account{}, false, nil
}

// SetActive selects one saved account.
func (s *Store) SetActive(label string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	for _, a := range st.Accounts {
		if a.Label == label {
			st.Active = label
			return s.save(st)
		}
	}
	return fmt.Errorf("plan: no saved account %q", label)
}

// SetDefaultModel records the slug selected for one account.
func (s *Store) SetDefaultModel(label, slug string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	for i := range st.Accounts {
		if st.Accounts[i].Label == label {
			st.Accounts[i].DefaultModel = slug
			return s.save(st)
		}
	}
	return fmt.Errorf("plan: no saved account %q", label)
}

func secretName(label string) string { return "plan-account-" + label }

// ProxyToken returns this install's loopback bearer, generating it on first
// use. It is not an OpenAI credential and never leaves this machine.
func (s *Store) ProxyToken() (string, error) {
	unlock, err := s.lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	const name = "plan-provider-token"
	if v, err := s.secrets.Get(name); err == nil && len(v) >= 32 {
		return v, nil
	} else if err != nil && !errors.Is(err, secret.ErrNotFound) {
		return "", err
	}
	a, err := randomString()
	if err != nil {
		return "", err
	}
	b, err := randomString()
	if err != nil {
		return "", err
	}
	tok := a + b
	if err := s.secrets.Set(name, tok); err != nil {
		return "", fmt.Errorf("plan: store provider token: %w", err)
	}
	return tok, nil
}

// Save stores the complete protected record and its non-secret metadata. The
// credential is written first: a crash can leave metadata without a secret,
// which is reported as a missing credential, never as a usable account.
func (s *Store) Save(p Profile, label string) (Account, error) {
	if p.Registration.ClientID == "" || p.Registration.Subject == "" || p.Identity.Subject != p.Registration.Subject {
		return Account{}, errors.New("plan: verified registration required")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return Account{}, errors.New("plan: cannot encode protected account record")
	}
	unlock, err := s.lock()
	if err != nil {
		return Account{}, err
	}
	defer unlock()
	st, err := s.load()
	if err != nil {
		return Account{}, err
	}
	if label == "" {
		for _, a := range st.Accounts {
			if a.Subject == p.Registration.Subject && a.ClientID == p.Registration.ClientID {
				label = a.Label
				break
			}
		}
	}
	if label == "" {
		label = LabelFor(p.Identity.Email, p.Registration.ClientID, p.Registration.Subject)
	}
	if !config.ValidName(label) {
		return Account{}, errors.New("plan: invalid account label")
	}
	if err := s.secrets.Set(secretName(label), string(b)); err != nil {
		return Account{}, fmt.Errorf("plan: store protected account record: %w", err)
	}
	acct := Account{
		Label:       label,
		Email:       p.Identity.Email,
		Subject:     p.Registration.Subject,
		ClientID:    p.Registration.ClientID,
		HostID:      p.Registration.HostID,
		PlanEnabled: p.PlanEnabled(),
		ExpiresAt:   p.Grant.ExpiresAt,
		SavedAt:     time.Now().UTC(),
	}
	for i, a := range st.Accounts {
		if a.Label == label {
			acct.DefaultModel = a.DefaultModel
			acct.SavedAt = a.SavedAt
			if acct.SavedAt.IsZero() {
				acct.SavedAt = time.Now().UTC()
			}
			st.Accounts[i] = acct
			goto saved
		}
	}
	st.Accounts = append(st.Accounts, acct)
saved:
	if st.Active == "" {
		st.Active = label
	}
	if err := s.save(st); err != nil {
		return Account{}, err
	}
	return acct, nil
}

// Profile decrypts one complete registration record.
func (s *Store) Profile(label string) (Profile, error) {
	if !config.ValidName(label) {
		return Profile{}, errors.New("plan: invalid account label")
	}
	raw, err := s.secrets.Get(secretName(label))
	if err != nil {
		return Profile{}, err
	}
	var p Profile
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return Profile{}, errors.New("plan: protected account record is unreadable")
	}
	if p.Registration.Subject != p.Identity.Subject || p.Registration.ClientID == "" {
		return Profile{}, errors.New("plan: protected account record is inconsistent")
	}
	return p, nil
}

// EnsureGrant returns a profile whose access token is usable for at least the
// next two minutes, refreshing under the cross-process lock when needed. A
// refresh result is saved atomically before it is returned.
func (s *Store) EnsureGrant(ctx context.Context, label string) (Profile, error) {
	p, err := s.Profile(label)
	if err != nil {
		return Profile{}, err
	}
	if !p.PlanEnabled() {
		return p, planNotAuthorized(label)
	}
	if time.Until(p.Grant.ExpiresAt) > 2*time.Minute {
		if err := p.Grant.Check(); err != nil {
			return p, err
		}
		return p, nil
	}
	unlock, err := s.lock()
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	p, err = s.Profile(label)
	if err != nil {
		return Profile{}, err
	}
	if time.Until(p.Grant.ExpiresAt) > 2*time.Minute {
		if err := p.Grant.Check(); err != nil {
			return p, err
		}
		return p, nil
	}
	next, err := s.refresh(ctx, p)
	if err != nil {
		return p, err
	}
	if err := s.saveProfileLocked(next, label); err != nil {
		return Profile{}, err
	}
	// A refresh may return a narrower scope. Persist that fact, but never hand
	// out a grant that no longer authorizes plan inference.
	if !next.PlanEnabled() {
		return next, planNotAuthorized(label)
	}
	return next, nil
}

// planNotAuthorized is the fail-closed error for a sign-in without the direct
// plan scope.
func planNotAuthorized(label string) error {
	return errors.New("ChatGPT plan usage is not authorized for this account; run: cwl plan login --account " + label)
}

// refreshRejectedGrant refreshes the refused token even before its expiry.
// Another request may already have rotated it while waiting for the lock.
func (s *Store) refreshRejectedGrant(ctx context.Context, label, rejectedToken string) (Profile, error) {
	unlock, err := s.lock()
	if err != nil {
		return Profile{}, err
	}
	defer unlock()
	p, err := s.Profile(label)
	if err != nil {
		return Profile{}, err
	}
	if p.Grant.AccessToken != rejectedToken {
		return p, p.Grant.Check()
	}
	if p.RefreshToken == "" {
		return Profile{}, errors.New("no refresh token is saved for this account")
	}
	next, err := s.refresh(ctx, p)
	if err != nil {
		return Profile{}, err
	}
	if err := s.saveProfileLocked(next, label); err != nil {
		return Profile{}, err
	}
	if !next.PlanEnabled() {
		return next, planNotAuthorized(label)
	}
	return next, nil
}

// saveProfileLocked writes the credential and metadata while the caller holds
// the plan lock.
func (s *Store) saveProfileLocked(p Profile, label string) error {
	b, err := json.Marshal(p)
	if err != nil {
		return errors.New("plan: cannot encode protected account record")
	}
	if err := s.secrets.Set(secretName(label), string(b)); err != nil {
		return fmt.Errorf("plan: replace protected account record: %w", err)
	}
	st, err := s.load()
	if err != nil {
		return err
	}
	for i := range st.Accounts {
		if st.Accounts[i].Label == label {
			st.Accounts[i].PlanEnabled = p.PlanEnabled()
			st.Accounts[i].ExpiresAt = p.Grant.ExpiresAt
			st.Accounts[i].SavedAt = time.Now().UTC()
			return s.save(st)
		}
	}
	return fmt.Errorf("plan: no metadata for account %q", label)
}

// Remove deletes the local credential record and metadata. Callers attempt
// remote revocation first; a failed revocation does not keep stale tokens.
func (s *Store) Remove(label string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	if err := s.secrets.Delete(secretName(label)); err != nil {
		return err
	}
	out := st.Accounts[:0]
	for _, a := range st.Accounts {
		if a.Label != label {
			out = append(out, a)
		}
	}
	st.Accounts = out
	if st.Active == label {
		st.Active = ""
	}
	return s.save(st)
}

// LabelFor derives a stable, readable, filename-safe label from e-mail and the
// registration identity. Two registrations for one e-mail still differ.
func LabelFor(email, clientID, subject string) string {
	base := "account"
	if local, _, ok := strings.Cut(strings.TrimSpace(email), "@"); ok {
		base = sanitizeLabel(local)
	}
	if base == "" {
		base = "account"
	}
	if len(base) > 24 {
		base = base[:24]
	}
	sum := sha256.Sum256([]byte(clientID + "\x00" + subject))
	return base + "-" + hex.EncodeToString(sum[:4])
}

func sanitizeLabel(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

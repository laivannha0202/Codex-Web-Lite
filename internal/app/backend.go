package app

import (
	"context"
	"fmt"

	"github.com/laivannha0202/codex-web-lite/internal/backend"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// Registry is every reasoning source this build can address. There is exactly
// one, deliberately: the operator's own ChatGPT Web conversation answering a
// turn through the labelled handoff. Adding a second means adding a capability
// check here, not a fallback somewhere else.
func (m *Manager) Registry() *backend.Registry {
	addr := m.ProviderAddr()
	return backend.New(backend.Backend{
		ID:     config.BackendWeb,
		Title:  "ChatGPT Web handoff",
		Manual: true,
		Verify: func() []backend.Capability {
			caps := []backend.Capability{
				{Name: "codex", Holds: true, Why: codexFact()},
				{Name: "loopback", Holds: true, Why: "127.0.0.1 bearer endpoint, no public interface"},
			}
			if providerUp(context.Background(), addr) {
				caps[1].Why += " (already answering on " + addr + ")"
			} else if addrBusy(addr) {
				caps[1].Holds = false
				caps[1].Why = "another process holds " + addr + " and does not answer its health route"
			}
			return caps
		},
	})
}

// codexFact reports the Codex binary this install would drive, or the reason
// there is none. It never starts Codex.
func codexFact() string {
	info := integration.Discover(integration.Home())
	switch {
	case info.Bin == "":
		return "no Codex binary found; install Codex or set " + integration.EnvBin
	case !info.Installed:
		return "Codex found at " + info.Bin + "; the cwl profile is not installed (run cwl install)"
	default:
		return "Codex " + firstNonEmpty(info.Version, "found") + " with the cwl profile"
	}
}

func firstNonEmpty(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// Models is the model catalog the manager serves: one row per backend slug, so
// Codex's picker offers only what this manager can answer and never a native
// OpenAI model that would leave cwl out of the path.
func (m *Manager) Models(ctx context.Context) localapi.Catalog {
	return localapi.WebCatalog()
}

// BackendState is one line of the manager's own report: which backend is
// configured, whether it verified, and the reason when it did not.
type BackendState struct {
	ID      string `json:"id"`
	Ready   bool   `json:"ready"`
	Verdict string `json:"verdict,omitempty"`
}

// BackendState reports the configured backend for the CLI and dashboard.
func (m *Manager) BackendState() BackendState {
	rep := m.Backend()
	st := BackendState{ID: rep.ID, Ready: rep.Ready}
	if err := rep.Check(); err != nil {
		st.Verdict = err.Error()
	}
	return st
}

// Backend is the configured backend and its verification, for the dashboard and
// the CLI. An id this build does not serve is reported, never replaced.
func (m *Manager) Backend() backend.Report {
	id := m.SettingsQuiet().Provider.Backend
	reg := m.Registry()
	rep, err := reg.Verify(id)
	if err != nil {
		return backend.Report{ID: id, Capabilities: []backend.Capability{{
			Name: "registered", Holds: false, Why: err.Error(),
		}}}
	}
	return rep
}

// Backends lists every backend and its measured state.
func (m *Manager) Backends() []backend.Report {
	reg := m.Registry()
	var out []backend.Report
	for _, b := range reg.All() {
		if rep, err := reg.Verify(b.ID); err == nil {
			out = append(out, rep)
		}
	}
	return out
}

// requireBackend refuses to serve a turn when the configured backend cannot be
// verified. The error names the capability that failed, so the fix is in the
// message instead of in a silent substitute provider.
func (m *Manager) requireBackend() error {
	rep := m.Backend()
	if err := rep.Check(); err != nil {
		return fmt.Errorf("backend: %w", err)
	}
	return nil
}

// SetBackend saves the operator's explicit choice. An id this build does not
// serve is refused before it is written, so settings cannot name a provider the
// manager would silently ignore.
func (m *Manager) SetBackend(id string) error {
	if _, err := m.Registry().Verify(id); err != nil {
		return err
	}
	st := m.SettingsQuiet()
	st.Provider.Backend = id
	return config.SaveSettings(m.paths, st)
}

// ProviderModel names what the provider serves, for /v1/models and the CLI.
func (m *Manager) ProviderModel() string { return localapi.BackendName }

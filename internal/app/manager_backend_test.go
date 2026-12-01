package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

func TestRegistryRefusesAnUnknownBackend(t *testing.T) {
	m, _ := newTestManager(t, "")
	if _, ok := m.Registry().Get("openai-api"); ok {
		t.Fatal("an id this build does not serve was accepted")
	}
	if err := m.SetBackend("openai-api"); err == nil {
		t.Fatal("SetBackend saved a backend the manager cannot serve")
	}
	if got := m.SettingsQuiet().Provider.Backend; got != config.BackendWeb {
		t.Fatalf("backend = %q after a refused set, want %q untouched", got, config.BackendWeb)
	}
}

func TestRegistryReportsAFailedCapability(t *testing.T) {
	m, _ := newTestManager(t, "")
	st := m.SettingsQuiet()
	st.Provider.Roots = nil
	if err := config.SaveSettings(m.Paths(), st); err != nil {
		t.Fatal(err)
	}
	rep, err := m.Registry().Verify(config.BackendWeb)
	if err != nil {
		t.Fatal(err)
	}
	if rep.ID != config.BackendWeb || len(rep.Capabilities) == 0 {
		t.Fatalf("report = %+v, want the named backend with measured capabilities", rep)
	}
	// Every capability must carry a reason: a "false" with no explanation is
	// what makes an operator unable to fix the install.
	for _, c := range rep.Capabilities {
		if strings.TrimSpace(c.Why) == "" {
			t.Fatalf("capability %q has no reason", c.Name)
		}
	}
	if err := rep.Check(); err != nil {
		if !strings.Contains(err.Error(), "loopback") && !strings.Contains(err.Error(), "codex") {
			t.Fatalf("refusal names no capability: %v", err)
		}
	}
}

func TestStartProviderRefusesAnUnverifiableBackend(t *testing.T) {
	m, _ := newTestManager(t, "")
	// A backend id this build does not serve must stop the provider before any
	// listener is opened, so Codex is never pointed at an unmeasured source.
	st := m.SettingsQuiet()
	st.Provider.Backend = "openai-api"
	if err := config.SaveSettings(m.Paths(), st); err != nil {
		t.Fatal(err)
	}
	if err := m.StartProvider(context.Background()); err == nil {
		t.Fatal("the provider started for an unserved backend")
	}
}

func TestRunStopsWhenTheBackendCannotBeVerified(t *testing.T) {
	m, _ := newTestManager(t, "")
	st := m.SettingsQuiet()
	st.Provider.Backend = "openai-api"
	if err := config.SaveSettings(m.Paths(), st); err != nil {
		t.Fatal(err)
	}
	err := m.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "backend") {
		t.Fatalf("Run = %v, want a backend refusal", err)
	}
}

func TestVersionStoreActivatesAndRollsBack(t *testing.T) {
	m, _ := newTestManager(t, "")
	prev := checkRelease
	checkRelease = func(string) error { return nil }
	t.Cleanup(func() { checkRelease = prev })

	for _, v := range []string{"1.0.0", "1.1.0"} {
		if err := m.InstallRelease(v); err != nil {
			t.Fatalf("install %s: %v", v, err)
		}
		if err := m.activate(v); err != nil {
			t.Fatalf("activate %s: %v", v, err)
		}
	}
	list := m.ReleaseList()
	if len(list.Releases) != 2 || list.Current != "1.1.0" || list.Previous != "1.0.0" {
		t.Fatalf("store = %+v, want 1.1.0 current and 1.0.0 as rollback target", list)
	}
	if got, err := m.Rollback(); err != nil || got != "1.0.0" {
		t.Fatalf("rollback = %q, %v", got, err)
	}
	if got := m.ReleaseList().Current; got != "1.0.0" {
		t.Fatalf("current after rollback = %q", got)
	}
}

func TestCollectKeepsCurrentAndPrevious(t *testing.T) {
	m, _ := newTestManager(t, "")
	prev := checkRelease
	checkRelease = func(string) error { return nil }
	t.Cleanup(func() { checkRelease = prev })
	for _, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		if err := m.InstallRelease(v); err != nil {
			t.Fatal(err)
		}
		if err := m.activate(v); err != nil {
			t.Fatal(err)
		}
	}
	if removed := m.Collect(); len(removed) != 1 || removed[0] != "ver-1.0.0" {
		t.Fatalf("collect removed %v, want only the release older than the rollback target", removed)
	}
	var kept []string
	for _, r := range m.ReleaseList().Releases {
		kept = append(kept, r.Version)
	}
	if len(kept) != 2 || kept[0] != "1.2.0" || kept[1] != "1.1.0" {
		t.Fatalf("kept %v, want the current and one rollback target", kept)
	}
}

func TestInstallAndVerifyLeavesCurrentOnAFailedCandidate(t *testing.T) {
	m, _ := newTestManager(t, "")
	prev := checkRelease
	checkRelease = func(string) error { return nil }
	t.Cleanup(func() { checkRelease = prev })
	if err := m.InstallAndVerify("1.0.0"); err != nil {
		t.Fatal(err)
	}
	checkRelease = func(string) error { return os.ErrInvalid }
	err := m.InstallAndVerify("1.1.0")
	if err == nil || !strings.Contains(err.Error(), "1.0.0 is still current") {
		t.Fatalf("InstallAndVerify = %v, want the broken release refused by name", err)
	}
	if got := m.ReleaseList().Current; got != "1.0.0" {
		t.Fatalf("current = %q after a failed candidate", got)
	}
}

func TestReconcileRestoresTheRunningCopy(t *testing.T) {
	m, _ := newTestManager(t, "")
	prev := checkRelease
	checkRelease = func(string) error { return nil }
	t.Cleanup(func() { checkRelease = prev })
	if err := m.InstallRelease("1.0.0"); err != nil {
		t.Fatal(err)
	}
	got, err := m.Reconcile("2.0.0")
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if got != "1.0.0" {
		t.Fatalf("reconcile = %q, want the stored release adopted, not a new one", got)
	}
	if _, err := os.Stat(filepath.Join(m.releaseDir("1.0.0"), exeName())); err != nil {
		t.Fatalf("release binary missing after reconcile: %v", err)
	}
}

package chatgptplan

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	t.Setenv(config.EnvDir, t.TempDir())
	sec, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	st, err := OpenStoreAt(filepath.Join(t.TempDir(), "plan"), sec)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func profileFor(email string, exp time.Time) Profile {
	return Profile{
		Registration: Registration{HostID: "urn:uuid:host", ClientID: "oaiapp_test", Subject: "subject-1"},
		Identity:     Identity{Subject: "subject-1", Email: email},
		Grant:        Grant{AccessToken: "access-1", Scope: DirectScope, ExpiresAt: exp},
		IDToken:      "id-token-1",
		RefreshToken: "refresh-1",
	}
}

func TestStoreSaveListAndProfile(t *testing.T) {
	st := testStore(t)
	acct, err := st.Save(profileFor("user@example.com", time.Now().Add(time.Hour)), "")
	if err != nil {
		t.Fatal(err)
	}
	if acct.Label != LabelFor("user@example.com", "oaiapp_test", "subject-1") || !acct.PlanEnabled {
		t.Fatalf("bad account %+v", acct)
	}
	accounts, err := st.Accounts()
	if err != nil || len(accounts) != 1 || accounts[0].Email != "user@example.com" {
		t.Fatalf("list: %+v %v", accounts, err)
	}
	active, ok, err := st.Active()
	if err != nil || !ok || active.Label != acct.Label {
		t.Fatalf("active: %+v %v %v", active, ok, err)
	}
	p, err := st.Profile(acct.Label)
	if err != nil || p.Grant.AccessToken != "access-1" || p.RefreshToken != "refresh-1" || p.IDToken != "id-token-1" {
		t.Fatalf("profile round trip: %+v %v", p, err)
	}
	// Saving the same registration again keeps its label and default model.
	if err := st.SetDefaultModel(acct.Label, "model-a"); err != nil {
		t.Fatal(err)
	}
	again, err := st.Save(profileFor("user@example.com", time.Now().Add(2*time.Hour)), "")
	if err != nil || again.Label != acct.Label || again.DefaultModel != "model-a" {
		t.Fatalf("re-save: %+v %v", again, err)
	}
}

func TestStoreSeparatesAccountsWithSameEmail(t *testing.T) {
	st := testStore(t)
	a := profileFor("same@example.com", time.Now().Add(time.Hour))
	a.Registration.ClientID, a.Registration.Subject, a.Identity.Subject = "oaiapp_a", "subject-a", "subject-a"
	b := profileFor("same@example.com", time.Now().Add(time.Hour))
	b.Registration.ClientID, b.Registration.Subject, b.Identity.Subject = "oaiapp_b", "subject-b", "subject-b"
	aa, err := st.Save(a, "")
	if err != nil {
		t.Fatal(err)
	}
	bb, err := st.Save(b, "")
	if err != nil {
		t.Fatal(err)
	}
	if aa.Label == bb.Label {
		t.Fatal("two registrations collapsed into one label")
	}
	accounts, _ := st.Accounts()
	if len(accounts) != 2 {
		t.Fatalf("got %d accounts", len(accounts))
	}
}

func TestEnsureGrantRefreshesBeforeExpiry(t *testing.T) {
	st := testStore(t)
	acct, err := st.Save(profileFor("user@example.com", time.Now().Add(30*time.Second)), "")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	st.Refresh = func(_ context.Context, old Profile) (Profile, error) {
		calls++
		old.Grant = Grant{AccessToken: "access-2", Scope: DirectScope, ExpiresAt: time.Now().Add(time.Hour)}
		old.RefreshToken = "refresh-2"
		return old, nil
	}
	p, err := st.EnsureGrant(context.Background(), acct.Label)
	if err != nil || p.Grant.AccessToken != "access-2" || calls != 1 {
		t.Fatalf("refresh: %+v %v calls=%d", p, err, calls)
	}
	saved, err := st.Profile(acct.Label)
	if err != nil || saved.RefreshToken != "refresh-2" {
		t.Fatalf("refreshed record not saved: %+v %v", saved, err)
	}
	if _, err := st.EnsureGrant(context.Background(), acct.Label); err != nil || calls != 1 {
		t.Fatalf("fresh grant refreshed again: %v calls=%d", err, calls)
	}
}

func TestEnsureGrantRefreshIsSerialized(t *testing.T) {
	t.Setenv(config.EnvDir, t.TempDir())
	sec, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "plan")
	one, err := OpenStoreAt(dir, sec)
	if err != nil {
		t.Fatal(err)
	}
	two, err := OpenStoreAt(dir, sec)
	if err != nil {
		t.Fatal(err)
	}
	acct, err := one.Save(profileFor("user@example.com", time.Now().Add(30*time.Second)), "")
	if err != nil {
		t.Fatal(err)
	}
	var calls, active, overlaps atomic.Int32
	refresh := func(_ context.Context, old Profile) (Profile, error) {
		calls.Add(1)
		if active.Add(1) != 1 {
			overlaps.Add(1)
		}
		time.Sleep(100 * time.Millisecond)
		active.Add(-1)
		old.Grant = Grant{AccessToken: "access-2", Scope: DirectScope, ExpiresAt: time.Now().Add(time.Hour)}
		old.RefreshToken = "refresh-2"
		return old, nil
	}
	one.Refresh, two.Refresh = refresh, refresh
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, st := range []*Store{one, two} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = st.EnsureGrant(context.Background(), acct.Label)
		}()
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent refresh: %v", err)
		}
	}
	if calls.Load() != 1 || overlaps.Load() != 0 {
		t.Fatalf("refresh was not serialized: calls=%d overlaps=%d", calls.Load(), overlaps.Load())
	}
	saved, err := one.Profile(acct.Label)
	if err != nil || saved.RefreshToken != "refresh-2" {
		t.Fatalf("rotated record not saved: %+v %v", saved, err)
	}
}

func TestEnsureGrantRefusesDowngradedRefresh(t *testing.T) {
	st := testStore(t)
	acct, err := st.Save(profileFor("user@example.com", time.Now().Add(30*time.Second)), "")
	if err != nil {
		t.Fatal(err)
	}
	st.Refresh = func(_ context.Context, old Profile) (Profile, error) {
		old.Grant = Grant{AccessToken: "access-2", Scope: "openid email", ExpiresAt: time.Now().Add(time.Hour)}
		return old, nil
	}
	if _, err := st.EnsureGrant(context.Background(), acct.Label); err == nil {
		t.Fatal("refresh that dropped the plan scope was served")
	}
	saved, err := st.Profile(acct.Label)
	if err != nil || saved.PlanEnabled() {
		t.Fatalf("downgraded grant not recorded: %+v %v", saved, err)
	}
	meta, ok, err := st.Account(acct.Label)
	if err != nil || !ok || meta.PlanEnabled {
		t.Fatalf("metadata still claimed plan access: %+v %v", meta, err)
	}
}

func TestEnsureGrantRefusesDisabledPlan(t *testing.T) {
	st := testStore(t)
	p := profileFor("user@example.com", time.Now().Add(time.Hour))
	p.Grant.Scope = "openid email"
	acct, err := st.Save(p, "")
	if err != nil {
		t.Fatal(err)
	}
	if acct.PlanEnabled {
		t.Fatal("metadata claimed plan access without the scope")
	}
	if _, err := st.EnsureGrant(context.Background(), acct.Label); err == nil {
		t.Fatal("disabled plan served a grant")
	}
}

func TestHostIDStable(t *testing.T) {
	st := testStore(t)
	a, err := st.HostID()
	if err != nil || len(a) < 10 {
		t.Fatalf("%q %v", a, err)
	}
	b, err := st.HostID()
	if err != nil || b != a {
		t.Fatalf("host ID changed: %q %q %v", a, b, err)
	}
}

func TestRemoveDeletesCredentialAndMetadata(t *testing.T) {
	st := testStore(t)
	acct, err := st.Save(profileFor("user@example.com", time.Now().Add(time.Hour)), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Remove(acct.Label); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Profile(acct.Label); err == nil {
		t.Fatal("credential survived removal")
	}
	accounts, _ := st.Accounts()
	if len(accounts) != 0 {
		t.Fatal("metadata survived removal")
	}
}

func TestProxyTokenStableAndLongEnough(t *testing.T) {
	st := testStore(t)
	a, err := st.ProxyToken()
	if err != nil || len(a) < 32 {
		t.Fatalf("%q %v", a, err)
	}
	b, _ := st.ProxyToken()
	if a != b {
		t.Fatal("proxy token rotated without an explicit request")
	}
}

func TestLabelForSanitizes(t *testing.T) {
	for _, tc := range []struct{ email, wantPrefix string }{
		{"Alice.Smith+tag@example.com", "alice-smith-tag"},
		{"@example.com", "account"},
		{"../../etc/passwd", "account"},
	} {
		got := LabelFor(tc.email, "oaiapp_x", "subject")
		if len(got) > 40 || got[len(got)-9] != '-' {
			t.Fatalf("bad label %q", got)
		}
		if tc.wantPrefix != "" && got[:min(len(tc.wantPrefix), len(got))] != tc.wantPrefix[:min(len(tc.wantPrefix), len(got))] {
			t.Fatalf("label %q does not start with %q", got, tc.wantPrefix)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/secret"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
)

// TestTunnelKeyVaultRoundTrip proves the runtime key is stored in the OS
// keystore, picked up without an environment variable, and never echoed.
func TestTunnelKeyVaultRoundTrip(t *testing.T) {
	isolate(t)
	t.Setenv(tunnel.EnvAPIKey, "")
	const key = "sk-test-tunnel-key-value"

	var out, errb bytes.Buffer
	code := Run(context.Background(), Env{
		Stdout: &out,
		Stderr: &errb,
		Stdin:  strings.NewReader(key + "\r\n"),
	}, []string{"tunnel", "key", "set"})
	if code != 0 {
		t.Fatalf("key set exit %d: %s", code, errb.String())
	}
	if strings.Contains(out.String()+errb.String(), key) {
		t.Fatal("key set printed the secret")
	}

	st, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := st.Get(tunnel.VaultKey)
	if err != nil || saved != key {
		t.Fatalf("saved key = %q, %v", saved, err)
	}

	got, source, err := tunnelAPIKey()
	if err != nil || got != key || !strings.Contains(source, "OS keystore") {
		t.Fatalf("resolved key source = %q, %v", source, err)
	}

	out.Reset()
	errb.Reset()
	code = Run(context.Background(), Env{Stdout: &out, Stderr: &errb}, []string{"tunnel", "key", "status"})
	if code != 0 || !strings.Contains(out.String(), "OS keystore") {
		t.Fatalf("status exit %d: %q %q", code, out.String(), errb.String())
	}
	if strings.Contains(out.String()+errb.String(), key) {
		t.Fatal("status printed the secret")
	}

	out.Reset()
	errb.Reset()
	code = Run(context.Background(), Env{Stdout: &out, Stderr: &errb}, []string{"doctor", "--root", t.TempDir()})
	if code != 0 || !strings.Contains(out.String(), "pass runtime api key") {
		t.Fatalf("doctor did not see the saved key: exit %d\n%s%s", code, out.String(), errb.String())
	}

	out.Reset()
	errb.Reset()
	code = Run(context.Background(), Env{Stdout: &out, Stderr: &errb}, []string{"tunnel", "key", "forget"})
	if code != 0 {
		t.Fatalf("forget exit %d: %s", code, errb.String())
	}
	if _, err := st.Get(tunnel.VaultKey); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("key still readable after forget: %v", err)
	}
}

// TestTunnelKeyEnvironmentWins keeps an explicitly exported key authoritative;
// the vault is a fallback, not an override.
func TestTunnelKeyEnvironmentWins(t *testing.T) {
	isolate(t)
	t.Setenv(tunnel.EnvAPIKey, "from-environment")
	key, source, err := tunnelAPIKey()
	if err != nil || key != "from-environment" || source != "environment" {
		t.Fatalf("key = %q, source = %q, err = %v", key, source, err)
	}
}

func TestReadTunnelKeyRejectsBadInput(t *testing.T) {
	for name, in := range map[string]string{
		"empty":     " \r\n\t",
		"two lines": "one\ntwo",
		"too big":   strings.Repeat("a", 16<<10+1),
	} {
		if _, err := readTunnelKey(strings.NewReader(in)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

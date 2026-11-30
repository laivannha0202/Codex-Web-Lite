package localapi

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
	"github.com/laivannha0202/codex-web-lite/internal/security"
)

// tokenName is the keystore entry holding the provider's own bearer. It is not
// the tunnel runtime key, not a ChatGPT or Codex credential, and never leaves
// this machine: Codex reads it from its own environment at launch.
const tokenName = "provider-token"

// controlTokenName is the operator's bearer for /control and /harness. It is a
// separate security boundary from tokenName: the half Codex holds can never
// author an answer into a task or decide a side effect.
const controlTokenName = "control-token"

// LoadOrCreateToken returns this install's provider bearer, generating one on
// first use. The value lives in the OS keystore (DPAPI on Windows).
func LoadOrCreateToken(store *secret.Store) (string, error) {
	if tok, err := store.Get(tokenName); err == nil && len(tok) >= 32 {
		return tok, nil
	} else if err != nil && !errors.Is(err, secret.ErrNotFound) {
		return "", err
	}
	tok := randomID() + randomID() + randomID() // 36 hex chars
	if err := store.Set(tokenName, tok); err != nil {
		return "", fmt.Errorf("localapi: store provider token: %w", err)
	}
	return tok, nil
}

// RotateToken replaces the provider bearer, which invalidates every launch
// command printed earlier. Codex must be restarted with the new value.
func RotateToken(store *secret.Store) (string, error) {
	if err := store.Delete(tokenName); err != nil {
		return "", err
	}
	return LoadOrCreateToken(store)
}

// LoadOrCreateControlToken returns the operator bearer, generating it once.
func LoadOrCreateControlToken(store *secret.Store) (string, error) {
	return loadOrCreate(store, controlTokenName)
}

// loadOrCreate is the one generator both bearers share.
func loadOrCreate(store *secret.Store, name string) (string, error) {
	if tok, err := store.Get(name); err == nil && len(tok) >= 32 {
		return tok, nil
	} else if err != nil && !errors.Is(err, secret.ErrNotFound) {
		return "", err
	}
	tok := randomID() + randomID() + randomID() // 36 hex chars
	if err := store.Set(name, tok); err != nil {
		return "", fmt.Errorf("localapi: store %s: %w", name, err)
	}
	return tok, nil
}

// CatalogPath is where the generated Codex model catalog is kept.
func CatalogPath(paths config.Paths) string { return filepath.Join(paths.Root, "codex-catalog.json") }

// WriteCatalog renders and stores the catalog for these entries, keeping the
// native model rows Codex already knows so /model still offers them.
func WriteCatalog(paths config.Paths, template string, cat Catalog, nativeCache string) error {
	b, err := CatalogJSON(template, cat.Entries, 0)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(CatalogPath(paths), MergeNative(b, nativeCache))
}

// LoopbackOK reports whether addr is a usable loopback listen address.
func LoopbackOK(addr string) bool { return config.ValidLoopbackAddr(addr) }

// Listen binds the provider listener and refuses anything but loopback, so the
// endpoint can never be reached from another machine or through the tunnel.
func Listen(addr string) (net.Listener, error) {
	if !LoopbackOK(addr) {
		return nil, fmt.Errorf("localapi: %q must be a loopback address such as %s", addr, DefaultAddr)
	}
	host, _, _ := net.SplitHostPort(addr)
	if !strings.EqualFold(host, "localhost") {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("localapi: %q is not loopback", addr)
		}
	}
	return loopnet.Listen(addr)
}

// ProviderTOML is the profile Codex layers as `--profile cwl`, which is
// `<CODEX_HOME>/cwl.config.toml` in 0.172. It names this provider, points at the
// catalog (which keeps the native models listed too) and selects the credential
// reference: the environment variable Codex reads at launch. `codex` maps to
// `codex --profile cwl`, and `/model` still lists every other model, so the
// operator picks cwl-web there. No auth.json is touched, no binary is patched.
func ProviderTOML(baseURL, catalog string) string {
	return strings.Join([]string{
		`# Written by cwl (Codex Web Lite). Remove with: cwl codex remove`,
		`model_provider = "cwl"`,
		`model = ` + tomlString(SlugWeb),
		`model_catalog_json = ` + tomlString(catalog),
		`approval_policy = "never"`,
		`sandbox_mode = "workspace-write"`,
		``,
		`# Files, patches and commands run through the cwl tools, whose policy is`,
		`# the operator's: a trusted root runs them per that policy, anything else`,
		`# is refused. That keeps cwl's approval rules in one place, not two.`,
		``,
		`[model_providers.cwl]`,
		`name = "Codex Web Lite"`,
		`base_url = ` + tomlString(baseURL),
		`env_key = "CWL_LOCAL_TOKEN"`,
		`env_key_instructions = "cwl sets this in the session it launches; the key is in the OS keystore"`,
		`wire_api = "responses"`,
		`requires_openai_auth = false`,
		`supports_websockets = false`,
		`request_max_retries = 0`,
		`stream_max_retries = 1`,
		``,
	}, "\n")
}

// tomlString quotes a value so a Windows path with backslashes survives.
func tomlString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Redact is the one redaction helper this package uses, so a backend error that
// echoes a key cannot reach a log.
func Redact(s string) string { return security.Redact(s) }

// FileExists reports a regular readable file.
func FileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

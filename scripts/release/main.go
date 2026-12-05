// Command release builds and hashes CWL and standalone Gateway releases.
package main

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/cli"
)

func main() {
	gatewayOnly := flag.Bool("gateway-only", false, "build only standalone GPT Web Gateway artifacts")
	cwlOnly := flag.Bool("cwl-only", false, "build only the CWL Windows artifact")
	flag.Parse()
	if err := release(*gatewayOnly, *cwlOnly); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func release(gatewayOnly, cwlOnly bool) error {
	if gatewayOnly && cwlOnly {
		return fmt.Errorf("choose at most one release target")
	}
	if !gatewayOnly {
		if err := build(); err != nil {
			return err
		}
	}
	if cwlOnly {
		return nil
	}
	return buildGateway()
}

func build() error {
	const out = "dist"
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	const name = "cwl-windows-amd64.exe"
	path := filepath.Join(out, name)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", path, "./cmd/cwl")
	cmd.Env = buildEnv("windows", "amd64")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build %s: %w", name, err)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	file.Close()
	if err != nil {
		return err
	}
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return err
	}
	metadata := map[string]any{
		"version": cli.Version, "file": name, "size_bytes": size,
		"sha256": fmt.Sprintf("%x", hash.Sum(nil)), "go": info.GoVersion,
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision", "vcs.modified", "GOOS", "GOARCH", "CGO_ENABLED":
			metadata[setting.Key] = setting.Value
		}
	}
	body, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return err
	}
	changelog, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		return err
	}
	heading := "## " + cli.Version
	_, section, ok := strings.Cut(strings.ReplaceAll(string(changelog), "\r\n", "\n"), "\n"+heading+"\n")
	if !ok {
		return fmt.Errorf("CHANGELOG.md missing release heading %q", heading)
	}
	notes, _, _ := strings.Cut(section, "\n## ")
	for _, output := range []struct{ name, body string }{
		{"version.json", string(body) + "\n"},
		{"RELEASE-NOTES.md", heading + "\n\n" + strings.TrimSpace(notes) + "\n"},
		{"SHA256SUMS", fmt.Sprintf("%x  %s\n", hash.Sum(nil), name)},
	} {
		if err := os.WriteFile(filepath.Join(out, output.name), []byte(output.body), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%s %d bytes\n", name, size)
	return nil
}

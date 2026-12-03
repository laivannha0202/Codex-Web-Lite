// Command release builds and hashes the CWL release binaries from the repo root.
package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	if err := build(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build() error {
	const out = "dist"
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	env := make([]string, 0)
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch strings.ToUpper(key) {
		case "GOOS", "GOARCH", "CGO_ENABLED":
		default:
			env = append(env, v)
		}
	}
	var manifest strings.Builder
	for _, target := range []struct{ os, arch, suffix string }{
		{"windows", "amd64", ".exe"},
		{"windows", "arm64", ".exe"},
		{"linux", "amd64", ""},
		{"linux", "arm64", ""},
		{"darwin", "amd64", ""},
		{"darwin", "arm64", ""},
	} {
		name := "cwl-" + target.os + "-" + target.arch + target.suffix
		path := filepath.Join(out, name)
		cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", path, "./cmd/cwl")
		cmd.Env = append(env, "GOOS="+target.os, "GOARCH="+target.arch, "CGO_ENABLED=0")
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
		fmt.Printf("%s %d bytes\n", name, size)
		fmt.Fprintf(&manifest, "%x  %s\n", hash.Sum(nil), name)
	}
	return os.WriteFile(filepath.Join(out, "SHA256SUMS"), []byte(manifest.String()), 0o644)
}

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

func buildEnv(goos, goarch string) []string {
	env := make([]string, 0)
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		switch strings.ToUpper(key) {
		case "GOOS", "GOARCH", "CGO_ENABLED":
		default:
			env = append(env, value)
		}
	}
	return append(env, "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
}

func buildGateway() error {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return fmt.Errorf("Gateway release requires a native Windows x64 Go toolchain")
	}
	out := filepath.Join("dist", "gateway")
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(out, ".build-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()
	const name = "GPT-Web-Gateway.exe"
	path := filepath.Join(stage, name)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", path, "./cmd/gpt-web-gateway")
	cmd.Env, cmd.Stderr = buildEnv(runtime.GOOS, runtime.GOARCH), os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build %s: %w", name, err)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, f)
	f.Close()
	if err != nil {
		return err
	}
	fmt.Printf("%s %d bytes\n", name, size)
	checksums := fmt.Sprintf("%x  %s\n", hash.Sum(nil), name)
	const manifest = "SHA256SUMS"
	if err := os.WriteFile(filepath.Join(stage, manifest), []byte(checksums), 0o644); err != nil {
		return err
	}
	unlock, err := config.Lock(config.Paths{Lock: filepath.Join(out, ".publish.lock")})
	if err != nil {
		return err
	}
	defer unlock()
	restored, err := publishGateway(out, stage, []string{name, manifest})
	if !restored {
		cleanup = false
		return fmt.Errorf("release failed and rollback could not finish; previous artifacts are retained in %s: %w", stage, err)
	}
	return err
}

// publishGateway moves existing outputs aside before installing the new pair.
// Windows can reject a rename over an existing executable even when a rename
// to a new name in the same directory succeeds.
func publishGateway(out, stage string, names []string) (bool, error) {
	previous := make([]string, 0, len(names))
	installed := make([]string, 0, len(names))
	rollback := func(cause error) (bool, error) {
		var recovery error
		for _, name := range installed {
			recovery = errors.Join(recovery, os.Rename(filepath.Join(out, name), filepath.Join(stage, name)))
		}
		for _, name := range previous {
			recovery = errors.Join(recovery, os.Rename(filepath.Join(stage, name+".previous"), filepath.Join(out, name)))
		}
		return recovery == nil, errors.Join(cause, recovery)
	}
	for _, name := range names {
		err := os.Rename(filepath.Join(out, name), filepath.Join(stage, name+".previous"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return rollback(err)
		}
		previous = append(previous, name)
	}
	for _, name := range names {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(out, name)); err != nil {
			return rollback(err)
		}
		installed = append(installed, name)
	}
	return true, nil
}

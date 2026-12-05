package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
	defer os.RemoveAll(stage)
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
	for _, name := range []string{name, manifest} {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(out, name)); err != nil {
			return err
		}
	}
	return nil
}

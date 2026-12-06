//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

func defaultGatewayDataDir() (string, error) {
	userDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(userDir, "GPT Web Gateway"), nil
}

func lockGatewayEdgeProfile(string) (func(), error) { return func() {}, nil }

func publishGatewaySnapshot(source, destination string) error { return os.Rename(source, destination) }

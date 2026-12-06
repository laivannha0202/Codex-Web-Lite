//go:build !windows

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func lease(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err != nil {
		file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errInstanceRunning
		}
		return nil, err
	}
	return file, nil
}

func openAdmin(string) error { return errors.New("GPT Web Gateway requires Windows x64") }

func openWebProfile(string) error { return errors.New("GPT Web Gateway requires Windows x64") }

func configureExplorer(string, string, string) error {
	return errors.New("Explorer integration requires Windows x64")
}

func defaultInstallDir() (string, error) {
	return "", errors.New("GPT Web Gateway requires Windows x64")
}

func replacePackage(string, string) error { return errors.New("GPT Web Gateway requires Windows x64") }

func configureAutostart(string, string, string) error {
	return errors.New("GPT Web Gateway requires Windows x64")
}

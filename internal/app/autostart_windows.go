//go:build windows

package app

// Autostart makes the runtime survive a reboot without a dashboard visit: the
// operator's logon shell runs `cwl provider`, which supervises the tunnel and
// reconnects a tunnel-client that exits. It is opt-in: installing it is the
// operator's consent, and removing it deletes only this one Run value.

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// runValueName is the HKCU Run value this product owns.
const runValueName = "cwl"

const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

// AutostartCommand is what logon starts: the installed binary, keeping the
// provider and its tunnel alive. It never opens a browser and never prompts.
func AutostartCommand() (string, error) {
	exe := runtimeExe()
	if exe == "" {
		return "", errors.New("cwl: no installed binary to start at logon")
	}
	return `"` + exe + `" provider`, nil
}

// AutostartStatus reports the command registered at logon, or "".
func AutostartStatus() (string, error) {
	out, err := exec.Command("reg", "query", runKey, "/v", runValueName).Output()
	if err != nil {
		return "", nil // no value: not an error, just off
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && f[0] == runValueName {
			return strings.Join(f[2:], " "), nil
		}
	}
	return "", nil
}

// AutostartInstall writes the logon value. It replaces a stale one in place, so
// reinstalling after a version change needs no separate cleanup.
func AutostartInstall() (string, error) {
	cmd, err := AutostartCommand()
	if err != nil {
		return "", err
	}
	if out, err := exec.Command("reg", "add", runKey, "/v", runValueName, "/t", "REG_SZ", "/d", cmd, "/f").CombinedOutput(); err != nil {
		return "", fmt.Errorf("cwl: register logon start: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return cmd, nil
}

// AutostartRemove deletes only this product's Run value.
func AutostartRemove() error {
	if _, err := exec.Command("reg", "delete", runKey, "/v", runValueName, "/f").CombinedOutput(); err != nil {
		return fmt.Errorf("cwl: remove logon start: %v", err)
	}
	return nil
}

//go:build !windows

package app

// Autostart is Windows-only: another platform invokes the operator's own
// service manager, and this build does not claim to have done it.

import "errors"

var errNoAutostart = errors.New("cwl: logon autostart is implemented for Windows only; use your platform's service manager")

func AutostartCommand() (string, error) { return "", errNoAutostart }
func AutostartStatus() (string, error)  { return "", nil }
func AutostartInstall() (string, error) { return "", errNoAutostart }
func AutostartRemove() error            { return errNoAutostart }

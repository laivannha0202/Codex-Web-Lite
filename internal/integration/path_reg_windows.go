package integration

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"
)

// openUserEnv opens HKCU\Environment for read and write.
func openUserEnv() (registry.Key, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return 0, errNoRegistry
	}
	return k, nil
}

func closeUserEnv(k registry.Key) { _ = k.Close() }

// readUserPATH reads the operator's own Path value; a missing value is empty,
// not an error.
func readUserPATH(k registry.Key) (string, error) {
	v, _, err := k.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return v, err
}

func writeUserPATH(k registry.Key, v string) error {
	return k.SetStringValue("Path", v)
}

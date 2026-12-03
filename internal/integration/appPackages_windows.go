//go:build windows

package integration

import "golang.org/x/sys/windows/registry"

// appPackageNames lists the package full names this user registered. The
// WindowsApps directory itself refuses enumeration to a standard user, so a
// glob over it finds nothing even when Codex is installed; the package
// repository key is readable and carries the same full names.
func appPackageNames() []string {
	k, err := registry.OpenKey(registry.CURRENT_USER,
		`Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`,
		registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	return names
}

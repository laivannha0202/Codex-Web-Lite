//go:build !windows

package integration

// setUserPATH has no portable equivalent that both CMD and a login shell read;
// install reports the directory for the operator to add instead of editing a
// shell profile behind their back.
func setUserPATH(dir string, add bool) (bool, error) { return false, nil }

// OnUserPATH has no portable user-PATH registry; the installer reports instead.
func OnUserPATH(string) bool { return false }

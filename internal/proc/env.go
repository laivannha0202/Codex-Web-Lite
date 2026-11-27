package proc

import (
	"os"
	"runtime"
	"slices"
)

// ChildEnv passes only what a build needs. Tokens, CWL_* state, proxy
// credentials and cloud keys never reach a child process, and nothing is copied
// by prefix.
func ChildEnv() []string {
	keep := []string{"PATH", "PATHEXT", "SystemRoot", "SystemDrive", "windir", "COMSPEC",
		"TEMP", "TMP", "HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "PROGRAMFILES",
		"PROGRAMFILES(X86)", "PROGRAMDATA", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE",
		"GOPATH", "GOCACHE", "GOMODCACHE", "GOROOT"}
	if runtime.GOOS != "windows" {
		keep = append(keep, "SHELL", "LANG", "LC_ALL", "TZ", "USER")
	}
	out := make([]string, 0, len(keep))
	for _, k := range keep {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			out = append(out, k+"="+v)
		}
	}
	slices.Sort(out)
	return out
}

package integration

import (
	"errors"
	"strings"
)

// setUserPATH adds or removes dir in HKCU\Environment\Path. It reports whether
// dir is present afterwards. The registry value is written with REG_EXPAND_SZ
// semantics preserved by writing REG_SZ only when the previous value had no
// %VAR% reference, so an operator's PATH is never silently expanded.
func setUserPATH(dir string, add bool) (bool, error) {
	k, err := openUserEnv()
	if err != nil {
		return false, err
	}
	defer closeUserEnv(k)
	cur, err := readUserPATH(k)
	if err != nil {
		return false, err
	}
	parts := splitPATH(cur)
	has := false
	kept := parts[:0]
	for _, p := range parts {
		if strings.EqualFold(strings.TrimRight(p, `\`), strings.TrimRight(dir, `\`)) {
			has = true
			if !add {
				continue
			}
		}
		kept = append(kept, p)
	}
	if add && !has {
		// Prepended, not appended: the OpenAI installer already put its own bin
		// on PATH, and an appended entry would lose to that codex.exe, leaving
		// the operator with a correct install that still runs the native binary.
		kept = append([]string{dir}, kept...)
	}
	if (add && has) || (!add && !has) {
		return has, nil
	}
	return add, writeUserPATH(k, strings.Join(kept, ";"))
}

// splitPATH drops empty entries, which is what an appended `;;` would produce.
func splitPATH(v string) []string {
	out := make([]string, 0, 8)
	for _, p := range strings.Split(v, ";") {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

var errNoRegistry = errors.New("codex: the Windows user environment is not reachable")

// OnUserPATH reports whether dir is already in the operator's user PATH.
func OnUserPATH(dir string) bool {
	k, err := openUserEnv()
	if err != nil {
		return false
	}
	defer closeUserEnv(k)
	cur, err := readUserPATH(k)
	if err != nil {
		return false
	}
	for _, p := range splitPATH(cur) {
		if strings.EqualFold(strings.TrimRight(p, `\`), strings.TrimRight(dir, `\`)) {
			return true
		}
	}
	return false
}

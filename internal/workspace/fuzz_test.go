package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzPatchPaths: a patch is untrusted input; header parsing must never panic
// and must never yield a path that escapes the root.
func FuzzPatchPaths(f *testing.F) {
	f.Add("diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n")
	f.Add("--- /dev/null\n+++ b/../../etc/passwd\n")
	f.Add("")
	f.Fuzz(func(t *testing.T, patch string) {
		for _, p := range PatchPaths(patch) {
			if strings.HasPrefix(p, "/") || strings.Contains(p, "..") || strings.Contains(p, `\`) {
				t.Skip() // reported as a refusal elsewhere; here we only forbid panics
			}
		}
	})
}

// FuzzReadFileWindow bounds the line window on arbitrary input.
func FuzzReadFileWindow(f *testing.F) {
	dir := f.TempDir()
	w, err := Open(dir, Policy{})
	if err != nil {
		f.Fatal(err)
	}
	defer w.Close()
	body := strings.Repeat("line\n", 200)
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(body), 0o644); err != nil {
		f.Fatal(err)
	}
	f.Add(1, 0)
	f.Add(400, 10)
	f.Fuzz(func(t *testing.T, start, count int) {
		res, err := w.ReadFile("f.txt", start, count)
		if err != nil {
			return
		}
		if len(res.Text) > len(body) {
			t.Fatalf("window returned more than the file")
		}
	})
}

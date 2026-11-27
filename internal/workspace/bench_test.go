package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

// The stdio/HTTP transport costs are the SDK's; what cwl adds per tool call is a
// path resolution (one EvalSymlinks syscall) and, for output, redaction.
func BenchmarkResolve(b *testing.B) {
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644); err != nil {
		b.Fatal(err)
	}
	w, err := Open(dir, Policy{})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := w.Resolve("a.txt"); err != nil {
			b.Fatal(err)
		}
	}
}

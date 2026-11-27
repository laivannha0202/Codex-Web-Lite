package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

// The transport costs are the SDK's; what cwl adds per tool call is a path
// validation and, for output, redaction.
func BenchmarkResolve(b *testing.B) {
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644); err != nil {
		b.Fatal(err)
	}
	w, err := Open(dir, Policy{})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { w.Close() })
	b.ReportAllocs()
	for b.Loop() {
		if _, err := w.Relative("a.txt"); err != nil {
			b.Fatal(err)
		}
	}
}

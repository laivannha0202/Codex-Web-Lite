package mcpserver

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestMCPPathHasNoInferenceOrCredentials guards the product boundary: the MCP
// runtime must not reach the token or app-server packages, and must not name an
// inference endpoint. A regression here would silently reintroduce inference.
func TestMCPPathHasNoInferenceOrCredentials(t *testing.T) {
	banned := []string{
		"github.com/laivannha0202/codex-web-lite/internal/auth",
		"github.com/laivannha0202/codex-web-lite/internal/session",
	}
	dirs := []string{".", "../workspace"}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.Join(dir, name)
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				for _, b := range banned {
					if p == b {
						t.Errorf("%s imports %s: the MCP path must not hold inference or token code", path, b)
					}
				}
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, needle := range []string{"api.openai.com", "chatgpt.com/backend-api", "responses.create"} {
				if strings.Contains(string(body), needle) {
					t.Errorf("%s mentions %q: no inference endpoint belongs in the MCP path", path, needle)
				}
			}
		}
	}
}

package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/security"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Symbol is one Go declaration found by inspectSymbols.
type Symbol struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Skill is one discovered instruction package.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

// registerResources exposes prompts, a workspace summary and a file template,
// so a host can attach context without spending a tool call.
func registerResources(s *mcp.Server, b *bindings) {
	for _, p := range prompts {
		spec := p
		s.AddPrompt(&mcp.Prompt{Name: spec.name, Title: spec.title, Description: spec.description},
			func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				return &mcp.GetPromptResult{
					Description: spec.description,
					Messages: []*mcp.PromptMessage{{
						Role:    "user",
						Content: &mcp.TextContent{Text: spec.template},
					}},
				}, nil
			})
	}

	s.AddResource(&mcp.Resource{
		URI:         "cwl://workspace/summary",
		Name:        "workspace summary",
		Description: "Root, branch, file counts and instruction files for this workspace.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		body, err := json.MarshalIndent(summarize(ctx, b), "", "  ")
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI: req.Params.URI, MIMEType: "application/json", Text: security.Redact(string(body)),
		}}}, nil
	})

	s.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "cwl://file{/path*}",
		Name:        "workspace file",
		Description: "A text file inside the workspace, addressed by its relative path.",
		MIMEType:    "text/plain",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		rel := strings.TrimPrefix(req.Params.URI, "cwl://file")
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			return nil, errors.New("resource URI needs a path, e.g. cwl://file/go.mod")
		}
		res, err := b.w.ReadFile(rel, 1, 0)
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI: req.Params.URI, MIMEType: "text/plain", Text: security.Redact(res.Text),
		}}}, nil
	})
}

// declRe matches one Go declaration at column zero.
var declRe = regexp.MustCompile(`^(?:func\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)|type\s+([A-Za-z_]\w*)|(const|var)\s+([A-Za-z_]\w*))`)

// inspectSymbols lists Go declarations under path without type checking.
func inspectSymbols(w *workspace.Workspace, path string, max int) ([]Symbol, error) {
	if max <= 0 || max > 2000 {
		max = 200
	}
	full, err := w.Resolve(path)
	if err != nil {
		return nil, err
	}
	var out []Symbol
	scan := func(p string) bool {
		f, err := os.Open(p)
		if err != nil {
			return false
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for i := 1; sc.Scan(); i++ {
			line := sc.Text()
			if declRe.MatchString(line) {
				rel, _ := filepath.Rel(w.Root, p)
				out = append(out, Symbol{Path: filepath.ToSlash(rel), Line: i, Text: strings.TrimRight(line, " \t")})
				if len(out) >= max {
					return true
				}
			}
		}
		return false
	}
	if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
		scan(full)
		return out, nil
	}
	err = filepath.WalkDir(full, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != full && w.SkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") && !strings.HasSuffix(d.Name(), "_test.go") && scan(p) {
			return fs.SkipAll
		}
		return nil
	})
	if errors.Is(err, fs.SkipAll) {
		err = nil
	}
	return out, err
}

var instructionNames = []string{"AGENTS.md", "CLAUDE.md", ".cursorrules", "CONTRIBUTING.md", "README.md"}

// readInstructions concatenates the instruction files found at path.
func readInstructions(w *workspace.Workspace, path string) (string, error) {
	dir, err := w.Resolve(path)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	seen := 0
	for _, name := range instructionNames {
		res, err := w.ReadFile(filepath.Join(dir, name), 1, 400)
		if err != nil {
			continue
		}
		fmt.Fprintf(&sb, "=== %s (truncated=%t) ===\n%s\n\n", name, res.Truncated, res.Text)
		seen++
	}
	if seen == 0 {
		return "no instruction files found (AGENTS.md, CLAUDE.md, .cursorrules, CONTRIBUTING.md, README.md)", nil
	}
	return sb.String(), nil
}

// discoverSkills finds SKILL.md packages in the usual locations.
func discoverSkills(w *workspace.Workspace) []Skill {
	var out []Skill
	for _, root := range []string{".", "skills", ".claude/skills", ".codex/skills", ".github/skills"} {
		dir, err := w.Resolve(root)
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			md := filepath.Join(dir, e.Name(), "SKILL.md")
			f, err := os.Open(md)
			if err != nil {
				continue
			}
			desc := ""
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" || line == "---" || strings.HasPrefix(line, "#") {
					continue
				}
				desc = line
				break
			}
			f.Close()
			rel, _ := filepath.Rel(w.Root, md)
			out = append(out, Skill{Name: e.Name(), Description: truncate(desc, 200), Path: filepath.ToSlash(rel)})
		}
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// summarize builds the cheap context payload shared by context_summary and the
// cwl://workspace/summary resource.
func summarize(ctx context.Context, b *bindings) map[string]any {
	st := status(b)
	if branch, err := b.w.Git(ctx, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		st["branch"] = branch
	}
	if head, err := b.w.Git(ctx, "rev-parse", "--short", "HEAD"); err == nil {
		st["head"] = head
	}
	if tracked, err := b.w.Git(ctx, "ls-files"); err == nil && tracked != "" {
		st["tracked_files"] = strings.Count(tracked, "\n") + 1
	}
	if entries, err := b.w.List(".", 1); err == nil {
		top := make([]string, 0, 40)
		for _, e := range entries {
			if !strings.Contains(e.Path, "/") {
				top = append(top, e.Path)
			}
		}
		st["top_level"] = top
	}
	if msg, err := readInstructions(b.w, "."); err == nil {
		st["instructions"] = truncate(msg, 4000)
	}
	return st
}

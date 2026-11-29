// Package localapi is the Codex Web Lite model provider: a loopback-only,
// bearer-protected Responses endpoint that Codex CLI/Desktop can select as a
// model, backed by a *local* OpenAI-compatible inference server the operator
// already runs (LM Studio or Ollama).
//
// What it never does: send a request to a hosted provider, read a ChatGPT or
// Codex credential, drive a browser, or advertise a model the backend does not
// list. If no local backend answers, the catalog is empty and every request is
// refused with the reason.
package localapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Endpoint defaults of the two supported local backends. They are variables so
// a test can point discovery at its own fixture.
var (
	LMStudioBase = "http://127.0.0.1:1234"
	OllamaBase   = "http://127.0.0.1:11434"
)

// AutoSlug is the alias Codex shows first; it routes to the operator's default
// discovered model (or the model named in Settings.Provider.Default).
const AutoSlug = "cwl-auto"

// Entry is one advertised model: a routing alias plus the exact backend model
// that serves it.
type Entry struct {
	Slug    string `json:"slug"`
	Display string `json:"display"`
	Model   string `json:"model"`   // backend model id, verbatim
	Base    string `json:"base"`    // OpenAI-compatible root, ".../v1"
	Backend string `json:"backend"` // "lmstudio" or "ollama"
	Context int    `json:"context,omitempty"`
	Vision  bool   `json:"vision"`
}

// Catalog is what discovery found. Backend is "" when nothing answered.
type Catalog struct {
	Backend   string    `json:"backend"`
	Entries   []Entry   `json:"entries"`
	Efforts   []string  `json:"efforts"`
	Context   int       `json:"context"`
	Err       string    `json:"error,omitempty"`
	FetchedAt time.Time `json:"fetched_at"`
}

// Models lists the aliases, cwl-auto included.
func (c Catalog) Models() []string {
	out := make([]string, 0, len(c.Entries))
	for _, e := range c.Entries {
		out = append(out, e.Slug)
	}
	return out
}

// Resolve maps a requested model to the entry that must serve it. An unknown
// name is an error, never a silent substitution; the one exception is
// cwl-auto, which is defined as "the default available model".
func (c Catalog) Resolve(want string) (Entry, error) {
	want = strings.TrimSpace(want)
	if want == "" || want == AutoSlug {
		if len(c.Entries) == 0 {
			if c.Err != "" {
				return Entry{}, fmt.Errorf("no local inference backend: %s", c.Err)
			}
			return Entry{}, fmt.Errorf("no local inference backend answered on this machine")
		}
		return c.Entries[0], nil
	}
	for _, e := range c.Entries {
		if e.Slug == want || e.Model == want {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("model %q is not available (backend: %s; available: %s)", want, c.Backend, strings.Join(c.Models(), ", "))
}

// Discover probes the local backends for this platform and builds a catalog.
// `only` restricts it to one backend ("lmstudio" or "ollama"); empty means
// auto-detect. It is bounded and loopback-only: no hosted provider is tried.
func Discover(ctx context.Context, only string) Catalog {
	cat := Catalog{FetchedAt: time.Now(), Efforts: []string{"low", "medium", "high"}}
	client := &http.Client{Timeout: 3 * time.Second}
	var problems []string
	try := func(name string, list func(context.Context, *http.Client) ([]Entry, error)) {
		if only != "" && only != name {
			return
		}
		if len(cat.Entries) > 0 {
			return
		}
		entries, err := list(ctx, client)
		if err == nil && len(entries) > 0 {
			cat.Backend, cat.Entries = name, entries
			return
		}
		if err != nil {
			problems = append(problems, name+": "+err.Error())
		}
	}
	if runtime.GOOS == "windows" {
		try("lmstudio", lmstudio)
	}
	try("ollama", ollama)
	if len(cat.Entries) == 0 {
		cat.Err = fmt.Sprintf("no local inference server answered on %s/%s%s. Start LM Studio with a model loaded (its server on 127.0.0.1:1234), or run `ollama serve` after pulling a model",
			runtime.GOOS, runtime.GOARCH, detail(problems))
		return cat
	}
	for _, e := range cat.Entries {
		if e.Context > cat.Context {
			cat.Context = e.Context
		}
	}
	if cat.Context == 0 {
		cat.Context = 8192
	}
	return cat
}

// detail renders the per-backend failures as one bounded clause.
func detail(problems []string) string {
	if len(problems) == 0 {
		return ""
	}
	return " (" + strings.Join(problems, "; ") + ")"
}

// lmstudio lists downloaded models through LM Studio's native REST API.
func lmstudio(ctx context.Context, c *http.Client) ([]Entry, error) {
	var body struct {
		Data []struct {
			ID            string `json:"id"`
			Type          string `json:"type"`
			Architecture  string `json:"arch"`
			MaxContext    int    `json:"max_context_length"`
			LoadedContext int    `json:"loaded_context_length"`
		} `json:"data"`
	}
	if err := getJSON(ctx, c, LMStudioBase+"/api/v0/models", &body); err != nil {
		return nil, err
	}
	var out []Entry
	for _, m := range body.Data {
		if m.Type != "" && m.Type != "llm" && m.Type != "vlm" {
			continue
		}
		ctxLen := m.LoadedContext
		if ctxLen == 0 {
			ctxLen = m.MaxContext
		}
		out = append(out, Entry{
			Slug: slugFor(m.ID), Display: "Codex Web Lite · " + m.ID,
			Model: m.ID, Base: LMStudioBase + "/v1", Backend: "lmstudio",
			Context: ctxLen, Vision: m.Type == "vlm",
		})
	}
	return out, nil
}

// ollama lists local models, reading each one's context length and projector
// (vision) flag. Failures of /api/show degrade the metadata, not the entry.
func ollama(ctx context.Context, c *http.Client) ([]Entry, error) {
	var tags struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := getJSON(ctx, c, OllamaBase+"/api/tags", &tags); err != nil {
		return nil, err
	}
	var out []Entry
	for _, m := range tags.Models {
		name := m.Model
		if name == "" {
			name = m.Name
		}
		e := Entry{
			Slug: slugFor(name), Display: "Codex Web Lite · " + name,
			Model: name, Base: OllamaBase + "/v1", Backend: "ollama", Context: 8192,
		}
		var show struct {
			ModelInfo map[string]any `json:"model_info"`
		}
		if err := postJSON(ctx, c, OllamaBase+"/api/show", map[string]string{"model": name}, &show); err == nil {
			for k, v := range show.ModelInfo {
				if strings.HasSuffix(k, ".context_length") {
					if n, ok := v.(float64); ok && n > 0 {
						e.Context = int(n)
					}
				}
			}
			_, e.Vision = show.ModelInfo["vision.block_count"]
		}
		out = append(out, e)
	}
	return out, nil
}

// slugFor turns a backend model id into a stable alias. The backend id is kept
// in Entry.Model, so nothing is lost and nothing is renamed.
func slugFor(model string) string {
	var b strings.Builder
	b.WriteString("cwl-")
	for _, r := range strings.ToLower(model) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.' || r == '/' || r == ':' || r == ' ':
			b.WriteRune('-')
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if len(s) > 0 {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return s
}

// SortEntries keeps the catalog deterministic: strongest context first.
func SortEntries(list []Entry) {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Context > list[j].Context })
}

func getJSON(ctx context.Context, c *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	return doJSON(c, req, v)
}

func postJSON(ctx context.Context, c *http.Client, url string, in, v any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(b)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return doJSON(c, req, v)
}

func doJSON(c *http.Client, req *http.Request, v any) error {
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered HTTP %d", req.URL.Host, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

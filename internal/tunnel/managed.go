package tunnel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

var tunnelIDPattern = regexp.MustCompile(`^tunnel_(?:[a-z0-9]{4}_)?[a-z0-9]{32}$`)

func ValidID(id string) bool { return tunnelIDPattern.MatchString(id) }

type ManagedConfig struct {
	HealthFile     string
	DiscoveryToken string
	OrganizationID string
}

const discoveryAuth = "CWL_TUNNEL_DISCOVERY_AUTH"

func (c ManagedConfig) configure(cmd *Command) {
	cmd.Args = cmd.Args[:len(cmd.Args)-1] // replace the fixed health address
	for i, arg := range cmd.Args {
		if strings.HasPrefix(arg, "--mcp.discovery-extra-headers=") {
			cmd.Args[i] = "--mcp.discovery-extra-headers=Authorization: env:" + discoveryAuth
		}
	}
	cmd.Args = append(cmd.Args,
		"--health.listen-addr=127.0.0.1:0", "--health.url-file="+c.HealthFile,
		"--control-plane.base-url=https://api.openai.com",
		"--control-plane.poll-channel=main", "--control-plane.exit-on-required-upgrade")
	if c.OrganizationID != "" {
		cmd.Args = append(cmd.Args, "--control-plane.organization-id="+c.OrganizationID)
	}
	cmd.Env = append(cmd.Env, discoveryAuth+"=Bearer "+c.DiscoveryToken)
}

func (c ManagedConfig) clearHealth() error {
	if err := os.Remove(c.HealthFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("could not clear the tunnel-client health URL file")
	}
	return nil
}

func (c ManagedConfig) healthBase() string {
	fi, err := os.Lstat(c.HealthFile)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 256 {
		return ""
	}
	data, err := os.ReadFile(c.HealthFile)
	if err != nil {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(string(data)))
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 {
		return ""
	}
	return u.String()
}

func (ManagedConfig) recentPoll(epoch float64) bool {
	age := time.Since(time.Unix(int64(epoch), 0))
	return age >= -time.Second && age <= 75*time.Second
}

// CheckHelp checks the actual CLI without passing any secrets to it.
func (s *Supervisor) CheckHelp(ctx context.Context) error {
	out, err := publicCommand(ctx, s.cmd.Path, "run", "--help")
	if err != nil {
		return errors.New("tunnel-client run --help failed")
	}
	for _, arg := range s.cmd.Args[1:] {
		flag, _, _ := strings.Cut(arg, "=")
		if !strings.Contains(out, flag+" ") {
			return fmt.Errorf("installed tunnel-client does not advertise %s", flag)
		}
	}
	return nil
}

func publicCommand(ctx context.Context, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = proc.ChildEnv()
	var output outputPrefix
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	return output.String(), err
}

type outputPrefix struct{ bytes.Buffer }

func (b *outputPrefix) Write(p []byte) (int, error) {
	if available := (128 << 10) - b.Len(); available > 0 {
		_, _ = b.Buffer.Write(p[:min(len(p), available)])
	}
	return len(p), nil
}

// ReadPermission checks only the documented runtime metadata operation. Its
// response does not expose the ChatGPT workspace associations.
func (s *Supervisor) ReadPermission(ctx context.Context) (int, error) {
	if s.cfg.Managed == nil || !ValidID(s.cfg.TunnelID) || s.cfg.APIKey == "" {
		return 0, errors.New("missing managed tunnel settings")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.openai.com/v1/tunnels/"+s.cfg.TunnelID, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)
	req.Header.Set("Accept", "application/json")
	if org := s.cfg.Managed.OrganizationID; org != "" {
		req.Header.Set("OpenAI-Organization", org)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, errors.New("could not reach OpenAI tunnel metadata")
	}
	defer res.Body.Close()
	return res.StatusCode, nil
}

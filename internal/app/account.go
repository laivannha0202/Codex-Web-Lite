package app

// The ChatGPT account half of the provider: sign in, sign out, and the
// logged-out state a first run sees. Tokens never appear in any of these
// values; the account view carries email, plan and expiry only.

import (
	"context"
	"os/exec"
	"runtime"

	"github.com/laivannha0202/codex-web-lite/internal/localapi"
)

// Account is the signed-in account, or the reason there is none.
func (m *Manager) Account() (*localapi.Account, error) { return localapi.AccountOf(m.secrets) }

// LoginChatGPT runs the documented interactive sign-in and returns the account.
// The browser shows the consent screen; nothing is stored unless the granted
// scopes include plan inference.
func (m *Manager) LoginChatGPT(ctx context.Context) (*localapi.Account, error) {
	a, err := localapi.Login(ctx, m.secrets, openURL)
	if err != nil {
		return nil, err
	}
	m.logf("chatgpt: signed in as %s (plan %s)", a.Email, planOrUnknown(a.Plan))
	if m.prov != nil {
		m.prov.Invalidate()
	}
	return a, nil
}

// LogoutChatGPT forgets the account. The model catalog empties immediately, so
// Codex cannot select a model no account backs.
func (m *Manager) LogoutChatGPT() error {
	if err := localapi.SignOut(m.secrets); err != nil {
		return err
	}
	if m.prov != nil {
		m.prov.Invalidate()
	}
	m.logf("chatgpt: signed out")
	return nil
}

func planOrUnknown(plan string) string {
	if plan == "" {
		return "unspecified"
	}
	return plan
}

// openURL asks the desktop to show a URL. It never passes the URL through a
// shell, so no quoting can turn it into a command.
func openURL(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

package chatgptplan

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// revocationBackoff is a variable so tests can exercise the retry path
// without sleeping for seconds.
var revocationBackoff = 500 * time.Millisecond

// RevocationEndpoint reads the documented revocation_endpoint from the
// issuer's OpenID configuration. The endpoint is never guessed.
func RevocationEndpoint(ctx context.Context, issuer string, hc *http.Client) (string, error) {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	u := strings.TrimRight(issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", errors.New("could not construct OIDC discovery request")
	}
	res, err := hc.Do(req)
	if err != nil {
		return "", errors.New("OIDC discovery transport failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", errors.New("OIDC discovery did not return metadata")
	}
	var doc struct {
		Issuer             string `json:"issuer"`
		RevocationEndpoint string `json:"revocation_endpoint"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&doc); err != nil {
		return "", errors.New("invalid OIDC discovery metadata")
	}
	if doc.Issuer != issuer {
		return "", errors.New("OIDC discovery issuer mismatch")
	}
	ep := strings.TrimSpace(doc.RevocationEndpoint)
	parsed, err := url.Parse(ep)
	if err != nil || parsed.Host == "" {
		return "", errors.New("OIDC discovery carried no revocation endpoint")
	}
	// Production must be HTTPS. A loopback test issuer may use HTTP; it can
	// never be reached from another machine.
	ip := net.ParseIP(parsed.Hostname())
	loopback := strings.EqualFold(parsed.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && loopback) {
		return "", errors.New("OIDC discovery carried no HTTPS revocation endpoint")
	}
	return ep, nil
}

// Revoke ends the renewable session with the refresh token. It retries a
// transport failure or 5xx with bounded backoff. An empty 200 is success. The
// caller must still clear local credentials when this returns an error, and
// report that remote revocation was not confirmed.
func Revoke(ctx context.Context, p Profile) error {
	return revoke(ctx, p, Issuer, &http.Client{Timeout: 30 * time.Second})
}

func revoke(ctx context.Context, p Profile, issuer string, hc *http.Client) error {
	if p.Registration.ClientID == "" || p.RefreshToken == "" {
		return errors.New("no renewable session is saved")
	}
	ep, err := RevocationEndpoint(ctx, issuer, hc)
	if err != nil {
		return err
	}
	body := url.Values{
		"token":           {p.RefreshToken},
		"token_type_hint": {"refresh_token"},
		"client_id":       {p.Registration.ClientID},
	}.Encode()
	var last error
	backoff := revocationBackoff
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, strings.NewReader(body))
		if err != nil {
			return errors.New("could not construct revocation request")
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := hc.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
			res.Body.Close()
			switch {
			case res.StatusCode == http.StatusOK:
				return nil
			case res.StatusCode >= 500:
				last = errors.New("revocation endpoint is unavailable")
			default:
				return errors.New("revocation was refused")
			}
		} else if ctx.Err() != nil {
			return ctx.Err()
		} else {
			last = errors.New("revocation transport failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff *= 2
	}
	if last == nil {
		last = errors.New("revocation did not complete")
	}
	return last
}

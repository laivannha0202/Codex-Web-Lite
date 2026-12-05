package chatgptplan

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"sync"
	"syscall"
	"time"
)

const DefaultRuntimeIdle = 2 * time.Minute

// ErrRuntimeAbsent permits a launcher to start a worker. All other errors
// fail closed because the port may belong to another account or service.
var ErrRuntimeAbsent = errors.New("no Plan runtime is listening")

func registrationBinding(subject, clientID string) string {
	sum := sha256.Sum256([]byte(subject + "\x00" + clientID))
	return hex.EncodeToString(sum[:])
}

func leaseProof(token, role, nonce, binding string) string {
	mac := hmac.New(sha256.New, []byte(token))
	fmt.Fprintf(mac, "cwl-plan-runtime-v1\x00%s\x00%s\x00%s", role, nonce, binding)
	return hex.EncodeToString(mac.Sum(nil))
}

// ServeRuntime owns the exclusive loopback socket and tracks sessions by
// their open lease connections. Closing a launcher, including on a crash,
// releases its lease without affecting other clients.
func (p *Proxy) ServeRuntime(ctx context.Context, addr string, account Account, idle time.Duration) error {
	if idle <= 0 || account.Label != p.Account || account.Subject == "" || account.ClientID == "" {
		return errors.New("plan runtime requires a bound account and a positive idle timeout")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p.binding = registrationBinding(account.Subject, account.ClientID)
	var mu sync.Mutex
	var sessions int
	var stopping bool
	var timer *time.Timer
	armIdle := func() {
		timer = time.AfterFunc(idle, func() {
			mu.Lock()
			defer mu.Unlock()
			if sessions == 0 {
				stopping = true
				cancel()
			}
		})
	}
	mu.Lock()
	armIdle()
	mu.Unlock()
	defer func() {
		mu.Lock()
		stopping = true
		timer.Stop()
		mu.Unlock()
	}()
	mux := http.NewServeMux()
	mux.Handle("/", p.Handler())
	mux.HandleFunc("POST /runtime/lease", func(w http.ResponseWriter, r *http.Request) {
		nonce := r.Header.Get("CWL-Nonce")
		if len(nonce) != 64 || !hmac.Equal([]byte(r.Header.Get("CWL-Proof")), []byte(leaseProof(p.Token, "client", nonce, p.binding))) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if _, err := p.ensureGrant(r.Context()); err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		mu.Lock()
		if stopping || sessions >= 64 {
			mu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if sessions == 0 && !timer.Stop() {
			// The timer has fired. Leave the port to shutdown instead of
			// racing a lease against the pending idle callback.
			mu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		sessions++
		mu.Unlock()
		defer func() {
			mu.Lock()
			defer mu.Unlock()
			sessions--
			if sessions == 0 && !stopping && ctx.Err() == nil {
				armIdle()
			}
		}()
		w.Header().Set("CWL-Proof", leaseProof(p.Token, "server", nonce, p.binding))
		w.WriteHeader(http.StatusOK)
		if err := http.NewResponseController(w).Flush(); err == nil {
			<-r.Context().Done()
		}
	})
	return p.serve(ctx, addr, mux)
}

// RuntimeLease cancels the session context when the runtime disconnects.
// Release closes the lease connection even if the parent context stays alive.
type RuntimeLease struct {
	Context context.Context
	release context.CancelFunc
}

func (l *RuntimeLease) Release() { l.release() }

func AcquireRuntime(ctx context.Context, addr, token string, account Account) (*RuntimeLease, error) {
	if err := ValidateProxyAddr(addr); err != nil {
		return nil, err
	}
	binding := registrationBinding(account.Subject, account.ClientID)
	var challenge [32]byte
	if _, err := rand.Read(challenge[:]); err != nil {
		return nil, err
	}
	nonce := hex.EncodeToString(challenge[:])
	ctx, release := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/runtime/lease", nil)
	if err != nil {
		release()
		return nil, err
	}
	req.Header.Set("CWL-Nonce", nonce)
	req.Header.Set("CWL-Proof", leaseProof(token, "client", nonce, binding))
	hc := &http.Client{
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: time.Second}).DialContext,
			ResponseHeaderTimeout: 6 * time.Second,
			DisableKeepAlives:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := hc.Do(req)
	if err != nil {
		release()
		const wsaConnectionRefused = syscall.Errno(10061)
		if errors.Is(err, syscall.ECONNREFUSED) || runtime.GOOS == "windows" && errors.Is(err, wsaConnectionRefused) {
			return nil, ErrRuntimeAbsent
		}
		return nil, fmt.Errorf("Plan runtime lease: %w", err)
	}
	if res.StatusCode != http.StatusOK || !hmac.Equal([]byte(res.Header.Get("CWL-Proof")), []byte(leaseProof(token, "server", nonce, binding))) {
		res.Body.Close()
		release()
		return nil, fmt.Errorf("Plan runtime on %s could not verify the selected account or lease (HTTP %d)", addr, res.StatusCode)
	}
	go func() {
		defer res.Body.Close()
		defer release()
		_, _ = io.CopyN(io.Discard, res.Body, 1)
	}()
	return &RuntimeLease{Context: ctx, release: release}, nil
}

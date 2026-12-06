package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/gateway"
)

type instance struct {
	Address   string
	Proof     string
	Bootstrap bool
}

func (i instance) sign(challenge string) string {
	mac := hmac.New(sha256.New, []byte(i.Proof))
	if i.Bootstrap {
		_, _ = io.WriteString(mac, "gateway-instance-proof-v1\x00")
	}
	_, _ = io.WriteString(mac, challenge)
	return hex.EncodeToString(mac.Sum(nil))
}

func (i instance) wrap(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/instance-proof" {
			handler.ServeHTTP(w, r)
			return
		}
		challenge := r.Header.Get("X-Gateway-Challenge")
		if r.Host != i.Address || r.Method != http.MethodGet || len(challenge) < 26 || len(challenge) > 64 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, i.sign(challenge))
	})
}

func runningInstance(ctx context.Context, dir string) (string, error) {
	active, err := findRunningInstance(ctx, dir)
	if err != nil {
		return "", err
	}
	return "http://" + active.Address, nil
}

func openRunningDashboard(ctx context.Context, dir string, open func(string) error) error {
	active, err := findRunningInstance(ctx, dir)
	if err != nil {
		return err
	}
	if !active.Bootstrap || len(active.Proof) < 32 {
		return errors.New("exit the previous Gateway version before starting this build")
	}
	return open(gateway.DesktopBootstrapURL(active.Address, active.Proof))
}

func openRunningProject(ctx context.Context, dir, path string) error {
	active, err := findRunningInstance(ctx, dir)
	if err != nil {
		return err
	}
	if !active.Bootstrap {
		return errors.New("exit the previous Gateway version before opening a project")
	}
	body, err := json.Marshal(struct{ Path string }{path})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+active.Address+"/native/project", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+active.Proof)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	res, err := client.Do(req)
	if err != nil {
		return errors.New("running Gateway did not accept the project request")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusConflict {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return errors.New(strings.TrimSpace(string(message)))
	}
	if res.StatusCode != http.StatusAccepted {
		return errors.New("running Gateway does not support Open Project")
	}
	return nil
}

func findRunningInstance(ctx context.Context, dir string) (instance, error) {
	return waitRunningInstance(ctx, dir, 3*time.Second)
}

func waitRunningInstance(ctx context.Context, dir string, timeout time.Duration) (instance, error) {
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	until := time.NewTimer(timeout)
	defer until.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		var active instance
		file, err := os.Open(filepath.Join(dir, "instance.json"))
		if err == nil {
			err = json.NewDecoder(io.LimitReader(file, 1024)).Decode(&active)
			file.Close()
			if err == nil && active.Proof != "" && validAddress(active.Address) && !strings.HasSuffix(active.Address, ":0") {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+active.Address+"/instance-proof", nil)
				if err != nil {
					return instance{}, err
				}
				challenge := rand.Text()
				req.Header.Set("X-Gateway-Challenge", challenge)
				if resp, err := client.Do(req); err == nil {
					body, readErr := io.ReadAll(io.LimitReader(resp.Body, 65))
					resp.Body.Close()
					if resp.StatusCode == 200 && readErr == nil && hmac.Equal(body, []byte(active.sign(challenge))) {
						return active, nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return instance{}, ctx.Err()
		case <-until.C:
			return instance{}, errors.New("another Gateway process owns this data directory but did not prove its loopback identity")
		case <-tick.C:
		}
	}
}

package main

import (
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
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

type instance struct {
	Address string
	Proof   string
}

func (i instance) sign(challenge string) string {
	mac := hmac.New(sha256.New, []byte(i.Proof))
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
		if r.Host != i.Address || r.Method != http.MethodGet || len(challenge) != len(i.Proof) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, i.sign(challenge))
	})
}

func runningInstance(ctx context.Context, dir string) (string, error) {
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	until := time.NewTimer(3 * time.Second)
	defer until.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		var active instance
		file, err := os.Open(filepath.Join(dir, "instance.json"))
		if err == nil {
			err = json.NewDecoder(io.LimitReader(file, 1024)).Decode(&active)
			file.Close()
			if err == nil && active.Proof != "" && validAddress(active.Address) {
				url := "http://" + active.Address
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/instance-proof", nil)
				if err != nil {
					return "", err
				}
				challenge := rand.Text()
				req.Header.Set("X-Gateway-Challenge", challenge)
				if resp, err := client.Do(req); err == nil {
					body, readErr := io.ReadAll(io.LimitReader(resp.Body, 65))
					resp.Body.Close()
					if resp.StatusCode == 200 && readErr == nil && hmac.Equal(body, []byte(active.sign(challenge))) {
						return url, nil
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-until.C:
			return "", errors.New("another Gateway process owns this data directory but did not prove its loopback identity")
		case <-tick.C:
		}
	}
}

func openAdmin(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

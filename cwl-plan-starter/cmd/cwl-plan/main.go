// cwl-plan is a smoke client for an already authorized OAuth profile.
// A production CWL build must load the grant from its protected account vault.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: cwl-plan models | infer MODEL | app-server ABSOLUTE_NATIVE_CODEX_PATH")
	}
	if os.Args[1] == "--help" {
		fmt.Println("Smoke tool: models | infer MODEL (reads prompt from stdin) | app-server ABSOLUTE_NATIVE_CODEX_PATH. Requires a previously authorized OAuth grant: ACCESS_TOKEN, CWL_PLAN_SCOPES, CWL_PLAN_EXPIRES_AT (RFC3339). Not an API key or a browser session.")
		return nil
	}
	exp, err := time.Parse(time.RFC3339, os.Getenv("CWL_PLAN_EXPIRES_AT"))
	if err != nil {
		return errors.New("CWL_PLAN_EXPIRES_AT must contain the OAuth token expiration in RFC3339")
	}
	g := chatgptplan.Grant{AccessToken: os.Getenv("ACCESS_TOKEN"), Scope: os.Getenv("CWL_PLAN_SCOPES"), ExpiresAt: exp}
	c, err := chatgptplan.New(g)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	switch os.Args[1] {
	case "models":
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		models, err := c.Models(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(models)
	case "infer":
		if len(os.Args) != 3 {
			return errors.New("usage: cwl-plan infer MODEL (prompt on stdin)")
		}
		b, err := io.ReadAll(io.LimitReader(os.Stdin, (4<<20)+1))
		if err != nil {
			return err
		}
		if len(b) > 4<<20 || strings.TrimSpace(string(b)) == "" {
			return errors.New("prompt must be nonempty and no larger than 4 MiB")
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		err = c.StreamText(ctx, chatgptplan.TextRequest{Model: os.Args[2], Input: []chatgptplan.Message{{Role: "user", Content: string(b)}}}, func(s string) error { _, err := fmt.Fprint(os.Stdout, s); return err })
		if err == nil {
			fmt.Println()
		}
		return err
	case "app-server":
		if len(os.Args) != 3 {
			return errors.New("usage: cwl-plan app-server ABSOLUTE_NATIVE_CODEX_PATH")
		}
		return chatgptplan.RunAppServer(ctx, os.Args[2], g, os.Stdin, os.Stdout)
	default:
		return errors.New("unknown command; see --help")
	}
}

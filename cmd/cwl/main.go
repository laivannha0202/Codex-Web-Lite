// Command cwl is a local GPT coding client driving the official Codex
// app-server over stdio with Sign in with ChatGPT plan auth.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/laivannha0202/codex-web-lite/internal/cli"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// One channel for the whole process. A turn consumes the next signal to
	// interrupt natively; a signal nobody is waiting for exits immediately with
	// the shell's interrupt status.
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-guard
		<-guard
		os.Exit(130)
	}()

	env := cli.Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Signals: sig}
	os.Exit(cli.Run(ctx, env, os.Args[1:]))
}

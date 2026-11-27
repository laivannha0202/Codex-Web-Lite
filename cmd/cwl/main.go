// Command cwl is a local GPT coding client driving the official Codex
// app-server over stdio with Sign in with ChatGPT plan auth.
package main

import (
	"context"
	"os"

	"github.com/laivannha0202/codex-web-lite/internal/cli"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env := cli.Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	os.Exit(cli.Run(ctx, env, os.Args[1:]))
}

// Command cwl is a local MCP tool server for ChatGPT: ChatGPT is the model,
// this process only touches one workspace through the tools it advertises.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/laivannha0202/codex-web-lite/internal/cli"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(cli.Run(ctx, cli.Env{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin}, os.Args[1:]))
}

package cli

import (
	"context"
	"fmt"

	"github.com/laivannha0202/codex-web-lite/internal/app"
)

// `cwl autostart` is the logon switch: on registers this install so `cwl
// provider` (and its tunnel) starts with the operator's session; off removes
// that one value. Both are idempotent and touch no other setting.

const usageAutostart = `cwl autostart — start the runtime with your Windows session

cwl autostart on     register this install at logon (keeps the tunnel alive)
cwl autostart off    remove that registration
cwl autostart        show what is registered

The logon command is the installed cwl.exe running "provider": it supervises
the Secure MCP Tunnel and reconnects the client when it exits. It opens no
browser and asks for nothing.
`

func runAutostart(_ context.Context, env Env, args []string) int {
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	switch action {
	case "on", "install":
		cmd, err := app.AutostartInstall()
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl autostart: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintf(env.Stdout, "registered at logon: %s\n", cmd)
		return 0
	case "off", "remove":
		if err := app.AutostartRemove(); err != nil {
			fmt.Fprintf(env.Stderr, "cwl autostart: %s\n", oneLine(err))
			return 1
		}
		fmt.Fprintln(env.Stdout, "logon registration removed")
		return 0
	case "status", "show":
		current, err := app.AutostartStatus()
		if err != nil {
			fmt.Fprintf(env.Stderr, "cwl autostart: %s\n", oneLine(err))
			return 1
		}
		if current == "" {
			fmt.Fprintln(env.Stdout, "autostart off; run `cwl autostart on` to start the runtime at logon")
			return 0
		}
		want, _ := app.AutostartCommand()
		fmt.Fprintf(env.Stdout, "autostart on: %s\n", current)
		if want != "" && current != want {
			fmt.Fprintf(env.Stdout, "stale: this install would register %s; run `cwl autostart on` again\n", want)
		}
		return 0
	default:
		fmt.Fprint(env.Stderr, usageAutostart)
		return 2
	}
}

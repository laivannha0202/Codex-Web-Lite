package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
)

func planRuntime(ctx context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("plan runtime", flag.ContinueOnError)
	label := fs.String("account", "", "saved account label")
	addr := fs.String("addr", chatgptplan.DefaultProxyAddr, "loopback host:port")
	idle := fs.Duration("idle", chatgptplan.DefaultRuntimeIdle, "shutdown delay after the last session")
	if ok, code := parse(fs, env, args); !ok {
		return code
	}
	err := servePlanRuntime(ctx, *label, *addr, *idle)
	if err != nil {
		fmt.Fprintf(env.Stderr, "cwl plan runtime: %v\n", err)
		return 1
	}
	return 0
}

func servePlanRuntime(ctx context.Context, label, addr string, idle time.Duration) error {
	st, err := planStore()
	if err != nil {
		return err
	}
	a, err := planAccount(st, label)
	if err != nil {
		return err
	}
	token, err := st.ProxyToken()
	if err != nil {
		return err
	}
	proxy, err := chatgptplan.NewProxy(token, st, a.Label)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	return proxy.ServeRuntime(ctx, addr, a, idle)
}

func ensurePlanProxy(ctx context.Context, account chatgptplan.Account, token, addr string) (*chatgptplan.RuntimeLease, error) {
	lease, err := chatgptplan.AcquireRuntime(ctx, addr, token, account)
	if !errors.Is(err, chatgptplan.ErrRuntimeAbsent) {
		return lease, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// Racing launchers may start candidate workers. Only the worker that
	// exclusively binds the loopback port can accept sessions.
	if err := app.StartDetached(exec.Command(self, "plan", "runtime", "--account", account.Label, "--addr", addr)); err != nil {
		return nil, err
	}
	wait := time.NewTimer(8 * time.Second)
	defer wait.Stop()
	retry := time.NewTicker(100 * time.Millisecond)
	defer retry.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait.C:
			return nil, fmt.Errorf("Plan runtime did not start on %s", addr)
		case <-retry.C:
			lease, err := chatgptplan.AcquireRuntime(ctx, addr, token, account)
			if !errors.Is(err, chatgptplan.ErrRuntimeAbsent) {
				return lease, err
			}
		}
	}
}

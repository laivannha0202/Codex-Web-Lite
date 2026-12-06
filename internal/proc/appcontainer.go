package proc

import (
	"context"
	"io"
	"os"
)

// AppContainer runs Gateway commands against a disposable workspace copy.
// Scratch must be private to the Gateway and separate from all workspace roots.
type AppContainer struct {
	scratch string
	goRoot  string
	slot    chan struct{}
}

func (a *AppContainer) Run(ctx context.Context, root *os.Root, include func(string) bool, tool, command string, output io.Writer) (int, error) {
	select {
	case a.slot <- struct{}{}:
		defer func() { <-a.slot }()
	case <-ctx.Done():
		return -1, ctx.Err()
	}
	return a.run(ctx, root, include, tool, command, output)
}

func (a *AppContainer) SupportsGo() bool { return a.goRoot != "" }

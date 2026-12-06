//go:build !windows

package proc

import (
	"context"
	"errors"
	"io"
	"os"
)

var errAppContainerPlatform = errors.New("Gateway AppContainer commands require Windows x64")

func NewAppContainer(string, string) (*AppContainer, error) { return nil, errAppContainerPlatform }

func (*AppContainer) run(context.Context, *os.Root, func(string) bool, string, string, io.Writer) (int, error) {
	return -1, errAppContainerPlatform
}

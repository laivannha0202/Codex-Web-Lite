package folderpicker

import (
	"context"
	"errors"
)

var (
	ErrUnavailable = errors.New("the Windows folder picker is unavailable")
	ErrCancelled   = errors.New("folder selection was cancelled")
)

var pickDirectory = func(context.Context) (string, error) { return "", ErrUnavailable }

func Pick(ctx context.Context) (string, error) { return pickDirectory(ctx) }

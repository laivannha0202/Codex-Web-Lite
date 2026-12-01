//go:build !windows

package host

import "context"

// windowAvailable is false where WebView2 does not exist, so the caller opens
// the default browser and says which route it used.
func windowAvailable() bool { return false }

// Open does nothing and reports false: there is no native window here.
func Open(context.Context, string, string) bool { return false }

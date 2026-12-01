//go:build windows

package host

import (
	"context"
	"runtime"

	webview2 "github.com/jchv/go-webview2"
)

// windowAvailable is true on every Windows build: whether the WebView2 runtime
// is installed is only known when the window is created, which reports false.
func windowAvailable() bool { return true }

// Open shows url in a native WebView2 window and returns once it exists. It
// runs until the operator closes the window or ctx ends, on a thread of its
// own. False means the runtime is missing, so the caller falls back to a
// browser.
func Open(ctx context.Context, url, title string) bool {
	created := make(chan bool, 1)
	go func() {
		// WebView2 owns a Win32 message loop, which must stay on one thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		w := webview2.NewWithOptions(webview2.WebViewOptions{
			WindowOptions: webview2.WindowOptions{Title: title, Width: 1280, Height: 860, Center: true},
			AutoFocus:     true,
		})
		if w == nil {
			created <- false
			return
		}
		defer w.Destroy()
		w.SetSize(1280, 860, webview2.HintNone)
		w.Navigate(url)
		closed := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				w.Terminate()
			case <-closed:
			}
		}()
		created <- true
		w.Run()
		close(closed)
	}()
	return <-created
}

// Package host shows the dashboard as a desktop window when this machine has
// the WebView2 runtime, and says so when it does not. It never becomes the
// server: the loopback dashboard keeps its own bearer and one-time link, and
// the window is only a second client of it.
package host

// Window reports whether this build can show the dashboard natively. A false
// answer means the caller opens the default browser instead.
func Window() bool { return windowAvailable() }

//go:build !darwin

package desktop

import "errors"

// Run returns an unsupported platform error on non-macOS targets.
func Run(title, url string, width, height int, onShutdown func()) error {
	return errors.New("native desktop window mode is currently supported on macOS only")
}

// RequestQuit is a no-op on non-macOS targets.
func RequestQuit() {}

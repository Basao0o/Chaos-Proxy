//go:build darwin

package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit

#include <stdlib.h>

void runCocoaDesktop(const char *cTitle, const char *cURL, int width, int height);
void terminateCocoaDesktop(void);
*/
import "C"

import (
	"sync"
	"unsafe"
)

var (
	quitMu sync.Mutex
	onQuit func()
)

//export goOnDesktopQuit
func goOnDesktopQuit() {
	quitMu.Lock()
	fn := onQuit
	onQuit = nil
	quitMu.Unlock()
	if fn != nil {
		fn()
	}
}

// Run opens a native macOS AppKit/WKWebView desktop window and runs the Cocoa event loop.
// Must be called from the locked main OS thread.
func Run(title, url string, width, height int, onShutdown func()) error {
	if width <= 0 {
		width = 1280
	}
	if height <= 0 {
		height = 820
	}

	quitMu.Lock()
	onQuit = onShutdown
	quitMu.Unlock()

	cTitle := C.CString(title)
	cURL := C.CString(url)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cURL))

	C.runCocoaDesktop(cTitle, cURL, C.int(width), C.int(height))
	return nil
}

// RequestQuit signals the native macOS desktop event loop to terminate cleanly.
func RequestQuit() {
	C.terminateCocoaDesktop()
}

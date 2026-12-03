//go:build !windows

package main

import (
	"os"
	"syscall"
)

// serveStopSignals stop serve as Ctrl-C does. systemd stops the user unit
// that starts serve at sign-in with SIGTERM, which would otherwise end serve
// on the spot, its watch lock and its fleet's hand-over with it.
var serveStopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

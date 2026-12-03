package main

import "os"

// serveStopSignals stop serve as Ctrl-C does. Go delivers a closing console
// as SIGTERM on Windows only to a process that asks for it, and serve does
// not, so its window's close ends it as before.
var serveStopSignals = []os.Signal{os.Interrupt}

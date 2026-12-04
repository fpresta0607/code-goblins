package main

import (
	"fmt"
	"io"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// runLeave makes this machine leave the board it works for, as Leave on
// that board's Devices tab asks over SSH: it turns Start at login off, so
// Code Goblins does not start here again, forgets the board, so this
// machine beats no more, and quits as goblins quit does, which saves each
// goblin's place. One that works for no board still does the rest, so a
// leave that did not finish runs again.
func runLeave(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: goblins leave")
		return 2
	}
	if pairingRefused("leave", stderr) {
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := boardStartAtLogin(h).SetStartsAtLogin(false); err != nil {
		fmt.Fprintln(stderr, "goblins leave: Start at login was not turned off:", err)
		return 1
	}
	fmt.Fprintln(stdout, "Start at login is off, so Code Goblins does not start here again.")
	left, err := fleetlink.LeaveBoard(linkDir(h))
	if err != nil {
		fmt.Fprintln(stderr, "goblins leave:", err)
		return 1
	}
	if left == "" {
		fmt.Fprintln(stdout, "This machine works for no board.")
	} else {
		fmt.Fprintf(stdout, "This machine no longer works for the board on %s.\n", left)
	}
	return runQuit(nil, stdout, stderr, runtime)
}

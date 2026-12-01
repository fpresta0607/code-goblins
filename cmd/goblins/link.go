package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// linkDir is where a home keeps its link with the owner's other homes: its
// device key, the links it printed and the machines paired with it, or the
// board it works for.
func linkDir(h home.Home) string { return filepath.Join(h.State, "fleetlink") }

// linkReading is how this home stands, which it tells the board it works
// for with each beat: the goblins it could read running, and its free
// memory where this system reads it.
func linkReading(h home.Home) func() fleetlink.Reading {
	return func() fleetlink.Reading {
		goblins, _ := supervisor.RunningGoblins(h.State)
		reading := fleetlink.Reading{Goblins: len(goblins)}
		if memory, err := supervisor.MachineMemory(); err == nil {
			reading.FreeMemory = memory.Available
		}
		return reading
	}
}

// serveLink links the board this serve answers with the owner's other homes
// that work for it, and this home with the board it works for: board lists
// the machines paired with it, gate hands their calls to its link, and this
// home beats to its board through caller, nil calling it directly, until
// ctx ends.
func serveLink(ctx context.Context, h home.Home, remote *remoteaccess.Manager, board *supervisor.HTTP, gate *remoteaccess.Gate, caller *http.Client, say func(string)) {
	link := &fleetlink.Board{Dir: linkDir(h), Self: remote.Self}
	board.Link = link
	gate.Link = link
	go (&fleetlink.Worker{Dir: linkDir(h), Read: linkReading(h), Caller: caller}).Run(ctx, say)
}

// pairingRefused refuses a pairing in a goblin's or a gate agent's
// terminal: which machines work for his board is the Overlord's choice,
// which the CEO makes on his word.
func pairingRefused(command string, stderr io.Writer) bool {
	if os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "" {
		fmt.Fprintf(stderr, "goblins %s: which machines work for this board is the Overlord's choice, which the CEO makes on his word, never a goblin or a gate agent\n", command)
		return true
	}
	return false
}

func runLink(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	isRemove := len(args) == 2 && args[0] == "remove"
	if len(args) != 0 && !isRemove {
		fmt.Fprintln(stderr, "usage: goblins link | goblins link remove <machine>")
		return 2
	}
	if pairingRefused("link", stderr) {
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	board := &fleetlink.Board{Dir: linkDir(h)}
	if isRemove {
		if err := board.Remove(args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s no longer works for this board: the board refuses its next call.\n", args[1])
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	target, isRunning := remoteTarget(ctx, h)
	remote := boardRemoteAccess(h, target)
	remote.Commands = runtime.tailscale
	status := remote.Status(ctx)
	switch {
	case status.Ready && !isRunning:
		fmt.Fprintln(stderr, "Start Code Goblins on this PC first: its board answers the other machine.")
		return 1
	case !status.Ready:
		fmt.Fprintln(stderr, "Turn remote access on first with goblins remote on: another machine reaches this board through it.")
		if status.Issue != "" {
			fmt.Fprintln(stderr, status.Issue)
		}
		return 1
	}
	link, err := board.NewLink(status.URL)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "On the other machine, with Code Goblins installed and Tailscale signed in to your account, run this within ten minutes:\n\n  goblins join %s\n\nThe link pairs one machine, once.\n", link)
	return 0
}

func runJoin(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: goblins join <link>")
		return 2
	}
	if pairingRefused("join", stderr) {
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	remote := boardRemoteAccess(h, "")
	remote.Commands = runtime.tailscale
	self, err := remote.Self(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "This machine's Tailscale is not ready:", err)
		return 1
	}
	paired, err := fleetlink.Join(ctx, linkDir(h), args[0], self, runtime.linkCaller)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "This machine, %s, now works for the board on %s.\n", paired.Machine, paired.Name)
	if _, isRunning := remoteTarget(ctx, h); !isRunning {
		fmt.Fprintln(stdout, "Start Code Goblins here so the board hears it.")
	}
	return 0
}

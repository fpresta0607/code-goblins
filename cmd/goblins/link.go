package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// linkDir is where a home keeps its link with the owner's other homes.
func linkDir(h home.Home) string { return fleetlink.Dir(h.State) }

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
// that work for it, and this home with the board it works for: gate hands
// their calls to service's side of the link, and this home beats to its
// board through caller, nil calling it directly, and starts what it takes,
// until ctx ends.
func serveLink(ctx context.Context, h home.Home, service *supervisor.Service, gate *remoteaccess.Gate, caller *http.Client, say func(string)) {
	gate.Link = service.Options.Link
	go (&fleetlink.Worker{Dir: linkDir(h), DataDir: h.Data, StateDir: h.State, Read: linkReading(h), Spawn: spawnFromBoard, Caller: caller}).Run(ctx, say)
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

// linkUsage is how goblins link is used.
const linkUsage = "usage: goblins link | goblins link remove <machine> | goblins link runs-on <project> [this-pc|automatic|<machine>] | goblins link cancel <task>"

func runLink(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	isValid := len(args) == 0
	if len(args) > 0 {
		switch args[0] {
		case "remove", "cancel":
			isValid = len(args) == 2
		case "runs-on":
			isValid = len(args) == 2 || len(args) == 3
		}
	}
	if !isValid {
		fmt.Fprintln(stderr, linkUsage)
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
	if len(args) > 0 {
		return runLinkChange(board, args, stdout, stderr, runtime)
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

// runLinkChange cuts a machine off, says or sets where a project's tasks
// run, or takes back a task placed on a machine.
func runLinkChange(board *fleetlink.Board, args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	switch args[0] {
	case "remove":
		if err := board.Remove(args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s no longer works for this board: the board refuses its next call.\n", args[1])
	case "cancel":
		if err := board.Forget(args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s is no longer placed on another machine: goblins spawn starts it where its project runs now.\n", args[1])
	case "runs-on":
		project, err := credentialScope(runtime, args[1])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if len(args) == 3 {
			if err := board.SetRunsOn(project, args[2]); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		where, err := board.RunsOn(project)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		switch where {
		case fleetlink.ThisPC:
			where = "this PC"
		case fleetlink.Automatic:
			where = "the machine with the most free memory, this PC or one in reach"
		}
		fmt.Fprintf(stdout, "New tasks of %s run on %s.\n", project, where)
	}
	return 0
}

// placeElsewhere sends the task a goblins spawn starts to the machine its
// project runs on, when that is not this PC, and says so. A task placed on
// a machine already is refused wherever its project runs now, and one
// whose start failed there is taken back first. A delivery exception is
// approved on the machine that runs the task, so none goes with it.
func placeElsewhere(h home.Home, placement fleetlink.Placement, hasException bool, stdout io.Writer) (bool, error) {
	board := &fleetlink.Board{Dir: linkDir(h)}
	if err := board.Clear(placement.ID); err != nil {
		return false, err
	}
	machine := placement.Machine
	if machine == "" {
		var free uint64
		if memory, err := supervisor.MachineMemory(); err == nil {
			free = memory.Available
		}
		var err error
		if machine, err = board.Where(placement.Project, free); err != nil {
			return false, err
		}
	}
	if machine == "" {
		return false, nil
	}
	if hasException {
		return false, fmt.Errorf("%s runs on %s, which approves its own delivery exceptions: start it without --delivery-exception", placement.ID, machine)
	}
	placement.Machine = machine
	if err := board.Place(placement); err != nil {
		return false, err
	}
	fmt.Fprintf(stdout, "%s goes to %s, whose own goblins spawn starts it. While %s is out of reach it waits, and never starts on this PC instead.\n", placement.ID, machine, machine)
	return true, nil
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

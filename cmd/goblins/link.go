package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/state"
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

// homeLink is both sides of h's link with the owner's other homes: the
// board's, whose tailnet self reads, which its supervisor lists machines
// and places tasks through, and the worker's, which beats to the board h
// works for through caller, nil calling it directly, and starts each task
// it takes with spawn unless h's own start check finds no room.
func homeLink(h home.Home, self func(context.Context) (remoteaccess.Self, error), spawn func(context.Context, []string) (string, error), caller *http.Client) (*fleetlink.Board, *fleetlink.Worker) {
	board := &fleetlink.Board{Dir: linkDir(h), Self: self}
	worker := &fleetlink.Worker{Dir: linkDir(h), DataDir: h.Data, StateDir: h.State, Read: linkReading(h), Admit: func() (string, error) { return startShortfall(h, "") }, Spawn: spawn, Caller: caller}
	return board, worker
}

// serveLink links the board this serve answers with the owner's other homes
// that work for it, and this home with the board it works for: gate hands
// their calls to service's side of the link, and worker beats to the board
// this home works for, telling it how the tasks it started for it stand as
// service reads them and handing service the Overlord's replies to their
// cards, until ctx ends.
func serveLink(ctx context.Context, service *supervisor.Service, worker *fleetlink.Worker, gate *remoteaccess.Gate, say func(string)) {
	gate.Link = service.Options.Link
	worker.Report, worker.Reply = service.RemoteReports, service.TakeReply
	go worker.Run(ctx, say)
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
const linkUsage = "usage: goblins link | goblins link add <address> [--new-host-key] | goblins link leave <machine> | goblins link restart <machine> | goblins link remove <machine> | goblins link runs-on <project> [this-pc|automatic|cloud|claude-cloud|codex-cloud|github-runner|<machine>] | goblins link cancel <task>"

func runLink(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	isValid := len(args) == 0
	if len(args) > 0 {
		switch args[0] {
		case "add":
			isValid = len(args) == 2 || len(args) == 3 && args[2] == "--new-host-key"
		case "leave", "restart", "remove", "cancel":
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
	if len(args) > 0 && (args[0] == "leave" || args[0] == "restart") {
		return runLinkThere(h, board, args[0], args[1], stdout, stderr, runtime)
	}
	isAdd := len(args) > 0 && args[0] == "add"
	if len(args) > 0 && !isAdd {
		return runLinkChange(board, args, stdout, stderr, runtime)
	}
	within := time.Minute
	if isAdd {
		within = addWithin
	}
	ctx, cancel := context.WithTimeout(context.Background(), within)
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
	if isAdd {
		board.Self = remote.Self
		return runLinkAdd(ctx, board, status.URL, args[1], len(args) == 3, stdout, stderr, runtime)
	}
	link, err := board.NewLink(status.URL)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "On the other machine, with Code Goblins installed and Tailscale signed in to your account, run this within ten minutes:\n\n  goblins join %s\n\nThe link pairs one machine, once.\n", link)
	return 0
}

// addWithin bounds goblins link add, whose install on the other machine
// sets up its gate and crawler as an install here does.
const addWithin = 15 * time.Minute

// runLinkAdd adds the machine at address to board, whose private origin
// is origin, with no visit there, over his own SSH: it puts this program,
// the home's build, there when the machine runs another, and pairs it.
// isNewHostKey takes the machine's new host key, which he accepted.
func runLinkAdd(ctx context.Context, board *fleetlink.Board, origin, address string, isNewHostKey bool, stdout, stderr io.Writer, runtime commandRuntime) int {
	program, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	name, err := board.Add(ctx, address, fleetlink.Addition{
		Origin:       origin,
		Build:        fleetlink.Build{Path: program, Version: "goblins " + version},
		SSH:          linkSSH(board, runtime),
		IsNewHostKey: isNewHostKey,
		Say:          func(line string) { fmt.Fprintln(stdout, line) },
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "%s works for this board now. Settings lists it under Devices.\n", name)
	return 0
}

// runLinkThere runs the machine named name's own goblins leave or goblins
// restart, as action names, over his own SSH at the address it was added
// by. Its leave turns its Start at login off, forgets the board and quits,
// and then the board drops it. Its restart saves each working goblin's place
// and starts Code Goblins there again, and it stays paired. Remote access
// need not be on, since the board makes the call. It waits a minute past the
// longest that the leave's quit waits there, and for a restart past its save,
// its end of what is stuck and its minute for Code Goblins to start again.
func runLinkThere(h home.Home, board *fleetlink.Board, action, name string, stdout, stderr io.Writer, runtime commandRuntime) int {
	within, there := quitWait+time.Minute, board.Leave
	if action == "restart" {
		within, there = restartSaveWait+restartEndWait+2*time.Minute, board.Restart
	}
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	remote := boardRemoteAccess(h, "")
	remote.Commands = runtime.tailscale
	board.Self = remote.Self
	if err := there(ctx, name, fleetlink.Reaching{SSH: linkSSH(board, runtime), Say: func(line string) { fmt.Fprintln(stdout, line) }}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// linkSSH is his own SSH as the board reaches a machine with it, pinning
// each machine's host key in the board's home.
func linkSSH(board *fleetlink.Board, runtime commandRuntime) fleetlink.SSH {
	runner := runtime.ssh
	if runner == nil {
		runner = execx.OSRunner{}
	}
	return fleetlink.SSH{Runner: runner, Dir: openSSHDir(), KnownHosts: filepath.Join(board.Dir, "known_hosts")}
}

// openSSHDir is the folder of Windows' own OpenSSH client, which his
// keys and agent are set up for, even where another ssh comes first on
// PATH, such as Git's. Elsewhere ssh is found on PATH.
func openSSHDir() string {
	if goruntime.GOOS != "windows" {
		return ""
	}
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH")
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
		case fleetlink.Cloud, fleetlink.ClaudeCloud, fleetlink.CodexCloud, fleetlink.GitHubRunner:
			fmt.Fprintf(stdout, "New tasks of %s go to %s, which goblins route previews; they start on this PC until a cloud place can start them (#3400).\n", project, where)
			return 0
		}
		fmt.Fprintf(stdout, "New tasks of %s run on %s.\n", project, where)
	}
	return 0
}

// placeElsewhere sends the task a goblins spawn starts to the machine its
// project runs on, when that is not this PC, and says so. A task placed on
// a machine already is refused wherever its project runs now, and one
// whose start failed there is taken back, once this spawn is not refused.
// A delivery exception is approved on the machine that runs the task, so
// none goes with it, and a task with a record on this PC runs here already,
// so it goes to no other.
func placeElsewhere(h home.Home, checkout string, placement fleetlink.Placement, hasException bool, stdout io.Writer, runtime commandRuntime) (bool, error) {
	board := &fleetlink.Board{Dir: linkDir(h)}
	machine := placement.Machine
	if fleetlink.IsCloud(machine) {
		return false, fmt.Errorf("%s names a cloud place. Select it in the brief or the project's Runs on setting", machine)
	}
	if machine == "" {
		staysHere, err := cloudStartPreflight(context.Background(), h, placement.ID, checkout, placement.Brief, runtime)
		if err != nil {
			return false, err
		}
		if staysHere {
			return false, board.Clear(placement.ID)
		}
		var free uint64
		if memory, err := supervisor.MachineMemory(); err == nil {
			free = memory.Available
		}
		if machine, err = board.Where(placement.Project, free); err != nil {
			return false, err
		}
	}
	if machine == "" {
		return false, board.Clear(placement.ID)
	}
	if hasException {
		return false, fmt.Errorf("%s runs on %s, which approves its own delivery exceptions: start it without --delivery-exception", placement.ID, machine)
	}
	switch _, err := os.Stat(state.TaskMetaPath(h.State, placement.ID)); {
	case err == nil:
		return false, fmt.Errorf("%s runs on this PC already, so it goes to no other machine", placement.ID)
	case !errors.Is(err, os.ErrNotExist):
		return false, err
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

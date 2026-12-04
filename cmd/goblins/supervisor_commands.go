package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// stopTimeout bounds the wait for a supervisor asked to stop, and stopPoll is
// how often goblins stop looks.
var (
	stopTimeout = 30 * time.Second
	stopPoll    = 250 * time.Millisecond
)

// runStatus says whether the supervisor runs and, when it does, where its
// board is, what the fleet is doing and its pid. It exits 1 when none runs,
// so a script can test for it.
func runStatus(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: goblins status")
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	record, err := readBoardRecord(h.State)
	if err != nil {
		fmt.Fprintln(stdout, "The supervisor is not running; goblins starts it.")
		return 1
	}
	if err := boardAlive(context.Background(), record); err != nil {
		fmt.Fprintln(stdout, "The supervisor is not running; goblins starts it.")
		return 1
	}
	fmt.Fprintf(stdout, "  board   %s\n  status  %s\n  pid     %d\n", record.URL, boardStatus(context.Background(), record.URL), record.PID)
	printCloudStatus(stdout, h.State, quotaClock(runtime))
	return 0
}

// printCloudStatus names the tasks at cloud places the board shows at now:
// how many are at each place, then each with its state and the pull request
// it opened, a failed or stopped one for a day after it ended. Records that
// cannot be read are named and change nothing else.
func printCloudStatus(stdout io.Writer, stateDir string, now time.Time) {
	records, err := cloudplace.Records(stateDir)
	if err != nil {
		fmt.Fprintf(stdout, "  cloud   unreadable: %s\n", strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	shown := slices.DeleteFunc(records, func(record cloudplace.Record) bool { return !record.IsShown(now) })
	if len(shown) == 0 {
		return
	}
	var counts []string
	for _, place := range []string{fleetlink.ClaudeCloud, fleetlink.CodexCloud, fleetlink.GitHubRunner} {
		count := 0
		for _, record := range shown {
			if record.Place == place {
				count++
			}
		}
		if count > 0 {
			counts = append(counts, fmt.Sprintf("%s %d", cloudplace.PlaceName(place), count))
		}
	}
	noun := "tasks"
	if len(shown) == 1 {
		noun = "task"
	}
	fmt.Fprintf(stdout, "  cloud   %d %s: %s\n", len(shown), noun, strings.Join(counts, ", "))
	for _, record := range shown {
		line := fmt.Sprintf("          %s in %s, %s", record.Task, cloudplace.PlaceName(record.Place), record.State)
		if record.PullRequest != "" {
			line += ", " + record.PullRequest
		}
		fmt.Fprintln(stdout, line)
	}
}

// runStop stops the supervisor: it asks the one its board record names to
// stop, as Ctrl-C would, and waits until its board no longer answers. With
// --force it ends the supervisor's whole process tree instead, for one that
// does not stop when asked.
func runStop(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	f := flag.NewFlagSet("stop", flag.ContinueOnError)
	f.SetOutput(stderr)
	force := f.Bool("force", false, "end the supervisor's process tree instead of asking it to stop")
	if !parseFlags(f, args) {
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx := context.Background()
	record, err := readBoardRecord(h.State)
	if err != nil {
		fmt.Fprintln(stdout, "The supervisor is not running.")
		return 0
	}
	if err := boardAlive(ctx, record); err != nil {
		// Nothing answers where the record points: its supervisor ended
		// without removing it.
		removeBoardRecord(h.State, record.PID)
		fmt.Fprintln(stdout, "The supervisor is not running.")
		return 0
	}
	if *force {
		// A forced stop leaves the fleet running, as a stop does: only the
		// supervisor's own processes end.
		held, err := fleetjob.Hold(h.State)
		switch {
		case err == nil:
			defer held.Close()
			if err := held.Release(); err != nil {
				fmt.Fprintf(stderr, "goblins: the supervisor (pid %d) was left running, since its fleet could not be left running without it: %v\n", record.PID, err)
				return 1
			}
		case !errors.Is(err, fleetjob.ErrNoFleet):
			fmt.Fprintf(stderr, "goblins: the supervisor (pid %d) was left running, since its fleet could not be held to leave it running without it: %v\n", record.PID, err)
			return 1
		}
		running := serveProcess{pid: record.PID}
		running.start, _ = proc.StartTime(record.PID)
		if err := runtime.killTree(record.PID); err != nil {
			if held != nil && awaitExit(running, 10*time.Second) {
				removeBoardRecord(h.State, record.PID)
				fmt.Fprintf(stderr, "goblins: the supervisor (pid %d) was ended and its fleet runs on, but not everything it ran could be ended: %v\n", record.PID, err)
				return 1
			}
			fmt.Fprintf(stderr, "goblins: the supervisor (pid %d) could not be ended: %v\n", record.PID, err)
			if held != nil {
				if err := held.Arm(); err != nil {
					fmt.Fprintf(stderr, "goblins: the fleet no longer ends with that supervisor until it starts again: %v\n", err)
				}
			}
			return 1
		}
		removeBoardRecord(h.State, record.PID)
		fmt.Fprintf(stdout, "The supervisor (pid %d) was ended.\n", record.PID)
		return 0
	}
	if err := supervisor.RequestStop(h.State, record.PID); err != nil {
		fmt.Fprintf(stderr, "goblins: the supervisor could not be asked to stop: %v\n", err)
		return 1
	}
	for deadline := time.Now().Add(stopTimeout); time.Now().Before(deadline); time.Sleep(stopPoll) {
		if err := boardAlive(ctx, record); err != nil {
			fmt.Fprintf(stdout, "The supervisor (pid %d) stopped.\n", record.PID)
			return 0
		}
	}
	fmt.Fprintf(stderr, "goblins: the supervisor (pid %d) did not stop within %s; goblins stop --force ends it\n", record.PID, stopTimeout)
	return 1
}

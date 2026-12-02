package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// quitWait bounds how long goblins quit waits for the quit to end: each
// working goblin writes its handoff before it pauses, as before a restart,
// which takes minutes on a loaded machine. quitLook is how often it looks.
var (
	quitWait = 15 * time.Minute
	quitLook = time.Second
)

// runQuit quits Code Goblins: it asks the supervisor, which quits only for a
// terminal of the Overlord's own, waits for every working goblin to save its
// place and every process the fleet started to end, and prints what ended
// and how much memory came back.
func runQuit(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	f := flag.NewFlagSet("quit", flag.ContinueOnError)
	f.SetOutput(stderr)
	if !parseFlags(f, args) {
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	record, err := readBoardRecord(h.State)
	if err == nil {
		err = boardAlive(context.Background(), record)
	}
	if err != nil {
		fmt.Fprintln(stdout, "Code Goblins is not running, so there is nothing to quit. If goblins stop left goblins running, open Code Goblins, then quit it.")
		return 0
	}
	started, isStartRead := proc.StartTime(record.PID)
	instance, instanceErr := lock.InstanceOf(record.PID)
	hostname, _ := os.Hostname()
	running := lock.Info{PID: record.PID, Start: started, Instance: instance, Hostname: hostname}
	isIdentified := isStartRead && instanceErr == nil
	asked := time.Now()
	if err := runtime.quitRequest()(h); err != nil {
		fmt.Fprintln(stderr, "goblins quit: "+err.Error())
		return 1
	}
	fmt.Fprintln(stdout, "Code Goblins is quitting: each working goblin saves its place, then every process the fleet started ends.")
	if isMember, err := fleetjob.Contains(h.State, os.Getpid()); err == nil && isMember {
		fmt.Fprintln(stdout, "This terminal is one the fleet started, so it ends with the fleet. The desktop window says what ended.")
	}
	for deadline := asked.Add(quitWait); time.Now().Before(deadline); time.Sleep(quitLook) {
		isStopped := isIdentified && !running.Alive()
		if quit, err := supervisor.ReadQuit(h.State); err == nil && quit.State == "ended" && quit.At.After(asked) {
			fmt.Fprintln(stdout, quit.Report)
			return 0
		}
		if isStopped {
			fmt.Fprintln(stderr, "goblins quit: the supervisor stopped before the quit ended, so what it had not ended yet runs on. Open Code Goblins, then quit it again.")
			return 1
		}
	}
	fmt.Fprintf(stderr, "goblins quit: the quit had not ended after %s. The board says how far it got.\n", quitWait)
	return 1
}

// quitRequest is how the command asks for the quit: over the supervisor's
// pipe, unless the runtime names another way.
func (r commandRuntime) quitRequest() func(h home.Home) error {
	if r.requestQuit != nil {
		return r.requestQuit
	}
	return supervisor.RequestQuit
}

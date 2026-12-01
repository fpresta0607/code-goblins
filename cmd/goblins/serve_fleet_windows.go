package main

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// adoptEvery is how often the supervisor puts in its fleet what a goblin's
// terminal started outside it.
const adoptEvery = time.Minute

// serveFleet makes this supervisor the owner of h's fleet (fleetjob.Own):
// every process it starts from now on, and every goblin's host however it
// starts, runs in the home's job, which ends them all when this process
// ends without letting go of them first. A host an earlier build started
// outside the job is put in it now and once a minute, with what its terminal
// started that left the terminal's own job. It returns when the fleet before
// this one had ended with every process in it, or zero where it had not
// (fleetjob.Owner.IsAfterEnd), and leave, which a supervisor that stops
// calls so the fleet runs on, as goblins stop and an update leave it, and
// which lets go of it the first time only. A supervisor that cannot own the
// fleet says why and runs without one.
func serveFleet(ctx context.Context, h home.Home, stderr io.Writer) (time.Time, func()) {
	asked := time.Now()
	owner, err := fleetjob.Own(h.State)
	if err != nil {
		fmt.Fprintf(stderr, "goblins serve: this board owns no fleet, so its end leaves every goblin running: %v\n", err)
		return time.Time{}, func() {}
	}
	var ended time.Time
	if owner.IsAfterEnd() {
		ended = asked
	}
	adoptHosts(h)
	go func() {
		tick := time.NewTicker(adoptEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				adoptHosts(h)
			}
		}
	}()
	return ended, sync.OnceFunc(func() {
		if err := owner.Release(); err != nil {
			fmt.Fprintf(stderr, "goblins serve: the fleet may end with this supervisor, since its job could not be left running: %v\n", err)
		}
	})
}

// adoptHosts puts each running terminal host of h in its fleet, with every
// process under it, by the host's record. A host started before there was a
// fleet, or before the supervisor began, is outside it, and so is what its
// terminal ran in the background, which leaves the terminal's own job. A
// process held in another job stays out: the terminal's program, which ends
// with its host, is one, and so is a host a supervisor stopped before this
// one left running (docs/native-board.md).
func adoptHosts(h home.Home) {
	ids, err := host.RecordIDs(h.State)
	if err != nil {
		return
	}
	processes, err := proc.Processes()
	if err != nil {
		return
	}
	for _, id := range ids {
		record, err := host.ReadRecord(h.State, id)
		if err != nil || !host.Running(record) {
			continue
		}
		tree, err := proc.Tree(processes, record.HostPID)
		if err != nil || tree[0].Start.After(record.Started) {
			continue
		}
		for _, process := range tree {
			_ = fleetjob.Join(h.State, process.PID, process.Start)
		}
	}
}

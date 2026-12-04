package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/installbase"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// The owner's word on 2026-12-03 (#3314): Leave stops Code Goblins on a
// machine, keeps it from starting again and unpairs it. goblins link leave
// reaches the desk at the address it was added by, where the desk's own
// goblins leave turns Start at login off, forgets the board and quits, and
// then the board drops the desk. The desk runs a real supervisor, which
// takes the quit from his SSH session there as his own and ends its fleet.
// A leave run again there finds no board.
func TestGoblinsLinkLeaveStopsTheDeskThereAndDropsIt(t *testing.T) {
	// Arrange
	board, desk := testHome(t), testHome(t)
	var hasFleetEnded atomic.Bool
	deps, overSSH, deskSupervisor := deskWithSupervisor(t, board, desk, supervisor.Options{
		Fleet: &supervisor.Fleet{End: func(context.Context) (supervisor.FleetEnd, error) {
			hasFleetEnded.Store(true)
			return supervisor.FleetEnd{Ended: []proc.Entry{{ExeBase: "claude.exe", PID: 5102}}}, nil
		}},
		Dispatch: &supervisor.Dispatch{
			Memory: func() (supervisor.Memory, error) {
				return supervisor.Memory{Available: 8 << 30, CommitAvailable: 8 << 30}, nil
			},
			Disk: func() (supervisor.Disk, error) { return supervisor.Disk{}, nil },
			Spawn: func(context.Context, []string) (string, error) {
				return "", errors.New("nothing starts on the desk in this test")
			},
		},
	}, os.Getpid())
	var stdout, stderr, again, againStderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"link", "leave", "desk"}, &stdout, &stderr, deps)
	if exit != 0 {
		t.Fatalf("goblins link leave: exit %d, stdout %q, stderr %q; want the desk to leave", exit, stdout.String(), stderr.String())
	}
	select {
	case <-deskSupervisor.Done():
	case <-time.After(time.Minute):
		t.Fatal("the desk's supervisor had not ended a minute after it quit")
	}
	againExit := runWithRuntime([]string{"leave"}, &again, &againStderr, overSSH.deps)

	// Assert
	if !strings.Contains(stdout.String(), "desk: This machine no longer works for the board on home.") || !strings.Contains(stdout.String(), "Ended 1 process: 1 claude.exe.") || !strings.Contains(stdout.String(), "desk left this board.") {
		t.Errorf("goblins link leave printed %q; want the desk's own words, its quit's report and the desk dropped", stdout.String())
	}
	if quit, err := supervisor.ReadQuit(desk.State); err != nil || quit.State != "ended" || !hasFleetEnded.Load() {
		t.Errorf("the desk's quit = %+v, %v, fleet ended %t; want it ended with its fleet", quit, err, hasFleetEnded.Load())
	}
	if _, err := os.Stat(filepath.Join(linkDir(desk), "board.json")); !os.IsNotExist(err) {
		t.Errorf("the desk still keeps the board it worked for: %v", err)
	}
	if choice, err := installbase.ReadStartAtLogin(desk.State); err != nil || choice != installbase.StartAtLoginOff {
		t.Errorf("the desk's Start at login is %q, %v; want it off", choice, err)
	}
	machines, err := (&fleetlink.Board{Dir: linkDir(board)}).Machines()
	if err != nil {
		t.Fatal(err)
	}
	if len(machines) != 0 {
		t.Errorf("the board lists %+v, want the desk dropped", machines)
	}
	if againExit != 0 || !strings.Contains(again.String(), "This machine works for no board.") {
		t.Errorf("goblins leave again: exit %d, stdout %q, stderr %q; want it to find no board", againExit, again.String(), againStderr.String())
	}
}

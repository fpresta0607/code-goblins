package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/installbase"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// workingOnDesk is a worker working on the desk, whose terminal's host is
// this test's process.
func workingOnDesk(t *testing.T, desk home.Home, id string) state.TaskMeta {
	t.Helper()
	meta := state.TaskMeta{ID: id, SpawnGen: "generation-" + id, Backend: "native", Harness: "claude", Project: desk.Root, Worktree: filepath.Join(desk.Root, ".worktrees", id), TaskTmp: filepath.Join(desk.State, "tasktmp", id)}
	if err := state.WriteTaskMeta(desk.State, meta); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(host.Record{ID: id, HostPID: os.Getpid(), Started: time.Now(), Pipe: "fixture", Token: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(desk.State, "hosts", id+".json"), string(data))
	return meta
}

// pauseOnDesk is goblins pause on the desk: it writes the worker's handoff,
// then its pause, as the real one does.
func pauseOnDesk(t *testing.T, desk home.Home, args []string) error {
	meta, err := state.ReadTaskMeta(desk.State, args[1])
	if err != nil {
		return err
	}
	reason, until := args[slices.Index(args, "--reason")+1], args[slices.Index(args, "--until")+1]
	condition, err := state.NewPauseCondition(reason, until, time.Now().UTC())
	if err != nil {
		return err
	}
	record := state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: reason + "-pause", Action: "pause", Phase: "paused", Pause: &condition, Reason: reason, Started: time.Now().UTC(), Updated: time.Now().UTC()}
	record.Handoff = filepath.Join(meta.TaskTmp, "pause-"+reason+".md")
	writeTestFile(t, record.Handoff, "# Handoff of "+meta.ID+"\n")
	record.HandoffSaved = true
	return state.WriteLifecycle(desk.State, record)
}

// The owner's word on 2026-12-03 (#3314): Restart on a machine's row saves
// running work there for at most a minute and starts Code Goblins there
// again over SSH. goblins link restart reaches the desk at the address it was
// added by, where the desk's own goblins restart quits its real supervisor
// from his SSH session, which pauses the working worker with its handoff
// written and ends the fleet, and then starts Code Goblins again in his
// session. The desk stays paired, keeps the board and keeps Start at login.
func TestGoblinsLinkRestartSavesTheDesksWorkAndStartsItAgain(t *testing.T) {
	// Arrange
	board, desk := testHome(t), testHome(t)
	standIn := lastingProgram(120)
	if err := standIn.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = standIn.Process.Kill(); _ = standIn.Wait() })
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
			Spawn: func(_ context.Context, args []string) (string, error) {
				if args[0] == "pause" {
					return "", pauseOnDesk(t, desk, args)
				}
				return "", errors.New("nothing starts on the desk in this test")
			},
		},
	}, standIn.Process.Pid)
	go func() {
		<-deskSupervisor.Done()
		_ = standIn.Process.Kill()
	}()
	meta := workingOnDesk(t, desk, "desk-task")
	var ended []int
	starts := 0
	overSSH.deps.killTree = func(pid int) error {
		ended = append(ended, pid)
		return nil
	}
	overSSH.deps.startAgain = func(home.Home) (bool, error) {
		starts++
		return true, nil
	}
	if err := installbase.WriteStartAtLogin(desk.State, installbase.StartAtLoginOn); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"link", "restart", "desk"}, &stdout, &stderr, deps)

	// Assert
	if exit != 0 {
		t.Fatalf("goblins link restart: exit %d, stdout %q, stderr %q; want the desk to restart", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{"desk: Code Goblins is quitting", "Paused for the quit: desk-task.", "Ended 1 process: 1 claude.exe.", "desk: Code Goblins started again."} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("goblins link restart printed %q; want it to hold %q", stdout.String(), want)
		}
	}
	record, err := state.ReadLifecycle(desk.State, meta.ID)
	if err != nil || record.Phase != "paused" || record.Pause == nil || record.Pause.Reason != "quit" || !record.HandoffSaved {
		t.Errorf("the desk's worker = %+v, %v; want it paused for the quit with its handoff saved", record, err)
	}
	if _, err := os.Stat(record.Handoff); err != nil {
		t.Errorf("the desk's worker's handoff: %v", err)
	}
	if !hasFleetEnded.Load() || len(ended) != 0 || starts != 1 {
		t.Errorf("fleet ended %t, ended by pid %v, started again %d times; want the fleet ended by the quit, nothing ended by its pid and one start", hasFleetEnded.Load(), ended, starts)
	}
	machines, err := (&fleetlink.Board{Dir: linkDir(board)}).Machines()
	if err != nil {
		t.Fatal(err)
	}
	if len(machines) != 1 || machines[0].Name != "desk" {
		t.Errorf("the board lists %+v, want the desk still paired", machines)
	}
	if _, err := os.Stat(filepath.Join(linkDir(desk), "board.json")); err != nil {
		t.Errorf("the desk no longer keeps the board it works for: %v", err)
	}
	if choice, err := installbase.ReadStartAtLogin(desk.State); err != nil || choice != installbase.StartAtLoginOn {
		t.Errorf("the desk's Start at login is %q, %v; want it on still", choice, err)
	}
}

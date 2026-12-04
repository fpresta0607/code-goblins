package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	goruntime "runtime"
	"time"

	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// restartSaveWait is how long goblins restart lets the quit save each
// working goblin's place before it ends what is stuck: the owner's minute
// (#3314).
var restartSaveWait = time.Minute

// restartEndWait is how long a supervisor whose quit ended may take to end
// by itself, a few seconds past the board it keeps serving after its quit,
// before goblins restart ends it by its pid.
var restartEndWait = 15 * time.Second

// runRestart starts Code Goblins again on this machine, as the board's
// Restart does over SSH: it asks the supervisor to quit, which saves each
// working goblin's place, ends a supervisor whose quit has not ended after
// restartSaveWait or that does not answer, by its pid, and then starts Code
// Goblins again in his session.
func runRestart(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: goblins restart")
		return 2
	}
	if os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "" {
		fmt.Fprintln(stderr, "goblins restart: restarting Code Goblins is the Overlord's, never a goblin or a gate agent's")
		return 2
	}
	if goruntime.GOOS != "windows" {
		fmt.Fprintln(stderr, "goblins restart: Code Goblins restarts this way on Windows alone for now")
		return 1
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := stopForRestart(h, stdout, runtime); err != nil {
		fmt.Fprintln(stderr, "goblins restart: "+err.Error())
		return 1
	}
	isStarted, err := runtime.startAgain(h)
	switch {
	case err != nil:
		fmt.Fprintln(stderr, "goblins restart: Code Goblins did not start again: "+err.Error())
		return 1
	case !isStarted:
		fmt.Fprintln(stdout, "Code Goblins did not start in a signed-in session here, so it starts again at the next sign-in.")
	default:
		fmt.Fprintln(stdout, "Code Goblins started again.")
	}
	return 0
}

// stopForRestart stops the supervisor of h for a restart and says how: by
// its quit, which saves each working goblin's place, or by its pid once the
// quit has not ended after restartSaveWait, or at once when its pipe gives
// no answer while its process runs. A supervisor that refuses the quit keeps
// running, unless its own quit is under way, which it waits for. The
// supervisor's end ends the fleet it started, since its job ends the fleet's
// processes with it.
func stopForRestart(h home.Home, stdout io.Writer, runtime commandRuntime) error {
	record, err := readBoardRecord(h.State)
	if err != nil {
		fmt.Fprintln(stdout, "Code Goblins was not running here.")
		return nil
	}
	// The supervisor holds the watcher lock for as long as it runs, whose
	// record names it by its start as well as its pid: a supervisor that
	// ended can leave its board record behind, and another program take its
	// pid.
	running, err := lock.ReadNamed(h.State, ".watch.lock")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the supervisor's lock could not be read: %w", err)
	}
	if err != nil || running.PID != record.PID || !running.Alive() {
		fmt.Fprintln(stdout, "Code Goblins was not running here.")
		return nil
	}
	asked := time.Now()
	if err := runtime.quitRequest()(h); err != nil {
		var refusal supervisor.Refusal
		if !errors.As(err, &refusal) {
			fmt.Fprintf(stdout, "The supervisor (pid %d) did not take the quit, so it ends now, and every process the fleet started with it: %v\n", record.PID, err)
			return endForRestart(*running, runtime)
		}
		if quit, err := supervisor.ReadQuit(h.State); err != nil || quit.State != "quitting" || !quit.At.After(running.Start) {
			return refusal
		}
	}
	fmt.Fprintln(stdout, "Code Goblins is quitting: each working goblin saves its place, then every process the fleet started ends.")
	// A supervisor that ends lets go of its lock, and one that died holds it
	// no longer either.
	isSupervisor := func() bool { return lock.HeldByNamed(h.State, ".watch.lock", running.PID) }
	for deadline := asked.Add(restartSaveWait); time.Now().Before(deadline); time.Sleep(quitLook) {
		isStopped := !isSupervisor()
		if quit, err := supervisor.ReadQuit(h.State); err == nil && quit.State == "ended" && quit.At.After(asked) {
			fmt.Fprintln(stdout, quit.Report)
			for ended := time.Now().Add(restartEndWait); time.Now().Before(ended); time.Sleep(quitLook) {
				if !isSupervisor() {
					return nil
				}
			}
			return endForRestart(*running, runtime)
		}
		if isStopped {
			fmt.Fprintln(stdout, "The supervisor stopped before its quit ended, so what it had not ended yet ended with it.")
			return nil
		}
	}
	fmt.Fprintf(stdout, "The quit had not saved every place after %s, so the supervisor (pid %d) ends now, and every process the fleet started with it.\n", restartSaveWait, record.PID)
	return endForRestart(*running, runtime)
}

// endForRestart ends the supervisor running and every process under it, by
// its pid, which ends the fleet it started too. One that ended already is
// left as it is, and one whose process cannot be read is never ended.
func endForRestart(running lock.Info, runtime commandRuntime) error {
	switch {
	case !running.Alive():
		return nil
	case !running.VerifiedAlive():
		return fmt.Errorf("the supervisor (pid %d) could not be read, so it was not ended by its pid", running.PID)
	}
	if err := runtime.killTree(running.PID); err != nil && running.Alive() {
		return fmt.Errorf("the supervisor (pid %d) could not be ended: %w", running.PID, err)
	}
	return nil
}

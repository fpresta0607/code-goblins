package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// restartRuntime is quitRuntime's home, whose supervisor quits as quit
// says and holds the watcher lock as a supervisor does, with ends recording
// each pid ended and ending the stand-in, and starts counting each start
// again in his session, which says isStarted.
func restartRuntime(t *testing.T, isStarted bool, quit func(h home.Home, board *exec.Cmd) error) (commandRuntime, home.Home, *int, *[]int, *int) {
	t.Helper()
	asTheCEO(t)
	runtime, h, asks := quitRuntime(t, quit)
	record, err := readBoardRecord(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.AcquireNamedOwner(h.State, ".watch.lock", record.PID, "exclusive-spawn"); err != nil {
		t.Fatal(err)
	}
	var ended []int
	runtime.killTree = func(pid int) error {
		ended = append(ended, pid)
		if pid != record.PID {
			return nil
		}
		process, err := os.FindProcess(pid)
		if err != nil {
			return err
		}
		return process.Kill()
	}
	starts := 0
	runtime.startAgain = func(home.Home) (bool, error) {
		starts++
		return isStarted, nil
	}
	return runtime, h, asks, &ended, &starts
}

func restartCommand(runtime commandRuntime, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	exit := runWithRuntime(append([]string{"restart"}, args...), &stdout, &stderr, runtime)
	return exit, stdout.String(), stderr.String()
}

// waitBrieflyToRestart makes goblins restart look often and give the save a
// moment rather than a minute.
func waitBrieflyToRestart(t *testing.T) {
	t.Helper()
	waitBriefly(t)
	save := restartSaveWait
	restartSaveWait = time.Second
	t.Cleanup(func() { restartSaveWait = save })
}

// The owner's word on 2026-12-03 (#3314): Restart saves running work for at
// most a minute, then starts Code Goblins there again, even when it is
// stuck. goblins restart asks the supervisor to quit, which saves each
// worker's place, prints what the quit did, and starts Code Goblins again in
// his session. Nobody signed in there starts it at the next sign-in.
func TestGoblinsRestartSavesEachPlaceThenStartsCodeGoblinsAgain(t *testing.T) {
	for _, c := range []struct {
		name      string
		isStarted bool
		want      string
	}{
		{name: "in his session", isStarted: true, want: "Code Goblins started again.\n"},
		{name: "with nobody signed in", want: "Code Goblins did not start in a signed-in session here, so it starts again at the next sign-in.\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			waitBrieflyToRestart(t)
			runtime, _, asks, ended, starts := restartRuntime(t, c.isStarted, func(h home.Home, board *exec.Cmd) error {
				go func() {
					time.Sleep(200 * time.Millisecond)
					writeQuit(t, h, supervisor.Quit{State: "ended", At: time.Now().UTC(), Report: quitReport})
					_ = board.Process.Kill()
				}()
				return nil
			})

			// Act
			exit, stdout, stderr := restartCommand(runtime)

			// Assert
			if exit != 0 || stderr != "" {
				t.Fatalf("goblins restart = %d, stdout %q, stderr %q, want it to restart", exit, stdout, stderr)
			}
			if *asks != 1 || *starts != 1 || len(*ended) != 0 {
				t.Errorf("goblins restart asked the quit %d times, started again %d times and ended %v, want once, once and nothing", *asks, *starts, *ended)
			}
			if want := quitReport + "\n" + c.want; !strings.HasSuffix(stdout, want) {
				t.Errorf("goblins restart printed\n%s\nwant it to end with\n%s", stdout, want)
			}
		})
	}
}

// A supervisor whose quit has not ended after the minute, or whose pipe gives
// no answer to the quit, whether its board answers or not, is stuck: goblins
// restart ends it by its pid, whose end ends the fleet it started, then
// starts Code Goblins again.
func TestGoblinsRestartEndsAStuckSupervisorByItsPid(t *testing.T) {
	unanswered := errors.New("the supervisor gave no answer to the run request")
	for _, c := range []struct {
		name         string
		isUnanswered bool
		quitErr      error
		want         string
	}{
		{name: "a quit that does not end", want: "had not saved every place after 1s"},
		{name: "a pipe that gives no answer", quitErr: unanswered, want: "did not take the quit"},
		{name: "a board and a pipe that give no answer", isUnanswered: true, quitErr: unanswered, want: "did not take the quit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			waitBrieflyToRestart(t)
			runtime, h, asks, ended, starts := restartRuntime(t, true, func(home.Home, *exec.Cmd) error { return c.quitErr })
			record, err := readBoardRecord(h.State)
			if err != nil {
				t.Fatal(err)
			}
			if c.isUnanswered {
				record.URL = "http://127.0.0.1:1"
				if err := writeBoardRecord(h.State, record); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			exit, stdout, stderr := restartCommand(runtime)

			// Assert
			if exit != 0 || stderr != "" {
				t.Fatalf("goblins restart = %d, stdout %q, stderr %q, want it to restart", exit, stdout, stderr)
			}
			if *asks != 1 || len(*ended) != 1 || (*ended)[0] != record.PID || *starts != 1 {
				t.Errorf("goblins restart asked the quit %d times, ended %v and started again %d times, want once, the supervisor pid %d and once", *asks, *ended, *starts, record.PID)
			}
			if !strings.Contains(stdout, c.want) || !strings.HasSuffix(stdout, "Code Goblins started again.\n") {
				t.Errorf("goblins restart printed %q, want it to say %q and that Code Goblins started again", stdout, c.want)
			}
		})
	}
}

// A supervisor that answers the quit with a refusal is not stuck. One whose
// own quit is under way already saves each place as goblins restart's own
// would, so goblins restart waits for it. One that refuses for any other
// reason, such as a PC restart under way, keeps running, and goblins restart
// says why and starts nothing.
func TestGoblinsRestartEndsNoSupervisorThatAnswersItsQuit(t *testing.T) {
	t.Run("a quit under way already", func(t *testing.T) {
		// Arrange
		waitBrieflyToRestart(t)
		runtime, _, asks, ended, starts := restartRuntime(t, true, func(h home.Home, board *exec.Cmd) error {
			writeQuit(t, h, supervisor.Quit{State: "quitting", At: time.Now().UTC()})
			go func() {
				time.Sleep(200 * time.Millisecond)
				writeQuit(t, h, supervisor.Quit{State: "ended", At: time.Now().UTC(), Report: quitReport})
				_ = board.Process.Kill()
			}()
			return supervisor.Refusal("Code Goblins is quitting already")
		})

		// Act
		exit, stdout, stderr := restartCommand(runtime)

		// Assert
		if exit != 0 || stderr != "" || !strings.HasSuffix(stdout, quitReport+"\nCode Goblins started again.\n") {
			t.Fatalf("goblins restart = %d, stdout %q, stderr %q, want it to wait for the quit under way and start again", exit, stdout, stderr)
		}
		if *asks != 1 || len(*ended) != 0 || *starts != 1 {
			t.Errorf("goblins restart asked the quit %d times, ended %v and started again %d times, want once, nothing and once", *asks, *ended, *starts)
		}
	})
	t.Run("a refusal", func(t *testing.T) {
		// Arrange
		waitBrieflyToRestart(t)
		runtime, _, _, ended, starts := restartRuntime(t, true, func(home.Home, *exec.Cmd) error {
			return supervisor.Refusal("The PC is restarting, which ends every program already")
		})

		// Act
		exit, _, stderr := restartCommand(runtime)

		// Assert
		if exit != 1 || stderr != "goblins restart: The PC is restarting, which ends every program already\n" || len(*ended) != 0 || *starts != 0 {
			t.Errorf("goblins restart = %d, stderr %q, ended %v, started %d times; want the refusal, nothing ended and no start", exit, stderr, *ended, *starts)
		}
	})
}

// goblins restart knows the supervisor by the watcher lock it holds for as
// long as it runs, which names it by its start as well as its pid, and never
// by a board record alone, which a supervisor that ended leaves behind for
// another program to take its pid. A board slow to answer is not stuck while
// its pipe takes the quit, and a supervisor that cannot be read is neither
// ended by its pid nor started beside.
func TestGoblinsRestartKnowsItsSupervisorByTheLockItHolds(t *testing.T) {
	quitEnds := func(h home.Home, board *exec.Cmd) error {
		go func() {
			time.Sleep(200 * time.Millisecond)
			writeQuit(t, h, supervisor.Quit{State: "ended", At: time.Now().UTC(), Report: quitReport})
			_ = board.Process.Kill()
		}()
		return nil
	}
	unanswered := func(home.Home, *exec.Cmd) error {
		return errors.New("the supervisor gave no answer to the run request")
	}
	for _, c := range []struct {
		name       string
		isUnheld   bool
		holder     func(*lock.Info)
		quit       func(h home.Home, board *exec.Cmd) error
		wantExit   int
		want       string
		wantErr    string
		wantAsks   int
		wantStarts int
	}{
		{name: "a board record whose pid another program holds now", holder: func(holder *lock.Info) { holder.Start = holder.Start.Add(-time.Hour) }, quit: unanswered, want: "Code Goblins was not running here.\nCode Goblins started again.\n", wantStarts: 1},
		{name: "a board record whose supervisor holds no lock", isUnheld: true, quit: unanswered, want: "Code Goblins was not running here.\nCode Goblins started again.\n", wantStarts: 1},
		{name: "a board slow to answer whose pipe takes the quit", quit: quitEnds, want: quitReport + "\nCode Goblins started again.\n", wantAsks: 1, wantStarts: 1},
		{name: "a supervisor that cannot be read", holder: func(holder *lock.Info) { holder.Hostname = "another-pc" }, quit: unanswered, wantExit: 1, wantErr: "could not be read, so it was not ended by its pid", wantAsks: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			waitBrieflyToRestart(t)
			runtime, h, asks, ended, starts := restartRuntime(t, true, c.quit)
			record, err := readBoardRecord(h.State)
			if err != nil {
				t.Fatal(err)
			}
			record.URL = "http://127.0.0.1:1"
			if err := writeBoardRecord(h.State, record); err != nil {
				t.Fatal(err)
			}
			watchLock := filepath.Join(h.State, ".watch.lock")
			if c.isUnheld {
				if err := os.Remove(watchLock); err != nil {
					t.Fatal(err)
				}
			}
			if c.holder != nil {
				holder, err := lock.ReadNamed(h.State, ".watch.lock")
				if err != nil {
					t.Fatal(err)
				}
				c.holder(holder)
				data, err := json.Marshal(holder)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(watchLock, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			exit, stdout, stderr := restartCommand(runtime)

			// Assert
			if exit != c.wantExit || !strings.HasSuffix(stdout, c.want) || !strings.Contains(stderr, c.wantErr) || (c.wantErr == "") != (stderr == "") {
				t.Fatalf("goblins restart = %d, stdout %q, stderr %q, want %d, stdout ending %q and stderr saying %q", exit, stdout, stderr, c.wantExit, c.want, c.wantErr)
			}
			if *asks != c.wantAsks || len(*ended) != 0 || *starts != c.wantStarts {
				t.Errorf("goblins restart asked the quit %d times, ended %v and started again %d times, want %d, nothing and %d", *asks, *ended, *starts, c.wantAsks, c.wantStarts)
			}
		})
	}
}

// With no supervisor running, there is nothing to save: goblins restart
// starts Code Goblins again.
func TestGoblinsRestartStartsCodeGoblinsWhenNothingRuns(t *testing.T) {
	// Arrange
	waitBrieflyToRestart(t)
	runtime, h, asks, ended, starts := restartRuntime(t, true, func(home.Home, *exec.Cmd) error { return nil })
	if err := os.Remove(boardRecordPath(h.State)); err != nil {
		t.Fatal(err)
	}

	// Act
	exit, stdout, stderr := restartCommand(runtime)

	// Assert
	if exit != 0 || stderr != "" || stdout != "Code Goblins was not running here.\nCode Goblins started again.\n" {
		t.Fatalf("goblins restart = %d, stdout %q, stderr %q, want it to start Code Goblins", exit, stdout, stderr)
	}
	if *asks != 0 || len(*ended) != 0 || *starts != 1 {
		t.Errorf("goblins restart asked the quit %d times, ended %v and started again %d times, want none, nothing and once", *asks, *ended, *starts)
	}
}

// Restarting Code Goblins is the owner's, so a worker's or gate agent's
// terminal is refused before anything stops, and a start that fails says
// why.
func TestGoblinsRestartIsRefusedInAWorkersTerminalAndSaysWhyAStartFailed(t *testing.T) {
	t.Run("a worker's terminal", func(t *testing.T) {
		// Arrange
		runtime, _, asks, ended, starts := restartRuntime(t, true, func(home.Home, *exec.Cmd) error { return nil })
		t.Setenv(harness.RoleVariable, harness.RoleGoblin)

		// Act
		exit, _, stderr := restartCommand(runtime)

		// Assert
		if exit != 2 || !strings.Contains(stderr, "never a goblin or a gate agent") || *asks != 0 || len(*ended) != 0 || *starts != 0 {
			t.Errorf("goblins restart = %d, stderr %q, asked %d, ended %v, started %d; want it refused before anything", exit, stderr, *asks, *ended, *starts)
		}
	})
	t.Run("a start that fails", func(t *testing.T) {
		// Arrange
		runtime, h, _, _, _ := restartRuntime(t, true, func(home.Home, *exec.Cmd) error { return nil })
		if err := os.Remove(boardRecordPath(h.State)); err != nil {
			t.Fatal(err)
		}
		runtime.startAgain = func(home.Home) (bool, error) {
			return false, errors.New("Start at login is off here")
		}

		// Act
		exit, _, stderr := restartCommand(runtime)

		// Assert
		if exit != 1 || stderr != "goblins restart: Code Goblins did not start again: Start at login is off here\n" {
			t.Errorf("goblins restart = %d, stderr %q, want it to say the start failed", exit, stderr)
		}
	})
}

// sessionTaskRunner stands in for PowerShell and Task Scheduler: it keeps
// each script, and its task's start runs start, as Windows would start the
// desktop window in his session.
type sessionTaskRunner struct {
	scripts []string
	start   func()
	refusal string
}

func (r *sessionTaskRunner) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	script := request.Args[len(request.Args)-1]
	r.scripts = append(r.scripts, script)
	if strings.Contains(script, "Register-ScheduledTask") {
		if r.refusal != "" {
			return execx.Result{ExitCode: 1, Stderr: []byte(r.refusal)}, nil
		}
		if r.start != nil {
			r.start()
		}
	}
	return execx.Result{}, nil
}

// sessionHome is a home holding the desktop window, as an install leaves it.
func sessionHome(t *testing.T) home.Home {
	t.Helper()
	h := testHome(t)
	writeTestFile(t, filepath.Join(h.Bin(), windowProgram), "")
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		t.Fatal(err)
	}
	return h
}

// answeringBoard records a board for h that answers as its supervisor, as
// the window started in his session leaves it.
func answeringBoard(t *testing.T, h home.Home) {
	t.Helper()
	board := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"pid":%d}`, os.Getpid())
	}))
	t.Cleanup(board.Close)
	if err := writeBoardRecord(h.State, boardRecord{PID: os.Getpid(), URL: board.URL}); err != nil {
		t.Fatal(err)
	}
}

// The owner's word on 2026-12-03 (#3314): Code Goblins starts again in his
// signed-in session, through a one-time task, so it comes back with his
// desktop and his saved sign-ins, or at his next sign-in. The task runs the
// desktop window as Start at login does, with no time limit, and is removed
// once the board answers or the wait ends.
func TestStartingInHisSessionRunsTheWindowThroughATaskItRemoves(t *testing.T) {
	for _, c := range []struct {
		name      string
		isAnswer  bool
		isLoginOn bool
		isStarted bool
		wantErr   string
	}{
		{name: "he is signed in", isAnswer: true, isStarted: true},
		{name: "nobody is signed in and Start at login is on", isLoginOn: true},
		{name: "nobody is signed in and Start at login is off", wantErr: "it did not start in a signed-in session here, and Start at login is off, so it starts when Code Goblins is next opened there"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			waitBriefly(t)
			wait := restartStartWait
			restartStartWait = 300 * time.Millisecond
			t.Cleanup(func() { restartStartWait = wait })
			h := sessionHome(t)
			commands := &sessionTaskRunner{}
			if c.isAnswer {
				commands.start = func() { answeringBoard(t, h) }
			}
			startsAtLogin := func() (bool, string, error) { return c.isLoginOn, "", nil }

			// Act
			isStarted, err := startInSessionBy(context.Background(), commands, h, startsAtLogin)

			// Assert
			if isStarted != c.isStarted || (err == nil) != (c.wantErr == "") || (err != nil && err.Error() != c.wantErr) {
				t.Fatalf("startInSessionBy = %v, %v, want %v, %q", isStarted, err, c.isStarted, c.wantErr)
			}
			if len(commands.scripts) != 2 {
				t.Fatalf("ran %d scripts, want the task's start and its removal: %q", len(commands.scripts), commands.scripts)
			}
			window := filepath.Join(h.Bin(), windowProgram)
			for _, want := range []string{"-Execute '" + window + "' -Argument '--background'", "-LogonType Interactive", "-ExecutionTimeLimit ([TimeSpan]::Zero)", "Start-ScheduledTask -TaskName 'Code Goblins restart'"} {
				if !strings.Contains(commands.scripts[0], want) {
					t.Errorf("the task's script\n%s\nwant it to hold %q", commands.scripts[0], want)
				}
			}
			if !strings.Contains(commands.scripts[1], "Unregister-ScheduledTask -TaskName 'Code Goblins restart' -Confirm:$false") {
				t.Errorf("the second script\n%s\nwant it to remove the task", commands.scripts[1])
			}
		})
	}
}

// A task Windows refuses starts nothing and says why, and its removal still
// runs. A home without the desktop window has nothing to start there.
func TestStartingInHisSessionSaysWhyItCouldNot(t *testing.T) {
	t.Run("a refused task", func(t *testing.T) {
		// Arrange
		h := sessionHome(t)
		commands := &sessionTaskRunner{refusal: "Access is denied."}

		// Act
		isStarted, err := startInSessionBy(context.Background(), commands, h, func() (bool, string, error) { return true, "", nil })

		// Assert
		if isStarted || err == nil || err.Error() != "the task that starts Code Goblins in his session: Access is denied." || len(commands.scripts) != 2 {
			t.Errorf("startInSessionBy = %v, %v after %d scripts, want the refusal and the task removed", isStarted, err, len(commands.scripts))
		}
	})
	t.Run("no desktop window", func(t *testing.T) {
		// Arrange
		commands := &sessionTaskRunner{}

		// Act
		isStarted, err := startInSessionBy(context.Background(), commands, testHome(t), func() (bool, string, error) { return true, "", nil })

		// Assert
		if isStarted || err == nil || !strings.HasPrefix(err.Error(), "this home holds no desktop app to start in his session") || len(commands.scripts) != 0 {
			t.Errorf("startInSessionBy = %v, %v after %d scripts, want it to say the home holds no desktop app and run nothing", isStarted, err, len(commands.scripts))
		}
	})
}

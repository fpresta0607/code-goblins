package main

import (
	"bytes"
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

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

const quitReport = "Paused for the quit: first-goblin. Ended 3 processes: 2 goblins.exe and 1 claude.exe. Free memory went from 3.0 GB to 19.0 GB, so 16.0 GB came back. When you open Code Goblins again, each goblin paused for the quit resumes where it stopped."

// quitRuntime is a home whose supervisor, a stand-in process, runs at a
// board that answers as the supervisor its record names, and whose quit
// request does quit, which writes what the quit did. Who may quit is the
// supervisor's own proof, tested there.
func quitRuntime(t *testing.T, quit func(h home.Home, board *exec.Cmd) error) (commandRuntime, home.Home, *int) {
	t.Helper()
	dir := t.TempDir()
	h := home.Home{Root: dir, State: filepath.Join(dir, "state"), Data: filepath.Join(dir, "data")}
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		t.Fatal(err)
	}
	board := lastingProgram(120)
	if err := board.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = board.Process.Kill(); _ = board.Wait() })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record, err := readBoardRecord(h.State)
		if r.URL.Path != "/api/alive" || err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"pid":%d}`, record.PID)
	}))
	t.Cleanup(server.Close)
	if err := writeBoardRecord(h.State, boardRecord{PID: board.Process.Pid, URL: server.URL}); err != nil {
		t.Fatal(err)
	}
	asks := 0
	return commandRuntime{
		resolveHome: func() (home.Home, error) { return h, nil },
		requestQuit: func(h home.Home) error {
			asks++
			return quit(h, board)
		},
	}, h, &asks
}

// writeQuit writes what a quit did, as the supervisor keeps it.
func writeQuit(t *testing.T, h home.Home, quit supervisor.Quit) {
	t.Helper()
	data, err := json.Marshal(quit)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.State, "quit.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func quitCommand(runtime commandRuntime, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	exit := runWithRuntime(append([]string{"quit"}, args...), &stdout, &stderr, runtime)
	return exit, stdout.String(), stderr.String()
}

// waitBriefly makes goblins quit look often and give up soon.
func waitBriefly(t *testing.T) {
	t.Helper()
	wait, look := quitWait, quitLook
	quitWait, quitLook = 2*time.Second, 10*time.Millisecond
	t.Cleanup(func() { quitWait, quitLook = wait, look })
}

// The Overlord, 2026-12-01: "need an immediate easier way to quit goblins".
// goblins quit asks the supervisor once, waits for the quit to end, and
// prints what ended and how much memory came back. A board that stops
// answering while its supervisor runs, as one slow to answer on a machine
// short of memory does, is still quitting: the supervisor stopped only once
// its process has, read as lock records read a process on each system. A
// supervisor whose process could not be read before it was asked is never
// taken for one that stopped.
func TestGoblinsQuitPrintsWhatEndedAndHowMuchMemoryCameBack(t *testing.T) {
	for _, c := range []struct {
		name         string
		isUnanswered bool
		isUnread     bool
	}{
		{name: "a board that answers"},
		{name: "a board that stops answering while its supervisor runs", isUnanswered: true},
		{name: "a supervisor whose process could not be read before it was asked", isUnread: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			waitBriefly(t)
			runtime, h, asks := quitRuntime(t, func(h home.Home, board *exec.Cmd) error {
				if c.isUnanswered {
					if err := writeBoardRecord(h.State, boardRecord{PID: board.Process.Pid, URL: "http://127.0.0.1:1"}); err != nil {
						return err
					}
				}
				go func() {
					time.Sleep(200 * time.Millisecond)
					writeQuit(t, h, supervisor.Quit{State: "ended", At: time.Now().UTC(), Report: quitReport})
				}()
				return nil
			})
			if c.isUnread {
				gone := lastingProgram(1)
				if err := gone.Run(); err != nil {
					t.Fatal(err)
				}
				record, err := readBoardRecord(h.State)
				if err == nil {
					record.PID = gone.Process.Pid
					err = writeBoardRecord(h.State, record)
				}
				if err != nil {
					t.Fatal(err)
				}
			}

			// Act
			exit, stdout, stderr := quitCommand(runtime)

			// Assert
			if exit != 0 || stderr != "" {
				t.Fatalf("goblins quit = %d, stderr %q, want it to quit", exit, stderr)
			}
			if *asks != 1 {
				t.Errorf("goblins quit asked the supervisor %d times, want once", *asks)
			}
			if want := "Code Goblins is quitting: each working goblin saves its place, then every process the fleet started ends.\n" + quitReport + "\n"; stdout != want {
				t.Errorf("goblins quit printed\n%s\nwant\n%s", stdout, want)
			}
		})
	}
}

// goblins quit says why it printed no report: the supervisor refused, the
// quit it asked for, not an earlier one, did not end in time, or a stop
// ended the supervisor while the quit ran. With no supervisor there is
// nothing to quit and nothing is asked.
func TestGoblinsQuitSaysWhyItPrintedNoReport(t *testing.T) {
	refusal := "Quitting Code Goblins is the Supreme Overlord's alone, and this command runs in a terminal a goblin started"
	none := func(home.Home, *exec.Cmd) error { return nil }
	for _, c := range []struct {
		name     string
		quit     func(h home.Home, board *exec.Cmd) error
		arrange  func(t *testing.T, h home.Home)
		wantExit int
		wantAsks int
		wantSaid string
	}{
		{name: "a refusal", quit: func(home.Home, *exec.Cmd) error { return errors.New(refusal) }, wantExit: 1, wantAsks: 1, wantSaid: "goblins quit: " + refusal + "\n"},
		{name: "an earlier quit", quit: none, arrange: func(t *testing.T, h home.Home) {
			writeQuit(t, h, supervisor.Quit{State: "ended", At: time.Now().UTC().Add(-time.Hour), Report: "An earlier quit."})
		}, wantExit: 1, wantAsks: 1, wantSaid: "the quit had not ended after 2s"},
		{name: "a stop while it quits", quit: func(_ home.Home, board *exec.Cmd) error {
			if err := board.Process.Kill(); err != nil {
				return err
			}
			_, _ = board.Process.Wait()
			return nil
		}, wantExit: 1, wantAsks: 1, wantSaid: "the supervisor stopped before the quit ended"},
		{name: "no supervisor", quit: none, arrange: func(t *testing.T, h home.Home) {
			if err := writeBoardRecord(h.State, boardRecord{PID: fakeBoardPID, URL: "http://127.0.0.1:1"}); err != nil {
				t.Fatal(err)
			}
		}, wantSaid: "Code Goblins is not running, so there is nothing to quit."},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			waitBriefly(t)
			runtime, h, asks := quitRuntime(t, c.quit)
			if c.arrange != nil {
				c.arrange(t, h)
			}

			// Act
			exit, stdout, stderr := quitCommand(runtime)

			// Assert
			if exit != c.wantExit || *asks != c.wantAsks || !strings.Contains(stdout+stderr, c.wantSaid) || strings.Contains(stdout, "An earlier quit.") {
				t.Errorf("goblins quit = %d, asked %d times, stdout %q, stderr %q, want %d, %d asks and %q", exit, *asks, stdout, stderr, c.wantExit, c.wantAsks, c.wantSaid)
			}
		})
	}
}

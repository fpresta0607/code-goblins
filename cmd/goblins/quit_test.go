package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

const quitReport = "Paused for the quit: first-goblin. Ended 3 processes: 2 goblins.exe and 1 claude.exe. Free memory went from 3.0 GB to 19.0 GB, so 16.0 GB came back. When you open Code Goblins again, each goblin paused for the quit resumes where it stopped."

// quitRuntime is a home whose supervisor runs, at a board that answers as
// it, and whose quit request does quit, which writes what the quit did.
// Who may quit is the supervisor's own proof, tested there.
func quitRuntime(t *testing.T, quit func(h home.Home) error) (commandRuntime, home.Home, *int) {
	t.Helper()
	dir := t.TempDir()
	h := home.Home{Root: dir, State: filepath.Join(dir, "state"), Data: filepath.Join(dir, "data")}
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeBoardRecord(h.State, boardRecord{PID: fakeBoardPID, URL: fakeBoard(t, "{}")}); err != nil {
		t.Fatal(err)
	}
	asks := 0
	return commandRuntime{
		resolveHome: func() (home.Home, error) { return h, nil },
		requestQuit: func(h home.Home) error {
			asks++
			return quit(h)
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
// prints what ended and how much memory came back.
func TestGoblinsQuitPrintsWhatEndedAndHowMuchMemoryCameBack(t *testing.T) {
	// Arrange
	waitBriefly(t)
	runtime, _, asks := quitRuntime(t, func(h home.Home) error {
		go func() {
			time.Sleep(50 * time.Millisecond)
			writeQuit(t, h, supervisor.Quit{State: "ended", At: time.Now().UTC(), FreedBytes: 16 << 30, Report: quitReport})
		}()
		return nil
	})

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
}

// A quit the supervisor refuses, as one from a terminal an agent runs in,
// says why and quits nothing.
func TestGoblinsQuitSaysWhyTheSupervisorRefusedIt(t *testing.T) {
	// Arrange
	waitBriefly(t)
	refusal := "Quitting Code Goblins is the Supreme Overlord's alone, and this command runs in a terminal a goblin started"
	runtime, _, _ := quitRuntime(t, func(home.Home) error { return errors.New(refusal) })

	// Act
	exit, stdout, stderr := quitCommand(runtime)

	// Assert
	if exit != 1 || stdout != "" || stderr != "goblins quit: "+refusal+"\n" {
		t.Errorf("goblins quit = %d, stdout %q, stderr %q, want the refusal", exit, stdout, stderr)
	}
}

// What an earlier quit did is not this one's: goblins quit waits for the
// quit it asked for, and says so when that one does not end in time.
func TestGoblinsQuitWaitsForItsOwnQuitNotAnEarlierOne(t *testing.T) {
	// Arrange
	waitBriefly(t)
	runtime, h, _ := quitRuntime(t, func(home.Home) error { return nil })
	writeQuit(t, h, supervisor.Quit{State: "ended", At: time.Now().UTC().Add(-time.Hour), Report: "An earlier quit."})

	// Act
	exit, stdout, stderr := quitCommand(runtime)

	// Assert
	if exit != 1 || strings.Contains(stdout, "An earlier quit.") || !strings.Contains(stderr, "the quit had not ended after 2s") {
		t.Errorf("goblins quit = %d, stdout %q, stderr %q, want it to wait for its own quit and say it had not ended", exit, stdout, stderr)
	}
}

// With no supervisor, as when its board's record names one nothing answers
// at, there is nothing to quit and nothing is asked.
func TestGoblinsQuitWithNoSupervisorAsksNothing(t *testing.T) {
	// Arrange
	runtime, h, asks := quitRuntime(t, func(home.Home) error { return nil })
	if err := writeBoardRecord(h.State, boardRecord{PID: fakeBoardPID, URL: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}

	// Act
	exit, stdout, _ := quitCommand(runtime)

	// Assert
	if exit != 0 || *asks != 0 || !strings.HasPrefix(stdout, "Code Goblins is not running, so there is nothing to quit.") {
		t.Errorf("goblins quit = %d, asked %d times, stdout %q, want nothing asked", exit, *asks, stdout)
	}
}

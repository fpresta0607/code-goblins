package main

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/standin"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// pastRun is a run of a command the line's records keep: how long ago it
// was created, how it ended, how long it ran and the most it committed, and
// the status of one whose command never started, which has no exit code.
type pastRun struct {
	ago    time.Duration
	state  verify.ExecutionState
	wall   time.Duration
	peak   uint64
	status string
}

// quick is a past run that ended by itself in a second having committed
// 50 MiB, as cargo fmt --check does.
func quick(ago time.Duration) pastRun {
	return pastRun{ago: ago, state: verify.Completed, wall: time.Second, peak: 50 << 20}
}

// refused is a run whose wait for its turn was refused, as one whose --wait
// ran out or that was interrupted before its command started.
func refused(ago time.Duration) pastRun {
	return pastRun{ago: ago, state: verify.Interrupted, status: "not_started"}
}

// killed is a run whose process was ended outright while it waited in line,
// which leaves its record pending.
func killed(ago time.Duration) pastRun {
	return pastRun{ago: ago, state: verify.Queued, status: "pending"}
}

// keepPastRuns keeps in the store of slots a record of each run, of command
// in the folder dir.
func keepPastRuns(t *testing.T, slots, dir string, command []string, runs ...pastRun) {
	t.Helper()
	executions := filepath.Join(filepath.Dir(slots), "executions")
	if err := os.MkdirAll(executions, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		exit := 0
		status, exitCode := "passed", &exit
		if run.status != "" {
			status, exitCode = run.status, nil
		}
		id := rand.Text()
		record := verify.ExecutionRecord{Version: 1, ID: id, Root: dir, Command: command, Created: time.Now().Add(-run.ago).UTC(), Status: status, ExitCode: exitCode,
			Measurement: verify.Measurement{State: run.state, WallSeconds: run.wall.Seconds(), Usage: execx.TreeUsage{PeakCommitBytes: run.peak}}}
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(executions, id+".json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A command whose last runs in the same folder the line's records show
// ended by themselves in under a minute and 1 GiB runs light beside a heavy
// run that holds the line, whatever waits of it were refused or killed before
// its command started. Any other waits for the slot as before, and given a wait
// takes no turn (#3065).
func TestGateTurnRunsACommandItsRecordsShowQuickAsALightTurn(t *testing.T) {
	for _, test := range []struct {
		name          string
		runs          []pastRun
		isOtherFolder bool
		isGateRun     bool
		isWSL         bool
		args          []string
		wantLight     bool
	}{
		{name: "its last runs here were quick and small", runs: []pastRun{quick(3 * time.Hour), quick(2 * time.Hour), quick(time.Hour)}, wantLight: true},
		{name: "one quick run here", runs: []pastRun{quick(time.Hour)}, wantLight: true},
		{name: "a wait refused after its quick runs", runs: []pastRun{quick(3 * time.Hour), quick(2 * time.Hour), refused(time.Hour), refused(time.Minute)}, wantLight: true},
		{name: "a wait killed after its quick runs", runs: []pastRun{quick(3 * time.Hour), quick(2 * time.Hour), killed(time.Hour)}, wantLight: true},
		{name: "a slow run before its last three", runs: []pastRun{{ago: 4 * time.Hour, state: verify.Completed, wall: 20 * time.Minute, peak: 50 << 20}, quick(3 * time.Hour), quick(2 * time.Hour), quick(time.Hour)}, wantLight: true},
		{name: "no run in the records"},
		{name: "its quick runs were in another folder", runs: []pastRun{quick(time.Hour)}, isOtherFolder: true},
		{name: "one of its last three took a minute", runs: []pastRun{quick(3 * time.Hour), {ago: 2 * time.Hour, state: verify.Completed, wall: time.Minute, peak: 50 << 20}, quick(time.Hour)}},
		{name: "one of its last three committed 1 GiB", runs: []pastRun{quick(2 * time.Hour), {ago: time.Hour, state: verify.Completed, wall: time.Second, peak: 1 << 30}}},
		{name: "its last run was ended", runs: []pastRun{quick(2 * time.Hour), {ago: time.Hour, state: verify.Interrupted, wall: time.Second, peak: 50 << 20}}},
		{name: "its last run measured no memory", runs: []pastRun{{ago: time.Hour, state: verify.Completed, wall: time.Second}}},
		{name: "a low-priority run", runs: []pastRun{quick(time.Hour)}, args: []string{"--low-priority"}},
		{name: "a run that names more memory than the bound", runs: []pastRun{quick(time.Hour)}, args: []string{"--memory", "2GiB"}},
		{name: "a run whose own execution limit is within the bound", runs: []pastRun{quick(time.Hour)}, args: []string{"--execution-limit", "1m"}},
		{name: "a run declared to start Docker", runs: []pastRun{quick(time.Hour)}, args: []string{"--docker", "--memory", "1GiB"}},
		{name: "a run whose command starts WSL", runs: []pastRun{quick(time.Hour)}, isWSL: true},
		{name: "a gate's Test step", runs: []pastRun{quick(time.Hour)}, isGateRun: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			flags := append([]string{"--wait", "2s"}, test.args...)
			if test.isGateRun {
				project, gateRoot, worktree := gateTaskFixture(t, "cg-example")
				comparison := writeGateSource(t, gateRoot, project, worktree, "feature")
				t.Setenv("NM_HOME", gateRoot)
				flags = append(flags, "--gate-run", "run", "--test-comparison-sha", comparison)
			}
			slots := turnLine(t)
			holdHeavyTurn(t, slots)
			dir := commandFolder(t)
			args := turnCommand(dir, "command", 0, false)
			if test.isWSL {
				line := strings.Join(append(args[1:], "||", "wsl"), " ")
				args = append([]string{"--"}, shellCommand(line, line)...)
			}
			folder, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if test.isOtherFolder {
				folder = t.TempDir()
			}
			keepPastRuns(t, slots, folder, args[1:], test.runs...)
			wantExit := exitNoTurn
			if test.wantLight {
				wantExit = 0
			}
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(turnRuntime(), &stdout, &stderr, append(flags, args...)...)

			// Assert
			if exit != wantExit || left(dir, "command", "ended") != test.wantLight {
				t.Fatalf("exit=%d ended=%v stderr=%q; want exit %d and ran %v", exit, left(dir, "command", "ended"), stderr.String(), wantExit, test.wantLight)
			}
		})
	}
}

// A light run the line's records gave a command that outlives the records'
// bound says so and runs again at once in a full turn, whose end is the
// run's, and leaves no turn behind (#3065).
func TestGateTurnRunsAgainInAFullTurnALightRunItsRecordsGaveThatOutlivesItsBound(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	programs := t.TempDir()
	standin.RemoveAtCleanup(t, programs)
	program := filepath.Join(programs, "stalled.exe")
	standin.Put(t, program)
	for _, variable := range standin.Env("", standin.Rule{Any: true, Hold: true}) {
		name, value, _ := strings.Cut(variable, "=")
		t.Setenv(name, value)
	}
	folder, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	keepPastRuns(t, slots, folder, []string{program}, quick(time.Hour))
	runtime := turnRuntime()
	runtime.lightByRecord.Limit = 2 * time.Second
	runtime.turnHold = verify.Hold{Work: time.Second, Idle: time.Second, Cap: time.Hour, Busy: time.Minute, Overtime: time.Minute}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(runtime, &stdout, &stderr, "--", program)

	// Assert
	said := strings.TrimSpace(stderr.String())
	last := said[strings.LastIndex(said, "\n")+1:]
	if !strings.Contains(said, "goblins gate turn: the light run its records gave it outlived its bound of 2s, so it runs again in a full turn") {
		t.Fatalf("stderr = %q; want the light run's bound named and the run taken again", said)
	}
	if exit != exitExecutionLimit || !strings.Contains(last, "the line ended it, since its processes did no work for 1s while it held the turn") {
		t.Fatalf("exit = %d, last line %q; want 124 and the full turn's own end", exit, last)
	}
	holding, waiting, err := verify.Line(slots)
	if err != nil || len(holding)+len(waiting) != 0 {
		t.Fatalf("line = %+v, %+v, %v; want it free", holding, waiting, err)
	}
}

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/install"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// The first-run page records the projects folder as this machine's setting,
// except on an example board: a test fixture or a gate driving one must never
// change the folder the machine's real CEO and goblins use.
func TestFirstRunRecordsTheProjectsFolderOnThisMachineUnlessTheBoardIsAnExample(t *testing.T) {
	for _, c := range []struct {
		name        string
		isExample   bool
		wantRecords int
	}{
		{"a real board", false, 1},
		{"an example board", true, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			t.Setenv(install.ProjectsRootVariable, `C:\before`)
			var machine []string
			run := firstRunOn(home.Home{State: t.TempDir()}, t.TempDir(), c.isExample, func(root string) error {
				machine = append(machine, root)
				return nil
			})

			// Act
			err := run.SetProjectsRoot(`C:\projects`)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if len(machine) != c.wantRecords {
				t.Fatalf("machine settings written = %q, want %d", machine, c.wantRecords)
			}
			if got := os.Getenv(install.ProjectsRootVariable); got != `C:\projects` {
				t.Fatalf("the board's own projects folder = %q, want the one picked", got)
			}
		})
	}
}

// The board's supervisor reads the machine's heavy line for a stall: with the
// turn free, a run waiting for its floor and memory well above it, the
// Dispatch serve hands the supervisor names the free turn and the run at the
// head of the line, so its wake can fire (#2377).
func TestServeDispatchReadsAHeavyLineStandingStill(t *testing.T) {
	// Arrange
	lineWithAWaitingRun(t)
	dispatch := serveDispatch(testHome(t))
	if dispatch.LineStall == nil {
		t.Fatal("serve's Dispatch reads no line stall")
	}

	// Act
	stall, err := dispatch.LineStall(supervisor.Memory{Available: 16 << 30, CommitAvailable: 16 << 30, Total: 32 << 30})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"turns free and 1 in line", "a run that waits first"} {
		if !strings.Contains(stall, want) {
			t.Errorf("serve's LineStall = %q; want %q", stall, want)
		}
	}
}

// The board's supervisor reads which goblins hold a turn of the machine's
// heavy line, for the memory floor to pause last: the task a holder's card
// names, as goblins gate turn writes it, or else the GOBLINS_TASK_ID of the
// holder's process, and none for a holder that names neither, or whose
// process is a gate's step, which runs in the gate daemon's environment, and
// that can be another goblin's (#2808). Each holder is a process of its own,
// started with its environment, as a goblin's run is.
func TestServeDispatchReadsWhichGoblinsHoldATurn(t *testing.T) {
	for _, test := range []struct {
		name        string
		cardTask    string
		environment string
		gate        string
		want        []string
	}{
		{name: "a card that names its task", cardTask: "cg-card", environment: "cg-environment", want: []string{"cg-card"}},
		{name: "a card that names none", environment: "cg-environment", want: []string{"cg-environment"}},
		{name: "a gate's step whose card names none", environment: "cg-daemon-starter", gate: "1"},
		{name: "a gate's step whose card names its task", cardTask: "cg-card", environment: "cg-daemon-starter", gate: "1", want: []string{"cg-card"}},
		{name: "no task anywhere"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			store := t.TempDir()
			t.Setenv("GOBLINS_VERIFY_DIR", store)
			holdTurn(t, filepath.Join(store, "slots"), test.cardTask, "GOBLINS_TASK_ID="+test.environment, "NO_MISTAKES_GATE="+test.gate)
			dispatch := serveDispatch(testHome(t))
			if dispatch.TurnHolders == nil {
				t.Fatal("serve's Dispatch reads no holders of the heavy line")
			}

			// Act
			holders, err := dispatch.TurnHolders()

			// Assert
			if err != nil || !slices.Equal(holders, test.want) {
				t.Fatalf("serve's TurnHolders = %q, %v; want %q", holders, err, test.want)
			}
		})
	}
}

// turnHolderTestProgram is this binary as a run that holds a turn of the
// machine's heavy line, in the line of the folder it is given, under the task
// its card is given, until its input closes.
const turnHolderTestProgram = "turn-holder-test-program"

// holdTurn starts a process that holds a turn of the line in slots, its card
// naming cardTask, with environment added to this test's own, and waits until
// it holds it. It lets the turn go when its test ends.
func holdTurn(t *testing.T, slots, cardTask string, environment ...string) {
	t.Helper()
	holder := execx.Command(os.Args[0], turnHolderTestProgram, slots, cardTask)
	holder.Env = append(os.Environ(), environment...)
	holder.Stderr = os.Stderr
	release, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	said, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(said).ReadString('\n'); err != nil || line != "held\n" {
		_ = holder.Process.Kill()
		_ = holder.Wait()
		t.Fatalf("the run holding a turn said %q, %v; want held", line, err)
	}
	t.Cleanup(func() {
		release.Close()
		if err := holder.Wait(); err != nil {
			t.Errorf("the run holding a turn ended with %v", err)
		}
	})
}

func runTurnHolderTestProgram() (int, bool) {
	if len(os.Args) != 4 || os.Args[1] != turnHolderTestProgram {
		return 0, false
	}
	plentyFree := func() (uint64, error) { return 16 << 30, nil }
	turn, err := verify.Admission{Dir: os.Args[2], Floor: 4 << 30, Available: plentyFree, Task: os.Args[3], Who: "a run that holds", Budget: time.Hour, Limit: time.Minute, Poll: 10 * time.Millisecond}.Wait(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, true
	}
	defer turn.Release()
	fmt.Println("held")
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, true
	}
	return 0, true
}

// The board's supervisor weighs the Docker of the run at the head of the
// machine's heavy line as the run itself does: 6 GiB free is short of the
// 4 GiB floor, the run's default 2.5 GiB and 2 GiB for Docker, so the line
// does not stand still, and no goblin starts while the line keeps 8.5 GiB
// (#2808).
func TestServeDispatchWeighsTheDockerOfTheRunAtTheHeadOfTheLine(t *testing.T) {
	// Arrange
	store := t.TempDir()
	t.Setenv("GOBLINS_VERIFY_DIR", store)
	short := func() (uint64, error) { return 1 << 30, nil }
	waitInLine(t, verify.Admission{Dir: filepath.Join(store, "slots"), Floor: 4 << 30, Available: short, IsDocker: true, Docker: 2 << 30, Who: "a run that starts Docker", Budget: time.Hour, Limit: time.Minute, Poll: 10 * time.Millisecond})
	dispatch := serveDispatch(testHome(t))
	memory := supervisor.Memory{Available: 6 << 30, CommitAvailable: 6 << 30, Total: 32 << 30}

	// Act
	stall, stallErr := dispatch.LineStall(memory)
	room, roomErr := dispatch.HeavyLine(memory)

	// Assert
	if stallErr != nil || roomErr != nil {
		t.Fatal(errors.Join(stallErr, roomErr))
	}
	if stall != "" {
		t.Errorf("serve's LineStall = %q; want none, the run at the head being short of its floor", stall)
	}
	if want := uint64(17 << 29); room.Floor != want || room.Hold == "" {
		t.Errorf("serve's HeavyLine = %+v; want the 8.5 GiB floor of the run that starts Docker, holding starts", room)
	}
}

// The board's supervisor reads the machine's heavy line for a goblin's own
// turn that has waited an hour: the Dispatch serve hands the supervisor names
// the run waiting in the line once an hour has passed since it joined, and not
// before, so the CEO's wake can fire (#2416).
func TestServeDispatchReadsAGoblinTurnWaitingAnHour(t *testing.T) {
	// Arrange
	lineWithAWaitingRun(t)
	dispatch := serveDispatch(testHome(t))
	if dispatch.LongTurnWaits == nil {
		t.Fatal("serve's Dispatch reads no goblin's turn waiting long")
	}
	now := time.Now()

	// Act
	young, youngErr := dispatch.LongTurnWaits(now)
	aged, agedErr := dispatch.LongTurnWaits(now.Add(61 * time.Minute))

	// Assert
	if youngErr != nil || agedErr != nil {
		t.Fatal(errors.Join(youngErr, agedErr))
	}
	if len(young) != 0 {
		t.Errorf("serve's LongTurnWaits now = %v; want none, as the run joined just now", young)
	}
	if len(aged) != 1 || !strings.HasPrefix(aged[0].Who, "a run that waits") {
		t.Errorf("serve's LongTurnWaits an hour on = %v; want the run that waits", aged)
	}
}

// A real board stops the machine's gate daemon on a quit and Restart PC and
// starts it once after a restart (#3206); an example board, as a test or a
// gate drives, is given neither, so it never reaches the machine's daemon.
func TestServeStopsAndStartsTheGateDaemonOnlyOnARealBoard(t *testing.T) {
	for _, c := range []struct {
		name      string
		args      []string
		isGranted bool
	}{
		{"a real board", nil, true},
		{"an example board", []string{"--example"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			runtime := testCommandRuntime(t)
			var started []supervisor.Options
			runtime.startSupervisor = func(_ context.Context, _ home.Home, options supervisor.Options) (*supervisor.Service, error) {
				started = append(started, options)
				return nil, errors.New("stop before serving")
			}
			var stdout, stderr bytes.Buffer

			// Act
			runServe(append([]string{"--listen", "127.0.0.1:0"}, c.args...), &stdout, &stderr, runtime)

			// Assert
			if len(started) != 1 {
				t.Fatalf("serve started %d supervisors, want one: %s", len(started), stderr.String())
			}
			if isStopped := started[0].StopGateDaemon != nil; isStopped != c.isGranted {
				t.Errorf("the board stops the gate daemon: %t, want %t", isStopped, c.isGranted)
			}
			if isStarted := started[0].Comeback != nil && started[0].Comeback.GateDaemon != nil; isStarted != c.isGranted {
				t.Errorf("the comeback starts the gate daemon: %t, want %t", isStarted, c.isGranted)
			}
		})
	}
}

// Serve's supervisor runs scheduled asks in the machine's zone, and an example
// home runs none of the real home's rules.
func TestServeRunsScheduledAsksInTheMachineZoneUnlessTheHomeIsAnExample(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want *time.Location
	}{
		{"a real home", nil, time.Local},
		{"an example home", []string{"--example"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			runtime := testCommandRuntime(t)
			var started []supervisor.Options
			runtime.startSupervisor = func(_ context.Context, _ home.Home, options supervisor.Options) (*supervisor.Service, error) {
				started = append(started, options)
				return nil, errors.New("stop before serving")
			}
			var stdout, stderr bytes.Buffer

			// Act
			code := runServe(append([]string{"--listen", "127.0.0.1:0"}, tc.args...), &stdout, &stderr, runtime)

			// Assert
			if code != 1 || len(started) != 1 {
				t.Fatalf("serve exited %d having started %d supervisors, want 1 and one: %s", code, len(started), stderr.String())
			}
			if started[0].Zone != tc.want {
				t.Fatalf("supervisor zone = %v, want %v", started[0].Zone, tc.want)
			}
		})
	}
}

// A real board watches the machine with a look at a folder, the heavy line's
// wait and the gate daemon's health call, and an example board watches
// nothing.
func TestServeWatchesTheMachineOnlyOnARealBoard(t *testing.T) {
	// Arrange
	t.Setenv("NM_HOME", t.TempDir())
	folder := t.TempDir()

	// Act
	example, watch := serveWatch(true), serveWatch(false)

	// Assert
	if example != nil {
		t.Fatalf("an example board watches %+v, want nothing", example)
	}
	if watch == nil || watch.LineWait == nil {
		t.Fatalf("a real board's watch = %+v, want every reader", watch)
	}
	if err := watch.FileAccess(folder); err != nil {
		t.Fatalf("a look at a folder = %v, want none", err)
	}
	if err := watch.FileAccess(filepath.Join(folder, "gone")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a look at a missing folder = %v, want it named missing", err)
	}
	if err := watch.GateHealth(t.Context()); err == nil || !strings.Contains(err.Error(), "cannot be reached") {
		t.Fatalf("the health call to a gate home with no daemon = %v, want it unreached", err)
	}
}

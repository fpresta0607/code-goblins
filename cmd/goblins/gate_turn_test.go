package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/services"
	"github.com/fpresta0607/code-goblins/internal/standin"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// The programs this test binary runs as for the tests of goblins gate turn, by
// its first argument. A test binary takes its turns in the store GOBLINS_VERIFY_DIR
// names and in no other, so none of them ever stands in the machine's own
// line: TestGateTurnTakesNoTurnWhereATestNamedNoLineOfItsOwn holds that.
const (
	// gateTurnTestWrapper is goblins gate turn as a process of its own, on a
	// machine whose memory gateTurnTestMemoryVariable sets.
	gateTurnTestWrapper = "gate-turn-test-wrapper"
	// gateTurnTestCommand is a command a turn is taken for.
	gateTurnTestCommand = "gate-turn-test-command"
	// gateTurnTestArguments prints the arguments it was given.
	gateTurnTestArguments = "gate-turn-test-arguments"
	// gateTurnTestGateTest is goblins gate test with stand-ins for go vet and go
	// test, as a command a turn is taken for.
	gateTurnTestGateTest = "gate-turn-test-gate-test"
	// gateTurnTestPrepush is goblins gate prepush on a machine with memory and
	// disk to spare, whose checks only say that they ran, as a command a turn
	// is taken for.
	gateTurnTestPrepush = "gate-turn-test-prepush"
	// gateTurnTestCtrlC sends a Ctrl+C to the console of the process its
	// argument names, as a person at that console would, and takes no part
	// in it itself.
	gateTurnTestCtrlC = "gate-turn-test-ctrl-c"
	// gateTurnTestMemoryVariable names a file. While it exists the wrapper's
	// machine is short of memory: of commit when the file is named
	// commit-short, of physical memory under the desktop reserve when it is
	// named reserve-short, and of physical memory under the floor otherwise.
	gateTurnTestMemoryVariable = "GOBLINS_GATE_TURN_TEST_MEMORY"
	// gateTurnTestCommitVariable is a number of MiB the command commits
	// before it says it started, and keeps until it ends.
	gateTurnTestCommitVariable = "GOBLINS_GATE_TURN_TEST_COMMIT_MIB"
)

// commandOutput and commandErrors are what the command name writes: bytes a
// wrapper that rewrote lines would change.
func commandOutput(name string) string {
	return "out of " + name + "\r\nthen a bare line feed\nand no end of line"
}

func commandErrors(name string) string {
	return "err of " + name + "\n"
}

// turnLine gives the test a line of its own for the turns it takes, and
// returns the folder its slots are in.
func turnLine(t *testing.T) string {
	t.Helper()
	store := t.TempDir()
	t.Setenv("GOBLINS_VERIFY_DIR", store)
	t.Setenv("GOBLINS_VERIFY_SLOTS", "")
	t.Setenv(verify.TurnVariable, "")
	// A goblin's terminal names its task, which is not these runs'.
	t.Setenv("GOBLINS_TASK_ID", "")
	return filepath.Join(store, "slots")
}

// commandFolder is a folder for the marks of a test's commands. A command
// still held when the test ends is let go there and waited for, so none
// outlives its test. One that was ended with its run is not waited for.
func commandFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() {
		started, _ := filepath.Glob(filepath.Join(dir, "*.started"))
		for _, mark := range started {
			name := strings.TrimSuffix(filepath.Base(mark), ".started")
			letGo(t, dir, name)
			data, _ := os.ReadFile(filepath.Join(dir, name+".pid"))
			pid, _ := strconv.Atoi(string(data))
			for deadline := time.Now().Add(time.Minute); !left(dir, name, "ended") && time.Now().Before(deadline); {
				if _, isRunning := proc.StartTime(pid); !isRunning {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	})
	return dir
}

// turnCommand is the arguments of goblins gate turn that run the command name of
// the folder dir, which exits with exit, and holds until released when hold
// is set.
func turnCommand(dir, name string, exit int, hold bool) []string {
	args := []string{"--", os.Args[0], gateTurnTestCommand, dir, name, strconv.Itoa(exit)}
	if hold {
		args = append(args, "hold")
	}
	return args
}

// left reports whether the command name of dir left the mark.
func left(dir, name, mark string) bool {
	_, err := os.Stat(filepath.Join(dir, name+"."+mark))
	return err == nil
}

// letGo lets the held command name of dir end.
func letGo(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name+".release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// eventually waits until ok, for at most a minute: a process starts in well
// under a second, and a loaded machine is the only thing the minute is for.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after a minute, not yet: %s", what)
		}
	}
}

// gateTurn runs goblins gate turn in this process, on a machine with memory to
// spare. Its output is pipes', as a process's own is files, copied into
// stdout and stderr as it comes.
func gateTurn(runtime commandRuntime, stdout, stderr *lockedBuffer, args ...string) int {
	outputReader, outputWriter, err := os.Pipe()
	if err != nil {
		panic(err)
	}
	errorsReader, errorsWriter, err := os.Pipe()
	if err != nil {
		panic(err)
	}
	var copied sync.WaitGroup
	copied.Add(2)
	go func() { defer copied.Done(); _, _ = io.Copy(stdout, outputReader) }()
	go func() { defer copied.Done(); _, _ = io.Copy(stderr, errorsReader) }()
	exit := runWithRuntime(append([]string{"gate", "turn"}, args...), outputWriter, errorsWriter, runtime)
	outputWriter.Close()
	errorsWriter.Close()
	// A process that outlives the run, as a machine service it left running
	// does, keeps the pipes open, so the copies are waited for a while and
	// then cut off.
	isCopied := make(chan struct{})
	go func() { copied.Wait(); close(isCopied) }()
	select {
	case <-isCopied:
	// stall-accepted: it is meant to run out when a machine service the run left running holds the pipes; otherwise the copies end at once.
	case <-time.After(5 * time.Second):
	}
	outputReader.Close()
	errorsReader.Close()
	return exit
}

// turnRuntime is the runtime of a machine with memory to spare.
func turnRuntime() commandRuntime {
	runtime := defaultCommandRuntime()
	runtime.availableMemory = plenty
	return runtime
}

// A test binary takes turns only in a line its test named. With none named,
// goblins gate turn takes no turn and starts nothing, so no test of this suite
// can stand in the machine's own line or be held back by it.
func TestGateTurnTakesNoTurnWhereATestNamedNoLineOfItsOwn(t *testing.T) {
	// Arrange
	turnLine(t)
	t.Setenv("GOBLINS_VERIFY_DIR", "")
	dir := commandFolder(t)
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(turnRuntime(), &stdout, &stderr, turnCommand(dir, "command", 0, false)...)

	// Assert
	if exit != 125 || left(dir, "command", "started") || stdout.String() != "" {
		t.Errorf("exit = %d, the command started = %v, stdout = %q; want 125 with nothing started and nothing printed", exit, left(dir, "command", "started"), stdout.String())
	}
	if want := "goblins gate turn: this run takes no turn: verify: a test must name its own report store in GOBLINS_VERIFY_DIR"; !strings.HasPrefix(stderr.String(), want) {
		t.Errorf("stderr = %q; want it to start with %q", stderr.String(), want)
	}
}

// Everything after -- is the command's, unparsed: its own flags, a -- of its
// own, an empty argument, spaces, quotes and what a shell would read as
// operators all reach it as they were given.
func TestGateTurnGivesTheCommandItsArgumentsAsTheyWere(t *testing.T) {
	// Arrange
	turnLine(t)
	given := []string{"--as", "not the wrapper's", "--", "-run", "Test A|B", "", `say "hello"`, "a && b", "%PATH%", `C:\with space\`}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(turnRuntime(), &stdout, &stderr, append([]string{"--as", "a named run", "--", os.Args[0], gateTurnTestArguments}, given...)...)

	// Assert
	var got []string
	if err := json.Unmarshal([]byte(stdout.String()), &got); exit != 0 || err != nil || fmt.Sprint(got) != fmt.Sprint(given) || len(got) != len(given) {
		t.Errorf("exit = %d, the command was given %q (%v); want %q; stderr=%q", exit, got, err, given, stderr.String())
	}
}

// A run ended with everything it started, as the janitor ends a prune at its
// time limit, leaves its command ended and its turn to the next run, so a
// prune that runs long never keeps the line.
func TestAGateTurnEndedWithItsTreeLeavesItsCommandEndedAndTheLineFree(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	dir := commandFolder(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := execx.OSRunner{}.Run(ctx, execx.Request{Name: os.Args[0], Args: append([]string{gateTurnTestWrapper, "--as", "the janitor, pruning the uv cache", "--wait", "30s"}, turnCommand(dir, "prune", 0, true)...), Dir: dir, KillTree: true})
		ended <- err
	}()
	eventually(t, "the prune starts in its turn", func() bool { return left(dir, "prune", "started") })
	data, err := os.ReadFile(filepath.Join(dir, "prune.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}

	// Act
	cancel()
	select {
	case <-ended:
	case <-time.After(time.Minute):
		t.Fatal("the run was not ended within a minute")
	}

	// Assert
	eventually(t, "the prune ends with its run", func() bool { _, isRunning := proc.StartTime(pid); return !isRunning })
	if left(dir, "prune", "ended") {
		t.Error("the prune ran to its end, though its run was ended first")
	}
	eventually(t, "the line holds nothing", func() bool {
		holding, _, err := verify.Line(slots)
		return err == nil && len(holding) == 0
	})
	next, err := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Who: "the next run", Limit: time.Minute, Poll: 10 * time.Millisecond}.Wait(context.Background())
	if err != nil {
		t.Fatalf("the next run took no turn: %v", err)
	}
	if err := next.Release(); err != nil {
		t.Error(err)
	}
}

// The wrapper guesses no limit. goblins gate test gives a run at the head of the
// line an hour of memory under the floor and then refuses it; behind goblins gate
// turn a run waits for as long as memory is short, and the limits that end it
// are its command's own and its caller's.
func TestGateTurnWaitsForMemoryPastTheLimitOfCeoGateTest(t *testing.T) {
	// Arrange
	turnLine(t)
	dir := commandFolder(t)
	var isShort atomic.Bool
	isShort.Store(true)
	runtime := turnRuntime()
	runtime.gateWaitLimit = 20 * time.Millisecond
	runtime.availableMemory = func() (supervisor.Memory, error) {
		if isShort.Load() {
			return supervisor.Memory{Available: 64 << 30, CommitAvailable: 1 << 30}, nil
		}
		return plenty()
	}
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)

	// Act
	go func() { exited <- gateTurn(runtime, &stdout, &stderr, turnCommand(dir, "command", 6, false)...) }()

	// Assert
	eventually(t, "the run says it waits for memory", func() bool { return strings.Contains(stderr.String(), "1.0 GB of memory is available") })
	// A waiting run looks again once a second, and a limit ends a wait only
	// when the run looks: the wait has to outlast one look to show that
	// none ended it.
	time.Sleep(1500 * time.Millisecond)
	select {
	case exit := <-exited:
		t.Fatalf("the run gave up with exit %d after memory was short for a second and a half; stderr=%q", exit, stderr.String())
	default:
	}
	isShort.Store(false)
	select {
	case exit := <-exited:
		if exit != 6 || !left(dir, "command", "ended") {
			t.Errorf("exit = %d; want the command's 6 once the machine had the memory; stderr=%q", exit, stderr.String())
		}
	case <-time.After(time.Minute):
		t.Fatalf("the run had not ended a minute after the machine had the memory; stderr=%q", stderr.String())
	}
}

// prepushModule is a module whose branch changed package a, which package b
// imports, under a policy with no slow package and no guard: a push picks
// four checks there.
func prepushModule(t *testing.T) string {
	t.Helper()
	return testStepModule(t,
		map[string]string{"config/verify.json": strings.Replace(quiet, `"slow_packages": ["a"]`, `"slow_packages": []`, 1), "a/a_test.go": passing},
		map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
}

// Interrupted while it waits, a run leaves the line and starts nothing. It
// exits 125, which says no turn was taken, and the run that holds the turn
// keeps it.
func TestGateTurnInterruptedWhileItWaitsLeavesTheLineAndStartsNothing(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	dir := commandFolder(t)
	holdTheTurn(t)
	signals := make(chan os.Signal, 1)
	runtime := turnRuntime()
	runtime.interrupts = func() (<-chan os.Signal, func()) { return signals, func() {} }
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)
	go func() { exited <- gateTurn(runtime, &stdout, &stderr, turnCommand(dir, "command", 0, false)...) }()
	eventually(t, "the run waits in line", func() bool {
		_, waiting, _ := verify.Line(slots)
		return len(waiting) == 1 && strings.Contains(stderr.String(), "goblins gate turn: waiting for its turn (")
	})

	// Act
	signals <- os.Interrupt

	// Assert
	select {
	case exit := <-exited:
		if exit != 125 || left(dir, "command", "started") || stdout.String() != "" {
			t.Errorf("exit = %d, the command started = %v, stdout = %q; want 125 with nothing started and nothing printed", exit, left(dir, "command", "started"), stdout.String())
		}
	case <-time.After(time.Minute):
		t.Fatalf("the run had not ended a minute after it was interrupted; stderr=%q", stderr.String())
	}
	if want := "goblins gate turn: this run takes no turn: it was interrupted before its command started\n"; !strings.HasSuffix(stderr.String(), want) {
		t.Errorf("stderr = %q; want it to end with %q", stderr.String(), want)
	}
	holding, waiting, err := verify.Line(slots)
	if err != nil || len(holding) != 1 || holding[0].Who != "another run" || len(waiting) != 0 {
		t.Errorf("the line holds %+v and %+v (%v); want the other run still holding its turn and no run waiting", holding, waiting, err)
	}
}

// Interrupted while its command runs, a run keeps its turn until the command
// has ended, and exits with the command's code: the command shares the
// console and is sent the same signal, and what it does about it is its own.
func TestGateTurnInterruptedWhileItsCommandRunsKeepsItsTurnUntilTheCommandEnds(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	dir := commandFolder(t)
	signals := make(chan os.Signal, 1)
	runtime := turnRuntime()
	runtime.interrupts = func() (<-chan os.Signal, func()) { return signals, func() {} }
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)
	go func() { exited <- gateTurn(runtime, &stdout, &stderr, turnCommand(dir, "command", 9, true)...) }()
	eventually(t, "the run's command starts", func() bool { return left(dir, "command", "started") })

	// Act
	signals <- os.Interrupt

	// Assert
	time.Sleep(300 * time.Millisecond)
	holding, _, err := verify.Line(slots)
	if len(exited) != 0 || err != nil || len(holding) != 1 || holding[0].PID != os.Getpid() || left(dir, "command", "ended") {
		t.Fatalf("after the interrupt the run had ended = %v and the line held %+v (%v); want the run still holding its turn while its command runs", len(exited) != 0, holding, err)
	}
	letGo(t, dir, "command")
	select {
	case exit := <-exited:
		if exit != 9 {
			t.Errorf("exit = %d; want the command's 9; stderr=%q", exit, stderr.String())
		}
	case <-time.After(time.Minute):
		t.Fatalf("the run had not ended a minute after its command; stderr=%q", stderr.String())
	}
	if holding, waiting, err := verify.Line(slots); err != nil || len(holding) != 0 || len(waiting) != 0 {
		t.Errorf("after the run the line holds %+v and %+v (%v); want it empty", holding, waiting, err)
	}
}

// A run that holds the turn is named to the runs behind it, and to goblins gate
// turns: by the name its caller gave it or by its folder, with its command,
// and with the fleet task and the goblin whose run it is. It names no budget,
// since it has none. Under a gate the task in the environment is the gate
// daemon's and not the run's, so it is not named.
func TestGateTurnNamesItsRunToTheRunsBehindIt(t *testing.T) {
	for name, test := range map[string]struct {
		as, task, goblin, gate string
	}{
		"named by its caller":                     {as: "PrecisionDocs feat/x, run 01M4FG7F"},
		"not named":                               {},
		"a goblin's own run":                      {task: "cg-example", goblin: "Zora"},
		"a goblin's run, named by its caller":     {as: "the whole suite", task: "cg-example", goblin: "Zora"},
		"a task whose record names no goblin":     {task: "cg-example"},
		"under a gate, whose task is not its own": {task: "cg-misleading", goblin: "Zora", gate: "1"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			slots := turnLine(t)
			dir := commandFolder(t)
			t.Chdir(dir)
			folder, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			t.Setenv("GOBLINS_HOME", home)
			t.Setenv("GOBLINS_STATE_OVERRIDE", "")
			t.Setenv("GOBLINS_TASK_ID", test.task)
			t.Setenv("NO_MISTAKES_GATE", test.gate)
			if err := os.MkdirAll(filepath.Join(home, "state"), 0o755); err != nil {
				t.Fatal(err)
			}
			if test.task != "" {
				if err := state.WriteTaskMeta(filepath.Join(home, "state"), state.TaskMeta{ID: test.task, Project: dir, Worktree: dir, GoblinName: test.goblin}); err != nil {
					t.Fatal(err)
				}
			}
			args := turnCommand(dir, "command", 0, true)
			want := strings.Join(args[1:], " ")
			if test.as != "" {
				want = test.as + ": " + want
				args = append([]string{"--as", test.as}, args...)
			} else {
				want += " in " + folder
			}
			switch {
			case test.gate != "" || test.task == "":
			case test.goblin != "":
				want += ", task " + test.goblin + " (" + test.task + ")"
			default:
				want += ", task " + test.task
			}
			var stdout, stderr lockedBuffer
			exited := make(chan int, 1)

			// Act
			go func() { exited <- gateTurn(turnRuntime(), &stdout, &stderr, args...) }()
			eventually(t, "the run's command starts", func() bool { return left(dir, "command", "started") })
			holding, _, lineErr := verify.Line(slots)
			var turns, turnsErr bytes.Buffer
			turnsExit := gateTurns(plenty, &turns, &turnsErr)
			letGo(t, dir, "command")

			// Assert
			wantTask := test.task
			if test.gate != "" {
				wantTask = ""
			}
			if lineErr != nil || len(holding) != 1 || holding[0].Who != want || holding[0].Task != wantTask || holding[0].Budget != 0 || holding[0].PID != os.Getpid() {
				t.Errorf("the line held %+v (%v); want this process holding the turn as %q of task %q under no budget", holding, lineErr, want, wantTask)
			}
			if line := fmt.Sprintf("turn: %s (pid %d), for ", want, os.Getpid()); turnsExit != 0 || !strings.HasPrefix(turns.String(), line) || strings.Contains(turns.String(), "budget") {
				t.Errorf("goblins gate turns exited %d and printed %q; want a line that starts %q and names no budget", turnsExit, turns.String(), line)
			}
			select {
			case exit := <-exited:
				if exit != 0 || stderr.String() != commandErrors("command") {
					t.Errorf("exit = %d and stderr = %q; want 0 and the command's own %q", exit, stderr.String(), commandErrors("command"))
				}
			case <-time.After(time.Minute):
				t.Fatalf("the run had not ended a minute after its command; stderr=%q", stderr.String())
			}
		})
	}
}

// goblins gate test names the goblin whose run it is beside its task too, and
// its report keeps the task's id.
func TestGateTestNamesTheGoblinWhoseRunItIs(t *testing.T) {
	// Arrange
	module := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(module)
	home := t.TempDir()
	t.Setenv("GOBLINS_HOME", home)
	t.Setenv("GOBLINS_STATE_OVERRIDE", "")
	t.Setenv("GOBLINS_TASK_ID", "cg-example")
	t.Setenv("NO_MISTAKES_GATE", "")
	if err := os.MkdirAll(filepath.Join(home, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(filepath.Join(home, "state"), state.TaskMeta{ID: "cg-example", Project: module, Worktree: module, GoblinName: "Zora"}); err != nil {
		t.Fatal(err)
	}
	var turns bytes.Buffer
	runtime := standIn()
	runtime.gateRun = func(command []string, _ string, _ []string, _, stderr io.Writer) (int, error) {
		if command[1] == "test" {
			if exit := runGateTurns(&turns, stderr, plenty); exit != 0 {
				t.Errorf("turns exited %d", exit)
			}
		}
		return 0, nil
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	report, _ := lastReport(t)
	if exit != 0 || report.Task != "cg-example" || !strings.Contains(turns.String(), ", task Zora (cg-example) (pid ") {
		t.Errorf("exit = %d, the report's task = %q, goblins gate turns printed %q; want 0, the task's id, and the run named as the task of Zora (cg-example); stderr=%q", exit, report.Task, turns.String(), stderr.String())
	}
}

// A run given arguments that name no command takes no turn and starts
// nothing: it exits 125 and says how it is called.
func TestGateTurnTakesNoTurnWithoutACommand(t *testing.T) {
	for name, args := range map[string][]string{
		"no arguments":                    nil,
		"nothing after --":                {"--"},
		"a name and nothing after":        {"--as", "a named run", "--"},
		"a command with no --":            {os.Args[0], gateTurnTestArguments},
		"a name with no --":               {"--as", "a named run", os.Args[0], gateTurnTestArguments},
		"a name that is missing":          {"--as"},
		"a run identity that is missing":  {"--gate-run"},
		"a run missing before --":         {"--gate-run", "--", os.Args[0], gateTurnTestArguments},
		"an empty run identity":           {"--gate-run", "", "--", os.Args[0], gateTurnTestArguments},
		"an empty equals run identity":    {"--gate-run=", "--", os.Args[0], gateTurnTestArguments},
		"a run given a wait's flag":       {"--gate-run", "--wait=30s", "--", os.Args[0], gateTurnTestArguments},
		"a run identity given twice":      {"--gate-run", "run", "--gate-run", "other-run", "--", os.Args[0], gateTurnTestArguments},
		"a run with no command":           {"--gate-run", "run", "--"},
		"a missing comparison":            {"--test-comparison-sha"},
		"a comparison missing before --":  {"--test-comparison-sha", "--", os.Args[0], gateTurnTestArguments},
		"an empty comparison":             {"--test-comparison-sha", "", "--", os.Args[0], gateTurnTestArguments},
		"a comparison without a run":      {"--test-comparison-sha", strings.Repeat("a", 40), "--", os.Args[0], gateTurnTestArguments},
		"a comparison given twice":        {"--gate-run", "run", "--test-comparison-sha", strings.Repeat("a", 40), "--test-comparison-sha", strings.Repeat("b", 40), "--", os.Args[0], gateTurnTestArguments},
		"an argument of no kind":          {"--level", "fast", "--", os.Args[0], gateTurnTestArguments},
		"an empty program":                {"--", ""},
		"a wait that is missing":          {"--wait"},
		"a limit that is missing":         {"--execution-limit"},
		"a limit missing before --":       {"--execution-limit", "--", os.Args[0], gateTurnTestArguments},
		"a wait given a limit's flag":     {"--wait", "--execution-limit=1s", "--", os.Args[0], gateTurnTestArguments},
		"a wait with nothing before --":   {"--wait", "--", os.Args[0], gateTurnTestArguments},
		"a wait that is no duration":      {"--wait", "soon", "--", os.Args[0], gateTurnTestArguments},
		"a wait of nothing":               {"--wait", "0s", "--", os.Args[0], gateTurnTestArguments},
		"a wait under nothing":            {"--wait=-1s", "--", os.Args[0], gateTurnTestArguments},
		"a wait given a name's flag":      {"--wait", "--as", "a named run", "--", os.Args[0], gateTurnTestArguments},
		"a name given a wait's flag":      {"--as", "--wait=30s", "--", os.Args[0], gateTurnTestArguments},
		"a detach with no log":            {"--detach", "--", os.Args[0], gateTurnTestArguments},
		"a detach with no command":        {"--detach", "run.log", "--"},
		"a log given a wait's flag":       {"--detach", "--wait=30s", "--", os.Args[0], gateTurnTestArguments},
		"a memory that is missing":        {"--memory"},
		"a memory with nothing before --": {"--memory", "--", os.Args[0], gateTurnTestArguments},
		"a memory with no unit":           {"--memory", "7", "--", os.Args[0], gateTurnTestArguments},
		"a memory in gigabytes":           {"--memory", "7GB", "--", os.Args[0], gateTurnTestArguments},
		"a memory of nothing":             {"--memory=0GiB", "--", os.Args[0], gateTurnTestArguments},
		"a memory under nothing":          {"--memory=-1GiB", "--", os.Args[0], gateTurnTestArguments},
		"a memory that is no number":      {"--memory=NaNGiB", "--", os.Args[0], gateTurnTestArguments},
		"a memory past any machine's":     {"--memory=InfMiB", "--", os.Args[0], gateTurnTestArguments},
		"a low priority given a value":    {"--low-priority=yes", "--", os.Args[0], gateTurnTestArguments},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			slots := turnLine(t)
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(turnRuntime(), &stdout, &stderr, args...)

			// Assert
			if exit != 125 || stdout.String() != "" {
				t.Errorf("exit = %d and stdout = %q; want 125 and nothing from a command", exit, stdout.String())
			}
			lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
			if len(lines) != 2 || lines[0] != "usage: goblins gate turn [--as <name>] [--gate-run <run-id>] [--test-comparison-sha <sha>] [--wait <duration>] [--execution-limit <duration>] [--memory <size>] [--low-priority] [--light] [--docker] [--detach <log-file>] -- <program> [<argument>...]" || !strings.HasPrefix(lines[1], "goblins gate turn: this run takes no turn: ") {
				t.Errorf("stderr = %q; want the usage, then a last line that starts goblins gate turn: this run takes no turn: ", stderr.String())
			}
			if _, err := os.Stat(slots); !os.IsNotExist(err) {
				t.Errorf("the line's folder %s: %v; want none made by a run that took no turn", slots, err)
			}
		})
	}
}

// A command that waits on a gate takes no turn and starts nothing: the gate's
// test command takes the turn itself, so a turn held while the gate's agents
// work only keeps the line waiting. The run exits 125, says why, and says
// what to run instead, its command on one line, so the last line is still
// the run's own. Every program here is missing, and each shell's command
// first changes to a folder that is, so a run that started one would start
// no gate.
func TestGateTurnRefusesACommandThatWaitsOnAGate(t *testing.T) {
	missing := t.TempDir()
	noMistakes := filepath.Join(missing, "no-mistakes.exe")
	for name, row := range map[string]struct {
		waits   string
		command []string
	}{
		"no-mistakes axi run":         {"no-mistakes axi run", []string{noMistakes, "axi", "run", "--wait", "10m"}},
		"no-mistakes axi respond":     {"no-mistakes axi respond", []string{noMistakes, "axi", "respond", "--action", "fix"}},
		"no-mistakes axi answer":      {"no-mistakes axi answer", []string{noMistakes, "axi", "answer", "--option", "1"}},
		"a program named in capitals": {"no-mistakes axi run", []string{filepath.Join(missing, "No-Mistakes.EXE"), "axi", "run"}},
		"goblins pipeline run":        {"goblins pipeline run", []string{filepath.Join(missing, "goblins.exe"), "pipeline", "run", "cg-example", "--intent", "an intent"}},
		"goblins pipeline respond":    {"goblins pipeline respond", []string{filepath.Join(missing, "goblins"), "pipeline", "respond", "cg-example", "--action", "approve"}},
		"inside a shell's command":    {"no-mistakes axi respond", []string{"cmd.exe", "/d", "/c", `cd /d "` + filepath.Join(missing, "absent") + `"&&no-mistakes axi respond --action fix`}},
		"beside a heavy command":      {"no-mistakes axi respond", []string{"cmd.exe", "/d", "/c", `cd /d "` + filepath.Join(missing, "absent") + `"&&go version&&no-mistakes axi respond --action fix`}},
		"across lines":                {"no-mistakes axi run", []string{"cmd.exe", "/d", "/c", "cd /d \"" + filepath.Join(missing, "absent") + "\"\r\nno-mistakes axi run"}},
		"a forward-slash path":        {"goblins pipeline respond", []string{filepath.ToSlash(filepath.Join(missing, "goblins.exe")), "pipeline", "respond", "cg-example"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			slots := turnLine(t)
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(turnRuntime(), &stdout, &stderr, append([]string{"--as", "a named run", "--"}, row.command...)...)

			// Assert
			if exit != 125 || stdout.String() != "" {
				t.Errorf("exit = %d and stdout = %q; want 125 and nothing from a command", exit, stdout.String())
			}
			lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
			why := "goblins gate turn: this run takes no turn: " + row.waits + " waits on a gate"
			instead := "goblins gate turn: run the gate's command without goblins gate turn, and any heavy command beside it in a goblins gate turn of its own: " + strings.Join(strings.Fields(strings.Join(row.command, " ")), " ")
			if len(lines) != 2 || !strings.HasPrefix(lines[0], why) || lines[1] != instead {
				t.Errorf("stderr = %q; want a line that starts %q, then %q", stderr.String(), why, instead)
			}
			if _, err := os.Stat(slots); !os.IsNotExist(err) {
				t.Errorf("the line's folder %s: %v; want none made by a run that took no turn", slots, err)
			}
		})
	}
}

// A command whose words only name a gate, or a step of one that does not
// wait, runs as any other does.
func TestGateTurnRunsACommandThatOnlyNamesAGate(t *testing.T) {
	for name, given := range map[string][]string{
		"a status":                         {"no-mistakes", "axi", "status"},
		"a step's logs":                    {"no-mistakes", "axi", "logs", "--step", "test"},
		"a recovery":                       {"goblins", "pipeline", "recover", "cg-example"},
		"a subcommand with no program":     {"axi", "run"},
		"a test of the gate's code":        {"go", "test", "./internal/pipeline", "-run", "TestRespond"},
		"a program named like goblins":     {"mygoblins", "pipeline", "run"},
		"a program named like no-mistakes": {"no-mistakes-helper", "axi", "run"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			turnLine(t)
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(turnRuntime(), &stdout, &stderr, append([]string{"--", os.Args[0], gateTurnTestArguments}, given...)...)

			// Assert
			var got []string
			if err := json.Unmarshal([]byte(stdout.String()), &got); exit != 0 || err != nil || fmt.Sprint(got) != fmt.Sprint(given) {
				t.Errorf("exit = %d, the command was given %q (%v); want %q; stderr=%q", exit, got, err, given, stderr.String())
			}
		})
	}
}

// A shell's command string ends a word wherever cmd or PowerShell would,
// with or without a space, so a gate's command is read however it is joined.
func TestGateWaitReadsTheWordsOfAShellsCommand(t *testing.T) {
	for name, line := range map[string]string{
		"a double-quoted program": `"C:\with space\no-mistakes.exe" axi run`,
		"a single-quoted program": `& 'C:\with space\no-mistakes.exe' axi run`,
		"after &&":                `cd /d C:\repo&&no-mistakes axi run`,
		"before a pipe":           `no-mistakes axi run|more`,
		"after a semicolon":       `cd C:\repo;no-mistakes axi run`,
		"in parentheses":          `(no-mistakes axi run)`,
		"across lines and tabs":   "no-mistakes\taxi\r\nrun",
		"before a redirect":       `no-mistakes axi run>out.txt`,
		"before an input":         `no-mistakes axi run<answers.txt`,
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			waits := gateWait([]string{"cmd.exe", "/c", line})

			// Assert
			if waits != "no-mistakes axi run" {
				t.Errorf("gateWait read %q in %q; want no-mistakes axi run", waits, line)
			}
		})
	}
}

// A command that cannot be started is said so, with exit 126, and the turn
// taken for it is given back.
func TestGateTurnSaysWhenItsCommandDidNotStart(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	missing := filepath.Join(t.TempDir(), "no-such-program.exe")
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(turnRuntime(), &stdout, &stderr, "--", missing, "an argument")

	// Assert
	if want := "goblins gate turn: the command did not start: "; exit != 126 || !strings.HasPrefix(stderr.String(), want) || strings.Count(stderr.String(), "\n") != 1 || stdout.String() != "" {
		t.Errorf("exit = %d, stderr = %q, stdout = %q; want 126 and one line that starts %q", exit, stderr.String(), stdout.String(), want)
	}
	if holding, waiting, err := verify.Line(slots); err != nil || len(holding) != 0 || len(waiting) != 0 {
		t.Errorf("the line holds %+v and %+v (%v); want the turn given back", holding, waiting, err)
	}
}

// A run keeps a record of its execution with the report store's others, and
// none of its command's output, which its caller keeps, and prunes the store
// after it, as a goblins verify tier does.
func TestGateTurnKeepsARecordOfItsRunButNotItsOutput(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	dir := commandFolder(t)
	executions := filepath.Join(filepath.Dir(slots), "executions")
	if err := os.MkdirAll(executions, 0o700); err != nil {
		t.Fatal(err)
	}
	abandoned := filepath.Join(executions, "AAAAAAAAAAAAAAAAAAAAAAAAAA.json.stdout.log")
	if err := os.WriteFile(abandoned, []byte("log"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(abandoned, old, old); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(turnRuntime(), &stdout, &stderr, turnCommand(dir, "command", 0, false)...)

	// Assert
	if exit != 0 || stdout.String() != commandOutput("command") {
		t.Fatalf("exit = %d, stdout = %q; want the command's 0 and its own output", exit, stdout.String())
	}
	records, err := filepath.Glob(filepath.Join(executions, "*.json"))
	if err != nil || len(records) != 1 {
		t.Fatalf("records = %v, %v; want the run's one", records, err)
	}
	record, err := verify.LoadExecution(records[0])
	if err != nil || record.Status != "passed" || record.StdoutLog != "" || record.StderrLog != "" || record.Command[0] != os.Args[0] {
		t.Fatalf("record = %+v, %v; want the command's pass with no logs", record, err)
	}
	if logs, err := filepath.Glob(filepath.Join(executions, "*.log")); err != nil || len(logs) != 0 {
		t.Fatalf("logs = %v, %v; want none, the abandoned one pruned", logs, err)
	}
}

// A run whose record cannot be begun, as in a store whose executions folder
// is a file, took no turn and started nothing, so it exits 125 and says so,
// which a gate parks rather than read as a failed test.
func TestGateTurnTakesNoTurnWhenItsRecordCannotBeBegun(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	dir := commandFolder(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(slots), "executions"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(turnRuntime(), &stdout, &stderr, turnCommand(dir, "command", 0, false)...)

	// Assert
	lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
	if exit != 125 || left(dir, "command", "started") || !strings.HasPrefix(lines[len(lines)-1], "goblins gate turn: this run takes no turn: ") {
		t.Fatalf("exit = %d, the command started = %v, stderr = %q; want 125 with nothing started and a last line that says so", exit, left(dir, "command", "started"), stderr.String())
	}
}

// A run with no standard output or error, as a process started without them
// has, takes no turn and starts nothing, rather than keep the command's
// output in the report store where its caller would never see it.
func TestGateTurnTakesNoTurnWithoutStandardOutput(t *testing.T) {
	// Arrange
	turnLine(t)
	dir := commandFolder(t)
	var missing *os.File

	// Act
	exit := runWithRuntime(append([]string{"gate", "turn"}, turnCommand(dir, "command", 0, false)...), missing, missing, turnRuntime())

	// Assert
	if exit != 125 || left(dir, "command", "started") {
		t.Fatalf("exit = %d, the command started = %v; want 125 with nothing started", exit, left(dir, "command", "started"))
	}
}

// A goblin starts its heavy run in the background with --detach, rather
// than with a process start of its own that may show a console window on the
// Overlord's desktop: the run starts hidden and detached, in a console with
// no window at all that its command shares, its output appended to the log
// and its pid written beside it, and goblins gate turn returns at once with the
// pid. Its last line in the log says how it ended.
func TestGateTurnDetachStartsTheRunHiddenWithItsPidAndLog(t *testing.T) {
	// Arrange
	turnLine(t)
	dir := commandFolder(t)
	log := filepath.Join(t.TempDir(), "run.log")
	runtime := turnRuntime()
	runtime.gateTurnSelf = []string{os.Args[0], gateTurnTestWrapper}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(runtime, &stdout, &stderr, append([]string{"--detach", log}, turnCommand(dir, "command", 3, true)...)...)

	// Assert
	if exit != 0 || stderr.String() != "" {
		t.Fatalf("exit = %d, stderr = %q; want 0 and nothing on stderr", exit, stderr.String())
	}
	data, err := os.ReadFile(log + ".pid")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("the pid file holds %q: %v", data, err)
	}
	endAtCleanup(t, pid)
	if want := fmt.Sprintf("goblins gate turn: started the run hidden and detached as pid %d: its output goes to %s, its pid is in %s, and its last line there says how it ended\n", pid, log, log+".pid"); stdout.String() != want {
		t.Errorf("stdout = %q; want %q", stdout.String(), want)
	}
	eventually(t, "the detached run's command starts", func() bool { return left(dir, "command", "started") })
	if window, err := os.ReadFile(filepath.Join(dir, "command.window")); err != nil || string(window) != "0" {
		t.Errorf("the command's console window = %q (%v); want 0, a console with no window", window, err)
	}
	letGo(t, dir, "command")
	eventually(t, "the detached run says how it ended", func() bool {
		data, _ := os.ReadFile(log)
		return strings.Contains(string(data), "goblins gate turn: the detached run ended with exit 3 after ")
	})
	if data, _ := os.ReadFile(log); !strings.HasPrefix(string(data), commandOutput("command")+commandErrors("command")) {
		t.Errorf("log = %q; want the command's output, then the run's last line", data)
	}
}

// goblins gate turns --json gives the line in a shape the board reads, its keys
// fixed: each run that holds a turn, each that waits, in the order it takes
// its turn, with its low priority, and the machine's memory against the
// floor the line's head waits for.
func TestGateTurnsJSONGivesTheLine(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	holder, err := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Who: "a suite that holds the line", Limit: time.Minute, Poll: 10 * time.Millisecond}.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	waiter := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Who: "PrecisionDocs CI: backend-shard (1)", Limit: time.Minute, Poll: 10 * time.Millisecond, IsLowPriority: true}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = waiter.Wait(ctx)
	}()
	defer func() {
		cancel()
		<-ended
	}()
	eventually(t, "the low-priority run joins the line", func() bool {
		_, waiting, err := verify.Line(slots)
		return err == nil && len(waiting) == 1 && waiting[0].Who == waiter.Who
	})
	var stdout, stderr bytes.Buffer

	// Act
	exit := runGateTurnsJSON(&stdout, &stderr, plenty)

	// Assert
	var report struct {
		Capacity  *int             `json:"capacity"`
		IsWeighed *bool            `json:"is_weighed"`
		Holding   []map[string]any `json:"holding"`
		Waiting   []map[string]any `json:"waiting"`
		Memory    map[string]any   `json:"memory"`
		Hold      *string          `json:"hold"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); exit != 0 || err != nil {
		t.Fatalf("goblins gate turns --json exited %d, printing %q (%v), and said %q; want the line as JSON", exit, stdout.String(), err, stderr.String())
	}
	if report.Capacity == nil || report.IsWeighed == nil || len(report.Holding) != 1 || report.Holding[0]["who"] != "a suite that holds the line" || len(report.Waiting) != 1 || report.Waiting[0]["who"] != waiter.Who || report.Waiting[0]["is_low_priority"] != true {
		t.Errorf("the report is %s; want the holder, then the waiter at the lowest priority", stdout.String())
	}
	for _, run := range append(report.Holding, report.Waiting...) {
		for _, key := range []string{"who", "pid", "since", "budget_seconds", "now", "estimate_bytes", "used_bytes", "is_low_priority", "is_test_step"} {
			if _, has := run[key]; !has {
				t.Errorf("a run %v lacks %q; want every run to carry every key", run, key)
			}
		}
	}
	if report.Memory["available_bytes"] != float64(64<<30) || report.Memory["commit_available_bytes"] != float64(64<<30) || report.Memory["is_short"] != false {
		t.Errorf("the memory is %v; want the machine's 64 GiB of each, not short", report.Memory)
	}
	if floor, isNumber := report.Memory["floor_bytes"].(float64); !isNumber || floor <= 0 {
		t.Errorf("the floor is %v; want the bytes the line's head waits for", report.Memory["floor_bytes"])
	}
	if report.Hold == nil || *report.Hold != "" {
		t.Errorf("the hold is %v; want it there and empty, since the line's floor and a new goblin's session are free", report.Hold)
	}
}

// goblins gate turns --json gives the floor the run at the head of the line
// waits for, the Docker it starts included: on a line of one turn, a run that
// starts Docker with the default 2.5 GiB and 2 GiB for Docker waits for the
// 4 GiB floor and both, 8.5 GiB (#2808).
func TestGateTurnsJSONGivesTheFloorOfADockerRunAtTheHead(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	waiter := verify.Admission{Dir: slots, Floor: 4 << 30, Available: func() (uint64, error) { return 1 << 30, nil }, IsDocker: true, Docker: 2 << 30, Who: "a run that starts Docker", Limit: time.Minute, Poll: 10 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = waiter.Wait(ctx)
	}()
	defer func() {
		cancel()
		<-ended
	}()
	eventually(t, "the run that starts Docker joins the line", func() bool {
		_, waiting, err := verify.Line(slots)
		return err == nil && len(waiting) == 1 && waiting[0].Who == waiter.Who
	})
	var stdout, stderr bytes.Buffer

	// Act
	exit := runGateTurnsJSON(&stdout, &stderr, plenty)

	// Assert
	var report struct {
		Memory struct {
			FloorBytes uint64 `json:"floor_bytes"`
		} `json:"memory"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); exit != 0 || err != nil || report.Memory.FloorBytes != 17<<29 {
		t.Fatalf("goblins gate turns --json exited %d, printing %q (%v), and said %q; want the 8.5 GiB floor of the run that starts Docker", exit, stdout.String(), err, stderr.String())
	}
}

// A line nobody holds or waits in is empty lists, never null, so the board
// reads one shape whatever the line holds.
func TestGateTurnsJSONGivesAnEmptyLineAsEmptyLists(t *testing.T) {
	// Arrange
	turnLine(t)
	var stdout, stderr bytes.Buffer

	// Act
	exit := runGateTurnsJSON(&stdout, &stderr, plenty)

	// Assert
	if exit != 0 || !strings.Contains(stdout.String(), `"holding":[]`) || !strings.Contains(stdout.String(), `"waiting":[]`) {
		t.Errorf("goblins gate turns --json exited %d and printed %q; want empty lists", exit, stdout.String())
	}
}

// goblins gate turns takes --json and nothing else.
func TestGateTurnsRefusesWhatItDoesNotTake(t *testing.T) {
	for _, args := range [][]string{{"turns", "--yaml"}, {"turns", "--json", "--json"}, {"turns", "json"}} {
		// Arrange
		var stdout, stderr bytes.Buffer

		// Act
		exit := runGate(args, &stdout, &stderr, commandRuntime{availableMemory: plenty})

		// Assert
		if exit != 2 || !strings.Contains(stderr.String(), "usage: goblins gate turns [--json]") || stdout.Len() != 0 {
			t.Errorf("goblins gate %q = %d, %q; want 2 and its usage", args, exit, stderr.String())
		}
	}
}

// goblins gate turns says which waiting run waits at the lowest priority.
func TestGateTurnsMarksALowPriorityRun(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	holder, err := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Who: "a suite that holds the line", Limit: time.Minute, Poll: 10 * time.Millisecond}.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	waiter := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Who: "PrecisionDocs CI: backend-shard (1)", Limit: time.Minute, Poll: 10 * time.Millisecond, IsLowPriority: true}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = waiter.Wait(ctx)
	}()
	defer func() {
		cancel()
		<-ended
	}()
	eventually(t, "the low-priority run joins the line", func() bool {
		_, waiting, err := verify.Line(slots)
		return err == nil && len(waiting) == 1 && waiting[0].Who == waiter.Who
	})
	var stdout, stderr bytes.Buffer

	// Act
	exit := runGateTurns(&stdout, &stderr, plenty)

	// Assert
	if exit != 0 || !strings.Contains(stdout.String(), "1. PrecisionDocs CI: backend-shard (1) (pid ") || !strings.Contains(stdout.String(), ", at the lowest priority") {
		t.Errorf("goblins gate turns exited %d and printed %q; want the waiting run marked as at the lowest priority", exit, stdout.String())
	}
}

// A detached run keeps its low priority.
func TestGateTurnDetachKeepsItsLowPriority(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	dir := commandFolder(t)
	holder, err := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Who: "a suite that holds the line", Limit: time.Minute, Poll: 10 * time.Millisecond}.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	log := filepath.Join(t.TempDir(), "run.log")
	runtime := turnRuntime()
	runtime.gateTurnSelf = []string{os.Args[0], gateTurnTestWrapper}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(runtime, &stdout, &stderr, append([]string{"--low-priority", "--detach", log}, turnCommand(dir, "command", 0, true)...)...)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %q; want the run started detached", exit, stderr.String())
	}
	if data, err := os.ReadFile(log + ".pid"); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
			endAtCleanup(t, pid)
		}
	}
	eventually(t, "the detached run joins the line at the lowest priority", func() bool {
		_, waiting, err := verify.Line(slots)
		return err == nil && len(waiting) == 1 && waiting[0].IsLowPriority
	})
}

// endAtCleanup ends the detached run pid when the test ends, and waits until
// it has: Kill only asks Windows to end it, and the run's log stays open, so
// its folder cannot be removed, until it has ended. The process is opened
// now, while the run lives, so a pid reused once it ends is never ended.
func endAtCleanup(t *testing.T, pid int) {
	t.Helper()
	process, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	t.Cleanup(func() {
		_ = process.Kill()
		_, _ = process.Wait()
	})
}

// A detached run keeps its wait: one that takes no turn within it starts
// nothing, and its log says so.
func TestGateTurnDetachKeepsItsWait(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	dir := commandFolder(t)
	holder, err := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Who: "a suite that holds the line", Limit: time.Minute, Poll: 10 * time.Millisecond}.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	log := filepath.Join(t.TempDir(), "run.log")
	runtime := turnRuntime()
	runtime.gateTurnSelf = []string{os.Args[0], gateTurnTestWrapper}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(runtime, &stdout, &stderr, append([]string{"--as", "suite", "--wait", "1s", "--detach", log}, turnCommand(dir, "command", 3, false)...)...)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %q; want the run started detached", exit, stderr.String())
	}
	if data, err := os.ReadFile(log + ".pid"); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
			endAtCleanup(t, pid)
		}
	}
	eventually(t, "the detached run says how it ended", func() bool {
		data, _ := os.ReadFile(log)
		return strings.Contains(string(data), fmt.Sprintf("goblins gate turn: the detached run ended with exit %d after ", exitNoTurn))
	})
	if data, _ := os.ReadFile(log); !strings.Contains(string(data), "goblins gate turn: this run takes no turn: it took no turn within its wait of 1s") || left(dir, "command", "started") {
		t.Errorf("log = %q, started = %v; want nothing started and the wait named as why", data, left(dir, "command", "started"))
	}
}

// A run that cannot be detached starts nothing, says why and takes no turn.
func TestGateTurnDetachThatCannotStartTakesNoTurn(t *testing.T) {
	// Arrange
	slots := turnLine(t)
	dir := commandFolder(t)
	log := filepath.Join(t.TempDir(), "no-such-folder", "run.log")
	runtime := turnRuntime()
	runtime.gateTurnSelf = []string{os.Args[0], gateTurnTestWrapper}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(runtime, &stdout, &stderr, append([]string{"--detach", log}, turnCommand(dir, "command", 0, false)...)...)

	// Assert
	if exit != 125 || stdout.String() != "" || !strings.HasPrefix(stderr.String(), "goblins gate turn: this run takes no turn: it could not be started detached: ") {
		t.Errorf("exit = %d, stdout = %q, stderr = %q; want 125, nothing on stdout and why on stderr", exit, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(log + ".pid"); !os.IsNotExist(err) {
		t.Errorf("pid file: %v; want none", err)
	}
	if _, err := os.Stat(slots); !os.IsNotExist(err) || left(dir, "command", "started") {
		t.Errorf("the line's folder %v, the command started %v; want neither", err, left(dir, "command", "started"))
	}
}

// A size of memory is read in GiB or MiB, and a run started detached carries
// it, as given, with its name and its wait.
func TestGateTurnMemoryIsReadAndCarriedDetached(t *testing.T) {
	for _, row := range []struct {
		given string
		want  uint64
	}{
		{"7GiB", 7 << 30},
		{"2.5GiB", 5 << 29},
		{"512MiB", 512 << 20},
	} {
		t.Run(row.given, func(t *testing.T) {
			// Act
			request, err := parseGateTurn([]string{"--as", "desktop CI", "--wait", "30s", "--memory", row.given, "--", "goblins", "ci-runner", "job"})

			// Assert
			if err != nil || request.memory != row.want {
				t.Fatalf("parseGateTurn = %+v, %v; want %d bytes", request, err, row.want)
			}
			want := []string{"--detached", "--as=desktop CI", "--wait=30s", "--memory=" + row.given, "--", "goblins", "ci-runner", "job"}
			if got := detachedArguments(request); !slices.Equal(got, want) {
				t.Errorf("detachedArguments = %q; want %q", got, want)
			}
		})
	}
}

func TestGateTurnCarriesRunIdentityWhenDetached(t *testing.T) {
	comparison := strings.Repeat("b", 64)
	request, err := parseGateTurn([]string{"--gate-run", "01M676ZFNGYZBZPD10GCJH9A0Y", "--test-comparison-sha", comparison, "--", "program", "--gate-run=command-owned", "--test-comparison-sha=command-owned"})
	if err != nil {
		t.Fatal(err)
	}

	arguments := detachedArguments(request)
	detached, err := parseGateTurn(arguments)

	want := []string{"--detached", "--gate-run", "01M676ZFNGYZBZPD10GCJH9A0Y", "--test-comparison-sha", comparison, "--", "program", "--gate-run=command-owned", "--test-comparison-sha=command-owned"}
	if !slices.Equal(arguments, want) || err != nil || !detached.isDetached || detached.gateRun != "01M676ZFNGYZBZPD10GCJH9A0Y" || detached.testComparisonSHA != comparison || !slices.Equal(detached.command, []string{"program", "--gate-run=command-owned", "--test-comparison-sha=command-owned"}) {
		t.Fatalf("arguments=%q detached=%+v err=%v; want the full run identity and unchanged command arguments", arguments, detached, err)
	}
}

func TestGateTurnExecutionLimitEndsAStalledCommand(t *testing.T) {
	for _, isDetached := range []bool{false, true} {
		t.Run(fmt.Sprintf("detached=%v", isDetached), func(t *testing.T) {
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
			runtime := turnRuntime()
			runtime.gateTurnSelf = []string{os.Args[0], gateTurnTestWrapper}
			log := filepath.Join(t.TempDir(), "limited.log")
			args := []string{"--execution-limit", "2s"}
			if isDetached {
				args = append(args, "--detach", log)
			}
			args = append(args, "--", program)
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(runtime, &stdout, &stderr, args...)
			said := stderr.String()
			if isDetached {
				if exit != 0 {
					t.Fatalf("detach = %d, %q; want the bounded run started", exit, said)
				}
				data, err := os.ReadFile(log + ".pid")
				if err != nil {
					t.Fatal(err)
				}
				pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
				if err != nil {
					t.Fatal(err)
				}
				endAtCleanup(t, pid)
				eventually(t, "the detached bounded run ends", func() bool {
					data, _ := os.ReadFile(log)
					said = string(data)
					return strings.Contains(said, "the detached run ended with exit 124 after ")
				})
			} else if exit != 124 {
				t.Fatalf("exit = %d, %q; want execution timeout 124", exit, said)
			}

			// Assert
			if !strings.Contains(said, "execution limit of 2s") {
				t.Fatalf("stderr = %q; want the execution timeout named", said)
			}
			records, err := filepath.Glob(filepath.Join(filepath.Dir(slots), "executions", "*.json"))
			if err != nil || len(records) != 1 {
				t.Fatalf("records = %v, %v; want one execution receipt", records, err)
			}
			record, err := verify.LoadExecution(records[0])
			if err != nil || record.Status != "failed" || !strings.Contains(record.Failure, verify.ErrLimit.Error()) || !record.Measurement.CleanupConfirmed || record.Measurement.Usage.ActiveProcesses != 0 || record.Measurement.Usage.TotalProcesses == 0 {
				t.Fatalf("receipt = %+v, %v; want a timed-out command with measured cleanup", record, err)
			}
			if holding, waiting, err := verify.Line(slots); err != nil || len(holding)+len(waiting) != 0 {
				t.Fatalf("line = %+v, %+v, %v; want no remaining custody", holding, waiting, err)
			}
		})
	}
}

func TestGateTurnRejectsInvalidExecutionLimitsBeforeStarting(t *testing.T) {
	for _, value := range []string{"", "soon", "0", "0s", "-1s", "999999999999h", "--wait=1s"} {
		t.Run(value, func(t *testing.T) {
			// Arrange
			slots := turnLine(t)
			log := filepath.Join(t.TempDir(), "never.log")
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(turnRuntime(), &stdout, &stderr, "--execution-limit="+value, "--detach", log, "--", os.Args[0], gateTurnTestArguments)

			// Assert
			if exit != exitNoTurn || stdout.String() != "" || !strings.Contains(stderr.String(), "--execution-limit takes a duration") {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q; want a duration refusal before detaching", exit, stdout.String(), stderr.String())
			}
			for _, path := range []string{slots, log, log + ".pid", filepath.Join(filepath.Dir(slots), "executions")} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("refused run created %s: %v", path, err)
				}
			}
		})
	}
}

func TestGateTurnCarriesExecutionLimitIndependentlyOfWait(t *testing.T) {
	for _, option := range [][]string{{"--execution-limit", "3s"}, {"--execution-limit=3s"}} {
		// Arrange
		args := append(append([]string{}, option...), "--wait=9s", "--", "program", "--execution-limit=child-argument")

		// Act
		request, err := parseGateTurn(args)
		if err != nil {
			t.Fatal(err)
		}
		detached, err := parseGateTurn(detachedArguments(request))

		// Assert
		if err != nil || !detached.isDetached || detached.wait != 9*time.Second || !slices.Equal(detached.command, []string{"program", "--execution-limit=child-argument"}) || !slices.Contains(detachedArguments(request), "--execution-limit=3s") {
			t.Fatalf("detached = %+v, %v; want both independent limits and untouched command arguments", detached, err)
		}
	}
}

// runGateTurnTestProgram runs this binary as one of those programs, or says
// that its arguments name none.
func runGateTurnTestProgram() (int, bool) {
	if len(os.Args) < 2 {
		return 0, false
	}
	switch os.Args[1] {
	case gateTurnTestWrapper:
		if !takeBackCtrlC() {
			return 6, true
		}
		runtime := defaultCommandRuntime()
		marker := os.Getenv(gateTurnTestMemoryVariable)
		runtime.availableMemory = func() (supervisor.Memory, error) {
			memory := supervisor.Memory{Available: 64 << 30, CommitAvailable: 64 << 30}
			if _, err := os.Stat(marker); err == nil {
				switch filepath.Base(marker) {
				case "commit-short":
					memory.CommitAvailable = 3 << 30
				case "reserve-short":
					memory.Available = 1 << 30
				default:
					memory.Available = 3 << 30
				}
			}
			return memory, nil
		}
		return runWithRuntime(append([]string{"gate", "turn"}, os.Args[2:]...), os.Stdout, os.Stderr, runtime), true
	case gateTurnTestCommand:
		return runGateTurnTestCommand(os.Args[2:]), true
	case gateTurnTestArguments:
		if err := json.NewEncoder(os.Stdout).Encode(os.Args[2:]); err != nil {
			return 1, true
		}
		return 0, true
	case gateTurnTestGateTest:
		return gateTestWith(standIn(), os.Stdout, os.Stderr, os.Args[2:]...), true
	case gateTurnTestPrepush:
		runtime := defaultCommandRuntime()
		runtime.availableMemory = plenty
		runtime.gateDisk = roomy
		runtime.pushRun = func(_ context.Context, command []string, _ string, _ []string, stdout, _ io.Writer) (int, error) {
			fmt.Fprintln(stdout, "ran "+strings.Join(command, " "))
			return 0, nil
		}
		return gatePrepushWith(runtime, os.Stdout, os.Stderr), true
	}
	return 0, false
}

// runGateTurnTestCommand is the command name of the folder dir: it leaves
// name.pid holding its pid and name.started holding the turn its
// environment names, leaves name.overlap
// when another command of the folder has started and not ended, writes its
// output, waits for name.release when it was told to hold, leaves name.ended
// and exits with the code it was given.
func runGateTurnTestCommand(args []string) int {
	dir, name := args[0], args[1]
	exit, err := strconv.Atoi(args[2])
	if err != nil {
		return 99
	}
	// A command told to answer a Ctrl+C listens for one before it says it
	// started, leaves name.interrupted when it hears it and exits 7.
	var interrupts chan os.Signal
	if len(args) > 3 && args[3] == "answer-ctrl-c" {
		interrupts = make(chan os.Signal, 1)
		signal.Notify(interrupts, os.Interrupt)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".pid"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return 99
	}
	if err := os.WriteFile(filepath.Join(dir, name+".window"), []byte(strconv.FormatUint(uint64(consoleWindow()), 10)), 0o644); err != nil {
		return 99
	}
	var committed []byte
	if mebibytes, err := strconv.Atoi(os.Getenv(gateTurnTestCommitVariable)); err == nil {
		committed = make([]byte, mebibytes<<20)
		for at := 0; at < len(committed); at += 4096 {
			committed[at] = 1
		}
	}
	defer runtime.KeepAlive(committed)
	started := filepath.Join(dir, name+".started")
	if err := os.WriteFile(started, []byte(os.Getenv(verify.TurnVariable)), 0o644); err != nil {
		return 99
	}
	others, _ := filepath.Glob(filepath.Join(dir, "*.started"))
	for _, other := range others {
		if _, err := os.Stat(strings.TrimSuffix(other, ".started") + ".ended"); other != started && err != nil {
			os.WriteFile(filepath.Join(dir, name+".overlap"), []byte(filepath.Base(other)), 0o644)
		}
	}
	os.Stdout.WriteString(commandOutput(name))
	os.Stderr.WriteString(commandErrors(name))
	if interrupts != nil {
		select {
		case <-interrupts:
			if err := os.WriteFile(filepath.Join(dir, name+".interrupted"), nil, 0o644); err != nil {
				return 99
			}
			return 7
		case <-time.After(time.Minute):
			return 98
		}
	}
	for len(args) > 3 && args[3] == "hold" {
		if _, err := os.Stat(filepath.Join(dir, name+".release")); err == nil {
			break
		}
		// Its test is over and took the folder with it.
		if _, err := os.Stat(dir); err != nil {
			return 98
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".ended"), nil, 0o644); err != nil {
		return 99
	}
	return exit
}

// A run starts Docker when the program it runs, or one a shell's command
// string among its arguments runs, is the docker or docker-compose program or
// goblins services up; a folder, a test or a search named docker runs no
// Docker (#2808).
func TestStartsDockerReadsTheCommandsWords(t *testing.T) {
	for _, test := range []struct {
		command []string
		want    bool
	}{
		{[]string{"docker", "compose", "up", "-d"}, true},
		{[]string{"docker-compose", "up"}, true},
		{[]string{`C:\Program Files\Docker\Docker\resources\bin\docker.exe`, "info"}, true},
		{[]string{"cmd", "/c", "docker compose up -d && npm test"}, true},
		{[]string{"goblins", "services", "up", "PrecisionDocs-AI", "--task", "cg-a"}, true},
		{[]string{`C:\dev\code-goblins\bin\goblins.exe`, "services", "up", "PrecisionDocs-AI"}, true},
		{[]string{"goblins", "services", "down", "PrecisionDocs-AI"}, false},
		{[]string{"go", "test", "./internal/docker/..."}, false},
		{[]string{"npm", "run", "docker:test"}, false},
		{[]string{"go", "test", "./..."}, false},
		{[]string{"sh", "-c", "npm ci; docker compose up -d"}, true},
		{[]string{"cmd", "/c", "cd docker && npm test"}, false},
		{[]string{"go", "test", "./...", "-run", "Docker"}, false},
		{[]string{"grep", "docker", "log.txt"}, false},
		{[]string{"cmd", "/c", "findstr docker log.txt"}, false},
		{[]string{"cmd", "/c", "docker", "compose", "up", "-d"}, true},
		{[]string{"pwsh", "-Command", "docker", "compose", "up", "-d"}, true},
		{[]string{`C:\Windows\System32\cmd.exe`, "/C", "npm ci && docker compose up -d"}, true},
		{[]string{"powershell.exe", "-NoProfile", "-Command", "docker info"}, true},
		{[]string{"bash", "-c", "docker-compose up"}, true},
		{[]string{"go", "test", "./...", "-run", "Docker compose"}, false},
		{[]string{"git", "commit", "-m", "docker compose fix"}, false},
		{[]string{"cmd", "/c", "echo", "docker"}, false},
	} {
		t.Run(strings.Join(test.command, " "), func(t *testing.T) {
			// Act
			got := startsDocker(test.command)

			// Assert
			if got != test.want {
				t.Fatalf("startsDocker(%q) = %v, want %v", test.command, got, test.want)
			}
		})
	}
}

// With 5.4 GB free against the 4 GB floor, as on 2026-11-19, a run that
// starts no Docker takes its turn, while one that starts Docker waits for the
// floor, Docker's engine and virtual machine and its own estimate, and
// starts nothing in its wait (#2808).
func TestGateTurnAdmitsARunThatStartsDockerOnlyWithRoomForDocker(t *testing.T) {
	for _, test := range []struct {
		name      string
		flags     []string
		command   []string
		wantExit  int
		wantSaid  string
		isStarted bool
	}{
		{name: "a run that starts no Docker", flags: []string{"--wait", "3s"}, wantExit: 6, isStarted: true},
		{name: "a run declared to start Docker", flags: []string{"--wait", "3s", "--docker", "--memory", "1GiB"}, wantExit: exitNoTurn, wantSaid: "5.4 GB of memory is available and the floor is 7.0 GB; this run is next in line; its command starts Docker, so its floor adds 2.0 GB for Docker (its engine and virtual machine, estimated) and 1.0 GB for its own run"},
		{name: "a run whose command starts Docker", flags: []string{"--wait", "3s"}, command: []string{"--", "docker", "compose", "up", "-d"}, wantExit: exitNoTurn, wantSaid: "5.4 GB of memory is available and the floor is 8.5 GB; this run is next in line; its command starts Docker, so its floor adds 2.0 GB for Docker (its engine and virtual machine, estimated) and 2.5 GB for its own run"},
		{name: "a light run declared to start Docker", flags: []string{"--wait", "3s", "--light", "--docker", "--memory", "1GiB", "--execution-limit", "1m"}, wantExit: exitNoTurn, wantSaid: "a light run waits beside the line for memory: 5.4 GB of memory is available and the floor is 7.0 GB; its command starts Docker, so its floor adds 2.0 GB for Docker (its engine and virtual machine, estimated) and 1.0 GB for its own run"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			turnLine(t)
			dir := commandFolder(t)
			runtime := turnRuntime()
			runtime.availableMemory = func() (supervisor.Memory, error) {
				return supervisor.Memory{Available: 5_850_000_000, CommitAvailable: 16 << 30}, nil
			}
			command := test.command
			if command == nil {
				command = turnCommand(dir, "command", 6, false)
			}
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(runtime, &stdout, &stderr, append(test.flags, command...)...)

			// Assert
			if exit != test.wantExit || left(dir, "command", "started") != test.isStarted || !strings.Contains(stderr.String(), test.wantSaid) {
				t.Fatalf("exit = %d, started = %v, stderr = %q; want exit %d, started %v, saying %q", exit, left(dir, "command", "started"), stderr.String(), test.wantExit, test.isStarted, test.wantSaid)
			}
		})
	}
}

// On a line of one slot, a run that names its memory waits for that memory
// and the 2 GB desktop reserve when the two pass the 4 GB floor, and one that
// names none, or names little, keeps the flat floor (#3083).
func TestGateTurnOnALineOfOneSlotWaitsForTheMemoryARunNames(t *testing.T) {
	for _, test := range []struct {
		name      string
		available uint64
		flags     []string
		wantExit  int
		wantSaid  string
		isStarted bool
	}{
		{name: "a run that names no memory", available: 5_850_000_000, flags: []string{"--wait", "3s"}, wantExit: 6, isStarted: true},
		{name: "a run that names 1 GiB", available: 5_850_000_000, flags: []string{"--wait", "3s", "--memory", "1GiB"}, wantExit: 6, isStarted: true},
		{name: "a run that names 1 GiB, with 3.5 GB free", available: 7 << 29, flags: []string{"--wait", "3s", "--memory", "1GiB"}, wantExit: exitNoTurn, wantSaid: "3.5 GB of memory is available and the floor is 4.0 GB"},
		{name: "a run that names 6 GiB", available: 5_850_000_000, flags: []string{"--wait", "3s", "--memory", "6GiB"}, wantExit: exitNoTurn, wantSaid: "5.4 GB of memory is available and the floor is 8.0 GB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			turnLine(t)
			dir := commandFolder(t)
			runtime := turnRuntime()
			runtime.availableMemory = func() (supervisor.Memory, error) {
				return supervisor.Memory{Available: test.available, CommitAvailable: 16 << 30}, nil
			}
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(runtime, &stdout, &stderr, append(test.flags, turnCommand(dir, "command", 6, false)...)...)

			// Assert
			if exit != test.wantExit || left(dir, "command", "started") != test.isStarted || !strings.Contains(stderr.String(), test.wantSaid) {
				t.Fatalf("exit = %d, started = %v, stderr = %q; want exit %d, started %v, saying %q", exit, left(dir, "command", "started"), stderr.String(), test.wantExit, test.isStarted, test.wantSaid)
			}
		})
	}
}

// A run of a task that starts Docker waits for the room its project's
// services stack needs, as services.json declares it until a start measured
// it, and none while a task holds the stack: 5.4 GB free is short of the 4 GB
// floor, its 1 GB and the declared 3 GB, and covers the floor and its 1 GB.
// A run whose task's record cannot be read takes no turn, as the room it
// needs is not known (#2808).
func TestGateTurnWaitsForTheRoomItsTasksServicesStackNeeds(t *testing.T) {
	for _, test := range []struct {
		name         string
		isUnreadable bool
		stack        services.Stack
		wantExit     int
		wantSaid     string
		isStarted    bool
	}{
		{name: "a stack declared and down", wantExit: exitNoTurn, wantSaid: "the floor is 8.0 GB; this run is next in line; its command starts Docker, so its floor adds 3.0 GB for Docker (PrecisionDocs-AI's services, estimated, not measured yet) and 1.0 GB for its own run"},
		{name: "a stack another task holds", stack: services.Stack{Holders: []services.Hold{{Task: "cg-other", Since: time.Now()}}}, wantExit: 6, isStarted: true},
		{name: "a task whose record cannot be read", isUnreadable: true, wantExit: exitNoTurn, wantSaid: "goblins gate turn: this run takes no turn: its command starts Docker, and the room it needs cannot be read"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			turnLine(t)
			dir := commandFolder(t)
			h := testHome(t)
			t.Setenv("GOBLINS_TASK_ID", "cg-docker")
			t.Setenv("NO_MISTAKES_GATE", "")
			project := filepath.Join(t.TempDir(), "PrecisionDocs-AI")
			manifest := services.ManifestPath(h.Data, project)
			if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(manifest, []byte(`{"project": "PrecisionDocs-AI", "compose": "docker-compose.dev.yml", "env_file": ".env.docker.local", "services": ["backend"], "check": ["powershell", "-NoProfile", "-File", "guard.ps1"], "memory_estimate_gb": 3}`), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(h.State, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := services.WriteRecord(h.State, services.Record{Stacks: map[string]services.Stack{"PrecisionDocs-AI": test.stack}}); err != nil {
				t.Fatal(err)
			}
			if !test.isUnreadable {
				if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "cg-docker", Project: project, Worktree: dir}); err != nil {
					t.Fatal(err)
				}
			}
			runtime := turnRuntime()
			runtime.resolveHome = func() (home.Home, error) { return h, nil }
			runtime.availableMemory = func() (supervisor.Memory, error) {
				return supervisor.Memory{Available: 5_850_000_000, CommitAvailable: 16 << 30}, nil
			}
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(runtime, &stdout, &stderr, append([]string{"--wait", "3s", "--docker", "--memory", "1GiB"}, turnCommand(dir, "command", 6, false)...)...)

			// Assert
			if exit != test.wantExit || left(dir, "command", "started") != test.isStarted || !strings.Contains(stderr.String(), test.wantSaid) {
				t.Fatalf("exit = %d, started = %v, stderr = %q; want exit %d, started %v, saying %q", exit, left(dir, "command", "started"), stderr.String(), test.wantExit, test.isStarted, test.wantSaid)
			}
		})
	}
}

// A run started detached keeps --docker, so the run that takes the turn
// waits for Docker's room as the one asked for it would have.
func TestGateTurnDetachKeepsItsDocker(t *testing.T) {
	// Act
	request, err := parseGateTurn([]string{"--docker", "--", "powershell", "-File", "stack.ps1"})

	// Assert
	want := []string{"--detached", "--docker", "--", "powershell", "-File", "stack.ps1"}
	if got := detachedArguments(request); err != nil || !slices.Equal(got, want) {
		t.Fatalf("detachedArguments = %q, %v; want %q", got, err, want)
	}
}

// A heavy turn is held only while its run works, and past its cap only while
// it still works, unless the run states its own limit. A run whose work runs
// in Docker's or WSL's virtual machine is never taken for idle (#2409).
func TestHeavyTurnHoldFitsWhatTheRunCanShowOfItsWork(t *testing.T) {
	for _, test := range []struct {
		name           string
		run            []string
		isDocker       bool
		executionLimit time.Duration
		wantWork       time.Duration
		wantCap        time.Duration
	}{
		{name: "a test suite", run: []string{"go", "test", "./..."}, wantWork: 7 * time.Second, wantCap: 90 * time.Minute},
		{name: "a run that states its own limit", run: []string{"npm", "test"}, executionLimit: 2 * time.Hour, wantWork: 7 * time.Second},
		{name: "a docker command", run: []string{"docker", "compose", "up"}, wantCap: 90 * time.Minute},
		{name: "a script declared to start docker", run: []string{"pwsh", "-File", "stack.ps1"}, isDocker: true, wantCap: 90 * time.Minute},
		{name: "a wsl command", run: []string{`C:\Windows\System32\wsl.exe`, "-d", "Ubuntu", "--", "make"}, wantCap: 90 * time.Minute},
		{name: "a shell that runs wsl", run: []string{"cmd", "/c", "npm ci && wsl -d Ubuntu -- make test"}, wantCap: 90 * time.Minute},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			var stderr strings.Builder

			// Act
			hold := heavyTurnHold(test.run, test.isDocker, test.executionLimit, defaultCommandRuntime().turnHold, &stderr)

			// Assert: the numbers the line's records chose, as docs/pipeline.md
			// gives them.
			if hold.Work != test.wantWork || hold.Idle != 20*time.Minute || hold.Cap != test.wantCap {
				t.Fatalf("hold = %+v; want work %s, idle 20m and cap %s", hold, test.wantWork, test.wantCap)
			}
			if test.wantCap == 0 {
				return
			}
			if hold.Busy != 2*time.Minute || hold.Overtime != 30*time.Minute || hold.PassedCap == nil {
				t.Fatalf("hold = %+v; want busy 2m, overtime 30m and a word on passing the cap", hold)
			}
			hold.PassedCap()
			if !strings.Contains(stderr.String(), "passed its turn's cap of 1h30m0s still working") {
				t.Fatalf("stderr = %q; want the cap's passing said", stderr.String())
			}
		})
	}
}

// A run whose work runs in WSL's virtual machine is never taken for idle,
// whether it runs wsl itself or a shell's command string does (#2409).
func TestStartsWSLReadsTheCommandsWords(t *testing.T) {
	for _, test := range []struct {
		command []string
		want    bool
	}{
		{[]string{"wsl", "-d", "Ubuntu", "--", "make"}, true},
		{[]string{`C:\Windows\System32\wsl.exe`, "make"}, true},
		{[]string{"cmd", "/c", "npm ci && wsl -d Ubuntu -- make test"}, true},
		{[]string{"pwsh", "-Command", "wsl.exe", "--", "make"}, true},
		{[]string{"bash", "-c", "cd src; wsl make"}, true},
		{[]string{"go", "test", "./internal/wsl/..."}, false},
		{[]string{"cmd", "/c", "cd wsl && npm test"}, false},
		{[]string{"git", "commit", "-m", "wsl fix"}, false},
		{[]string{"cmd", "/c", "echo", "wsl"}, false},
	} {
		t.Run(strings.Join(test.command, " "), func(t *testing.T) {
			// Act
			got := startsWSL(test.command)

			// Assert
			if got != test.want {
				t.Fatalf("startsWSL(%q) = %v, want %v", test.command, got, test.want)
			}
		})
	}
}

// goblins gate turn ends a heavy run that holds its turn and does no work, or
// that is quiet past its cap, with exit 124, a last line that says why and
// what to do next, the same words typed into its goblin, and the line free.
// A light run keeps its own bound, which the hold leaves be (#2409).
func TestGateTurnEndsAnIdleHeavyRunButNotALightOne(t *testing.T) {
	for _, test := range []struct {
		name     string
		args     []string
		hold     verify.Hold
		wantLast string
	}{
		{name: "heavy", hold: verify.Hold{Work: time.Second, Idle: time.Second, Cap: time.Hour, Busy: time.Minute, Overtime: time.Minute}, wantLast: "the line ended it, since its processes did no work for 1s while it held the turn"},
		{name: "past its cap", hold: verify.Hold{Work: time.Hour, Cap: time.Second, Busy: 500 * time.Millisecond, Overtime: time.Minute}, wantLast: "the line ended it, since it held the turn past its cap of 1s"},
		{name: "light", args: []string{"--light", "--memory", "100MiB", "--execution-limit", "4s"}, hold: verify.Hold{Work: time.Second, Idle: time.Second}, wantLast: "the light run outlived its bound of 4s"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			slots := turnLine(t)
			h, worktree, proof := goblinTerminal(t, "codex")
			t.Setenv(host.IDVariable, runEndGoblin)
			t.Setenv(host.ProofVariable, proof)
			t.Chdir(worktree)
			programs := t.TempDir()
			standin.RemoveAtCleanup(t, programs)
			program := filepath.Join(programs, "idle.exe")
			standin.Put(t, program)
			for _, variable := range standin.Env("", standin.Rule{Any: true, Hold: true}) {
				name, value, _ := strings.Cut(variable, "=")
				t.Setenv(name, value)
			}
			sent := &sentTexts{}
			runtime := turnRuntime()
			runtime.resolveHome = func() (home.Home, error) { return h, nil }
			runtime.sendText, runtime.idle = sent.send, showing(codexIdle)
			runtime.turnHold = test.hold
			args := append(append([]string{}, test.args...), "--", program)
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(runtime, &stdout, &stderr, args...)

			// Assert
			said := strings.TrimSpace(stderr.String())
			last := said[strings.LastIndex(said, "\n")+1:]
			if exit != 124 || !strings.Contains(last, test.wantLast) {
				t.Fatalf("exit = %d, last line %q; want 124 and %q\n%s", exit, last, test.wantLast, said)
			}
			if test.name == "light" && strings.Contains(said, "the line ended it") {
				t.Fatalf("stderr = %q; want a light run left to its own bound", said)
			}
			typed := sent.all()
			if len(typed) != 1 || strings.Contains(test.wantLast, "the line ended it") != strings.Contains(typed[0], ": "+test.wantLast) {
				t.Fatalf("typed %q; want one line with the last line's %q exactly when the line ended the run", typed, test.wantLast)
			}
			if holding, waiting, err := verify.Line(slots); err != nil || len(holding)+len(waiting) != 0 {
				t.Fatalf("line = %+v, %+v, %v; want it free", holding, waiting, err)
			}
		})
	}
}

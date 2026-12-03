package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/gatedb"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/processor"
	projectcfg "github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/sandbox"
	"github.com/fpresta0607/code-goblins/internal/services"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// goblins gate turn's own exit codes, for a run whose command gave none. Neither
// is a test result, and a command that itself exits with one is told apart
// by the last line on standard error, which then is not goblins gate turn's.
const (
	// exitExecutionLimit says the requested execution deadline expired.
	exitExecutionLimit = 124
	// exitNoTurn says the run gave no result of its command's: the command
	// never started, as no turn was taken or the run was interrupted before
	// it could start, or the line ended the command for the machine's
	// memory.
	exitNoTurn = verify.ExitNoResult
	// exitNotStarted says the command could not be started, including a
	// required environment binding refused before admission.
	exitNotStarted = 126
)

// How long a heavy turn is held (verify.Hold), from the line's own records of
// 2026-11-12 to 2026-12-01 on the Overlord's PC (#2409). Of 222 runs that ran,
// the longest took 61 minutes and worked all through it, with 83 minutes of
// processor time, and the longest gate Test step took 22. Real runs also go
// quiet: two goblins gate test runs on 2026-12-01 each spent 10 to 15 minutes
// before their first check at 0.5 to 1.6 seconds of processor time a minute,
// within the 15 minutes the gate gives its plan read, while a goblins process
// that only waits used 0.1 to 0.3.
const (
	// turnCap is half again the longest run measured.
	turnCap = 90 * time.Minute
	// turnBusy is how long a run past its cap may go without work.
	turnBusy = 2 * time.Minute
	// turnOvertime is how long a run still working at its cap runs on.
	turnOvertime = 30 * time.Minute
	// turnIdle is how long a run of any age may go without work, past the
	// gate's plan read.
	turnIdle = 20 * time.Minute
	// turnWork is the processor time that counts as work: 0.35 seconds a
	// minute over turnIdle, over the 0.1 to 0.3 a waiting goblins process
	// uses and under the 0.5 of the quietest real run.
	turnWork = 7 * time.Second
)

// recordedLight is when the line's own records make a run light (#3065): a
// command whose last Runs runs in the same folder, at least one, each ended
// by itself within Work having committed under Memory, runs light with Memory
// as its estimate and Limit as its bound.
type recordedLight struct {
	Runs   int
	Work   time.Duration
	Memory uint64
	Limit  time.Duration
}

// lightByRecord is the bound goblins gate turn goes by, which a test shortens.
// In the line's records
// of 2026-11-12 to 2026-12-02 on the Overlord's PC, 14 runs repeated a command
// whose earlier runs in its folder took under a minute and 1 GiB, as cargo
// fmt, ruff check and cargo test did, and they waited 5,440 seconds for a turn
// in all, one cargo fmt that ran in a second 1,625 of them. Each took under
// 90 seconds again, within the bound of twice the minute.
var lightByRecord = recordedLight{Runs: 3, Work: time.Minute, Memory: 1 << 30, Limit: 2 * time.Minute}

// statusControlCExit is the exit status of a console program Ctrl+C ended.
const statusControlCExit = 0xC000013A

const gateTurnUsage = "usage: goblins gate turn [--as <name>] [--gate-run <run-id>] [--test-comparison-sha <sha>] [--wait <duration>] [--execution-limit <duration>] [--memory <size>] [--low-priority] [--light] [--docker] [--detach <log-file>] -- <program> [<argument>...]"

// runGateTurn runs any command in the machine's one line for heavy runs, the
// line goblins gate test takes its turns in, so that one such run goes at a time
// whoever started it: another repository's test command under its gate, a
// goblin's own suite, a run one of the Overlord's sessions starts. It waits
// while another run holds the turn and while free physical memory or free
// commit is under the floor, for as long as that lasts unless --wait bounds
// that wait, or a gate's agent started the run, which waits gateAgentLineLimit
// at most (gateLineLimit). An explicit --execution-limit bounds startup and
// execution after admission, including what the command leaves running, and
// a heavy run holds its turn only while it works (heavyTurnHold).
// While it waits it says on standard error, as it starts to, whenever its
// place in line changes and once a minute, which run holds the turn and
// since when, and where this run stands.
//
// The command is the wrapper's in every other respect. It is started with
// the arguments after --, unparsed, in this folder, with this process's
// standard input, output and error and its environment, to which the turn is
// added (verify.TurnVariable) so that a command that takes turns itself, as
// goblins gate test does, runs inside this one. Standard output is the command's
// alone, every line of goblins gate turn's own goes to standard error and starts
// with its name, and with the turn free and memory to spare it writes none,
// unless the goblin whose run it is could not be told that it ended
// (tellGoblinRunEnded), or is told that its project's CI runs every test, or
// that its project's record cannot be read to tell whether it does
// (sayEveryTestInCI). The exit code is the command's. The turn is held
// until the command has ended, through an interrupt too, which the command
// is sent as well, in the console group it shares with this run, and
// answers for itself; an interrupt while the run waits takes it out of the
// line.
//
// The command runs as a measured execution (verify.Executor), in a job of
// its own that nothing it starts can leave: a run that is ended, as its
// caller's time limit ends it, ends with everything its command started.
// Once the command's own process has exited, what it left running may run
// on for the linger, after which the run ends it and names each process,
// but a machine service it started, which serves the whole machine, is left
// running and named. While free memory or commit stays under the desktop
// reserve, the run ends its command with everything it started and says so.
// The execution's record is kept with the report store's others, and holds
// no output, which is this run's caller's.
//
// A command that waits on a gate (gateWait) takes no turn: the gate's test
// command takes its own, and a turn held through the gate's agents' work
// would only keep every other run waiting.
//
// A goblin of a project whose CI runs every test is told so once, as its own
// run of goblins gate test or a whole browser suite starts (sayEveryTestInCI).
//
// A light run (--light, or a gate's Test step of a project whose record
// declares its Test light) takes a turn of its own beside the slots once free
// memory covers its estimate, however many runs hold the slots or wait for
// them (verify.Admission.IsLight), and is ended with everything it started
// once it has run its bound, its execution limit, which its last line says.
// A command the line's records show quick and small in this folder
// (isQuickByRecord) runs light too, within the records' bound, unless it is a
// gate's Test step, a low-priority run, starts Docker or WSL, or names more
// memory or a shorter execution limit than that bound. When that bound ends
// it, it says so and runs again at once in a full turn, whose end is the run's.
//
// With --detach the run is started again as a process of its own, hidden and
// detached (detachGateTurn), and this one returns at once. The detached run
// says on its last line how it ended.
func runGateTurn(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	request, err := parseGateTurn(args)
	if err != nil {
		fmt.Fprintln(stderr, gateTurnUsage)
		fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: %v\n", err)
		return exitNoTurn
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: %v\n", err)
		return exitNoTurn
	}
	if !request.isDetached {
		sayEveryTestInCI(request, stderr, runtime)
	}
	if request.detachLog != "" {
		return detachGateTurn(request, dir, stdout, stderr, runtime)
	}
	started := time.Now()
	exit := runGateTurnCommand(request, dir, started, stdout, stderr, runtime)
	if request.isDetached {
		fmt.Fprintf(stderr, "goblins gate turn: the detached run ended with exit %d after %s\n", exit, time.Since(started).Round(time.Second))
	}
	return exit
}

// runGateTurnCommand waits for the turn and runs the request's command in
// dir, as runGateTurn says, and returns the run's exit code.
func runGateTurnCommand(request gateTurnRequest, dir string, started time.Time, stdout, stderr io.Writer, runtime commandRuntime) int {
	as, wait, command := request.as, request.wait, request.command
	signals, stop := runtime.interrupts()
	defer stop()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	// One reader takes every interrupt the run is sent, while it waits and
	// while its command runs, so none is lost between the two.
	var isInterrupted atomic.Bool
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-signals:
				isInterrupted.Store(true)
				leave()
			case <-done:
				return
			}
		}
	}()
	// A run its goblin may have left in the background tells it how it
	// ended, once the turn is given back, unless it was interrupted, and why
	// when the line ended it.
	var ended string
	tell := func(exit int) {
		if isInterrupted.Load() || exit == statusControlCExit {
			return
		}
		what := strings.Join(command, " ")
		if as != "" {
			what = as
		}
		tellGoblinRunEnded(ctx, runtime, os.Getenv, "goblins gate turn", dir, what, request.isDetached, exit, time.Since(started), ended, stderr)
	}
	if waits := gateWait(command); waits != "" {
		fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: %s waits on a gate, whose test command takes its own turn, so a turn held while it waits only keeps every other run in line through the gate's agents' work\n", waits)
		// The command goes on one line, so the last line is still this run's.
		fmt.Fprintf(stderr, "goblins gate turn: run the gate's command without goblins gate turn, and any heavy command beside it in a goblins gate turn of its own: %s\n", strings.Join(strings.Fields(strings.Join(command, " ")), " "))
		tell(exitNoTurn)
		return exitNoTurn
	}
	// A run whose task cannot be read stands in line all the same, under what
	// is known of it.
	task, taskErr := gateTurnTask(ctx, dir, request.gateRun, runtime)
	if taskErr != nil {
		task = ""
	}
	executor, err := measuredExecutor("goblins gate turn", gateTurnWho(as, command, dir, task, runtime), stderr, runtime.availableMemory)
	if err != nil {
		fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: %v\n", err)
		tell(exitNoTurn)
		return exitNoTurn
	}
	executor.Admission.IsLowPriority = request.isLowPriority
	// Only a gate's Test step names its run, with its wrapper's --gate-run.
	executor.Admission.IsTestStep = request.gateRun != ""
	executor.Admission.LineLimit = gateLineLimit(runtime, os.Getenv, executor.Admission.IsTestStep)
	executor.Admission.Priority = taskPriority("goblins gate turn", task, stderr, runtime)
	executor.Admission.Task = task
	executor.Admission.Estimate = request.memory
	executor.ExecutionLimit = request.executionLimit
	if request.isLight {
		executor.Admission.IsLight = true
		executor.Admission.Budget = request.executionLimit
	}
	// The command writes to this run's own output, which a process's always
	// is a file of, so it sees what this run's caller gives it, console or
	// pipe, and the caller keeps what it writes.
	commandOutput, isOutputFile := stdout.(*os.File)
	commandErrors, isErrorsFile := stderr.(*os.File)
	if !isOutputFile || !isErrorsFile || commandOutput == nil || commandErrors == nil {
		fmt.Fprintln(stderr, "goblins gate turn: this run takes no turn: its standard output and error are not files, as a process's own are")
		tell(exitNoTurn)
		return exitNoTurn
	}
	executor.Stdin, executor.Stdout, executor.Stderr = os.Stdin, commandOutput, commandErrors
	executor.IsConsoleShared = true
	bound, err := gateTestEnvironment(ctx, dir, request.gateRun, request.testComparisonSHA, runtime)
	if err != nil {
		fmt.Fprintf(stderr, "goblins gate turn: the command did not start: required test environment refused: %s\n", oneLine(err))
		tell(exitNotStarted)
		return exitNotStarted
	}
	// A gate's Test step of a project whose record declares its Test light
	// runs light within the record's bound, or a shorter one it was given.
	if light := bound.lightTest; light != nil {
		limit := time.Duration(light.LimitMinutes) * time.Minute
		if request.executionLimit > 0 {
			limit = min(limit, request.executionLimit)
		}
		executor.Admission.IsLight = true
		executor.Admission.Estimate = uint64(light.MemoryMiB) << 20
		executor.Admission.Budget = limit
		executor.ExecutionLimit = limit
	}
	// Docker's engine, its virtual machine and the stack on them take memory
	// no process of the run's holds, so a run that starts Docker waits for room
	// for them and its own estimate on top of the floor, and the memory floor
	// never has to cut what the line admitted (#2808).
	if request.isDocker || startsDocker(command) {
		room, basis, err := dockerRoom(task, runtime)
		if err != nil {
			fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: its command starts Docker, and the room it needs cannot be read: %s\n", oneLine(err))
			tell(exitNoTurn)
			return exitNoTurn
		}
		estimate := cmp.Or(executor.Admission.Estimate, verify.DefaultEstimate)
		executor.Admission.IsDocker, executor.Admission.Docker = true, room
		waiting := executor.Admission.Waiting
		executor.Admission.Waiting = func(waited time.Duration, why string) {
			waiting(waited, fmt.Sprintf("%s; its command starts Docker, so its floor adds %.1f GB for Docker (%s) and %.1f GB for its own run", why, verify.Gigabytes(room), basis, verify.Gigabytes(estimate)))
		}
	}
	isLightByRecord := false
	if !executor.Admission.IsLight && request.gateRun == "" && !request.isLowPriority && !executor.Admission.IsDocker && !startsWSL(command) &&
		request.memory <= runtime.lightByRecord.Memory && (request.executionLimit == 0 || request.executionLimit > runtime.lightByRecord.Limit) {
		isQuick, err := isQuickByRecord(dir, command, runtime.lightByRecord)
		if err != nil {
			fmt.Fprintf(stderr, "goblins gate turn: the line's records of its command cannot be read, so it waits for a full turn: %s\n", oneLine(err))
		}
		if isQuick {
			isLightByRecord = true
			executor.Admission.IsLight = true
			executor.Admission.Estimate = runtime.lightByRecord.Memory
			executor.Admission.Budget = runtime.lightByRecord.Limit
			executor.ExecutionLimit = runtime.lightByRecord.Limit
		}
	}
	run := command
	if request.gateRun != "" {
		engine := sandboxDocker(runtime, stderr)
		contained, container, err := gateSandboxCommand(ctx, engine, dir, task, taskErr, command, runtime)
		if err != nil {
			fmt.Fprintf(stderr, "goblins gate turn: the command did not start: %s\n", oneLine(err))
			tell(exitNotStarted)
			return exitNotStarted
		}
		if container != "" {
			run = contained
			defer removeSandboxContainer(engine, container, "goblins gate turn", stderr)
		}
	}
	// A light turn has its bound already.
	if !executor.Admission.IsLight {
		executor.Monitor.Hold = heavyTurnHold(run, executor.Admission.IsDocker, request.executionLimit, runtime.turnHold, stderr)
	}
	environment := os.Environ()
	for _, entry := range bound.environment {
		name, _, _ := strings.Cut(entry, "=")
		environment = slices.DeleteFunc(environment, func(existing string) bool {
			existingName, _, _ := strings.Cut(existing, "=")
			return strings.EqualFold(existingName, name)
		})
		environment = append(environment, entry)
	}
	executor.Ready = func(ctx context.Context) error {
		current, err := gateTestEnvironment(ctx, dir, request.gateRun, request.testComparisonSHA, runtime)
		if err != nil {
			return fmt.Errorf("required test environment refused: %w", err)
		}
		if current.source != bound.source || !slices.Equal(current.environment, bound.environment) {
			return errors.New("required test environment or source changed while waiting; verify the project binding and retry")
		}
		return nil
	}
	// A run given a wait takes its turn within it or runs nothing. Whichever
	// comes first, the wait running out or the turn, decides once: a turn
	// taken first is never cut by the wait, so the command runs until it
	// ends, and a wait run out first starts no command though the turn came a
	// moment later. The wait ends only the wait, so the goblin is still told
	// how the run ended.
	waiting, stopWaiting := context.WithCancel(ctx)
	defer stopWaiting()
	ownTook := executor.Took
	const (
		waitUndecided int32 = iota
		waitTurnTaken
		waitOver
	)
	var decided atomic.Int32
	if wait > 0 {
		timer := time.AfterFunc(wait, func() {
			if decided.CompareAndSwap(waitUndecided, waitOver) {
				stopWaiting()
			}
		})
		defer timer.Stop()
		took := executor.Took
		executor.Took = func(waited time.Duration) {
			if !decided.CompareAndSwap(waitUndecided, waitTurnTaken) {
				// The timer may not have cancelled the wait yet, and the
				// command must see it cancelled before it starts.
				stopWaiting()
				return
			}
			if took != nil {
				took(waited)
			}
		}
	}
	// The gate daemon, whose Test step runs here, is started by Task
	// Scheduler on every processor thread, and Windows keeps its hidden work
	// on the efficiency cores (#2107), so the command keeps to the fleet's
	// threads, as a goblin's terminal does. Threads that cannot be read hold
	// no command back.
	if err := processor.KeepToFleetThreads(); err != nil {
		fmt.Fprintf(stderr, "goblins gate turn: the command runs on the processor threads this run was started on: %s\n", oneLine(err))
	}
	runOnce := func(ctx context.Context) (execx.Result, string, error) {
		result, record, runError := executor.RunWithin(ctx, execx.Request{Dir: dir, Name: run[0], Args: run[1:], Env: environment}, 0)
		// A command whose cleanup was not confirmed keeps the machine's line
		// until it is, and this process is its only owner.
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := executor.RetryCleanup(cleanup); err != nil {
			fmt.Fprintf(stderr, "goblins gate turn: what its command left may not all have ended: %s\n", oneLine(err))
		}
		if record != "" {
			if evidence, err := verify.LoadExecution(record); err == nil {
				if leftovers := evidence.Measurement.Leftovers; len(leftovers) > 0 {
					fmt.Fprintf(stderr, "goblins gate turn: its command left %s running after it exited, which the run ended\n", processNames(leftovers))
				}
				if spared := evidence.Measurement.Spared; len(spared) > 0 {
					fmt.Fprintf(stderr, "goblins gate turn: its command started %s, which serves the whole machine, so the run left it running\n", processNames(spared))
				}
			}
		}
		return result, record, runError
	}
	result, record, runError := runOnce(waiting)
	// A light run its records gave that its bound ended runs again at once in
	// a full turn. The light turn met the run's wait, so the full turn has none.
	if isLightByRecord && errors.Is(runError, verify.ErrLimit) && !isInterrupted.Load() {
		fmt.Fprintf(stderr, "goblins gate turn: the light run its records gave it outlived its bound of %s, so it runs again in a full turn; execution record: %s\n", executor.ExecutionLimit, record)
		executor.Admission.IsLight = false
		executor.Admission.Estimate, executor.Admission.Budget = request.memory, 0
		executor.ExecutionLimit = request.executionLimit
		executor.Monitor.Hold = heavyTurnHold(run, false, request.executionLimit, runtime.turnHold, stderr)
		executor.Took = ownTook
		result, record, runError = runOnce(ctx)
	}
	if err := verify.PruneExecutions(time.Now()); err != nil {
		fmt.Fprintf(stderr, "goblins gate turn: old execution records could not all be removed: %s\n", oneLine(err))
	}
	switch {
	case errors.Is(runError, verify.ErrIdle):
		ended = fmt.Sprintf("the line ended it, since its processes did no work for %s while it held the turn. Find what it waited on, such as a prompt, a sign-in or a wait with no limit, and run it again once that cannot hang.", runtime.turnHold.Idle)
		fmt.Fprintf(stderr, "goblins gate turn: %s Execution record: %s\n", ended, record)
		tell(exitExecutionLimit)
		return exitExecutionLimit
	case errors.Is(runError, verify.ErrCap):
		ended = fmt.Sprintf("the line ended it, since it held the turn past its cap of %s, and a run past its cap keeps the turn only while it works, for %s more at most. Split it into shorter runs, or give it its own --execution-limit when it truly needs longer.", runtime.turnHold.Cap, runtime.turnHold.Overtime)
		fmt.Fprintf(stderr, "goblins gate turn: %s Execution record: %s\n", ended, record)
		tell(exitExecutionLimit)
		return exitExecutionLimit
	case errors.Is(runError, verify.ErrLimit) && executor.Admission.IsLight:
		fmt.Fprintf(stderr, "goblins gate turn: the light run outlived its bound of %s, so it was ended with everything it started: %s; execution record: %s\n", executor.ExecutionLimit, oneLine(runError), record)
		tell(exitExecutionLimit)
		return exitExecutionLimit
	case errors.Is(runError, verify.ErrLimit):
		fmt.Fprintf(stderr, "goblins gate turn: the run exceeded its execution limit of %s: %s; execution record: %s\n", request.executionLimit, oneLine(runError), record)
		tell(exitExecutionLimit)
		return exitExecutionLimit
	case errors.Is(runError, verify.ErrNoTurn):
		why := oneLine(runError)
		switch {
		case errors.Is(runError, verify.ErrLineLimit):
			why = agentLeftLine(executor.Admission.LineLimit)
		case errors.Is(runError, context.Canceled) && decided.Load() == waitOver && !isInterrupted.Load():
			why = fmt.Sprintf("it took no turn within its wait of %s", wait)
		case errors.Is(runError, context.Canceled):
			why = "it was interrupted before its command started"
		}
		fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: %s\n", why)
		tell(exitNoTurn)
		return exitNoTurn
	case errors.Is(runError, verify.ErrNotStarted):
		fmt.Fprintf(stderr, "goblins gate turn: the command did not start: %s\n", oneLine(runError))
		tell(exitNotStarted)
		return exitNotStarted
	// What the command was ended at is no result of its own, so a gate parks
	// the run on 125 and this last line rather than ask for a repair.
	case errors.Is(runError, verify.ErrPressure) && !isInterrupted.Load():
		fmt.Fprintf(stderr, "goblins gate turn: the run ended its command, since free memory or commit stayed under the desktop reserve: %s\n", oneLine(runError))
		tell(exitNoTurn)
		return exitNoTurn
	case runError != nil && !isInterrupted.Load():
		fmt.Fprintf(stderr, "goblins gate turn: %s\n", oneLine(runError))
	}
	exit := result.ExitCode
	// A command whose own exit status could not be read failed all the same.
	if exit < 0 {
		exit = 1
	}
	tell(exit)
	return exit
}

// heavyTurnHold is how long a heavy turn running run is held, by turn, which
// is the turn* constants but in tests: only while the run works, and past
// turn's cap only while it still works, unless the run states its own
// execution limit, which then is its cap (#2409). Work in Docker's or WSL's
// virtual machine is no processor time of the run's job, so a run that
// starts Docker (isDocker, or run itself) or WSL is never taken for idle.
// Passing the cap is said on stderr.
func heavyTurnHold(run []string, isDocker bool, executionLimit time.Duration, turn verify.Hold, stderr io.Writer) verify.Hold {
	hold := verify.Hold{Work: turn.Work, Idle: turn.Idle}
	if isDocker || startsDocker(run) || startsWSL(run) {
		hold.Work = 0
	}
	if executionLimit == 0 {
		hold.Cap, hold.Busy, hold.Overtime = turn.Cap, turn.Busy, turn.Overtime
		hold.PassedCap = func() {
			fmt.Fprintf(stderr, "goblins gate turn: the run passed its turn's cap of %s still working, so it keeps the turn while it works, for %s more at most\n", turn.Cap, turn.Overtime)
		}
	}
	return hold
}

// isQuickByRecord says whether the line's records show command quick and
// small in dir by bound (#3065): its last bound.Runs runs there, at least
// one, each ended by itself with an exit code, within bound.Work, having
// committed under bound.Memory. A run still going, or one its limit, its
// hold or the machine's memory ended, shows nothing quick.
func isQuickByRecord(dir string, command []string, bound recordedLight) (bool, error) {
	runs, err := verify.RecentRuns(dir, command, bound.Runs)
	if err != nil || len(runs) == 0 {
		return false, err
	}
	for _, run := range runs {
		measured := run.Measurement
		if measured.State != verify.Completed || run.ExitCode == nil || measured.WallSeconds >= bound.Work.Seconds() || measured.Usage.PeakCommitBytes == 0 || measured.Usage.PeakCommitBytes >= bound.Memory {
			return false, nil
		}
	}
	return true, nil
}

// gateTestBinding is what a gate's Test step is bound to by its project's
// record: the environment its command is given and the source it runs on, and
// the light Test the record declares, or nil.
type gateTestBinding struct {
	environment []string
	source      pipeline.RunSource
	lightTest   *projectcfg.LightTest
}

func gateTestEnvironment(ctx context.Context, dir, runID, comparison string, runtime commandRuntime) (gateTestBinding, error) {
	if runID == "" {
		return gateTestBinding{}, nil
	}
	h, err := runtime.resolveHome()
	if err != nil {
		return gateTestBinding{}, err
	}
	reader := pipeline.Reader{Commands: gatedb.Runner{Next: execx.OSRunner{}}}
	reader.Root, err = pipeline.DefaultRoot()
	var project string
	if err == nil {
		project, err = reader.RunProject(ctx, runID)
	}
	if err != nil {
		return gateTestBinding{}, fmt.Errorf("required test environment: cannot read the gate's source project: %w", err)
	}
	manifest, _, err := projectcfg.LoadForCheckout(h.Data, project)
	if errors.Is(err, os.ErrNotExist) {
		return gateTestBinding{}, nil
	}
	if err != nil {
		return gateTestBinding{}, fmt.Errorf("required test environment: %w", err)
	}
	if manifest.TestEnvironment == nil && manifest.TestEvidence == "" {
		return gateTestBinding{lightTest: manifest.LightTest}, nil
	}
	source, err := reader.CommandSource(ctx, dir, runID, comparison)
	if err != nil {
		return gateTestBinding{}, fmt.Errorf("required test environment: cannot verify the gate's source project: %w", err)
	}
	id, err := gateTask(source.Worktree, runtime)
	// A run that is no fleet task's has no frozen policy, so its Test step
	// runs the local level in a full turn, as before version 8.
	if errors.Is(err, errNoFleetTask) && manifest.TestEnvironment == nil {
		return gateTestBinding{source: source}, nil
	}
	if err != nil {
		return gateTestBinding{}, fmt.Errorf("required test environment: cannot verify the gate's source task: %w", err)
	}
	meta, err := state.ReadTaskMeta(h.State, id)
	if err != nil {
		return gateTestBinding{}, err
	}
	binding := gateTestBinding{source: source, lightTest: manifest.LightTest}
	// The project's test evidence goes to its Test command, as goblins gate
	// test reads it to choose its level, only for a task whose frozen policy
	// runs the changed-files check. Under any other the step runs the local
	// level in a full turn, since the record's light bound is the changed
	// check's.
	if manifest.TestEvidence != "" {
		selection, err := pipeline.LoadSelection(filepath.Join(meta.TaskTmp, "pipeline.json"))
		if err != nil {
			return gateTestBinding{}, fmt.Errorf("required test environment: cannot read task %s's frozen pipeline policy: %w", id, err)
		}
		if selection.Policy.IsChangedFilesTest() {
			binding.environment = []string{testEvidenceVariable + "=" + manifest.TestEvidence}
		} else {
			binding.lightTest = nil
		}
	}
	if manifest.TestEnvironment == nil {
		return binding, nil
	}
	environment, err := pipeline.ProjectTestEnvironment(ctx, execx.OSRunner{}, h.Data, meta.Project, meta.Worktree)
	binding.environment = append(environment, binding.environment...)
	return binding, err
}

// gateTurnTask is the fleet task whose run this is. A gate's Test step names
// its run, so its task is the one that owns the run's recorded managed
// checkout: the step may run in the run's base clone, and neither that folder
// nor the environment it inherits from the gate's daemon says it. This orders
// the line and binds nothing, so it needs none of the provenance
// gateTestEnvironment proves.
func gateTurnTask(ctx context.Context, dir, runID string, runtime commandRuntime) (string, error) {
	if runID == "" {
		return gateTask(dir, runtime)
	}
	root, err := pipeline.DefaultRoot()
	if err != nil {
		return "", err
	}
	reader := pipeline.Reader{Root: root, Commands: gatedb.Runner{Next: execx.OSRunner{}}}
	worktree, err := reader.RunWorktree(ctx, runID)
	if err != nil {
		return "", err
	}
	return gateTask(worktree, runtime)
}

// gateSandboxCommand is what a gate's Test step runs in dir for task: its
// command, or, for a sandbox task, the docker run of the command in the
// task's container, with dir alone mounted, and that container's name. A
// step whose task cannot be read is refused unless its run is no fleet
// task's (errNoFleetTask), since it could be a sandbox task's, whose code
// never runs on this PC.
func gateSandboxCommand(ctx context.Context, engine sandboxEngine, dir, task string, taskErr error, command []string, runtime commandRuntime) ([]string, string, error) {
	if errors.Is(taskErr, errNoFleetTask) || taskErr == nil && task == "" {
		return command, "", nil
	}
	if taskErr != nil {
		return nil, "", fmt.Errorf("cannot tell whether the run's task runs its commands in a container: %w", taskErr)
	}
	h, err := runtime.resolveHome()
	if err != nil {
		return nil, "", fmt.Errorf("cannot tell whether task %s runs its commands in a container: %w", task, err)
	}
	meta, err := state.ReadTaskMeta(h.State, task)
	if err != nil {
		return nil, "", fmt.Errorf("cannot tell whether task %s runs its commands in a container: %w", task, err)
	}
	if meta.SandboxImage == "" {
		return command, "", nil
	}
	name := sandboxContainerName(task) + "-gate"
	contained, err := sandboxCommand(ctx, engine, sandbox.Run{Task: task, Name: name, Image: meta.SandboxImage, Checkout: dir, Cwd: dir, Command: sandbox.ShellCommand(command)})
	if err != nil {
		return nil, "", fmt.Errorf("task %s runs its commands in a container: %w", task, err)
	}
	return contained, name, nil
}

// oneLine is err's text on one line, the errors it joins separated by commas.
func oneLine(err error) string {
	return strings.ReplaceAll(err.Error(), "\n", ", ")
}

// gateTurnRequest is what goblins gate turn's arguments ask for.
type gateTurnRequest struct {
	gateRun           string
	testComparisonSHA string
	// as is the name the run goes by in the line, empty for its command's.
	as string
	// wait, when set, bounds the wait for the turn.
	wait time.Duration
	// executionLimit, when set, bounds the execution after admission.
	executionLimit time.Duration
	// isLowPriority has the run wait at the lowest priority, behind every
	// other run that waits, whenever that one joined, until it is overdue.
	isLowPriority bool
	// memory, when set, is the most memory, in bytes, the run is expected
	// to use, which the line weighs when it has two slots, and memoryText
	// how it was given.
	memory     uint64
	memoryText string
	// isLight has the run take a light turn beside the slots, bounded by its
	// memory and its execution limit, which it must name both of.
	isLight bool
	// isDocker says the run starts Docker, as a script whose words the run
	// does not read may (startsDocker).
	isDocker bool
	// detachLog, when set, asks for the run to be started detached and
	// hidden, its output appended to this file.
	detachLog string
	// isDetached says this process is a run --detach started.
	isDetached bool
	command    []string
}

// parseGateTurn reads goblins gate turn's arguments: its own before --, the
// command's after it. Only -- says where the command starts, so nothing of
// the command's is ever read as the wrapper's. --detached is not for people:
// it is how detachGateTurn starts the run it detaches.
func parseGateTurn(args []string) (gateTurnRequest, error) {
	var request gateTurnRequest
	for at := 0; at < len(args); at++ {
		name, isNamed := strings.CutPrefix(args[at], "--as=")
		waitText, isWaitGiven := strings.CutPrefix(args[at], "--wait=")
		if args[at] == "--wait" && at+1 < len(args) && args[at+1] != "--" {
			at++
			waitText, isWaitGiven = args[at], true
		}
		limitText, isLimitGiven := strings.CutPrefix(args[at], "--execution-limit=")
		if args[at] == "--execution-limit" && at+1 < len(args) && args[at+1] != "--" {
			at++
			limitText, isLimitGiven = args[at], true
		}
		memoryText, isMemoryGiven := strings.CutPrefix(args[at], "--memory=")
		if args[at] == "--memory" && at+1 < len(args) && args[at+1] != "--" {
			at++
			memoryText, isMemoryGiven = args[at], true
		}
		// A duration or a size just taken is read as one first, however it
		// is spelled.
		switch {
		case isWaitGiven:
			wait, err := time.ParseDuration(waitText)
			if err != nil || wait <= 0 {
				return gateTurnRequest{}, fmt.Errorf("--wait takes a duration over nothing, as 30s, not %q", waitText)
			}
			request.wait = wait
		case isLimitGiven:
			limit, err := time.ParseDuration(limitText)
			if err != nil || limit <= 0 {
				return gateTurnRequest{}, fmt.Errorf("--execution-limit takes a duration over nothing, as 30s, not %q", limitText)
			}
			request.executionLimit = limit
		case isMemoryGiven:
			memory, err := parseMemory(memoryText)
			if err != nil {
				return gateTurnRequest{}, err
			}
			request.memory, request.memoryText = memory, memoryText
		case args[at] == "--":
			if at+1 == len(args) {
				return gateTurnRequest{}, errors.New("no command follows --")
			}
			if args[at+1] == "" {
				return gateTurnRequest{}, errors.New("the command after -- names no program")
			}
			if request.testComparisonSHA != "" && request.gateRun == "" {
				return gateTurnRequest{}, errors.New("--test-comparison-sha requires --gate-run")
			}
			if request.isLight && (request.memory == 0 || request.executionLimit == 0) {
				return gateTurnRequest{}, errors.New("--light requires --memory and --execution-limit, the memory the run is expected to use and the bound it is ended at")
			}
			request.command = args[at+1:]
			return request, nil
		case isNamed:
			request.as = name
		// A flag after --as or --detach is never its value, so a bound such
		// as --wait=30s is never lost as a name or a log file.
		case args[at] == "--as" && at+1 < len(args) && !strings.HasPrefix(args[at+1], "-"):
			at++
			request.as = args[at]
		case args[at] == "--as":
			return gateTurnRequest{}, errors.New("--as is given no name")
		case args[at] == "--gate-run" && at+1 < len(args) && args[at+1] != "" && !strings.HasPrefix(args[at+1], "-"):
			at++
			if request.gateRun != "" {
				return gateTurnRequest{}, errors.New("--gate-run is given twice")
			}
			request.gateRun = args[at]
		case args[at] == "--gate-run":
			return gateTurnRequest{}, errors.New("--gate-run is given no run identity")
		case args[at] == "--test-comparison-sha" && at+1 < len(args) && args[at+1] != "" && !strings.HasPrefix(args[at+1], "-"):
			at++
			if request.testComparisonSHA != "" {
				return gateTurnRequest{}, errors.New("--test-comparison-sha is given twice")
			}
			request.testComparisonSHA = args[at]
		case args[at] == "--test-comparison-sha":
			return gateTurnRequest{}, errors.New("--test-comparison-sha is given no comparison identity")
		case args[at] == "--wait":
			return gateTurnRequest{}, errors.New("--wait is given no duration")
		case args[at] == "--execution-limit":
			return gateTurnRequest{}, errors.New("--execution-limit is given no duration")
		case args[at] == "--low-priority":
			request.isLowPriority = true
		case args[at] == "--light":
			request.isLight = true
		case args[at] == "--docker":
			request.isDocker = true
		case args[at] == "--memory":
			return gateTurnRequest{}, errors.New("--memory is given no size")
		case args[at] == "--detach" && at+1 < len(args) && args[at+1] != "" && !strings.HasPrefix(args[at+1], "-"):
			at++
			request.detachLog = args[at]
		case args[at] == "--detach":
			return gateTurnRequest{}, errors.New("--detach is given no log file")
		case args[at] == "--detached":
			request.isDetached = true
		default:
			return gateTurnRequest{}, fmt.Errorf("%q is no argument of goblins gate turn, and its command goes after --", args[at])
		}
	}
	return gateTurnRequest{}, errors.New("no -- comes before a command")
}

// parseMemory reads a size of memory over nothing in GiB or MiB, as 7GiB or
// 512MiB.
func parseMemory(text string) (uint64, error) {
	for _, unit := range []struct {
		suffix string
		bytes  float64
	}{{"GiB", 1 << 30}, {"MiB", 1 << 20}} {
		number, isUnit := strings.CutSuffix(text, unit.suffix)
		if !isUnit {
			continue
		}
		value, err := strconv.ParseFloat(number, 64)
		if err != nil || !(value > 0 && value*unit.bytes < 1<<50) {
			break
		}
		return uint64(value * unit.bytes), nil
	}
	return 0, fmt.Errorf("--memory takes a size over nothing in GiB or MiB, as 7GiB, not %q", text)
}

// detachedArguments are the arguments, after the program and its leading
// ones, that start the run request asks for as the detached run. Each value
// goes in one argument, so one that starts with a dash is never read as a
// flag.
func detachedArguments(request gateTurnRequest) []string {
	args := []string{"--detached"}
	if request.gateRun != "" {
		args = append(args, "--gate-run", request.gateRun)
	}
	if request.testComparisonSHA != "" {
		args = append(args, "--test-comparison-sha", request.testComparisonSHA)
	}
	if request.as != "" {
		args = append(args, "--as="+request.as)
	}
	if request.wait > 0 {
		args = append(args, "--wait="+request.wait.String())
	}
	if request.executionLimit > 0 {
		args = append(args, "--execution-limit="+request.executionLimit.String())
	}
	if request.memoryText != "" {
		args = append(args, "--memory="+request.memoryText)
	}
	if request.isLowPriority {
		args = append(args, "--low-priority")
	}
	if request.isLight {
		args = append(args, "--light")
	}
	if request.isDocker {
		args = append(args, "--docker")
	}
	return append(append(args, "--"), request.command...)
}

// dockerEngineRoom is the room a run that starts Docker waits for when its
// project declares no services stack: an estimate of what Docker's engine and
// its virtual machine take before anything runs on them. On 2026-11-19 free
// memory fell from 5.4 GB under the 4 GB floor within about 4 seconds of the
// engine coming up (#2808).
const dockerEngineRoom uint64 = 2 << 30

// startsDocker says command starts Docker: commandRuns the docker or
// docker-compose program, bare or as its executable's path, or goblins
// services up. A script the command runs is not read, which --docker
// declares.
func startsDocker(command []string) bool {
	return commandRuns(command, runsDocker)
}

// startsWSL says command starts WSL: commandRuns the wsl program, bare or as a
// path, with or without its .exe.
func startsWSL(command []string) bool {
	return commandRuns(command, func(program string, _ []string) bool {
		name, _, _ := programName(program)
		return name == "wsl"
	})
}

// commandRuns says runs holds for the program command runs, or for one the
// command string of a shell (cmd, sh, bash, pwsh or powershell) runs, its
// arguments after its /c, -c or -Command, at the string's start or after &,
// &&, |, ||, ; or (, with the words after it. A word anywhere else, as a
// folder, a test's name, a search's or a commit message's, runs nothing.
func commandRuns(command []string, runs func(program string, arguments []string) bool) bool {
	if len(command) == 0 {
		return false
	}
	if runs(command[0], command[1:]) {
		return true
	}
	if shell, _, _ := programName(command[0]); !slices.Contains([]string{"cmd", "sh", "bash", "pwsh", "powershell"}, shell) {
		return false
	}
	at := slices.IndexFunc(command, func(argument string) bool {
		return strings.EqualFold(argument, "/c") || strings.EqualFold(argument, "-c") || strings.EqualFold(argument, "-command")
	})
	if at < 0 {
		return false
	}
	for _, statement := range strings.FieldsFunc(strings.Join(command[at+1:], " "), func(r rune) bool { return strings.ContainsRune("&|;(", r) }) {
		words := strings.FieldsFunc(statement, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`"')<>`, r) })
		if len(words) > 0 && runs(words[0], words[1:]) {
			return true
		}
	}
	return false
}

// programName is the name of program, lowered and without its folder or its
// .exe, whether program named a path, and whether it named an executable.
func programName(program string) (name string, isPath, isExecutable bool) {
	lowered := strings.ToLower(program)
	name = lowered[strings.LastIndexAny(lowered, `/\`)+1:]
	name, isExecutable = strings.CutSuffix(name, ".exe")
	return name, strings.ContainsAny(lowered, `/\`), isExecutable
}

// runsDocker says program, run with arguments, starts Docker, as
// startsDocker says it.
func runsDocker(program string, arguments []string) bool {
	name, isPath, isExecutable := programName(program)
	if name == "docker" || name == "docker-compose" {
		return !isPath || isExecutable
	}
	return name == "goblins" && len(arguments) >= 2 && arguments[0] == "services" && arguments[1] == "up"
}

// dockerRoom is the memory a run of task that starts Docker needs free on top
// of the floor and its own estimate, and what that rests on: the room a start
// of the task's project's services stack needs (services.StartRoom) when the
// project declares one, and dockerEngineRoom otherwise.
func dockerRoom(task string, runtime commandRuntime) (uint64, string, error) {
	if task != "" {
		h, err := runtime.resolveHome()
		if err != nil {
			return 0, "", err
		}
		meta, err := state.ReadTaskMeta(h.State, task)
		if err != nil {
			return 0, "", err
		}
		room, basis, isDeclared, err := services.StartRoom(h.State, h.Data, meta.Project)
		if err != nil || isDeclared {
			return room, basis, err
		}
	}
	return dockerEngineRoom, "its engine and virtual machine, estimated", nil
}

// detachGateTurn starts the run request asks for as a process of its own in
// dir, the way the supervisor is started (startDetached): with a console of
// its own that has no window, which its command shares, so nothing of the
// run ever shows on the desktop, in a process group of its own and out of
// its caller's job where the job allows it, so it outlives its caller as a
// background run must. Its output and its errors are appended to the log,
// and its pid is written to the log's name with .pid added, for its goblin
// to end it by. It returns once the run has started, saying on standard
// output where to find it, and 125 when it could not start it.
func detachGateTurn(request gateTurnRequest, dir string, stdout, stderr io.Writer, runtime commandRuntime) int {
	self := runtime.gateTurnSelf
	if self == nil {
		executable, err := os.Executable()
		if err != nil {
			fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: it could not be started detached: %v\n", err)
			return exitNoTurn
		}
		self = []string{executable, "gate", "turn"}
	}
	log, err := filepath.Abs(request.detachLog)
	if err != nil {
		fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: it could not be started detached: %v\n", err)
		return exitNoTurn
	}
	args := append(append([]string(nil), self[1:]...), detachedArguments(request)...)
	command, err := startDetached(self[0], dir, log, args...)
	if err != nil {
		fmt.Fprintf(stderr, "goblins gate turn: this run takes no turn: it could not be started detached: %v\n", err)
		return exitNoTurn
	}
	pid := command.Process.Pid
	_ = command.Process.Release()
	pidFile := log + ".pid"
	if err := fsx.AtomicWriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n")); err != nil {
		fmt.Fprintf(stderr, "goblins gate turn: started the run hidden and detached as pid %d, its output going to %s, but its pid could not be written to %s: %v\n", pid, log, pidFile, err)
		return 1
	}
	fmt.Fprintf(stdout, "goblins gate turn: started the run hidden and detached as pid %d: its output goes to %s, its pid is in %s, and its last line there says how it ended\n", pid, log, pidFile)
	return 0
}

// gateWaits are the commands that wait for a no-mistakes gate's next
// decision, through every agent step before it.
var gateWaits = []string{
	"no-mistakes axi run", "no-mistakes axi respond", "no-mistakes axi answer",
	"goblins pipeline run", "goblins pipeline respond",
}

// gateWait names the command of gateWaits that command holds, or is empty.
// Every argument's words are read, so a shell's command string, as cmd /c
// and powershell -Command take, is read too. A script the command runs is
// not.
func gateWait(command []string) string {
	words := strings.FieldsFunc(strings.Join(command, " "), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(`"'&|;()<>`, r)
	})
	for at := 0; at+2 < len(words); at++ {
		program := strings.ToLower(words[at][strings.LastIndexAny(words[at], `/\`)+1:])
		said := strings.TrimSuffix(program, ".exe") + " " + words[at+1] + " " + words[at+2]
		if slices.Contains(gateWaits, said) {
			return said
		}
	}
	return ""
}

// browserSuites are the words that start a browser suite, with each program's
// folder and .exe left out.
var browserSuites = []string{"playwright test", "run test:browser"}

// redirectStream is a word of only digits or * right before a < or >, which
// is a redirect's stream (2>&1, 2>$null, *>) and not a word of the command.
var redirectStream = regexp.MustCompile(`(^|\s)[0-9*]+([<>])`)

// commandLine joins a command's arguments into the line a shell would read.
// An argument that holds a space is kept whole in quotes, as a value such as
// "slow tests" is, unless it holds a suite, as a shell's script does, whose
// own words the line reads.
func commandLine(command []string) string {
	line := make([]string, 0, len(command))
	for _, argument := range command {
		lower := strings.ToLower(argument)
		switch {
		case !strings.ContainsFunc(argument, unicode.IsSpace) || strings.Contains(lower, "gate test") || slices.ContainsFunc(browserSuites, func(suite string) bool { return strings.Contains(lower, suite) }):
			line = append(line, argument)
		case !strings.Contains(argument, `"`):
			line = append(line, `"`+argument+`"`)
		default:
			line = append(line, "'"+argument+"'")
		}
	}
	return strings.Join(line, " ")
}

// commandStatements reads a command line as a shell does, as far as a suite's
// words need: its statements, which end at &, |, ;, (, ), {, }, <, > and line
// ends outside quotes, and each statement's words, which end at spaces
// outside quotes, with the quotes taken out.
func commandStatements(line string) [][]string {
	var statements [][]string
	var words []string
	var word strings.Builder
	var quote rune
	isWord := false
	endWord := func() {
		if isWord {
			words = append(words, word.String())
			word.Reset()
			isWord = false
		}
	}
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote = r
			isWord = true
		case strings.ContainsRune("&|;(){}<>\n\r", r):
			endWord()
			if len(words) > 0 {
				statements = append(statements, words)
				words = nil
			}
		case unicode.IsSpace(r):
			endWord()
		default:
			word.WriteRune(r)
			isWord = true
		}
	}
	endWord()
	if len(words) > 0 {
		statements = append(statements, words)
	}
	return statements
}

// npmValueOptions are npm's options whose value is the next word when it is
// not given after =, among those given to npm run. npm reads any other option
// before -- as a flag of its own (#3129).
var npmValueOptions = []string{"-C", "--prefix", "-w", "--workspace", "--loglevel", "--script-shell", "--userconfig"}

// isNamedBrowserScriptRun reports whether the words after npm run
// test:browser narrow the browser suite. npm reads each option before -- as
// its own, with its value for one of npmValueOptions, and passes every other
// word before -- and every word after it to the script, which Playwright reads.
func isNamedBrowserScriptRun(words []string) bool {
	for at := 0; at < len(words); at++ {
		switch {
		case words[at] == "--":
			return isNamedBrowserRun(words[at+1:])
		case slices.Contains(npmValueOptions, words[at]):
			at++
		case !strings.HasPrefix(words[at], "-"):
			return true
		}
	}
	return false
}

// browserSuiteValueOptions are the options of Playwright's test command whose
// value is the next word when it is not given after =.
var browserSuiteValueOptions = []string{"-c", "--config", "-j", "--workers", "--add-reporter", "--browser", "--global-timeout", "-G", "--grep-invert", "--last-failed-file", "--max-failures", "--output", "--repeat-each", "--reporter", "--retries", "--run-agents", "--shard", "--test-list-invert", "--timeout", "--trace", "--tsconfig", "--ui-host", "--ui-port", "--update-source-method"}

// browserSuiteMaybeValueOptions are the options of Playwright's test command
// whose value is the next word when it is not an option.
var browserSuiteMaybeValueOptions = []string{"--debug", "-u", "--update-snapshots"}

// browserSuitePartOptions are the options of Playwright's test command that
// each run a chosen part of the suite.
var browserSuitePartOptions = []string{"--only-changed", "--last-failed", "--test-list"}

// isNamedBrowserRun reports whether a browser suite's words narrow it to
// named tests, as Playwright 1.63.0's test command reads them (#3129). A
// suite's words are those after playwright test in the same statement, as
// commandStatements reads it, without a redirect's stream, or those npm run
// test:browser passes its script. These narrow the run to named tests:
//
//   - any word that is neither an option nor an option's value, which
//     Playwright takes as a test file filter (tests/afk.spec.ts, tests/board,
//     afk.spec.ts:42, afk)
//   - -g or --grep with its value in any form (-g afk, -gafk, --grep afk,
//     --grep=afk)
//   - --only-changed, --last-failed and --test-list, which each run a chosen
//     part
//
// Nothing else narrows it:
//
//   - every other option in either form (--reporter=line, --config=x) and the
//     npm separator --
//   - the next word after an option of browserSuiteValueOptions
//   - every word after --project up to the next option, since it takes a list
//   - the next word after --debug, -u and --update-snapshots when it is not an
//     option
//   - --grep-invert, which is not --grep
//
// A group of short flags, as -xj 4, reads as its flags one by one, up to one
// that takes a value, whose value is the rest of the group or, for its last
// flag, the next word.
func isNamedBrowserRun(words []string) bool {
	for at := 0; at < len(words); at++ {
		word := words[at]
		name, _, _ := strings.Cut(word, "=")
		switch {
		case !strings.HasPrefix(word, "-"):
			return true
		case name == "--grep" || strings.HasPrefix(word, "-g"):
			return true
		case slices.Contains(browserSuitePartOptions, name):
			return true
		case word == "--project":
			for at+1 < len(words) && !strings.HasPrefix(words[at+1], "-") {
				at++
			}
		case slices.Contains(browserSuiteValueOptions, word):
			at++
		case slices.Contains(browserSuiteMaybeValueOptions, word) && at+1 < len(words) && !strings.HasPrefix(words[at+1], "-"):
			at++
		case len(word) > 2 && word[1] != '-':
			for letter := 1; letter < len(word); letter++ {
				flag := "-" + word[letter:letter+1]
				isValue := slices.Contains(browserSuiteValueOptions, flag)
				if !isValue && !slices.Contains(browserSuiteMaybeValueOptions, flag) {
					continue
				}
				if letter == len(word)-1 && at+1 < len(words) && (isValue || !strings.HasPrefix(words[at+1], "-")) {
					at++
				}
				break
			}
		}
	}
	return false
}

// sayEveryTestInCI tells a no-mistakes goblin of a project whose record says
// its CI runs every test, once as its own run of goblins gate test or a whole
// browser suite starts, that CI runs it on each pull request and that the
// named tests of its change need no turn (#3066). The run goes on as asked.
// A helper is told as its parent would be, since its work reaches CI on its
// parent's pull request. A gate's run, a run of no task, a goblin of another
// mode and a task or project with no record are told nothing.
func sayEveryTestInCI(request gateTurnRequest, stderr io.Writer, runtime commandRuntime) {
	task := taskID(os.Getenv)
	if request.gateRun != "" || task == "" {
		return
	}
	isWholeSuite := false
	for _, arguments := range commandStatements(redirectStream.ReplaceAllString(commandLine(request.command), "$1$2")) {
		said := ""
		for at, argument := range arguments {
			said += " " + strings.TrimSuffix(strings.ToLower(argument[strings.LastIndexAny(argument, `/\`)+1:]), ".exe")
			switch {
			case strings.HasSuffix(said, " goblins gate test"):
				isWholeSuite = true
			case strings.HasSuffix(said, " playwright test"):
				isWholeSuite = isWholeSuite || !isNamedBrowserRun(arguments[at+1:])
			case strings.HasSuffix(said, " run test:browser"):
				isWholeSuite = isWholeSuite || !isNamedBrowserScriptRun(arguments[at+1:])
			}
		}
	}
	if !isWholeSuite {
		return
	}
	h, err := runtime.resolveHome()
	var meta state.TaskMeta
	if err == nil {
		meta, err = state.ReadTaskMeta(h.State, task)
	}
	mode := meta.Mode
	if err == nil && meta.Parent != "" {
		var parent state.TaskMeta
		parent, err = state.ReadTaskMeta(h.State, meta.Parent)
		mode = parent.Mode
	}
	if err == nil && mode != "no-mistakes" {
		return
	}
	var manifest projectcfg.Manifest
	if err == nil {
		manifest, _, err = projectcfg.LoadForCheckout(h.Data, meta.Project)
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		fmt.Fprintf(stderr, "goblins gate turn: cannot tell whether the CI of task %s's project runs every test: %s\n", task, oneLine(err))
	case manifest.Verification.IsEveryTestInCI:
		fmt.Fprintf(stderr, "goblins gate turn: %s's CI runs every test, its browser suite too, on each pull request, so this run repeats CI: run the named tests of your change, which need no turn, and leave goblins gate test and the browser suite to CI\n", filepath.Base(meta.Project))
	}
}

// gateTurnWho names a run to the runs that wait behind it and to goblins gate
// turns: the name its caller gave it, or else its folder, with its command,
// and the fleet task whose run it is when it is one's. A caller such as a
// gate knows its repository, branch and run, which the command and the
// folder do not say.
func gateTurnWho(as string, command []string, dir, task string, runtime commandRuntime) string {
	who := strings.Join(command, " ")
	if as != "" {
		who = as + ": " + who
	} else {
		who += " in " + dir
	}
	if task != "" {
		who += ", task " + taskLabel(task, runtime)
	}
	return who
}

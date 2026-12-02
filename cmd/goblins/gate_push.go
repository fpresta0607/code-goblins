package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/gatetest"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// pushLimit is how long a push's checks run when --limit names no other
// time: about what CI takes to answer a push, so the check costs no more
// than the red run it saves.
const pushLimit = 15 * time.Minute

// runGatePrepush is what a goblin runs before it pushes: it picks what the
// branch's change can break, says each check with why, and runs them one at
// a time until one fails, which ends the run with one plain line. Of the 164
// tests that failed pull requests from 2026-09-05 to 2026-10-10, 52 percent
// were in a test file the pull request had changed and 23 percent in another
// file of a package it had changed, tests their goblin had not run. The run
// takes the machine's turn, as goblins gate test does, starts no check while
// memory is under the floor and none after its time limit, and ends one
// still running at the limit. What it does not run it names as left to CI.
// --plan prints the pick with each command and runs nothing.
func runGatePrepush(args []string, dir string, stdout, stderr io.Writer, runtime commandRuntime) (exit int) {
	started := time.Now()
	flags := flag.NewFlagSet("goblins gate prepush", flag.ContinueOnError)
	flags.SetOutput(stderr)
	planOnly := flags.Bool("plan", false, "print the pick and run nothing")
	limit := flags.Duration("limit", pushLimit, "how long the checks may run before the rest is left to CI")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || *limit <= 0 {
		fmt.Fprintln(stderr, "usage: goblins gate prepush [--plan] [--limit <duration>]")
		return 2
	}
	// A run its goblin may have left in the background tells it how it
	// ended. Deferred before the turn is taken, it runs once the turn is
	// given back.
	if !*planOnly {
		defer func() {
			tellGoblinRunEnded(context.Background(), runtime, os.Getenv, "goblins gate prepush", dir, "goblins gate prepush", false, exit, time.Since(started), "", stderr)
		}()
	}
	project := ""
	// Beside a working fleet on 2026-10-10 the pick took 2 to 67 seconds
	// for sixteen pull requests, nearly all of it go list, and over two
	// minutes once, in a checkout just made while a test run held the
	// machine. A cold read can take far longer (planLimit).
	ctx, cancel := context.WithTimeout(context.Background(), runtime.gatePlanLimit)
	pick, err := gatetest.ReadPush(ctx, execx.OSRunner{}, dir, func(module string) gatetest.Times {
		project = path.Base(module)
		times, err := verify.Times(project)
		if err != nil {
			fmt.Fprintf(stderr, "goblins gate prepush: this machine's test times cannot be read, so no slow package counts as timed: %v\n", err)
		}
		return times
	})
	isStalled := err != nil && ctx.Err() != nil
	cancel()
	if isStalled {
		return planStalled("goblins gate prepush", runtime.gatePlanLimit, err, stdout, stderr)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	printPush(stdout, pick, *limit, *planOnly)
	if *planOnly {
		return 0
	}
	if len(pick.Steps) == 0 {
		if len(pick.Left) > 0 {
			fmt.Fprintf(stdout, "goblins gate prepush: no check ran here. CI is the check of the %d left to it, named above.\n", len(pick.Left))
			return 0
		}
		fmt.Fprintln(stdout, "goblins gate prepush: passed. This change picks no check to run here.")
		return 0
	}
	if short, err := gateDiskShortfall(runtime, pick.Root); err != nil || short != "" {
		if err != nil {
			short = "free disk cannot be read: " + err.Error()
		}
		fmt.Fprintf(stdout, "goblins gate prepush: nothing ran, since %s. CI is the only check of this push.\n", short)
		return 1
	}
	who := fmt.Sprintf("%s at %.8s, before a push, in %s", project, pick.Commit, pick.Root)
	task := taskID(os.Getenv)
	if task != "" {
		who += ", task " + task
	}
	turn, err := takePushTurn(stdout, runtime, who, taskPriority("goblins gate prepush", task, stdout, runtime), *limit)
	if err != nil {
		fmt.Fprintf(stdout, "goblins gate prepush: nothing ran, since the machine gave this run no turn: %v. CI is the only check of this push.\n", err)
		return 1
	}
	defer turn.Release()

	began := time.Now()
	env := gatetest.Environment(os.Environ())
	ran, cut := 0, ""
	for index, step := range pick.Steps {
		used := time.Since(began)
		switch {
		case used >= *limit:
			cut = fmt.Sprintf("the time limit of %s passed", *limit)
		case index > 0:
			cut = waitForPushMemory(stdout, runtime, index+1, began.Add(*limit), *limit)
		}
		if cut != "" {
			break
		}
		fmt.Fprintf(stdout, "goblins gate prepush: check %d of %d: %s\n", index+1, len(pick.Steps), step.What)
		stepCtx, cancel := context.WithTimeout(context.Background(), *limit-used)
		failure, isCutShort := runPushStep(stepCtx, step, pick.Root, project, env, turn, stdout, stderr, runtime)
		cancel()
		if failure != "" {
			fmt.Fprintf(stdout, "goblins gate prepush: failed at check %d of %d, %s: %s\n", index+1, len(pick.Steps), step.What, failure)
			return 1
		}
		if isCutShort {
			cut = fmt.Sprintf("the time limit of %s passed while check %d ran", *limit, index+1)
			break
		}
		ran++
	}
	if cut != "" {
		fmt.Fprintf(stdout, "left to CI, since %s:\n", cut)
		for _, step := range pick.Steps[ran:] {
			fmt.Fprintln(stdout, "- "+step.String())
		}
	}
	took := time.Since(began).Round(time.Second)
	if left := len(pick.Left) + len(pick.Steps) - ran; left > 0 {
		fmt.Fprintf(stdout, "goblins gate prepush: passed what it ran. %d of %d checks ran in %s, and CI is the check of the %d left to it, named above.\n", ran, len(pick.Steps), took, left)
		return 0
	}
	fmt.Fprintf(stdout, "goblins gate prepush: passed. All %d checks ran in %s.\n", ran, took)
	return 0
}

// printPush prints a pick: how much changed, each check with why, what the
// pick leaves to CI with why, and the policy it follows. With commands it
// prints under each check the command it would run.
func printPush(w io.Writer, pick gatetest.Push, limit time.Duration, commands bool) {
	count := func(number int, one, many string) string {
		if number == 1 {
			return fmt.Sprintf("1 %s", one)
		}
		return fmt.Sprintf("%d %s", number, many)
	}
	fmt.Fprintf(w, "goblins gate prepush: %s changed since %.8s, which picks %s to run within %s\n", count(pick.Changed, "file", "files"), pick.Base, count(len(pick.Steps), "check", "checks"), limit)
	for index, step := range pick.Steps {
		fmt.Fprintf(w, "%d. %s\n", index+1, step)
		for _, detail := range step.Detail {
			fmt.Fprintln(w, "   - "+detail)
		}
		if commands {
			where := ""
			if step.Dir != "" {
				where = " in " + step.Dir
			}
			fmt.Fprintf(w, "   would run%s: %s\n", where, strings.Join(step.Command, " "))
		}
	}
	if len(pick.Left) > 0 {
		fmt.Fprintln(w, "left to CI:")
		for _, left := range pick.Left {
			fmt.Fprintln(w, "- "+left.String())
		}
	}
	fmt.Fprintln(w, "policy: "+pick.Policy)
}

// pushFix ends the line of a check that failed as CI would fail it.
const pushFix = ". CI would fail on it too, so fix it before you push."

// runPushStep runs one check of a pick from the repository's root and says
// why it failed and what to do, or "" when it did not. isCutShort says its
// time ended it, which is no failure. A test that fails runs once more by
// itself, and fails the check only when it fails again: on 2026-10-10 a test
// of cmd/goblins that waits 15 seconds for a real terminal failed here while
// another run held the processors, which the change had not caused and CI
// would not see. That second run has time of its own, runtime.pushAgain,
// whether or not the limit ended the check: a replay that day had a test
// fail by chance 25 seconds before the limit, and with no second run the
// check said CI would fail on it too.
func runPushStep(ctx context.Context, step gatetest.Step, root, project string, env []string, turn verify.Turn, stdout, stderr io.Writer, runtime commandRuntime) (failure string, isCutShort bool) {
	dir := filepath.Join(root, filepath.FromSlash(step.Dir))
	var exit int
	var err error
	if step.Command[0] != "go" || step.Command[1] != "test" {
		output := stdout
		var cases *gatetest.BrowserReport
		if step.Browser {
			cases = gatetest.NewBrowserReport(ctx, stdout)
			output = cases
		}
		exit, err = runtime.pushRun(ctx, step.Command, dir, env, output, stderr)
		sayEnded(stdout, "the time limit", step.What, err)
		if err != nil && ctx.Err() != nil && cases != nil {
			if failed := cases.Failed(); len(failed) > 0 {
				return browserCasesFailed(failed), false
			}
		}
	} else {
		var failed []string
		var isBuilt bool
		failed, isBuilt, exit, err = runPushTests(ctx, step.Command, dir, project, env, turn, stdout, stderr, runtime)
		sayEnded(stdout, "the time limit", step.What, err)
		if len(failed) > 0 {
			it, its, itself, them := "it runs", "its", "itself", "it"
			if len(failed) > 1 {
				it, its, itself, them = "they run", "their", "themselves", "them"
			}
			fmt.Fprintf(stdout, "goblins gate prepush: %s failed, so %s again by %s\n", namedPushTests(failed), it, itself)
			againCtx, cancel := context.WithTimeout(context.Background(), runtime.pushAgain)
			again, _, againExit, againErr := runPushTests(againCtx, step.Again(failed), dir, project, env, turn, stdout, stderr, runtime)
			isAgainCut := againCtx.Err() != nil
			cancel()
			sayEnded(stdout, fmt.Sprintf("its own time of %s", runtime.pushAgain), "the second run of "+namedPushTests(failed), againErr)
			switch {
			case len(again) > 0:
				return namedPushTests(again) + " failed" + pushFix, false
			case isAgainCut:
				return fmt.Sprintf("%s failed, and %s second run by %s did not end within %s. Fix %s before you push, or run %s by %s to see.", namedPushTests(failed), its, itself, runtime.pushAgain, them, them, itself), false
			case againExit != 0 || againErr != nil:
				return namedPushTests(failed) + " failed" + pushFix, false
			}
			fmt.Fprintf(stdout, "goblins gate prepush: %s passed by %s, so this machine was busy and the change did not break %s\n", namedPushTests(failed), itself, them)
			if ctx.Err() != nil {
				return "", true
			}
			exit, err = 0, nil
		}
		if !isBuilt {
			return "it does not build" + pushFix, false
		}
	}
	switch {
	case err != nil && ctx.Err() != nil:
		return "", true
	case err != nil:
		return "it did not run: " + err.Error() + pushFix, false
	case exit != 0:
		return fmt.Sprintf("it exited %d, and what it said is above", exit) + pushFix, false
	}
	return "", false
}

// runPushTests runs one go test of a pick and returns the top-level tests
// that failed and whether every package built. Its output is what go test
// prints without -v, its tests' times are kept for the next pick, and while
// it runs it says beside the run's turn how far it is.
func runPushTests(ctx context.Context, command []string, dir, project string, env []string, turn verify.Turn, stdout, stderr io.Writer, runtime commandRuntime) (failed []string, isBuilt bool, exit int, err error) {
	events := gatetest.NewEvents(stdout, io.Discard)
	stopSaying := sayProgress(turn, events, runtime.gateProgress)
	exit, err = runtime.pushRun(ctx, command, dir, env, events, stderr)
	stopSaying()
	if outputErr := events.End(); outputErr != nil && err == nil {
		err = outputErr
	}
	if keepErr := verify.KeepTimes(project, events.Times()); keepErr != nil {
		fmt.Fprintf(stderr, "goblins gate prepush: this run's test times are not kept: %v\n", keepErr)
	}
	isBuilt = true
	for _, result := range events.Results() {
		isBuilt = isBuilt && result.Status != "build_failed"
		for _, test := range result.Failed {
			if !strings.Contains(test, "/") {
				failed = append(failed, test)
			}
		}
	}
	return failed, isBuilt, exit, err
}

// browserCasesFailed says the cases a browser check reported as failed
// before the time limit ended it. A case that ended before the limit is a
// failure the run knows, whatever came after it never ran, so the check
// fails the push rather than leaving the cases it reached to CI (issue 1542).
func browserCasesFailed(cases []string) string {
	if len(cases) == 1 {
		return fmt.Sprintf("1 browser case failed before the time limit ended the check: %s. CI would fail on it too, so fix it before you push.", cases[0])
	}
	return fmt.Sprintf("%d browser cases failed before the time limit ended the check: %s. CI would fail on them too, so fix them before you push.", len(cases), namedPushTests(cases))
}

// namedPushTests names tests in one line: the first few, and how many more.
func namedPushTests(tests []string) string {
	if more := len(tests) - namedTests; more > 0 {
		return fmt.Sprintf("%s and %d more", strings.Join(tests[:namedTests], ", "), more)
	}
	return strings.Join(tests, ", ")
}

// runPushCommand runs one check as a process in dir with env and returns
// its exit code. A check its context ended is ended with everything it
// started, since npm's and go test's own children do the work, and a test's
// helper whose parent already exited is among it (execx.StartTree). So is
// a check whose run is ended, as a goblin's tool ends it.
func runPushCommand(ctx context.Context, command []string, dir string, env []string, stdout, stderr io.Writer) (int, error) {
	return execx.OSRunner{}.Stream(ctx, execx.Request{Name: command[0], Args: command[1:], Dir: dir, Env: env, KillTree: true}, stdout, stderr)
}

// sayEnded names, by name and pid, the processes a check's run ended when
// its time ended it (execx.Ended), so a run cut short says what of it no
// longer runs.
func sayEnded(stdout io.Writer, cause, what string, err error) {
	var ended *execx.Ended
	if errors.As(err, &ended) && len(ended.Processes) > 0 {
		fmt.Fprintf(stdout, "goblins gate prepush: %s ended %s and these processes it ran: %s\n", cause, what, execx.Names(ended.Processes))
	}
}

// takePushTurn waits in the machine's common line, the one goblins gate test
// runs wait in, so a push's checks and a gate's tests never run together.
// The turn's budget is the run's time limit, which the run keeps itself. A
// run a gate's agent started leaves the line at its limit (gateLineLimit).
func takePushTurn(stdout io.Writer, runtime commandRuntime, who, priority string, budget time.Duration) (verify.Turn, error) {
	store, err := verify.AdmissionDir()
	if err != nil {
		return verify.Turn{}, err
	}
	floor, err := gateMemoryFloor()
	if err != nil {
		return verify.Turn{}, err
	}
	var available func() (uint64, error)
	if runtime.availableMemory != nil {
		available = func() (uint64, error) {
			memory, err := runtime.availableMemory()
			return min(memory.Available, memory.CommitAvailable), err
		}
	}
	lineLimit := gateLineLimit(runtime, os.Getenv, false)
	turn, err := verify.Admission{
		Dir:       store,
		Floor:     floor,
		Available: available,
		Who:       who,
		Priority:  priority,
		Budget:    budget,
		Limit:     runtime.gateWaitLimit,
		LineLimit: lineLimit,
		Poll:      time.Second,
		Waiting: func(waited time.Duration, why string) {
			fmt.Fprintf(stdout, "goblins gate prepush: waiting for its turn on the machine, %s so far: %s\n", waited.Round(time.Second), strings.ReplaceAll(why, "; ", ", "))
		},
	}.Wait(context.Background())
	if errors.Is(err, verify.ErrLineLimit) {
		err = errors.New(agentLeftLine(lineLimit))
	}
	return turn, err
}

// waitForPushMemory lets check number start only once the machine has the
// memory floor free, physical and commit both, as a run's turn requires. It
// returns "" once it has. Beside a working fleet free memory dips under the
// floor for seconds at a time, so the run waits, saying once what for, and
// reads memory again every pushMemoryPoll. It returns why no further check
// starts when the run's time ends first, at deadline, or at once when memory
// cannot be read, since no reading would say when to go on.
func waitForPushMemory(stdout io.Writer, runtime commandRuntime, number int, deadline time.Time, limit time.Duration) string {
	for isSaid := false; ; isSaid = true {
		if runtime.availableMemory == nil {
			return "free memory cannot be read"
		}
		memory, err := runtime.availableMemory()
		if err != nil {
			return "free memory cannot be read (" + err.Error() + ")"
		}
		floor, err := gateMemoryFloor()
		if err != nil {
			return err.Error()
		}
		free := min(memory.Available, memory.CommitAvailable)
		if free >= floor {
			return ""
		}
		short := fmt.Sprintf("the machine has %.1f GB of memory free and a check starts only above %.1f GB", verify.Gigabytes(free), verify.Gigabytes(floor))
		if !time.Now().Before(deadline) {
			return fmt.Sprintf("%s, and the time limit of %s passed while the run waited for it", short, limit)
		}
		if !isSaid {
			fmt.Fprintf(stdout, "goblins gate prepush: waiting to start check %d, since %s\n", number, short)
		}
		time.Sleep(min(runtime.pushMemoryPoll, time.Until(deadline)))
	}
}

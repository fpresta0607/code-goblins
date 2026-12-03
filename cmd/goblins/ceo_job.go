package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/ceojob"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// The limits a CEO job runs under. A gate command waits on the gate daemon,
// whose bounded holds and admissions ran most of an hour on 2026-12-02; a
// merge train drives a landing batch through CI for up to hours, and the
// supervisor carries on any train its job leaves; a memory write ran past 15
// minutes.
const (
	gateJobLimit   = 2 * time.Hour
	trainJobLimit  = 6 * time.Hour
	memoryJobLimit = 30 * time.Minute
)

// ceoJobOf says whether args are a command the CEO runs as a job (issues
// 3216 and 3218), with the limit its job runs under and the task it acts on.
func ceoJobOf(args []string) (time.Duration, string, bool) {
	switch {
	case len(args) >= 2 && args[0] == "pipeline" && slices.Contains([]string{"run", "respond", "validate-authored", "validate-terminal"}, args[1]):
		subject := ""
		if len(args) >= 3 {
			subject = args[2]
		}
		return gateJobLimit, subject, true
	case len(args) >= 2 && args[0] == "pr" && args[1] == "train":
		return trainJobLimit, "", true
	case len(args) >= 2 && args[0] == "memory" && args[1] == "sync",
		len(args) >= 3 && args[0] == "memory" && args[1] == "lesson" && args[2] == "accept",
		len(args) >= 2 && args[0] == "memory" && args[1] == "scope" && actsAsCEO(args):
		return memoryJobLimit, "", true
	}
	return 0, "", false
}

// inCEOTerminal says whether this process runs in the CEO's own native
// terminal and in no job: a goblin, a gate agent and a job's own command run
// their commands in place.
func inCEOTerminal(getenv func(string) string) bool {
	return getenv(host.IDVariable) == supervisor.NativeCEOTerminal && getenv(harness.RoleVariable) != harness.RoleGoblin && getenv(gateAgentVariable) == "" && getenv(ceojob.Variable) == ""
}

// startCEOJob records the CEO's long command as a job and starts its hidden
// runner, which returns at once: the command waits or computes outside the
// CEO's session, and the CEO is told how it ended with one wake. A repeat of a
// command whose job still runs names that job and starts nothing. It returns
// false when this system cannot start a job detached, and the command then
// runs in place.
func startCEOJob(args []string, limit time.Duration, subject string, stdout, stderr io.Writer, runtime commandRuntime) (int, bool) {
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1, true
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1, true
	}
	request := ceojob.Job{Args: args, Dir: dir, Subject: subject, LimitSeconds: int64(limit / time.Second)}
	job, isNew, err := ceojob.Start(h.State, request, time.Now(), func(job ceojob.Job) (lock.Info, error) {
		return runtime.launchJob(runtime.jobSelf, h, job)
	})
	if errors.Is(err, errors.ErrUnsupported) {
		fmt.Fprintf(stderr, "goblins: this system cannot start a job detached yet, so %s runs here: %v\n", request.Command(), err)
		return 0, false
	}
	if err != nil {
		fmt.Fprintf(stderr, "goblins: %s did not start as a job, so nothing ran: %v\n", request.Command(), err)
		return 1, true
	}
	if !isNew {
		fmt.Fprintf(stdout, "goblins: job %s has run %s since %s, so nothing more was started: it tells you how it ended with a wake. End it with %s\n", job.ID, job.Command(), job.Started.Local().Format("15:04:05"), ceojob.StopCommand(job.ID))
		return 0, true
	}
	fmt.Fprintf(stdout, "goblins: %s runs as job %s, hidden and detached, for up to %s, and tells you how it ended with a wake; its output goes to %s. End it with %s\n", job.Command(), job.ID, limit, ceojob.LogPath(h.State, job.ID), ceojob.StopCommand(job.ID))
	return 0, true
}

// launchCEOJob starts job's runner, goblins job run with self the program and
// leading arguments that run goblins, hidden and detached as goblins gate turn
// --detach starts its run, its output going to the job's log. It carries this
// process's environment, the CEO terminal's proof among it, so its command
// acts as the CEO as this one would. Its start is read while it is held
// suspended, so a runner that ends at once is still known by its pid and
// start.
func launchCEOJob(self []string, h home.Home, job ceojob.Job) (lock.Info, error) {
	if self[0] == "" {
		return lock.Info{}, errors.New("goblins could not name its own program, so it starts no job's runner")
	}
	hostname, err := os.Hostname()
	if err != nil {
		return lock.Info{}, err
	}
	var runner lock.Info
	command, err := startDetachedAfter(func(pid int) error {
		entries, err := proc.Ancestry(pid, 1)
		if err != nil || len(entries) != 1 {
			return fmt.Errorf("the start of runner pid %d cannot be read: %w", pid, err)
		}
		runner = lock.Info{PID: pid, OwnerPID: pid, Start: entries[0].Start, Hostname: hostname}
		return nil
	}, nil, self[0], job.Dir, ceojob.LogPath(h.State, job.ID), append(slices.Clone(self[1:]), "job", "run", job.ID)...)
	if err != nil {
		return lock.Info{}, err
	}
	_ = command.Process.Release()
	return runner, nil
}

const jobUsage = "usage: goblins job stop <id>"

// runJob ends a CEO job (goblins job stop <id>), which a goblin and a gate
// agent never do. goblins job run <id> is not for people: it is the runner
// launchCEOJob starts.
func runJob(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) != 2 || args[0] != "stop" && args[0] != "run" {
		fmt.Fprintln(stderr, jobUsage)
		return 2
	}
	if args[0] == "stop" && (os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "") {
		fmt.Fprintln(stderr, "goblins job stop: a goblin and a gate agent never end a job of the CEO's, so nothing was done. Ending a job is the CEO's alone: ask the CEO.")
		return 1
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := ceojob.ValidID(args[1]); err != nil {
		fmt.Fprintln(stderr, "goblins job: "+err.Error())
		return 2
	}
	if args[0] == "run" {
		return runCEOJobRunner(h, args[1], stdout, stderr, runtime)
	}
	job, err := ceojob.Stop(h.State, args[1], time.Now(), func(runner lock.Info) error { return runtime.killTree(runner.PID) })
	if err != nil {
		fmt.Fprintln(stderr, "goblins job stop: "+err.Error())
		return 1
	}
	fmt.Fprintf(stdout, "goblins job stop: ended job %s, %s, with everything it started\n", job.ID, job.Command())
	return 0
}

// jobOutcomeLines is how many of the last lines a job's command wrote its
// end tells the CEO, and jobOutcomeReach how much of them. jobFinishWithin
// bounds a runner's tries to record its job's end while a start, a stop or the
// supervisor holds the jobs' lock to end another runner.
const (
	jobOutcomeLines = 3
	jobOutcomeReach = 600
	jobFinishWithin = time.Minute
)

// runCEOJobRunner runs job id's command, goblins with the job's arguments in
// its folder, as a tree its limit ends with everything it started, its
// output going to this runner's own, the job's log, and records how it ended,
// which tells the CEO with one wake.
func runCEOJobRunner(h home.Home, id string, stdout, stderr io.Writer, runtime commandRuntime) int {
	job, err := ceojob.Read(h.State, id)
	if err != nil {
		fmt.Fprintln(stderr, "goblins job run: "+err.Error())
		return 1
	}
	if job.State != ceojob.Running || job.Runner.PID != 0 && job.Runner.PID != os.Getpid() {
		// A job's command runs once, in the runner its start launched, so a
		// second runner for it never runs it again.
		fmt.Fprintf(stderr, "goblins job run: job %s is %s with runner %d, so this ran nothing: a job's command runs once, in the runner its start launched\n", job.ID, job.State, job.Runner.PID)
		return 1
	}
	fmt.Fprintf(stderr, "goblins job: job %s runs %s in %s for up to %s\n", job.ID, job.Command(), job.Dir, job.Limit())
	var output bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), job.Limit())
	defer cancel()
	request := execx.Request{Dir: job.Dir, Env: append(os.Environ(), ceojob.Variable+"="+job.ID), Name: runtime.jobSelf[0], Args: append(slices.Clone(runtime.jobSelf[1:]), job.Args...), KillTree: true}
	// One writer takes both streams, so one copy at a time writes to output.
	both := io.MultiWriter(stdout, &output)
	exit, runErr := execx.OSRunner{}.Stream(ctx, request, both, both)
	outcome := lastLines(output.String())
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		exit = exitExecutionLimit
		outcome = fmt.Sprintf("it ran past its limit of %s, so it was ended with everything it started. %s", job.Limit(), outcome)
	case runErr != nil && exit < 0:
		exit = exitNotStarted
		outcome = "its command could not run: " + oneLine(runErr)
	case runErr != nil:
		// The command ended with exit, and only the tree it ran in could not
		// be let go of after.
		outcome += " Its process tree could not be let go of after it ended: " + oneLine(runErr)
	}
	fmt.Fprintf(stderr, "goblins job: job %s ended with exit %d\n", job.ID, exit)
	for deadline := time.Now().Add(jobFinishWithin); ; time.Sleep(time.Second) {
		_, err := ceojob.Finish(h.State, job.ID, exit, outcome, time.Now())
		if err == nil {
			return exit
		}
		if time.Now().After(deadline) {
			fmt.Fprintln(stderr, "goblins job: "+err.Error())
			return 1
		}
	}
}

// lastLines is the last jobOutcomeLines lines of output that hold anything,
// on one line, at most jobOutcomeReach long, and says so when there are none.
func lastLines(output string) string {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return "its command wrote nothing."
	}
	said := strings.Join(lines[max(0, len(lines)-jobOutcomeLines):], " ")
	if runes := []rune(said); len(runes) > jobOutcomeReach {
		said = "..." + string(runes[len(runes)-jobOutcomeReach:])
	}
	return said
}

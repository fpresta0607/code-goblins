package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/ceojob"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/standin"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// ceoJobsCommands are the long commands of issues 3216 and 3218, as the CEO
// types them.
var ceoJobsCommands = [][]string{
	{"pipeline", "run", "cg-task", "--intent-file", "intent.md"},
	{"pipeline", "respond", "cg-task", "--action", "approve", "--accept", "review-1"},
	{"pipeline", "validate-authored", "cg-task", "--admission-file", "admission.json"},
	{"pipeline", "validate-terminal", "cg-task", "--admission-file", "admission.json"},
	{"pr", "train", "code-goblins"},
	{"memory", "sync"},
	{"memory", "lesson", "accept", "lesson-1"},
	{"memory", "scope", "--fleet", "ruling-1"},
	{"memory", "scope", "--project", "--list", "ruling-1"},
}

// inTheCEOsTerminal makes this process one of the CEO's own native terminal,
// in no job.
func inTheCEOsTerminal(t *testing.T) {
	t.Helper()
	t.Setenv(host.IDVariable, supervisor.NativeCEOTerminal)
	t.Setenv(harness.RoleVariable, "")
	t.Setenv(gateAgentVariable, "")
	t.Setenv(ceojob.Variable, "")
}

// heldByAnother writes the record of lock name in dir as held by a live
// process of another, the go command that runs this test.
func heldByAnother(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := proc.Ancestry(os.Getppid(), 1)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the start of this test's parent cannot be read: %v", err)
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(lock.Info{PID: os.Getppid(), OwnerPID: os.Getppid(), Start: entries[0].Start, Hostname: hostname, Acquired: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// jobLaunches is a runtime whose jobs start no runner: each launch is
// counted and runs as this live process.
func jobLaunches(t *testing.T, h home.Home) (commandRuntime, *[]ceojob.Job) {
	t.Helper()
	runner := liveRunner(t)
	var launched []ceojob.Job
	runtime := testCommandRuntimeForHome(h)
	runtime.launchJob = func(_ []string, _ home.Home, job ceojob.Job) (lock.Info, error) {
		launched = append(launched, job)
		return runner, nil
	}
	return runtime, &launched
}

// liveRunner is this live process as a job's runner, recorded as a lock
// records its holder, by its instance where the system has one, so it is
// proved alive as a launched runner is.
func liveRunner(t *testing.T) lock.Info {
	t.Helper()
	dir := t.TempDir()
	held, err := lock.AcquireNamedOwner(dir, ".runner.lock", os.Getpid(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.ReleaseNamed(dir, ".runner.lock"); err != nil {
		t.Fatal(err)
	}
	return *held
}

func TestEachLongCommandOfTheCEORecordsAJobAndReturnsWithinTwoSeconds(t *testing.T) {
	for _, command := range ceoJobsCommands {
		t.Run(strings.Join(command[:2], " "), func(t *testing.T) {
			// Arrange: the task's gate and the memory catalog are held by
			// another command, as a busy gate and a long sync hold them.
			h := testHome(t)
			inTheCEOsTerminal(t)
			heldByAnother(t, h.State, state.PipelineLockName("cg-task"))
			heldByAnother(t, h.State, ".lessons.lock")
			runtime, launched := jobLaunches(t, h)
			var stdout, stderr bytes.Buffer

			// Act
			started := time.Now()
			exit := runWithRuntime(command, &stdout, &stderr, runtime)
			took := time.Since(started)

			// Assert
			// stall-accepted: it times the call against the two seconds the CEO's commands return in (#3216), and the waits it rules out, such as the gate daemon's 30 s start reply, a 30 s bound would let pass.
			if exit != 0 || took >= 2*time.Second {
				t.Fatalf("goblins %s exited %d after %s, want 0 within 2s; stderr: %s", strings.Join(command, " "), exit, took, stderr.String())
			}
			jobs, err := ceojob.List(h.State)
			if err != nil || len(jobs) != 1 || len(*launched) != 1 || strings.Join(jobs[0].Args, " ") != strings.Join(command, " ") || jobs[0].State != ceojob.Running {
				t.Fatalf("the command left jobs %+v and launched %d runners (%v), want one running job of its own arguments", jobs, len(*launched), err)
			}
			if said := stdout.String(); !strings.Contains(said, "runs as job "+jobs[0].ID) || !strings.Contains(said, "wake") || !strings.Contains(said, ceojob.StopCommand(jobs[0].ID)) {
				t.Fatalf("the command said %q, want the job, the wake that tells its end and how to end it", said)
			}
		})
	}
}

func TestARepeatOfTheCEOsCommandWhileItsJobRunsFindsTheFirstAndStartsNothing(t *testing.T) {
	for _, command := range ceoJobsCommands {
		t.Run(strings.Join(command[:2], " "), func(t *testing.T) {
			h := testHome(t)
			inTheCEOsTerminal(t)
			runtime, launched := jobLaunches(t, h)
			if exit := runWithRuntime(command, &bytes.Buffer{}, &bytes.Buffer{}, runtime); exit != 0 {
				t.Fatalf("the first request exited %d", exit)
			}
			var stdout bytes.Buffer

			exit := runWithRuntime(command, &stdout, &bytes.Buffer{}, runtime)

			jobs, err := ceojob.List(h.State)
			if exit != 0 || err != nil || len(jobs) != 1 || len(*launched) != 1 || !strings.Contains(stdout.String(), "job "+jobs[0].ID+" has run") {
				t.Fatalf("a repeat exited %d, said %q and left %d jobs from %d launches (%v), want the first job named and nothing started", exit, stdout.String(), len(jobs), len(*launched), err)
			}
		})
	}
}

func TestAGoblinsOwnPipelineCommandRunsInPlaceAndStartsNoJob(t *testing.T) {
	cases := map[string]map[string]string{
		"a goblin":      {host.IDVariable: "cg-task", harness.RoleVariable: harness.RoleGoblin},
		"a gate agent":  {host.IDVariable: supervisor.NativeCEOTerminal, gateAgentVariable: "1"},
		"a job's own":   {host.IDVariable: supervisor.NativeCEOTerminal, ceojob.Variable: "20261202T231500Z-abcdef"},
		"no CEO at all": {host.IDVariable: ""},
	}
	for name, environment := range cases {
		t.Run(name, func(t *testing.T) {
			h := testHome(t)
			inTheCEOsTerminal(t)
			for variable, value := range environment {
				t.Setenv(variable, value)
			}
			runtime, launched := jobLaunches(t, h)

			runWithRuntime([]string{"pipeline", "respond", "cg-task", "--action", "approve"}, &bytes.Buffer{}, &bytes.Buffer{}, runtime)

			if jobs, _ := ceojob.List(h.State); len(jobs) != 0 || len(*launched) != 0 {
				t.Fatalf("%s's command started %d jobs, want it run in place", name, len(jobs))
			}
		})
	}
}

func TestReadingCommandsOfTheCEORunInPlace(t *testing.T) {
	for _, command := range [][]string{{"memory", "scope", "--list"}, {"memory", "lesson", "reject", "lesson-1", "--reason", "no"}, {"pipeline", "recover", "cg-task"}} {
		if _, _, isJob := ceoJobOf(command); isJob {
			t.Errorf("goblins %s runs as a job, want it run in place", strings.Join(command, " "))
		}
	}
}

// runnerJob records a job of command in h, as the CEO's request would, and
// returns it with a runtime whose runner starts the stand-in program as
// goblins, doing what rules say.
func runnerJob(t *testing.T, h home.Home, limit time.Duration, rules ...standin.Rule) (ceojob.Job, commandRuntime) {
	t.Helper()
	programs := t.TempDir()
	standin.RemoveAtCleanup(t, programs)
	program := filepath.Join(programs, "goblins-standin.exe")
	standin.Put(t, program)
	for _, entry := range standin.Env("", rules...) {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
	job, _, err := ceojob.Start(h.State, ceojob.Job{Args: []string{"pipeline", "respond", "cg-task", "--action", "approve"}, Dir: programs, Subject: "cg-task", LimitSeconds: int64(limit / time.Second)}, time.Now(), func(ceojob.Job) (lock.Info, error) {
		return liveRunner(t), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime := testCommandRuntimeForHome(h)
	runtime.jobSelf = []string{program}
	return job, runtime
}

func jobWakesOf(t *testing.T, h home.Home) []wake.Record {
	t.Helper()
	records, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []wake.Record
	for _, record := range records {
		if record.Kind == "job" {
			jobs = append(jobs, record)
		}
	}
	return jobs
}

func TestAJobsRunnerTellsTheCEOHowItsCommandEndedWithOneWake(t *testing.T) {
	// Arrange
	h := testHome(t)
	job, runtime := runnerJob(t, h, time.Minute, standin.Rule{Any: true, Stdout: "run 01M8 review: approved\nnext gate: document\n", Exit: 3})
	var log bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"job", "run", job.ID}, &log, &log, runtime)

	// Assert
	ended, err := ceojob.Read(h.State, job.ID)
	if exit != 3 || err != nil || ended.State != ceojob.Ended || ended.Exit != 3 {
		t.Fatalf("the runner exited %d and left %+v (%v), want its command's exit 3 recorded; log: %s", exit, ended, err, log.String())
	}
	wakes := jobWakesOf(t, h)
	if len(wakes) != 1 || wakes[0].Key != "cg-task" || !strings.Contains(wakes[0].Detail, "ended with exit 3") || !strings.Contains(wakes[0].Detail, "run 01M8 review: approved next gate: document") {
		t.Fatalf("the job's end woke the CEO with %+v, want one wake with its exit and its last words", wakes)
	}
	if !strings.Contains(log.String(), "next gate: document") {
		t.Fatalf("the job's log holds %q, want its command's output", log.String())
	}
}

// A job's command runs once: a runner started again for a job that ended, or
// for one another runner runs, runs nothing and wakes nobody.
func TestAJobsCommandRunsOnlyInTheRunnerItsStartLaunched(t *testing.T) {
	for _, test := range []struct {
		name  string
		ready func(t *testing.T, h home.Home, runtime commandRuntime, job ceojob.Job)
		wakes int
	}{
		{"a job that ended", func(t *testing.T, h home.Home, runtime commandRuntime, job ceojob.Job) {
			if exit := runWithRuntime([]string{"job", "run", job.ID}, &bytes.Buffer{}, &bytes.Buffer{}, runtime); exit != 3 {
				t.Fatalf("the job's own runner exited %d, want its command's 3", exit)
			}
		}, 1},
		{"a job another runner runs", func(t *testing.T, h home.Home, runtime commandRuntime, job ceojob.Job) {
			other := job
			other.Runner.PID = os.Getppid()
			data, err := json.Marshal(other)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.State, "ceo-jobs", job.ID+".json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			job, runtime := runnerJob(t, h, time.Minute, standin.Rule{Any: true, Stdout: "approved\n", Exit: 3})
			test.ready(t, h, runtime, job)
			var log bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"job", "run", job.ID}, &log, &log, runtime)

			// Assert
			if exit != 1 || !strings.Contains(log.String(), "so this ran nothing") || strings.Contains(log.String(), "approved") {
				t.Fatalf("a second runner exited %d and wrote %q, want 1 and its command not run", exit, log.String())
			}
			if wakes := jobWakesOf(t, h); len(wakes) != test.wakes {
				t.Fatalf("the CEO was woken with %+v, want %d job wakes", wakes, test.wakes)
			}
		})
	}
}

func TestAJobsRunnerEndsItsCommandAtItsLimitWithEverythingItStarted(t *testing.T) {
	h := testHome(t)
	job, runtime := runnerJob(t, h, time.Second, standin.Rule{Any: true, Stdout: "waiting on the gate\n", Hold: true})

	started := time.Now()
	exit := runWithRuntime([]string{"job", "run", job.ID}, &bytes.Buffer{}, &bytes.Buffer{}, runtime)

	ended, err := ceojob.Read(h.State, job.ID)
	if exit != exitExecutionLimit || err != nil || ended.Exit != exitExecutionLimit || time.Since(started) > time.Minute {
		t.Fatalf("a job past its limit exited %d after %s and left %+v (%v), want exit %d", exit, time.Since(started), ended, err, exitExecutionLimit)
	}
	if wakes := jobWakesOf(t, h); len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "past its limit of 1s") {
		t.Fatalf("a job past its limit woke the CEO with %+v", wakes)
	}
}

// goblins' own runtime starts a job's runner as this program, whose job run
// then runs the job's command as this program too.
func TestGoblinsOwnRuntimeStartsAJobsRunnerAsThisProgram(t *testing.T) {
	// Arrange
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	// Act
	runtime := defaultCommandRuntime()

	// Assert
	if !slices.Equal(runtime.jobSelf, []string{executable}) || runtime.launchJob == nil {
		t.Fatalf("goblins' own runtime starts a job's runner as %q, with a launcher %t; want %q and a launcher", runtime.jobSelf, runtime.launchJob != nil, executable)
	}
}

func TestJobStopEndsTheRunnerAndTellsTheCEOOnce(t *testing.T) {
	h := testHome(t)
	runtime, _ := jobLaunches(t, h)
	inTheCEOsTerminal(t)
	if exit := runWithRuntime([]string{"memory", "sync"}, &bytes.Buffer{}, &bytes.Buffer{}, runtime); exit != 0 {
		t.Fatal("the job did not start")
	}
	jobs, _ := ceojob.List(h.State)
	var ended []int
	runtime.killTree = func(pid int) error { ended = append(ended, pid); return nil }
	var stdout bytes.Buffer

	exit := runWithRuntime([]string{"job", "stop", jobs[0].ID}, &stdout, &bytes.Buffer{}, runtime)
	again := runWithRuntime([]string{"job", "stop", jobs[0].ID}, &bytes.Buffer{}, &bytes.Buffer{}, runtime)

	if exit != 0 || again != 1 || len(ended) != 1 || ended[0] != os.Getpid() || len(jobWakesOf(t, h)) != 1 {
		t.Fatalf("job stop exited %d then %d, ended pids %v and woke the CEO %d times", exit, again, ended, len(jobWakesOf(t, h)))
	}
}

// Ending a job is the CEO's alone: a goblin's and a gate agent's job stop is
// refused before it reads or ends anything, and the job runs on.
func TestJobStopIsRefusedToAGoblinAndAGateAgent(t *testing.T) {
	for name, environment := range map[string]map[string]string{
		"a goblin":     {harness.RoleVariable: harness.RoleGoblin},
		"a gate agent": {gateAgentVariable: "1"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			runtime, _ := jobLaunches(t, h)
			inTheCEOsTerminal(t)
			if exit := runWithRuntime([]string{"pr", "train", "code-goblins"}, &bytes.Buffer{}, &bytes.Buffer{}, runtime); exit != 0 {
				t.Fatal("the job did not start")
			}
			jobs, _ := ceojob.List(h.State)
			var ended []int
			runtime.killTree = func(pid int) error { ended = append(ended, pid); return nil }
			for variable, value := range environment {
				t.Setenv(variable, value)
			}
			var stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"job", "stop", jobs[0].ID}, &bytes.Buffer{}, &stderr, runtime)

			// Assert
			job, err := ceojob.Read(h.State, jobs[0].ID)
			if exit != 1 || len(ended) != 0 || err != nil || job.State != ceojob.Running || len(jobWakesOf(t, h)) != 0 {
				t.Fatalf("%s's job stop exited %d, ended pids %v, left the job %+v (%v) and woke the CEO %d times; want it refused with the job running", name, exit, ended, job, err, len(jobWakesOf(t, h)))
			}
			if !strings.Contains(stderr.String(), "the CEO's alone") {
				t.Fatalf("%s's job stop said %q, want it told ending a job is the CEO's alone", name, stderr.String())
			}
		})
	}
}

func TestAJobThatCannotStartDetachedHereRunsInPlace(t *testing.T) {
	h := testHome(t)
	inTheCEOsTerminal(t)
	runtime := testCommandRuntimeForHome(h)
	runtime.launchJob = func([]string, home.Home, ceojob.Job) (lock.Info, error) { return lock.Info{}, errors.ErrUnsupported }
	var stderr bytes.Buffer

	runWithRuntime([]string{"memory", "lesson", "accept", "lesson-1"}, &bytes.Buffer{}, &stderr, runtime)

	if jobs, _ := ceojob.List(h.State); len(jobs) != 0 || !strings.Contains(stderr.String(), "runs here") {
		t.Fatalf("a system that cannot detach kept %d jobs and said %q, want the command run in place", len(jobs), stderr.String())
	}
}

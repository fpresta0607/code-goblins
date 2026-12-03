package ceojob

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/standin"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// thisProcess is a runner that is alive for the whole test, recorded as a
// lock records its holder, by its instance where the system has one, so it
// is proved alive as a launched runner is.
func thisProcess(t *testing.T) lock.Info {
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

// goneProcess is a runner that no longer runs: this process's pid under an
// earlier start and another instance.
func goneProcess(t *testing.T) lock.Info {
	t.Helper()
	runner := thisProcess(t)
	runner.Start = runner.Start.Add(-time.Hour)
	if runner.Instance != "" {
		runner.Instance += "-earlier"
	}
	return runner
}

func jobWakes(t *testing.T, stateDir string) []wake.Record {
	t.Helper()
	records, err := wake.Pending(stateDir)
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

func startJob(t *testing.T, stateDir string, args []string, runner lock.Info, now time.Time) (Job, bool) {
	t.Helper()
	job, isNew, err := Start(stateDir, Job{Args: args, Dir: stateDir, Subject: "cg-task", LimitSeconds: 60}, now, func(Job) (lock.Info, error) { return runner, nil })
	if err != nil {
		t.Fatal(err)
	}
	return job, isNew
}

func TestARepeatedRequestWhileItsJobRunsFindsThatJobAndStartsNothing(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	now := time.Now()
	args := []string{"pipeline", "respond", "cg-task", "--action", "approve"}
	first, isNew := startJob(t, stateDir, args, thisProcess(t), now)
	if !isNew {
		t.Fatal("the first request started no job")
	}
	launches := 0

	// Act
	// stall-accepted: a fake clock handed to Start, not the runner's.
	again, isNew, err := Start(stateDir, Job{Args: args}, now.Add(time.Second), func(Job) (lock.Info, error) {
		launches++
		return thisProcess(t), nil
	})

	// Assert
	if err != nil || isNew || again.ID != first.ID || launches != 0 {
		t.Fatalf("a repeat of a running job's request gave job %q (new %v, %d launches, %v), want job %q and no launch", again.ID, isNew, launches, err, first.ID)
	}
}

func TestARequestStartsAJobAgainOnceTheFirstsRunnerIsGone(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Now()
	args := []string{"memory", "sync"}
	first, _ := startJob(t, stateDir, args, goneProcess(t), now)

	// stall-accepted: a fake clock handed to Start, not the runner's.
	second, isNew := startJob(t, stateDir, args, thisProcess(t), now.Add(time.Second))

	if !isNew || second.ID == first.ID {
		t.Fatalf("a request after its first job's runner ended found job %q again, want a new job", second.ID)
	}
}

func TestAnotherCommandStartsAJobOfItsOwn(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Now()
	first, _ := startJob(t, stateDir, []string{"pipeline", "respond", "cg-task", "--action", "approve"}, thisProcess(t), now)

	second, isNew := startJob(t, stateDir, []string{"pipeline", "respond", "cg-task", "--action", "fix", "--findings", "a"}, thisProcess(t), now)

	if !isNew || second.ID == first.ID {
		t.Fatal("a different command found the running job of another")
	}
}

func TestAJobWhoseRunnerCouldNotStartIsNotKept(t *testing.T) {
	stateDir := t.TempDir()

	_, _, err := Start(stateDir, Job{Args: []string{"memory", "sync"}}, time.Now(), func(Job) (lock.Info, error) {
		return lock.Info{}, errors.New("no process")
	})

	jobs, listErr := List(stateDir)
	if err == nil || listErr != nil || len(jobs) != 0 {
		t.Fatalf("a launch that failed returned %v and kept %d jobs (%v), want its error and none kept", err, len(jobs), listErr)
	}
}

func TestAJobsEndTellsTheCEOWithOneWakeHoweverOftenItIsRecorded(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	now := time.Now()
	job, _ := startJob(t, stateDir, []string{"pr", "train", "code-goblins"}, thisProcess(t), now)

	// Act
	ended, err := Finish(stateDir, job.ID, 0, "train T landed #1 and #2.", now.Add(time.Minute))
	_, againErr := Finish(stateDir, job.ID, 1, "a second end", now.Add(2*time.Minute))

	// Assert
	if err != nil || againErr != nil {
		t.Fatal(errors.Join(err, againErr))
	}
	wakes := jobWakes(t, stateDir)
	if len(wakes) != 1 || wakes[0].Key != "cg-task" || !strings.Contains(wakes[0].Detail, "ended with exit 0 after 1m0s: train T landed #1 and #2.") || !strings.Contains(wakes[0].Detail, LogPath(stateDir, job.ID)) {
		t.Fatalf("the job's end woke the CEO with %+v, want one wake naming its exit, outcome and output", wakes)
	}
	if read, _ := Read(stateDir, job.ID); read.State != Ended || read.Exit != 0 || ended.Exit != 0 {
		t.Fatalf("the job reads %+v after its end, want it ended with exit 0", read)
	}
}

func TestTheSupervisorEndsAJobWhoseRunnerIsGoneAsLostWithOneWake(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Now()
	job, _ := startJob(t, stateDir, []string{"memory", "sync"}, goneProcess(t), now)
	never := func(lock.Info) error { t.Fatal("a gone runner was ended"); return nil }

	_, err := Reconcile(stateDir, now.Add(time.Minute), never)
	kept, againErr := Reconcile(stateDir, now.Add(2*time.Minute), never)

	if err != nil || againErr != nil {
		t.Fatal(errors.Join(err, againErr))
	}
	if len(kept) != 1 || kept[0].ID != job.ID || kept[0].State != Ended || kept[0].Exit != ExitLost {
		t.Fatalf("the jobs read %+v, want job %s ended as lost", kept, job.ID)
	}
	if wakes := jobWakes(t, stateDir); len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "ended without saying how") {
		t.Fatalf("a lost job woke the CEO with %+v, want one wake", wakes)
	}
}

func TestTheSupervisorEndsAJobPastItsLimitAndGrace(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Now()
	job, _ := startJob(t, stateDir, []string{"memory", "sync"}, thisProcess(t), now)
	var ended []lock.Info

	// stall-accepted: a fake clock handed to Reconcile, not the runner's.
	kept, err := Reconcile(stateDir, now.Add(job.Limit()+overdueGrace+time.Second), func(runner lock.Info) error {
		ended = append(ended, runner)
		return nil
	})

	if err != nil || len(ended) != 1 || ended[0].PID != os.Getpid() || len(kept) != 1 || kept[0].State != Ended || kept[0].Exit != ExitPastLimit {
		t.Fatalf("an overdue job left runners %+v ended and jobs %+v (%v), want its runner ended and the job ended at its limit", ended, kept, err)
	}
	if wakes := jobWakes(t, stateDir); len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "was ended at its limit after") || !strings.Contains(wakes[0].Detail, "past its limit of 1m0s") || strings.Contains(wakes[0].Detail, "without saying how") {
		t.Fatalf("an overdue job woke the CEO with %+v, want it told the job was ended at its limit", wakes)
	}
}

func TestAJobStartingWithNoRunnerYetIsNotLost(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Now()
	job, _ := startJob(t, stateDir, []string{"memory", "sync"}, lock.Info{}, now)

	kept, err := Reconcile(stateDir, now.Add(startGrace/2), func(lock.Info) error { return nil })

	if err != nil || len(kept) != 1 || kept[0].ID != job.ID || kept[0].State != Running {
		t.Fatalf("a job starting its runner read %+v (%v), want it running", kept, err)
	}
}

func TestAnEndedJobIsForgottenWithItsOutputADayAfterItEnded(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Now()
	job, _ := startJob(t, stateDir, []string{"memory", "sync"}, thisProcess(t), now)
	if err := os.WriteFile(LogPath(stateDir, job.ID), []byte("done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Finish(stateDir, job.ID, 0, "done.", now); err != nil {
		t.Fatal(err)
	}

	kept, err := Reconcile(stateDir, now.Add(keptFor+time.Minute), func(lock.Info) error { return nil })

	if _, statErr := os.Stat(LogPath(stateDir, job.ID)); err != nil || len(kept) != 0 || !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a day-old ended job kept %+v and its output (%v, %v)", kept, err, statErr)
	}
}

func TestStopEndsARunningJobsRunnerAndRefusesAnEndedJob(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Now()
	job, _ := startJob(t, stateDir, []string{"pr", "train", "code-goblins"}, thisProcess(t), now)
	terminated := 0

	stopped, err := Stop(stateDir, job.ID, now, func(lock.Info) error { terminated++; return nil })
	_, againErr := Stop(stateDir, job.ID, now, func(lock.Info) error { terminated++; return nil })

	if err != nil || terminated != 1 || stopped.State != Ended || stopped.Exit != ExitStopped || againErr == nil {
		t.Fatalf("stop ended %d runners and gave %+v (%v), and a second stop gave %v", terminated, stopped, err, againErr)
	}
	if wakes := jobWakes(t, stateDir); len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "was stopped after") || !strings.Contains(wakes[0].Detail, StopCommand(job.ID)) || strings.Contains(wakes[0].Detail, "without saying how") {
		t.Fatalf("a stopped job woke the CEO with %+v, want it told the job was stopped", wakes)
	}
}

func TestReadRefusesAnIDNoJobCouldHave(t *testing.T) {
	stateDir := t.TempDir()
	for _, id := range []string{"", "..", filepath.Join("..", "x"), "20261202T231500Z-zzzzzz"} {
		if _, err := Read(stateDir, id); err == nil {
			t.Errorf("Read(%q) gave no error", id)
		}
	}
}

// A job's command reads as the one the CEO typed: an argument that is empty
// or holds a space or a quote is quoted, so it reads as the one argument it
// is.
func TestAJobsCommandQuotesAnArgumentThatHoldsASpaceOrAQuote(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"plain arguments", []string{"pr", "train", "code-goblins"}, "goblins pr train code-goblins"},
		{"an argument with spaces", []string{"pipeline", "respond", "T", "--instructions", "drop the retry loop"}, `goblins pipeline respond T --instructions "drop the retry loop"`},
		{"an empty argument", []string{"pipeline", "respond", "T", "--reason", ""}, `goblins pipeline respond T --reason ""`},
		{"an argument with a quote", []string{"memory", "lesson", "accept", `say "no"`}, `goblins memory lesson accept "say \"no\""`},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			command := Job{Args: test.args}.Command()

			// Assert
			if command != test.want {
				t.Errorf("Command() = %s, want %s", command, test.want)
			}
		})
	}
}

// A runner that started but that its record could not then name would run a
// command nobody sees, so it is ended, the start is refused and no job is
// kept.
func TestARunnerItsRecordCannotNameIsEndedAndNoJobIsKept(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	bin := t.TempDir()
	standin.RemoveAtCleanup(t, bin)
	program := filepath.Join(bin, "runner"+filepath.Ext(standin.Program(t)))
	standin.Put(t, program)
	runner := execx.Command(program)
	runner.Env = append(os.Environ(), standin.Env("", standin.Rule{Any: true, Hold: true})...)
	launch := func(job Job) (lock.Info, error) {
		if err := runner.Start(); err != nil {
			return lock.Info{}, err
		}
		t.Cleanup(func() { _ = runner.Process.Kill() })
		entries, err := proc.Ancestry(runner.Process.Pid, 1)
		if err != nil || len(entries) != 1 {
			return lock.Info{}, fmt.Errorf("the runner's start cannot be read: %v", err)
		}
		// A folder in its place keeps the record from naming its runner.
		if err := errors.Join(os.Remove(recordPath(stateDir, job.ID)), os.Mkdir(recordPath(stateDir, job.ID), 0o700)); err != nil {
			return lock.Info{}, err
		}
		return lock.Info{PID: runner.Process.Pid, OwnerPID: runner.Process.Pid, Start: entries[0].Start}, nil
	}

	// Act
	_, isNew, err := Start(stateDir, Job{Args: []string{"pr", "train", "code-goblins"}, LimitSeconds: 60}, time.Now(), launch)

	// Assert
	if err == nil || isNew {
		t.Fatalf("Start = new %t, %v; want a refusal", isNew, err)
	}
	ended := make(chan error, 1)
	go func() { ended <- runner.Wait() }()
	select {
	case <-ended:
	case <-time.After(time.Minute):
		t.Fatal("the runner its record could not name still runs")
	}
	if jobs, err := List(stateDir); err != nil || len(jobs) != 0 {
		t.Fatalf("List = %+v, %v; want no job kept", jobs, err)
	}
}

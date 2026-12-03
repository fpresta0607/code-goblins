package supervisor

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/ceojob"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/standin"
)

// A running supervisor keeps the CEO's jobs by itself: a job whose runner is
// gone reads ended as lost on the board, and the live runner of a job past
// its limit and grace is ended, its job ended at its limit.
func TestARunningSupervisorEndsALostJobAndTheLiveRunnerOfAnOverdueOne(t *testing.T) {
	// Arrange
	_, h := testStore(t)
	runner := exec.Command(standin.Program(t), "quiet")
	runner.Env = append(os.Environ(), standin.Env("", standin.Rule{Any: true, Hold: true})...)
	runner.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = runner.Wait(); close(exited) }()
	t.Cleanup(func() { _ = runner.Process.Kill(); <-exited })
	entries, err := proc.Ancestry(runner.Process.Pid, 1)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the stand-in runner's start cannot be read: %v", err)
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	live := lock.Info{PID: runner.Process.Pid, OwnerPID: runner.Process.Pid, Start: entries[0].Start, Hostname: hostname}
	gone := live
	gone.Start = gone.Start.Add(-time.Hour)
	start := func(args []string, runner lock.Info, at time.Time) ceojob.Job {
		job, _, err := ceojob.Start(h.State, ceojob.Job{Args: args, LimitSeconds: 60}, at, func(ceojob.Job) (lock.Info, error) { return runner, nil })
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	lost := start([]string{"memory", "sync"}, gone, time.Now())
	overdue := start([]string{"pr", "train", "code-goblins"}, live, time.Now().Add(-time.Hour))

	// Act
	s, err := Start(context.Background(), h, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Assert
	select {
	case <-exited:
	case <-time.After(time.Minute):
		t.Fatal("the overdue job's runner still runs a minute after the supervisor started")
	}
	shown := map[string]ceojob.Job{}
	for deadline := time.Now().Add(time.Minute); shown[lost.ID].State != ceojob.Ended || shown[overdue.ID].State != ceojob.Ended; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the board shows %+v a minute after the supervisor started, want both jobs ended", shown)
		}
		snapshot, err := s.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		for _, job := range snapshot.CEOJobs {
			shown[job.ID] = job
		}
	}
	if shown[lost.ID].Exit != ceojob.ExitLost || shown[overdue.ID].Exit != ceojob.ExitPastLimit {
		t.Fatalf("the board shows the lost job with exit %d and the overdue one with exit %d, want %d and %d", shown[lost.ID].Exit, shown[overdue.ID].Exit, ceojob.ExitLost, ceojob.ExitPastLimit)
	}
}

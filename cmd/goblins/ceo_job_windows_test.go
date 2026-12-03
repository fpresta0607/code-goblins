package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/ceojob"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/standin"
)

const (
	// ceoJobTestRunner runs this binary as goblins, as a CEO job's runner is
	// started, in the test home ceoJobTestHomeVariable names, with the job's
	// command the program ceoJobTestCommandVariable names.
	ceoJobTestRunner          = "ceo-job-test-runner"
	ceoJobTestHomeVariable    = "GOBLINS_CEO_JOB_TEST_HOME"
	ceoJobTestCommandVariable = "GOBLINS_CEO_JOB_TEST_COMMAND"
)

// runCEOJobTestRunner is goblins with args in the test home
// ceoJobTestHomeVariable names, whose jobs' commands are the program
// ceoJobTestCommandVariable names.
func runCEOJobTestRunner(args []string) int {
	root := os.Getenv(ceoJobTestHomeVariable)
	runtime := testCommandRuntimeForHome(home.Home{Root: root, State: filepath.Join(root, "state"), Data: filepath.Join(root, "data")})
	runtime.jobSelf = []string{os.Getenv(ceoJobTestCommandVariable)}
	return runWithRuntime(args, os.Stdout, os.Stderr, runtime)
}

// The CEO's long command, started by goblins' own runtime, returns within
// two seconds, while its runner, a hidden process of its own, runs the
// command, records how it ended, tells the CEO with one wake and keeps the
// command's output in the job's log.
func TestTheCEOsLongCommandStartsItsRunnerAndHearsHowItEnded(t *testing.T) {
	// Arrange
	h := testHome(t)
	inTheCEOsTerminal(t)
	t.Setenv(ceoJobTestHomeVariable, h.Root)
	t.Setenv(ceoJobTestCommandVariable, standin.Program(t))
	for _, entry := range standin.Env("", standin.Rule{Any: true, Stdout: "train T landed #1 and #2\n", Exit: 3}) {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
	runtime := defaultCommandRuntime()
	runtime.resolveHome = func() (home.Home, error) { return h, nil }
	runtime.jobSelf = []string{os.Args[0], ceoJobTestRunner}
	var stdout, stderr bytes.Buffer

	// Act
	started := time.Now()
	exit := runWithRuntime([]string{"pr", "train", "code-goblins"}, &stdout, &stderr, runtime)
	took := time.Since(started)

	// Assert
	jobs, err := ceojob.List(h.State)
	// stall-accepted: it times the call against the two seconds the CEO's commands return in (#3216), and the waits it rules out, such as the gate daemon's 30 s start reply, a 30 s bound would let pass.
	if exit != 0 || took >= 2*time.Second || err != nil || len(jobs) != 1 {
		t.Fatalf("goblins pr train exited %d after %s and left jobs %+v (%v); want 0 within 2s and one job; stderr: %s", exit, took, jobs, err, stderr.String())
	}
	id := jobs[0].ID
	t.Cleanup(func() {
		if job, err := ceojob.Read(h.State, id); err == nil && job.Runner.VerifiedAlive() {
			_ = proc.TerminateVerified(job.Runner.PID, job.Runner.Start, func([]string) error { return nil })
		}
	})
	if runner := jobs[0].Runner; runner.PID == 0 || runner.PID == os.Getpid() || runner.Start.IsZero() {
		t.Fatalf("the job names runner %+v, want the process its start launched", runner)
	}
	var ended ceojob.Job
	eventually(t, "the job's runner records how its command ended", func() bool {
		ended, err = ceojob.Read(h.State, id)
		return err == nil && ended.State == ceojob.Ended
	})
	if ended.Exit != 3 || !strings.Contains(ended.Outcome, "train T landed #1 and #2") {
		t.Fatalf("the job ended as %+v, want its command's exit 3 and last words", ended)
	}
	if wakes := jobWakesOf(t, h); len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "ended with exit 3") {
		t.Fatalf("the job's end woke the CEO with %+v, want one job wake with its exit", wakes)
	}
	if log, err := os.ReadFile(ceojob.LogPath(h.State, id)); err != nil || !strings.Contains(string(log), "train T landed #1 and #2") {
		t.Fatalf("the job's log holds %q (%v), want its command's output", log, err)
	}
}

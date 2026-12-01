package verify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/standin"
)

// On 2026-11-12 a run that sat at a wait with no end held the line for 31
// minutes while eight runs waited (#2409). An idle holder is ended within its
// hold's Idle, and the next run takes its turn.
func TestAnIdleHolderGivesTheLineToTheNextRun(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())
	root := t.TempDir()
	standin.RemoveAtCleanup(t, root)
	program := filepath.Join(root, "idle.exe")
	standin.Put(t, program)
	holder := Executor{
		Admission:       admission(t),
		Monitor:         Monitor{Poll: 10 * time.Millisecond, Headroom: plentyOfMemory, Hold: Hold{Work: time.Second, Idle: 2 * time.Second}},
		IsConsoleShared: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	type ended struct {
		path string
		err  error
	}
	held := make(chan ended, 1)
	go func() {
		_, path, err := holder.RunWithin(ctx, execx.Request{Dir: root, Name: program, Env: append(os.Environ(), standin.Env("", standin.Rule{Any: true, Hold: true})...)}, 0)
		held <- ended{path, err}
	}()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if holders, _, err := Line(holder.Admission.Dir); err == nil && len(holders) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the idle run never took its turn")
		}
	}
	next := admission(t)
	next.Dir = holder.Admission.Dir
	next.Who = "the next run"
	next.LineLimit = 40 * time.Second

	// Act
	turn, err := next.Wait(ctx)

	// Assert
	if err != nil {
		t.Fatalf("the next run took no turn behind the idle holder: %v", err)
	}
	if err := turn.Release(); err != nil {
		t.Fatal(err)
	}
	end := <-held
	if !errors.Is(end.err, ErrIdle) {
		t.Fatalf("the idle holder ended with %v; want ErrIdle", end.err)
	}
	if record := readExecution(t, end.path); !record.Measurement.CleanupConfirmed || record.Status == "passed" {
		t.Fatalf("receipt = %+v; want a failed run with everything it started ended", record)
	}
}

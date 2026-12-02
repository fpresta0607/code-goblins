package verify

import (
	"context"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/awake"
	"github.com/fpresta0607/code-goblins/internal/awake/awaketest"
	"github.com/fpresta0607/code-goblins/internal/execx"
)

// pausedTree is a job that does no work, says the pause may fall at its
// first reading, and whose processes have all ended once ends is done.
type pausedTree struct {
	measuredTree
	ends    *awake.Context
	endsNow context.CancelFunc
}

func (tree *pausedTree) Usage() (execx.TreeUsage, error) {
	if tree.ends == nil {
		tree.ends, tree.endsNow = awake.WithTimeout(context.Background(), 300*time.Millisecond)
		awaketest.Ready()
	}
	if tree.ends.Err() != nil {
		tree.usage.ActiveProcesses = 0
	}
	return tree.usage, nil
}

// A machine that sleeps stops the run that holds the turn with it, so the
// hold takes none of the sleep for the run being idle (#2409).
func TestAPauseOfTheWholeMachineIsNoIdleTimeOfTheRun(t *testing.T) {
	if !awaketest.IsPausedProcess() {
		awaketest.Across(t)
		return
	}
	// Arrange: an idle limit under the pause's length, and a run that ends
	// 300 ms of running time after the pause may fall.
	tree := &pausedTree{measuredTree: measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1, TotalProcesses: 1}}}
	monitor := Monitor{Poll: 10 * time.Millisecond, Headroom: plentyOfMemory, Hold: Hold{Work: time.Second, Idle: 2 * time.Second}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	defer func() {
		if tree.endsNow != nil {
			tree.endsNow()
		}
	}()

	// Act
	result, err := monitor.Watch(ctx, tree)

	// Assert
	if err != nil || result.State != Completed {
		t.Fatalf("result = %+v, %v across a pause of %s; want the run's own result, since the machine ran only 300 ms of its idle limit of 2s", result, err, awaketest.Length)
	}
}

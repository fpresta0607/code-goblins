package supervisor

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/train"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const heldResumePull = "https://github.com/o/r/pull/42"

// writeLandedRiderTrain writes a merge train that landed pull as its one rider, the way
// a train that finished leaves its record.
func writeLandedRiderTrain(t *testing.T, h home.Home, pull string) {
	t.Helper()
	landed := train.Train{
		Schema: train.Schema, ID: "r-20261127-122858", Repository: "o/r", Base: "main", Branch: train.BranchPrefix + "20261127-122858",
		PR: "https://github.com/o/r/pull/900", State: train.StateLanded, Runs: 1,
		Cars: []train.Car{{Number: 42, URL: pull, State: train.CarLanded}},
	}
	data, err := json.Marshal(landed)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(train.Dir(h.State), landed.ID+".json"), string(data))
}

// heldResumeWakes is the wakes the CEO has not read that tell of a resume the
// scheduler held back.
func heldResumeWakes(t *testing.T, stateDir string) []wake.Record {
	t.Helper()
	pending, err := wake.Pending(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var held []wake.Record
	for _, record := range pending {
		if strings.HasPrefix(record.Once, "resume-held/") {
			held = append(held, record)
		}
	}
	return held
}

// A goblin paused until a pull request merges resumes at the reading that
// finds it merged, whether it merged by itself or as the rider of a merge
// train, because GitHub says MERGED for both (#2926).
func TestAGoblinPausedOnATrainRidersPullRequestResumesOnceItMerged(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	now := time.Now().UTC()
	pausedGoblin(t, h, "rider-task", "dependency", "pr:"+heldResumePull, now.Add(-time.Hour))
	writeLandedRiderTrain(t, h, heldResumePull)
	handler.Service.Options.PullRequestState = func(_ context.Context, url string) (PullRequestInfo, error) {
		if url != heldResumePull {
			t.Fatalf("read unrelated PR %s", url)
		}
		return PullRequestInfo{State: "MERGED"}, nil
	}

	// Act
	err := handler.Service.checkFleet(t.Context(), now)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	calls := awaitDispatch(t, handler.Service, spawner, 1)
	if calls[0][0] != "resume" || calls[0][1] != "rider-task" {
		t.Fatalf("dispatches=%v", calls)
	}
}

// The same holds for a goblin whose pause a prepared wait holds.
func TestAPreparedGoblinWaitingOnATrainRidersPullRequestResumesOnceItMerged(t *testing.T) {
	// Arrange
	fixture := preparedPackage(t)
	fixture.record.Condition.Until = "pr:" + heldResumePull
	fixture.save(t)
	if err := state.AppendStatus(fixture.home.State, fixture.meta.ID, fixture.record.Report()); err != nil {
		t.Fatal(err)
	}
	fixture.service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) { return PullRequestInfo{State: "OPEN"}, nil }
	fixture.reconcile(t)
	writeLandedRiderTrain(t, fixture.home, heldResumePull)
	fixture.service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) { return PullRequestInfo{State: "MERGED"}, nil }

	// Act
	_, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, "")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	calls := awaitDispatch(t, fixture.service, fixture.spawner, 2)
	if calls[1][0] != "resume" || calls[1][1] != fixture.meta.ID {
		t.Fatalf("dispatches=%v", calls)
	}
}

// A paused goblin whose pull request merged but whose resume the scheduler
// holds back is named to the CEO once, after the hold has lasted
// heldResumeWakeAfter, and never again for that pause (#2926).
func TestAResumeTheSchedulerHoldsBackIsNamedOnceInAWake(t *testing.T) {
	for _, test := range []struct {
		name   string
		hold   func(t *testing.T, handler *HTTP, h home.Home, now time.Time)
		reason string
	}{
		{
			name: "heavy line",
			hold: func(_ *testing.T, handler *HTTP, _ home.Home, _ time.Time) {
				handler.Service.Options.Dispatch.HeavyLine = func(Memory) (LineRoom, error) {
					return LineRoom{Hold: "6.0 GB of memory and commit is free"}, nil
				}
			},
			reason: "keeping the test slots open",
		},
		{
			name: "allowance at its floor",
			hold: func(t *testing.T, handler *HTTP, h home.Home, now time.Time) {
				meta, err := state.ReadTaskMeta(h.State, "rider-task")
				if err != nil {
					t.Fatal(err)
				}
				meta.Harness = "claude"
				if err := state.WriteTaskMeta(h.State, meta); err != nil {
					t.Fatal(err)
				}
				reset := now.Add(24 * time.Hour)
				handler.Service.Options.Quota = func(context.Context) (quota.Report, string) {
					return quota.Report{Providers: map[string]quota.Provider{"claude": {Known: true, Windows: []quota.Window{{ID: "week", Kind: "weekly", PercentUsed: 97, ResetsAt: reset}}, Scopes: map[string]quota.Scope{"all_models": {Name: "all_models", Known: true, PercentRemaining: 3, ResetsAt: reset, BoundedBy: []string{"week"}}}}}}, ""
				}
			},
			reason: "its claude allowance is at its floor",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 8*gigabyte, spawner)
			now := time.Now().UTC()
			pausedGoblin(t, h, "rider-task", "dependency", "pr:"+heldResumePull, now.Add(-time.Hour))
			writeLandedRiderTrain(t, h, heldResumePull)
			handler.Service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) {
				return PullRequestInfo{State: "MERGED"}, nil
			}
			test.hold(t, handler, h, now)

			// Act
			readings := []time.Time{now, now.Add(heldResumeWakeAfter), now.Add(heldResumeWakeAfter + time.Hour)}
			var counts []int
			for _, at := range readings {
				if err := handler.Service.checkFleet(t.Context(), at); err != nil {
					t.Fatal(err)
				}
				counts = append(counts, len(heldResumeWakes(t, h.State)))
			}

			// Assert
			if calls := spawner.recorded(); len(calls) != 0 {
				t.Fatalf("held goblin resumed: %v", calls)
			}
			if want := []int{0, 1, 1}; !slices.Equal(counts, want) {
				t.Fatalf("held resume wakes after each reading = %v, want %v", counts, want)
			}
			named := heldResumeWakes(t, h.State)[0]
			for _, want := range []string{"rider-task", "pr:" + heldResumePull, "5 minutes", test.reason, "goblins resume rider-task"} {
				if !strings.Contains(named.Detail, want) {
					t.Errorf("wake %q does not say %q", named.Detail, want)
				}
			}
			if named.Kind != "idle" {
				t.Errorf("wake kind = %q, want idle", named.Kind)
			}
		})
	}
}

// A prepared wait held back by the heavy line is named the same way.
func TestAPreparedResumeTheSchedulerHoldsBackIsNamedOnceInAWake(t *testing.T) {
	// Arrange
	fixture := preparedPackage(t)
	fixture.record.Condition.Until = "pr:" + heldResumePull
	fixture.save(t)
	if err := state.AppendStatus(fixture.home.State, fixture.meta.ID, fixture.record.Report()); err != nil {
		t.Fatal(err)
	}
	fixture.service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) { return PullRequestInfo{State: "OPEN"}, nil }
	fixture.reconcile(t)
	fixture.service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) { return PullRequestInfo{State: "MERGED"}, nil }
	watched := &fleetWakes{}
	memory := Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}
	dispatchedBefore := len(fixture.spawner.recorded())

	// Act
	var counts []int
	for _, at := range []time.Time{fixture.now, fixture.now.Add(heldResumeWakeAfter), fixture.now.Add(2 * heldResumeWakeAfter)} {
		if _, err := fixture.service.schedule(t.Context(), at, watched, memory, Room{Floor: 4 * gigabyte}, "test slot held"); err != nil {
			t.Fatal(err)
		}
		counts = append(counts, len(heldResumeWakes(t, fixture.home.State)))
	}

	// Assert
	if calls := fixture.spawner.recorded(); len(calls) != dispatchedBefore {
		t.Fatalf("held goblin resumed: %v", calls)
	}
	if want := []int{0, 1, 1}; !slices.Equal(counts, want) {
		t.Fatalf("held resume wakes after each reading = %v, want %v", counts, want)
	}
}

// A hold that ends before heldResumeWakeAfter, as another goblin's resume in
// flight does, wakes nobody, and what the scheduler remembered of it is gone.
func TestAResumeHeldBackBrieflyRaisesNoWake(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	now := time.Now().UTC()
	pausedGoblin(t, h, "rider-task", "dependency", "pr:"+heldResumePull, now.Add(-time.Hour))
	handler.Service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) {
		return PullRequestInfo{State: "MERGED"}, nil
	}
	hold := "6.0 GB of memory and commit is free"
	handler.Service.Options.Dispatch.HeavyLine = func(Memory) (LineRoom, error) { return LineRoom{Hold: hold}, nil }

	// Act
	if err := handler.Service.checkFleet(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	remembered, err := readFleetWakes(h.State)
	if err != nil {
		t.Fatal(err)
	}
	hold = ""
	if err := handler.Service.checkFleet(t.Context(), now.Add(heldResumeWakeAfter-time.Second)); err != nil {
		t.Fatal(err)
	}
	cleared, err := readFleetWakes(h.State)
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	calls := awaitDispatch(t, handler.Service, spawner, 1)
	if calls[0][0] != "resume" || calls[0][1] != "rider-task" {
		t.Fatalf("dispatches=%v", calls)
	}
	if len(remembered.HeldResumes) != 1 || len(cleared.HeldResumes) != 0 {
		t.Fatalf("remembered holds = %v then %v, want one and then none", remembered.HeldResumes, cleared.HeldResumes)
	}
	if wakes := heldResumeWakes(t, h.State); len(wakes) != 0 {
		t.Fatalf("wakes for a brief hold: %v", wakes)
	}
}

// A reading that schedules nothing, such as one under the memory floor,
// forgets every hold, so a brief hold after it is not taken for one that
// lasted since before it.
func TestAHoldIsTimedFromTheFirstReadingThatSchedulesAfterOneThatDoesNot(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	now := time.Now().UTC()
	pausedGoblin(t, h, "rider-task", "dependency", "pr:"+heldResumePull, now.Add(-time.Hour))
	handler.Service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) {
		return PullRequestInfo{State: "MERGED"}, nil
	}
	handler.Service.Options.Dispatch.HeavyLine = func(Memory) (LineRoom, error) {
		return LineRoom{Hold: "6.0 GB of memory and commit is free"}, nil
	}
	handler.Service.Options.Dispatch.Memory = (&memoryReadings{readings: [][2]float64{{8, 8}, {1, 1}, {8, 8}}}).read

	// Act
	for _, at := range []time.Time{now, now.Add(20 * time.Minute), now.Add(21 * time.Minute)} {
		if err := handler.Service.checkFleet(t.Context(), at); err != nil {
			t.Fatal(err)
		}
	}

	// Assert
	if wakes := heldResumeWakes(t, h.State); len(wakes) != 0 {
		t.Fatalf("wakes for a hold one reading old: %v", wakes)
	}
	remembered, err := readFleetWakes(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if since := remembered.HeldResumes["rider-task/pause-rider-task"].Since; !since.Equal(now.Add(21 * time.Minute)) {
		t.Fatalf("hold remembered since %v, want the last reading %v", since, now.Add(21*time.Minute))
	}
}

// A goblin ready to resume though its own pause has not cleared, a helper
// whose parent runs or a goblin moving off the harness whose allowance paused
// it, is named with why it is ready, never as a pause that cleared.
func TestAHeldResumeWhosePauseHasNotClearedSaysWhyItIsReady(t *testing.T) {
	for _, test := range []struct {
		name, id string
		arrange  func(t *testing.T, handler *HTTP, h home.Home, at time.Time)
		ready    string
	}{
		{
			name: "helper whose parent runs",
			id:   "fam-h1",
			arrange: func(t *testing.T, handler *HTTP, h home.Home, at time.Time) {
				parent := pausedGoblin(t, h, "fam", "overlord", "", at)
				if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: parent.ID, Generation: parent.SpawnGen, Operation: "resume-fam", Action: "resume", Phase: "running", Started: at, Updated: at}); err != nil {
					t.Fatal(err)
				}
				helper := state.TaskMeta{ID: "fam-h1", Parent: parent.ID, SpawnGen: "generation-fam-h1", Backend: "native", Project: h.Root, Worktree: filepath.Join(h.Root, ".worktrees", "gb-fam-h1")}
				if err := state.WriteTaskMeta(h.State, helper); err != nil {
					t.Fatal(err)
				}
				condition, err := state.NewPauseCondition("dependency", "pr:"+heldResumePull, at)
				if err != nil {
					t.Fatal(err)
				}
				if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: helper.ID, Generation: helper.SpawnGen, Operation: state.HelperOperation("pause-fam", helper.ID), Action: "pause", Phase: "paused", Started: at, Updated: at, Pause: &condition, Reason: "dependency"}); err != nil {
					t.Fatal(err)
				}
				handler.Service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) {
					return PullRequestInfo{State: "OPEN"}, nil
				}
			},
			ready: "it resumes with its parent fam",
		},
		{
			name: "goblin moving off its allowance harness",
			id:   "chosen-task",
			arrange: func(t *testing.T, handler *HTTP, h home.Home, at time.Time) {
				meta := pausedGoblin(t, h, "chosen-task", "allowance", "2999-01-01T00:00:00Z", at)
				meta.Harness, meta.Model = "claude", "claude-model"
				if err := state.WriteTaskMeta(h.State, meta); err != nil {
					t.Fatal(err)
				}
				if err := state.WriteEngineChoice(h.State, state.EngineChoice{ID: meta.ID, Generation: meta.SpawnGen, Harness: "codex", Model: "codex-model", Effort: "high", When: "resume", Requested: at}); err != nil {
					t.Fatal(err)
				}
				handler.Service.Options.Quota = func(context.Context) (quota.Report, string) { return quota.Report{}, "" }
			},
			ready: "it resumes on codex, away from the claude allowance it paused on",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 8*gigabyte, spawner)
			now := time.Now().UTC().Truncate(time.Second)
			test.arrange(t, handler, h, now.Add(-time.Hour))
			handler.Service.Options.Dispatch.HeavyLine = func(Memory) (LineRoom, error) {
				return LineRoom{Hold: "6.0 GB of memory and commit is free"}, nil
			}

			// Act
			for _, at := range []time.Time{now, now.Add(heldResumeWakeAfter)} {
				if err := handler.Service.checkFleet(t.Context(), at); err != nil {
					t.Fatal(err)
				}
			}

			// Assert
			wakes := heldResumeWakes(t, h.State)
			if len(wakes) != 1 || wakes[0].Key != test.id {
				t.Fatalf("held resume wakes = %v, want one for %s", wakes, test.id)
			}
			if !strings.Contains(wakes[0].Detail, test.ready) || strings.Contains(wakes[0].Detail, "has cleared") {
				t.Errorf("wake %q does not say %q, or says a pause cleared", wakes[0].Detail, test.ready)
			}
		})
	}
}

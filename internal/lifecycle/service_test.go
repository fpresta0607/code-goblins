package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/crewstate"
	"github.com/fpresta0607/code-goblins/internal/state"
)

func lifecycleFixture(t *testing.T) (Service, state.TaskMeta) {
	t.Helper()
	directory := t.TempDir()
	meta := state.TaskMeta{ID: "task", SpawnGen: "generation-1", Backend: "native", Worktree: filepath.Join(directory, "worktree"), TaskTmp: filepath.Join(directory, "scratch")}
	if err := os.MkdirAll(meta.TaskTmp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(directory, meta); err != nil {
		t.Fatal(err)
	}
	return Service{StateDir: directory, PrepareWait: 10 * time.Millisecond, PauseWait: 10 * time.Millisecond, Operations: Operations{
		Prepare: func(context.Context, state.TaskMeta, string) error { return nil },
		Stop: func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
			return []string{"fixture process"}, nil
		},
		Resume: func(context.Context, state.TaskMeta, *state.Lifecycle) error { return nil },
		Archive: func(context.Context, state.TaskMeta, *state.Lifecycle) (Preservation, error) {
			return Preservation{Kept: []string{"worktree"}}, nil
		},
		Notify: func(state.Lifecycle) error { return nil },
	}}, meta
}

// On 2026-10-07 each goblin the CEO retired woke it again with the pause it
// had just typed, sixteen times as "paused: Requested by the operator", and
// five more as the goblin failing when a teardown ran out of time. Whoever
// typed a request reads its outcome from the command, so finishing it wakes
// nobody, a retry included; an operation the board or the scheduler started
// still tells the CEO how it ended.
func TestOnlyAnOperationNobodyWatchesSendsItsOutcome(t *testing.T) {
	for _, test := range []struct {
		name        string
		isWatched   bool
		hasStopFail bool
		wantNotices int
	}{
		{"a pause the CEO typed", true, false, 0},
		{"a pause the CEO typed whose teardown ran out of time", true, true, 0},
		{"a pause the board asked for", false, false, 1},
		{"a pause the board asked for whose teardown ran out of time", false, true, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			notices := 0
			service.Operations.Notify = func(state.Lifecycle) error {
				notices++
				return nil
			}
			if test.hasStopFail {
				service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
					return nil, context.DeadlineExceeded
				}
			}
			request := Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord", IsWatched: test.isWatched}

			// Act
			record, _ := service.Run(context.Background(), request)
			_, _ = service.Run(context.Background(), request)

			// Assert
			if notices != test.wantNotices || !record.NoticeSent {
				t.Fatalf("notices = %d (record %+v), want %d and the notice settled", notices, record, test.wantNotices)
			}
		})
	}
}

// Shirley's pause on 2026-10-08 failed, though her session was gone, and her
// card stayed in progress (the Overlord: "shirley was paused but position on
// board did not move to pause window section"). A pause whose goblin's
// terminal no longer runs took effect, whatever the rest of its stop met, and
// one whose terminal still runs did not.
func TestAPauseWhoseTerminalNoLongerRunsIsPausedWhateverItsStopMet(t *testing.T) {
	for _, isRunning := range []bool{false, true} {
		name := "terminal gone"
		if isRunning {
			name = "terminal still runs"
		}
		t.Run(name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
				return nil, errors.New("task host ended before identifying its resources")
			}
			service.Operations.IsRunning = func(context.Context, state.TaskMeta) (bool, error) { return isRunning, nil }

			// Act
			record, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "memory", Session: "session-1"})

			// Assert
			if isRunning {
				if err == nil || record.Phase != "failed" {
					t.Fatalf("pause = %+v, %v, want it failed while the goblin runs", record, err)
				}
				return
			}
			if err != nil || record.Phase != "paused" || record.Session != "session-1" || !slices.ContainsFunc(record.Problems, func(problem string) bool { return strings.Contains(problem, "task host ended") }) {
				t.Fatalf("pause = %+v, %v, want it paused with what its stop met named", record, err)
			}
		})
	}
}

// On 2026-10-08 a memory pause typed its instruction into Shirley's pane
// while a 600-second command held her turn. She took it four minutes later,
// pushed, wrote her handoff and sat idle "still paused", but the pause had
// failed and her session ran on until the CEO told her. A pause that fails
// while its goblin runs takes its instruction back, and one that took effect
// leaves the goblin stopped.
func TestAFailedPauseTellsItsRunningGoblinItIsNotPaused(t *testing.T) {
	for _, isRunning := range []bool{true, false} {
		name := "terminal still runs"
		if !isRunning {
			name = "terminal gone"
		}
		t.Run(name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
				return nil, context.DeadlineExceeded
			}
			service.Operations.IsRunning = func(context.Context, state.TaskMeta) (bool, error) { return isRunning, nil }
			var told []string
			service.Operations.Withdraw = func(_ context.Context, goblin state.TaskMeta) error {
				told = append(told, goblin.ID)
				return nil
			}

			// Act
			record, _ := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "memory-pause-1", Action: "pause", Reason: "memory"})

			// Assert
			if isRunning {
				if record.Phase != "failed" || !slices.Equal(told, []string{meta.ID}) {
					t.Fatalf("pause = %s, told %v, want it failed and its goblin told once", record.Phase, told)
				}
				if !slices.ContainsFunc(record.Problems, func(problem string) bool { return strings.Contains(problem, "told the goblin it is not paused") }) {
					t.Fatalf("problems = %q, want the CEO told the goblin carries on", record.Problems)
				}
				return
			}
			if record.Phase != "paused" || len(told) != 0 {
				t.Fatalf("pause = %s, told %v, want it paused and its goblin told nothing", record.Phase, told)
			}
		})
	}
}

// A goblin that could not be told the pause failed is named, so the CEO
// tells it.
func TestAFailedPauseNamesAGoblinItCouldNotTell(t *testing.T) {
	// Arrange
	service, meta := lifecycleFixture(t)
	service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
		return nil, context.DeadlineExceeded
	}
	service.Operations.IsRunning = func(context.Context, state.TaskMeta) (bool, error) { return true, nil }
	service.Operations.Withdraw = func(context.Context, state.TaskMeta) error { return errors.New("pane did not answer") }

	// Act
	record, _ := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "memory-pause-1", Action: "pause", Reason: "memory"})

	// Assert
	if record.Phase != "failed" || !slices.ContainsFunc(record.Problems, func(problem string) bool {
		return strings.Contains(problem, "could not tell the goblin it is not paused") && strings.Contains(problem, "pane did not answer")
	}) {
		t.Fatalf("pause = %+v, want the goblin it could not tell named", record)
	}
}

// A pause that failed while its goblin ran, whose goblin has gone since,
// resumes: its card shows it paused.
func TestAFailedPauseWhoseTerminalEndedSinceResumes(t *testing.T) {
	// Arrange
	service, meta := lifecycleFixture(t)
	if err := state.WriteLifecycle(service.StateDir, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: "pause-1", Action: "pause", Phase: "failed", NoticeSent: true}); err != nil {
		t.Fatal(err)
	}
	resumed := 0
	service.Operations.Resume = func(context.Context, state.TaskMeta, *state.Lifecycle) error { resumed++; return nil }
	service.Operations.IsRunning = func(context.Context, state.TaskMeta) (bool, error) { return false, nil }

	// Act
	record, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-1", Action: "resume"})

	// Assert
	if err != nil || record.Phase != "running" || resumed != 1 {
		t.Fatalf("resume = %+v, %v, resumed %d times, want it resumed once", record, err, resumed)
	}
}

// A paused goblin paused again takes the new condition, so what resumes it
// can be changed: goblins pause on a paused task used to answer paused and keep
// the old record, so a goblin paused for memory went on waiting for memory.
// What its first pause stopped and kept stays as it was, and nothing is
// stopped again.
func TestAPausedTaskPausedAgainTakesTheNewCondition(t *testing.T) {
	// Arrange
	service, meta := lifecycleFixture(t)
	stops := 0
	service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
		stops++
		return []string{"fixture process"}, nil
	}
	first, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "memory-pause-1", Action: "pause", Reason: "memory"})
	if err != nil || first.Phase != "paused" {
		t.Fatalf("first pause = %+v, %v", first, err)
	}

	// Act
	again, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-2", Action: "pause", Reason: "dependency", Until: "task:other"})
	recorded, readErr := state.ReadLifecycle(service.StateDir, meta.ID)

	// Assert
	if err != nil || readErr != nil {
		t.Fatalf("pause again = %v, read = %v", err, readErr)
	}
	for _, record := range []state.Lifecycle{again, recorded} {
		if record.Phase != "paused" || record.Operation != "pause-2" || record.Pause == nil || record.Pause.Reason != "dependency" || record.Pause.Until != "task:other" {
			t.Fatalf("record = %+v, want it paused until task other delivers", record)
		}
		if !slices.Equal(record.Stopped, first.Stopped) || !slices.Equal(record.Kept, first.Kept) || record.Handoff != first.Handoff {
			t.Fatalf("record = %+v, want what the first pause stopped and kept kept", record)
		}
	}
	if stops != 1 {
		t.Fatalf("stopped %d times, want the goblin stopped once", stops)
	}
}

// A busy goblin misses its stopping point, and on a machine short of memory
// the sweep for its processes then ran out of time too, so the pause failed
// and nothing paused (cg-proc-partial-read and cg-project-services,
// 2026-10-08). Once its terminal has ended the goblin is stopped, so the
// pause takes effect: paused, with the unfinished sweep named, and its
// session kept for its resume.
func TestAPauseTakesEffectOnceTheTerminalEndsWhateverTheSweepMeets(t *testing.T) {
	// Arrange
	service, meta := lifecycleFixture(t)
	service.Operations.Prepare = func(ctx context.Context, _ state.TaskMeta, _ string) error {
		<-ctx.Done()
		return ctx.Err()
	}
	service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
		return []string{"claude.exe pid 42"}, UnfinishedStop{Err: context.DeadlineExceeded}
	}

	// Act
	record, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "memory-pause-1", Action: "pause", Reason: "memory", Session: "session-1"})

	// Assert
	if err != nil || record.Phase != "paused" || record.Session != "session-1" || !slices.Equal(record.Stopped, []string{"claude.exe pid 42"}) {
		t.Fatalf("pause = %+v, %v, want it paused with its session kept", record, err)
	}
	if !slices.ContainsFunc(record.Problems, func(problem string) bool { return strings.Contains(problem, "did not finish") }) {
		t.Fatalf("problems = %q, want the unfinished sweep named", record.Problems)
	}
}

// A stop still fails while the sweep is unfinished: it removes the
// worktree, which a process left in it would hold.
func TestAStopFailsWhileTheSweepIsUnfinished(t *testing.T) {
	// Arrange
	service, meta := lifecycleFixture(t)
	service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
		return nil, UnfinishedStop{Err: context.DeadlineExceeded}
	}

	// Act
	record, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "stop-1", Action: "stop", Reason: "overlord"})

	// Assert
	if err == nil || record.Phase != "failed" {
		t.Fatalf("stop = %+v, %v, want it failed", record, err)
	}
}

func TestPauseReleasesResourcesAfterTheStoppingPointDeadline(t *testing.T) {
	service, meta := lifecycleFixture(t)
	var phases []string
	var waitingAt, stoppedAt time.Time
	service.Operations.Prepare = func(ctx context.Context, _ state.TaskMeta, _ string) error {
		waitingAt = time.Now()
		<-ctx.Done()
		return ctx.Err()
	}
	service.Operations.Stop = func(_ context.Context, _ state.TaskMeta, _ *state.Lifecycle) ([]string, error) {
		stoppedAt = time.Now()
		record, err := state.ReadLifecycle(service.StateDir, meta.ID)
		if err != nil {
			return nil, err
		}
		phases = append(phases, record.Phase)
		return []string{"server pid 42", "browser pid 43"}, nil
	}
	record, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"})
	if err != nil {
		t.Fatal(err)
	}
	if stoppedAt.Sub(waitingAt) > 30*time.Second || record.Phase != "paused" || record.HandoffSaved || len(record.Stopped) != 2 || len(record.Problems) == 0 {
		t.Fatalf("pause did not finish honestly within its bound: %+v", record)
	}
	if !reflect.DeepEqual(phases, []string{"pausing"}) {
		t.Fatalf("state before stop = %v", phases)
	}
	if _, err := state.ReadTaskMeta(service.StateDir, meta.ID); err != nil {
		t.Fatalf("paused task was archived: %v", err)
	}
}

func TestPauseRecordsAHandoffAndAnIdempotentCompletion(t *testing.T) {
	service, meta := lifecycleFixture(t)
	service.Operations.Prepare = func(_ context.Context, _ state.TaskMeta, path string) error {
		return os.WriteFile(path, []byte("Continue the retained branch."), 0o600)
	}
	notices := 0
	service.Operations.Notify = func(state.Lifecycle) error { notices++; return nil }
	request := Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"}
	record, err := service.Run(context.Background(), request)
	if err != nil || !record.HandoffSaved {
		t.Fatalf("handoff not saved: %+v %v", record, err)
	}
	// A fresh value represents a service restarted after the request completed.
	restarted := Service{StateDir: service.StateDir, PrepareWait: service.PrepareWait, PauseWait: service.PauseWait, Operations: service.Operations}
	again, err := restarted.Run(context.Background(), request)
	if err != nil || again.Phase != "paused" || notices != 1 {
		t.Fatalf("retry = %+v, %v, notices=%d", again, err, notices)
	}
}

// A goblin that answers the pause's request with text alone writes no
// handoff (issue #1338), so the pause writes one for it before its stop ends
// what the handoff names, and never over one the goblin published.
func TestPauseWritesTheHandoffOfAGoblinThatWroteNone(t *testing.T) {
	for _, test := range []struct {
		name string
		// publish is what the goblin writes at its handoff's path, and
		// isLate says it writes it only after the pause's deadline, as the
		// pause reads where the task stands.
		publish        func(string) error
		isLate         bool
		wantHandoff    string
		isHandoffSaved bool
		wantProblem    string
	}{
		{name: "no handoff", wantHandoff: "Written for the goblin.", isHandoffSaved: true, wantProblem: "so the pause wrote one for it from the task's record"},
		{name: "its own handoff in time", publish: func(path string) error { return os.WriteFile(path, []byte("The goblin's own."), 0o600) }, wantHandoff: "The goblin's own.", isHandoffSaved: true},
		{name: "its own handoff past the deadline", publish: func(path string) error { return os.WriteFile(path, []byte("The goblin's own."), 0o600) }, isLate: true, wantHandoff: "The goblin's own.", isHandoffSaved: true},
		{name: "an empty file past the deadline", publish: func(path string) error { return os.WriteFile(path, nil, 0o600) }, isLate: true, wantHandoff: "", wantProblem: "the handoff the pause wrote for the goblin was not saved"},
		{name: "a task folder that is gone", publish: func(path string) error { return os.RemoveAll(filepath.Dir(path)) }, isLate: true, wantProblem: "the handoff the pause wrote for the goblin was not saved"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			service.Operations.Prepare = func(_ context.Context, _ state.TaskMeta, path string) error {
				if test.publish != nil && !test.isLate {
					return test.publish(path)
				}
				return nil
			}
			asked := 0
			service.Operations.Handoff = func(_ context.Context, of state.TaskMeta) []byte {
				asked++
				if of.ID != meta.ID {
					t.Errorf("handoff asked for %q, want %q", of.ID, meta.ID)
				}
				if test.isLate {
					record, err := state.ReadLifecycle(service.StateDir, meta.ID)
					if err != nil || test.publish(record.Handoff) != nil {
						t.Errorf("the goblin's late handoff was not published: %v", err)
					}
				}
				return []byte("Written for the goblin.")
			}
			var atStop string
			service.Operations.Stop = func(_ context.Context, _ state.TaskMeta, record *state.Lifecycle) ([]string, error) {
				data, _ := os.ReadFile(record.Handoff)
				atStop = string(data)
				return nil, nil
			}

			// Act
			record, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"})

			// Assert
			if err != nil || record.Phase != "paused" || record.HandoffSaved != test.isHandoffSaved {
				t.Fatalf("pause = %+v, %v, want it paused with a handoff saved %v", record, err, test.isHandoffSaved)
			}
			if atStop != test.wantHandoff {
				t.Errorf("handoff at the stop = %q, want %q", atStop, test.wantHandoff)
			}
			if wantAsked := map[bool]int{true: 0, false: 1}[test.publish != nil && !test.isLate]; asked != wantAsked {
				t.Errorf("the pause read where the task stands %d times, want %d", asked, wantAsked)
			}
			if problems := strings.Join(record.Problems, "; "); test.wantProblem == "" && problems != "" || !strings.Contains(problems, test.wantProblem) {
				t.Errorf("problems = %q, want %q", problems, test.wantProblem)
			}
		})
	}
}

func TestPauseChecksThePublishedHandoffAfterUnconfirmedDelivery(t *testing.T) {
	for _, testCase := range []struct {
		name           string
		publish        func(string) error
		isHandoffSaved bool
	}{
		{name: "published", publish: func(path string) error {
			if err := os.WriteFile(path+".partial", []byte("Continue the retained branch."), 0o600); err != nil {
				return err
			}
			return os.Rename(path+".partial", path)
		}, isHandoffSaved: true},
		{name: "empty", publish: func(path string) error { return os.WriteFile(path, nil, 0o600) }},
		{name: "partial", publish: func(path string) error { return os.WriteFile(path+".partial", []byte("Still writing."), 0o600) }},
		{name: "directory", publish: func(path string) error { return os.Mkdir(path, 0o700) }},
		{name: "absent", publish: func(string) error { return nil }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			service, meta := lifecycleFixture(t)
			retained := filepath.Join(meta.TaskTmp, "handoff.md")
			if err := os.WriteFile(retained, []byte("Earlier handoff."), 0o600); err != nil {
				t.Fatal(err)
			}
			service.Operations.Prepare = func(_ context.Context, _ state.TaskMeta, path string) error {
				if err := testCase.publish(path); err != nil {
					return err
				}
				return context.DeadlineExceeded
			}

			record, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"})

			if err != nil || record.Phase != "paused" || record.HandoffSaved != testCase.isHandoffSaved || (len(record.Problems) == 0) != testCase.isHandoffSaved {
				t.Fatalf("published handoff=%v: %+v, %v", testCase.isHandoffSaved, record, err)
			}
			if data, err := os.ReadFile(retained); err != nil || string(data) != "Earlier handoff." {
				t.Fatalf("prior handoff changed: %q, %v", data, err)
			}
		})
	}
}

func TestPauseStartsTheStoppingPointWindowAfterDelivery(t *testing.T) {
	service, meta := lifecycleFixture(t)
	service.PrepareWait = time.Minute
	service.PauseWait = 50 * time.Millisecond
	var accepted, stopped time.Time
	service.Operations.Prepare = func(ctx context.Context, _ state.TaskMeta, _ string) error {
		select {
		case <-time.After(100 * time.Millisecond): // stall-accepted: the stand-in's delivery is meant to take this long, and the minute it is given cannot race it.
			accepted = time.Now()
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
		stopped = time.Now()
		return nil, nil
	}

	record, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"})

	// stall-accepted: it times the stopping-point window, and the longer window it rules out, the 5 s default, is too short for a bound past a stall to tell apart.
	if err != nil || accepted.IsZero() || stopped.Sub(accepted) < service.PauseWait || stopped.Sub(accepted) > time.Second || record.Phase != "paused" || record.HandoffSaved || len(record.Problems) == 0 {
		t.Fatalf("stopping-point window after acceptance=%s: %+v, %v", stopped.Sub(accepted), record, err)
	}
}

func TestPublishedHandoffCancelsUnconfirmedDeliveryBeforeStopping(t *testing.T) {
	service, meta := lifecycleFixture(t)
	service.PrepareWait = time.Minute
	prepared := make(chan struct{})
	service.Operations.Prepare = func(ctx context.Context, _ state.TaskMeta, path string) error {
		defer close(prepared)
		if err := os.WriteFile(path, []byte("Continue the retained branch."), 0o600); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	isDeliveryFinished := false
	service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
		select {
		case <-prepared:
			isDeliveryFinished = true
		default:
		}
		return nil, nil
	}
	started := time.Now()

	record, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"})

	// stall-accepted: PrepareWait is a minute here, so this bound is 30 s, half the wait it rules out.
	if elapsed := time.Since(started); err != nil || !record.HandoffSaved || record.Phase != "paused" || !isDeliveryFinished || elapsed >= service.PrepareWait/2 {
		t.Fatalf("handoff did not finish delivery before stopping after %s: %+v, %v, delivery finished=%v", elapsed, record, err, isDeliveryFinished)
	}
}

func TestResumeThatTheMachineHasNoRoomForKeepsThePauseOnRefusal(t *testing.T) {
	service, meta := lifecycleFixture(t)
	if _, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"}); err != nil {
		t.Fatal(err)
	}
	resumed := false
	service.Operations.Admit = func() error { return errors.New("Only 4.9 GB of memory is free") }
	service.Operations.Resume = func(context.Context, state.TaskMeta, *state.Lifecycle) error { resumed = true; return nil }
	_, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-1", Action: "resume"})
	if err == nil || resumed {
		t.Fatal("resume ran without room")
	}
	record, err := state.ReadLifecycle(service.StateDir, meta.ID)
	if err != nil || record.Phase != "paused" {
		t.Fatalf("memory refusal lost pause: %+v %v", record, err)
	}
	service.Operations.Admit = func() error { return nil }
	record, err = service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-2", Action: "resume"})
	if err != nil || record.Phase != "running" || !resumed {
		t.Fatalf("resume = %+v %v", record, err)
	}
}

// A relaunch refused for room started nothing, so a resume that only waits
// for room leaves the goblin paused as it was, for the scheduler to resume
// before it starts anything new, and wakes nobody. On 2026-10-09 Pablo,
// paused for memory, resumed once memory cleared: the relaunch read 4.9 GB
// under the spawn lock, the resume was recorded failed, nothing tried him
// again, and three new tasks started ahead of him.
func TestAResumeThatOnlyWaitsForRoomLeavesThePauseAsItWas(t *testing.T) {
	// Arrange
	service, meta := lifecycleFixture(t)
	var notices []string
	service.Operations.Notify = func(record state.Lifecycle) error {
		notices = append(notices, record.Action+" "+record.Phase)
		return nil
	}
	if _, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "memory"}); err != nil {
		t.Fatal(err)
	}
	paused, err := state.ReadLifecycle(service.StateDir, meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	hasRoom := false
	service.Operations.Resume = func(context.Context, state.TaskMeta, *state.Lifecycle) error {
		if !hasRoom {
			return fmt.Errorf("%w: %w", state.ErrNoRoom, errors.New("Only 4.9 GB of memory is free"))
		}
		return nil
	}

	// Act
	_, refusal := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "auto-resume-1", Action: "resume", Reason: "Pause condition cleared"})
	left, readErr := state.ReadLifecycle(service.StateDir, meta.ID)
	hasRoom = true
	resumed, resumeErr := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "auto-resume-2", Action: "resume", Reason: "Pause condition cleared"})

	// Assert
	if !errors.Is(refusal, state.ErrNoRoom) {
		t.Errorf("refusal = %v, want it to say the resume waits for room", refusal)
	}
	if readErr != nil || !reflect.DeepEqual(left, paused) {
		t.Errorf("record after the refusal = %+v %v\nwant the memory pause as it was: %+v", left, readErr, paused)
	}
	if resumeErr != nil || resumed.Phase != "running" {
		t.Errorf("resume once there is room = %+v %v, want it running", resumed, resumeErr)
	}
	if want := []string{"pause paused", "resume running"}; !reflect.DeepEqual(notices, want) {
		t.Errorf("the CEO was told %v, want %v: a wait for room is nothing to act on", notices, want)
	}
	if lines, _ := state.TailStatus(service.StateDir, meta.ID, 50); slices.ContainsFunc(lines, func(line string) bool { return strings.Contains(line, "lifecycle-failed") }) {
		t.Errorf("status log = %v, want no failed resume in it", lines)
	}
}

// On 2026-10-10 goblins resume pd-whats-new was refused, rightly, for a gate
// policy older than the machine's, and the refusal took the task out of its
// pause: its record was already written as resuming, so the refusal was
// recorded as a failed resume, its card stopped reading paused, and five
// minutes later a wake said its host does not answer. A resume refused before
// its relaunch published a replacement generation started nothing, whatever
// refused it and whenever, so the task is left exactly as it was. Its status
// log says why in one line, but for a wait for room, which passes by itself.
func TestARefusedResumeLeavesTheTaskExactlyAsItWas(t *testing.T) {
	const migrate = "pipeline: the machine's gate config has moved on from the policy task task is frozen at (agent). Run goblins pipeline migrate task, then resume it"
	relaunch := func(refusal error) func(*Service, *Request) {
		return func(service *Service, _ *Request) {
			service.Operations.Resume = func(context.Context, state.TaskMeta, *state.Lifecycle) error { return refusal }
		}
	}
	tests := []struct {
		name    string
		arrange func(*Service, *Request)
		want    string
		logged  string
	}{
		{name: "its session changed since the click", arrange: func(_ *Service, request *Request) { request.Generation = "another-session" }, want: "task session changed"},
		{name: "the machine has no room for one more terminal", arrange: func(service *Service, _ *Request) {
			service.Operations.Admit = func() error { return errors.New("free disk is under its floor") }
		}, want: "free disk is under its floor"},
		{name: "its relaunch waits for room", arrange: relaunch(fmt.Errorf("%w: %w", state.ErrNoRoom, errors.New("only 4.9 GB of memory is free"))), want: "waits for room"},
		{name: "its gate policy is older than the machine's", arrange: relaunch(errors.New("validation did not restart: " + migrate)), want: migrate, logged: "lifecycle-refused: resume refused, and the task is left as it was: validation did not restart: " + migrate},
		{name: "its relaunch is refused before it starts anything", arrange: relaunch(errors.New("switch: validate harness codex: codex is not installed")), want: "codex is not installed", logged: "lifecycle-refused: resume refused, and the task is left as it was: switch: validate harness codex: codex is not installed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			var notices []string
			service.Operations.Notify = func(record state.Lifecycle) error {
				notices = append(notices, record.Action+" "+record.Phase)
				return nil
			}
			if _, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "dependency", Until: "pr:https://github.com/northwind/api/pull/7", Session: "session-1"}); err != nil {
				t.Fatal(err)
			}
			paused, err := state.ReadLifecycle(service.StateDir, meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			logged, _ := state.TailStatus(service.StateDir, meta.ID, 50)
			request := Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "auto-resume-1", Action: "resume", Reason: "Pause condition cleared"}
			test.arrange(&service, &request)

			// Act
			_, refusal := service.Run(t.Context(), request)

			// Assert
			if refusal == nil || !strings.Contains(refusal.Error(), test.want) {
				t.Errorf("refusal = %v, want it to say %q", refusal, test.want)
			}
			left, readErr := state.ReadLifecycle(service.StateDir, meta.ID)
			if readErr != nil || !reflect.DeepEqual(left, paused) {
				t.Errorf("record after the refusal = %+v %v\nwant the pause, its reason and its condition as they were: %+v", left, readErr, paused)
			}
			if !left.SuppressesMonitoring(service.StateDir) {
				t.Errorf("record after the refusal = %+v, want one no wake reads as a running task", left)
			}
			var added []string
			if lines, _ := state.TailStatus(service.StateDir, meta.ID, 50); len(lines) > len(logged) {
				for _, line := range lines[len(logged):] {
					_, event := state.SplitStatus(line)
					added = append(added, event)
					if !crewstate.IsCEOAudit(line) {
						t.Errorf("status line %q reads as the goblin's own report, want the CEO's record", line)
					}
				}
			}
			var want []string
			if test.logged != "" {
				want = []string{test.logged}
			}
			if !reflect.DeepEqual(added, want) {
				t.Errorf("status log gained %q, want %q", added, want)
			}
			if wantNotices := []string{"pause paused"}; !reflect.DeepEqual(notices, wantNotices) {
				t.Errorf("the lifecycle told the CEO %v, want %v: whoever asked reads the refusal", notices, wantNotices)
			}
		})
	}
}

// A relaunch that published its replacement generation began: its terminal
// may run, and the session the pause kept is no longer the task's. A resume
// that fails from there on is a failed resume, as it always was, and is tried
// again as one.
func TestAResumeThatFailsAfterItsRelaunchBeganIsAFailedResume(t *testing.T) {
	// Arrange
	service, meta := lifecycleFixture(t)
	if _, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"}); err != nil {
		t.Fatal(err)
	}
	service.Operations.Resume = func(_ context.Context, launched state.TaskMeta, _ *state.Lifecycle) error {
		launched.SpawnGen, launched.ResumeOperation = "generation-2", "resume-1"
		if err := state.WriteTaskMeta(service.StateDir, launched); err != nil {
			return err
		}
		return errors.New("the harness did not reach its composer")
	}

	// Act
	record, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-1", Action: "resume"})

	// Assert
	if err == nil || record.Phase != "failed" || record.Action != "resume" || record.Generation != "generation-2" || !slices.ContainsFunc(record.Problems, func(problem string) bool { return strings.Contains(problem, "did not reach its composer") }) {
		t.Fatalf("resume = %+v, %v, want a failed resume of the replacement generation that names what it met", record, err)
	}
	if lines, _ := state.TailStatus(service.StateDir, meta.ID, 50); !slices.ContainsFunc(lines, func(line string) bool { return strings.Contains(line, "lifecycle-failed") }) {
		t.Errorf("status log = %v, want the failed resume in it", lines)
	}
}

func TestLifecycleRejectsStaleGenerationBeforeStoppingAnything(t *testing.T) {
	service, meta := lifecycleFixture(t)
	stopped := false
	service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
		stopped = true
		return nil, nil
	}
	_, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: "older", Operation: "stop-1", Action: "stop"})
	if err == nil || stopped {
		t.Fatal("stale card stopped a replacement session")
	}
}

// A lifecycle record read whole that is no valid record keeps no gate run
// anything can read, so only a stop goes past it, which retires the task: it
// writes a fresh record with no saved run, so its stop finds the task's run by
// its branch, and names the record it could not read. A pause or a resume,
// which carry what the record saved, refuse with nothing stopped and the
// record as it was, and so does a stop whose read of the record failed, since
// a later read can find it whole (#2263).
func TestOnlyAStopGoesPastALifecycleRecordThatIsNoRecord(t *testing.T) {
	for _, tc := range []struct {
		name, action  string
		isReadFailure bool
	}{
		{name: "a pause", action: "pause"},
		{name: "a resume", action: "resume"},
		{name: "a stop", action: "stop"},
		{name: "a stop whose read failed", action: "stop", isReadFailure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange: a record that is no record, or one whose read fails,
			// as a folder in its place does.
			service, meta := lifecycleFixture(t)
			record := state.LifecyclePath(service.StateDir, meta.ID)
			if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.isReadFailure {
				if err := os.Mkdir(record, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(record, []byte("not a lifecycle record"), 0o600); err != nil {
				t.Fatal(err)
			}
			stoppedWith := []string{}
			service.Operations.Stop = func(_ context.Context, _ state.TaskMeta, record *state.Lifecycle) ([]string, error) {
				stoppedWith = append(stoppedWith, record.GateRun)
				return nil, nil
			}
			reason := ""
			if tc.action == "pause" {
				reason = "overlord"
			}

			// Act
			result, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: tc.action + "-1", Action: tc.action, Reason: reason})

			// Assert
			if tc.action != "stop" || tc.isReadFailure {
				if err == nil || len(stoppedWith) != 0 {
					t.Fatalf("%s = %+v, %v, stopped %d times; want it refused with nothing stopped", tc.name, result, err, len(stoppedWith))
				}
				if tc.isReadFailure {
					if info, statErr := os.Stat(record); statErr != nil || !info.IsDir() {
						t.Fatalf("the record after a refused %s: %v, want it as it was", tc.name, statErr)
					}
				} else if data, readErr := os.ReadFile(record); readErr != nil || string(data) != "not a lifecycle record" {
					t.Fatalf("the record after a refused %s = %q, %v; want it as it was", tc.name, data, readErr)
				}
				return
			}
			if err != nil || result.Phase != "stopped" || !slices.Equal(stoppedWith, []string{""}) {
				t.Fatalf("stop = %+v, %v, stopped with saved runs %q; want it stopped once with none saved", result, err, stoppedWith)
			}
			if !slices.ContainsFunc(result.Problems, func(problem string) bool { return strings.Contains(problem, "lifecycle record could not be read") }) {
				t.Errorf("the stop's problems %q do not name the record it could not read", result.Problems)
			}
			if fresh, readErr := state.ReadLifecycle(service.StateDir, meta.ID); readErr != nil || fresh.Phase != "stopped" {
				t.Errorf("the record after the stop = %+v, %v; want a fresh stopped record", fresh, readErr)
			}
		})
	}
}

func TestStopNeverArchivesWhileProcessesCouldNotBeStopped(t *testing.T) {
	service, meta := lifecycleFixture(t)
	archived := false
	service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
		return nil, errors.New("server pid 42 could not be stopped")
	}
	service.Operations.Archive = func(context.Context, state.TaskMeta, *state.Lifecycle) (Preservation, error) {
		archived = true
		return Preservation{}, nil
	}
	record, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "stop-1", Action: "stop"})
	if err == nil || archived || record.Phase != "failed" {
		t.Fatalf("stop = %+v %v, archived=%v", record, err, archived)
	}
}

// A board message kept for a paused goblin's resume rides on its record, and
// once a goblins switch replaced that session no resume of the record runs again.
// A pause or stop of the later session hands on what the record keeps before
// it writes its own record over it, so the message is never dropped (issue
// #1280); a hand-off that fails refuses the operation, with nothing stopped
// and the record as it was. One that handed the messages on and failed after
// them, as a wake episode that is not published, lets the operation go on,
// since a retry would hand them on twice, and names what it met.
func TestAPauseOrStopHandsOnAReplacedSessionsRecordBeforeOverwritingIt(t *testing.T) {
	queueFailure := errors.New("the wake queue cannot be written")
	publishFailure := errors.New("the wake episode cannot be published")
	for _, tc := range []struct {
		name     string
		action   string
		isHanded bool
		failure  error
		phase    string
	}{
		{name: "a pause", action: "pause", isHanded: true, phase: "paused"},
		{name: "a stop", action: "stop", isHanded: true, phase: "stopped"},
		{name: "a pause whose hand-off fails", action: "pause", failure: queueFailure},
		{name: "a stop whose hand-off fails", action: "stop", failure: queueFailure},
		{name: "a pause whose hand-off fails after the messages", action: "pause", isHanded: true, failure: publishFailure, phase: "paused"},
		{name: "a stop whose hand-off fails after the messages", action: "stop", isHanded: true, failure: publishFailure, phase: "stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			if err := state.WriteLifecycle(service.StateDir, state.Lifecycle{ID: meta.ID, Generation: "generation-0", RequestGeneration: "generation-0", Operation: "pause-0", Action: "pause", Phase: "paused", ResumeNote: "Message from the Overlord, typed on the board: use the staging database", NoticeSent: true}); err != nil {
				t.Fatal(err)
			}
			replaced, err := state.ReadLifecycle(service.StateDir, meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			var handed, recorded []state.Lifecycle
			var handedMeta state.TaskMeta
			service.Operations.HandOver = func(current state.TaskMeta, prior state.Lifecycle) (bool, error) {
				onDisk, err := state.ReadLifecycle(service.StateDir, meta.ID)
				if err != nil {
					t.Error(err)
				}
				handedMeta, handed, recorded = current, append(handed, prior), append(recorded, onDisk)
				return tc.isHanded, tc.failure
			}
			isStopped := false
			service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
				isStopped = true
				return []string{"fixture process"}, nil
			}

			// Act
			record, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: tc.action + "-1", Action: tc.action, Reason: "overlord"})
			after, readErr := state.ReadLifecycle(service.StateDir, meta.ID)

			// Assert
			if len(handed) != 1 || !reflect.DeepEqual(handed[0], replaced) || !reflect.DeepEqual(recorded[0], replaced) || handedMeta.SpawnGen != meta.SpawnGen {
				t.Fatalf("handed over %+v for session %q while the record read %+v, want %+v handed over once for %q before it was overwritten", handed, handedMeta.SpawnGen, recorded, replaced, meta.SpawnGen)
			}
			if !tc.isHanded {
				if !errors.Is(err, tc.failure) || isStopped || readErr != nil || !reflect.DeepEqual(after, replaced) {
					t.Fatalf("%s = %+v, %v, stopped %v, record %+v, %v; want it refused with nothing stopped and the record as it was", tc.action, record, err, isStopped, after, readErr)
				}
				return
			}
			if err != nil || readErr != nil || after.Generation != meta.SpawnGen || after.Action != tc.action || after.Phase != tc.phase || !isStopped {
				t.Fatalf("%s = %+v, %v, record %+v, %v; want it %s in the later session", tc.action, record, err, after, readErr, tc.phase)
			}
			if isNamed := slices.Contains(after.Problems, publishFailure.Error()); isNamed != (tc.failure != nil) {
				t.Fatalf("problems = %q, want %q named only when the hand-off met it", after.Problems, publishFailure)
			}
		})
	}
}

// A stop ends a paused goblin before the resume its own record keeps board
// messages for, and the stop's record keeps no note, so the stop hands that
// record to HandOverEnded before it writes its own record over it (issue
// #1317). So does a pause of a goblin whose resume failed, whose record
// replaces the failed resume's, so that resume never runs again (issue
// #1382). A hand-off that hands nothing on refuses the operation, with
// nothing stopped and the record as it was, and what one that handed them on
// met after them is named. A resume carries the note, so it hands nothing on.
func TestAStopOrPauseHandsOnItsGoblinsOwnRecordBeforeOverwritingIt(t *testing.T) {
	queueFailure := errors.New("the wake queue cannot be written")
	publishFailure := errors.New("the wake episode cannot be published")
	note := "Message from the Overlord, typed on the board: use the staging database"
	paused := state.Lifecycle{Operation: "pause-1", Action: "pause", Phase: "paused", ResumeNote: note, NoticeSent: true}
	failedResume := state.Lifecycle{Operation: "resume-1", Action: "resume", Phase: "failed", ResumeNote: note, NoticeSent: true}
	for _, tc := range []struct {
		name     string
		prior    state.Lifecycle
		action   string
		isHanded bool
		failure  error
		phase    string
	}{
		{name: "a stop of a paused goblin", prior: paused, action: "stop", isHanded: true, phase: "stopped"},
		{name: "a stop whose hand-off fails", prior: paused, action: "stop", failure: queueFailure},
		{name: "a stop whose hand-off fails after the messages", prior: paused, action: "stop", isHanded: true, failure: publishFailure, phase: "stopped"},
		{name: "a stop of a goblin whose resume failed", prior: failedResume, action: "stop", isHanded: true, phase: "stopped"},
		{name: "a pause of a goblin whose resume failed", prior: failedResume, action: "pause", isHanded: true, phase: "paused"},
		{name: "a pause whose hand-off fails", prior: failedResume, action: "pause", failure: queueFailure},
		{name: "a pause whose hand-off fails after the messages", prior: failedResume, action: "pause", isHanded: true, failure: publishFailure, phase: "paused"},
		{name: "a resume of a paused goblin", prior: paused, action: "resume", phase: "running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			prior := tc.prior
			prior.ID, prior.Generation, prior.RequestGeneration = meta.ID, meta.SpawnGen, meta.SpawnGen
			if err := state.WriteLifecycle(service.StateDir, prior); err != nil {
				t.Fatal(err)
			}
			kept, err := state.ReadLifecycle(service.StateDir, meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			var handed, recorded []state.Lifecycle
			var handedMeta state.TaskMeta
			var actions []string
			service.Operations.HandOverEnded = func(current state.TaskMeta, prior state.Lifecycle, action string) (bool, error) {
				onDisk, err := state.ReadLifecycle(service.StateDir, meta.ID)
				if err != nil {
					t.Error(err)
				}
				handedMeta, handed, recorded, actions = current, append(handed, prior), append(recorded, onDisk), append(actions, action)
				return tc.isHanded, tc.failure
			}
			isStopped := false
			service.Operations.Stop = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
				isStopped = true
				return []string{"fixture process"}, nil
			}

			// Act
			record, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: tc.action + "-2", Action: tc.action, Reason: "overlord"})
			after, readErr := state.ReadLifecycle(service.StateDir, meta.ID)

			// Assert
			if tc.action == "resume" {
				if len(handed) != 0 || err != nil || readErr != nil || after.Phase != tc.phase {
					t.Fatalf("%s = %+v, %v, handed over %+v; want it %s with nothing handed over", tc.action, after, errors.Join(err, readErr), handed, tc.phase)
				}
				return
			}
			if len(handed) != 1 || !reflect.DeepEqual(handed[0], kept) || !reflect.DeepEqual(recorded[0], kept) || handedMeta.SpawnGen != meta.SpawnGen || actions[0] != tc.action {
				t.Fatalf("handed over %+v for session %q and %q while the record read %+v, want %+v handed over once for %q and %q before it was overwritten", handed, handedMeta.SpawnGen, actions, recorded, kept, meta.SpawnGen, tc.action)
			}
			if !tc.isHanded {
				if !errors.Is(err, tc.failure) || isStopped || readErr != nil || !reflect.DeepEqual(after, kept) {
					t.Fatalf("%s = %+v, %v, stopped %v, record %+v, %v; want it refused with nothing stopped and the record as it was", tc.action, record, err, isStopped, after, readErr)
				}
				return
			}
			if err != nil || readErr != nil || after.Action != tc.action || after.Phase != tc.phase || after.ResumeNote != "" || !isStopped {
				t.Fatalf("%s = %+v, %v, record %+v, %v; want it %s with no note kept", tc.action, record, err, after, readErr, tc.phase)
			}
			if isNamed := slices.Contains(after.Problems, publishFailure.Error()); isNamed != (tc.failure != nil) {
				t.Fatalf("problems = %q, want %q named only when the hand-off met it", after.Problems, publishFailure)
			}
		})
	}
}

func TestResumeRecoversAnInterruptedController(t *testing.T) {
	service, meta := lifecycleFixture(t)
	if err := state.WriteLifecycle(service.StateDir, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: "resume-1", Action: "resume", Phase: "resuming", Session: "original-session"}); err != nil {
		t.Fatal(err)
	}
	resumes := 0
	service.Operations.Resume = func(_ context.Context, _ state.TaskMeta, prior *state.Lifecycle) error {
		resumes++
		if prior.Session != "original-session" {
			t.Fatal("interrupted Resume lost its saved session")
		}
		return nil
	}
	request := Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-1", Action: "resume"}
	for attempt := 0; attempt < 2; attempt++ {
		result, err := service.Run(context.Background(), request)
		if err != nil || result.Phase != "running" {
			t.Fatalf("interrupted resume=%+v %v", result, err)
		}
	}
	if resumes != 1 {
		t.Fatalf("launched %d times", resumes)
	}
}

// A resume's note is told after what the paused record kept for the goblin,
// as the comeback after a restart tells it the machine restarted, and the
// record keeps only what it kept.
func TestAResumeNoteIsToldAfterTheRecordsOwn(t *testing.T) {
	for _, kept := range []string{"", "Answered while paused: ship it."} {
		t.Run(fmt.Sprintf("kept %q", kept), func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			if err := state.WriteLifecycle(service.StateDir, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: "resume-1", Action: "resume", Phase: "resuming", ResumeNote: kept}); err != nil {
				t.Fatal(err)
			}
			var told string
			service.Operations.Resume = func(_ context.Context, _ state.TaskMeta, prior *state.Lifecycle) error {
				told = prior.ResumeNote
				return nil
			}

			// Act
			record, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-2", Action: "resume", ResumeNote: "The machine restarted."})

			// Assert
			want := strings.TrimPrefix(kept+"\nThe machine restarted.", "\n")
			if err != nil || record.Phase != "running" || told != want || record.ResumeNote != kept {
				t.Fatalf("resume %+v, %v, told %q; want %q told and %q kept", record, err, told, want, kept)
			}
		})
	}
}

func TestResumeRetryRecognizesItsPublishedReplacementGeneration(t *testing.T) {
	service, meta := lifecycleFixture(t)
	request := Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-1", Action: "resume"}
	if err := state.WriteLifecycle(service.StateDir, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: request.Operation, Action: "resume", Phase: "resuming", Session: "retained-session"}); err != nil {
		t.Fatal(err)
	}
	meta.SpawnGen, meta.ResumeOperation = "replacement-generation", request.Operation
	if err := state.WriteTaskMeta(service.StateDir, meta); err != nil {
		t.Fatal(err)
	}
	service.Operations.Resume = func(_ context.Context, got state.TaskMeta, prior *state.Lifecycle) error {
		if got.SpawnGen != meta.SpawnGen || prior.Session != "retained-session" {
			t.Fatalf("lost interrupted launch identity: %+v %+v", got, prior)
		}
		return nil
	}
	record, err := service.Run(t.Context(), request)
	if err != nil || record.Phase != "running" || record.Generation != meta.SpawnGen {
		t.Fatalf("replacement retry=%+v %v", record, err)
	}
}

func TestResumeRetryCompletesAnExistingLaunchBelowTheMemoryThreshold(t *testing.T) {
	for _, isRunning := range []bool{false, true} {
		t.Run(map[bool]string{false: "requires a new launch", true: "already launched"}[isRunning], func(t *testing.T) {
			service, meta := lifecycleFixture(t)
			request := Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-1", Action: "resume"}
			if err := state.WriteLifecycle(service.StateDir, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: request.Operation, Action: "resume", Phase: "resuming", Session: "retained-session"}); err != nil {
				t.Fatal(err)
			}
			meta.SpawnGen, meta.ResumeOperation = "replacement-generation", request.Operation
			if err := state.WriteTaskMeta(service.StateDir, meta); err != nil {
				t.Fatal(err)
			}
			service.Operations.IsRunning = func(context.Context, state.TaskMeta) (bool, error) { return isRunning, nil }
			service.Operations.Admit = func() error { return errors.New("Only 4.0 GB of memory is free") }
			service.Operations.Resume = func(context.Context, state.TaskMeta, *state.Lifecycle) error {
				t.Fatal("retry launched another harness without room")
				return nil
			}
			record, err := service.Run(t.Context(), request)
			if isRunning && (err != nil || record.Phase != "running" || record.Generation != meta.SpawnGen) {
				t.Fatalf("existing launch was not recovered: %+v %v", record, err)
			}
			if !isRunning && err == nil {
				t.Fatal("new launch bypassed the admission")
			}
		})
	}
}

// A Resume that finds the terminal its interrupted resume started already up
// relaunches nothing, so it hands that resume's record to HandOverRelaunched
// before it writes its own record over it: a hand-off that hands nothing on
// refuses the Resume and leaves the record as it was for a later Resume, and
// what one met after it handed them on is named. A Resume that relaunches
// carries the record's note in its instruction instead (issue #1281).
func TestAResumeOfAResumeAlreadyUpHandsOnItsRecordBeforeOverwritingIt(t *testing.T) {
	publishFailure := errors.New("the wake episode cannot be published")
	queueFailure := errors.New("the wake queue cannot be written")
	for _, tc := range []struct {
		name      string
		isRunning bool
		isHanded  bool
		failure   error
	}{
		{name: "its terminal is up", isRunning: true, isHanded: true},
		{name: "its terminal is up and the hand-off fails", isRunning: true, failure: queueFailure},
		{name: "its terminal is up and the hand-off fails after the messages", isRunning: true, isHanded: true, failure: publishFailure},
		{name: "its terminal has ended"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			meta.ResumeOperation = "resume-1"
			if err := state.WriteTaskMeta(service.StateDir, meta); err != nil {
				t.Fatal(err)
			}
			if err := state.WriteLifecycle(service.StateDir, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: meta.ResumeOperation, Action: "resume", Phase: "failed", ResumeNote: "Message from the Overlord, typed on the board: use the staging database", NoticeSent: true}); err != nil {
				t.Fatal(err)
			}
			failed, err := state.ReadLifecycle(service.StateDir, meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			var handed, recorded []state.Lifecycle
			service.Operations.HandOverRelaunched = func(prior state.Lifecycle) (bool, error) {
				onDisk, err := state.ReadLifecycle(service.StateDir, meta.ID)
				if err != nil {
					t.Error(err)
				}
				handed, recorded = append(handed, prior), append(recorded, onDisk)
				return tc.isHanded, tc.failure
			}
			service.Operations.IsRunning = func(context.Context, state.TaskMeta) (bool, error) { return tc.isRunning, nil }
			var carried []string
			service.Operations.Resume = func(_ context.Context, _ state.TaskMeta, prior *state.Lifecycle) error {
				carried = append(carried, prior.ResumeNote)
				return nil
			}

			// Act
			record, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-2", Action: "resume"})
			after, readErr := state.ReadLifecycle(service.StateDir, meta.ID)

			// Assert
			if !tc.isRunning {
				if len(handed) != 0 || !slices.Equal(carried, []string{failed.ResumeNote}) || err != nil || readErr != nil || after.Phase != "running" {
					t.Fatalf("resume = %+v, %v, handed over %+v, relaunch carried %q; want it running with the note carried and nothing handed over", after, errors.Join(err, readErr), handed, carried)
				}
				return
			}
			if len(handed) != 1 || !reflect.DeepEqual(handed[0], failed) || !reflect.DeepEqual(recorded[0], failed) || len(carried) != 0 {
				t.Fatalf("handed over %+v while the record read %+v, relaunch carried %q; want %+v handed over once before it was overwritten and nothing relaunched", handed, recorded, carried, failed)
			}
			if !tc.isHanded {
				if !errors.Is(err, tc.failure) || readErr != nil || !reflect.DeepEqual(after, failed) {
					t.Fatalf("resume = %+v, %v, record %+v, %v; want it refused with the record as it was", record, err, after, readErr)
				}
				return
			}
			if err != nil || readErr != nil || after.Operation != "resume-2" || after.Phase != "running" {
				t.Fatalf("resume = %+v, %v, record %+v, %v; want the task running under the new Resume", record, err, after, readErr)
			}
			if isNamed := slices.Contains(after.Problems, publishFailure.Error()); isNamed != (tc.failure != nil) {
				t.Fatalf("problems = %q, want %q named only when the hand-off met it", after.Problems, publishFailure)
			}
		})
	}
}

func TestGateRecoverySurvivesAFailedResumeButNotASuccessfulOne(t *testing.T) {
	service, meta := lifecycleFixture(t)
	isGateOpen := true
	service.Operations.Checkpoint = func(_ context.Context, _ state.TaskMeta, record *state.Lifecycle) error {
		if isGateOpen {
			record.GateRun, record.GateIntent, record.GateHead = "run-1", "saved intent", strings.Repeat("a", 40)
		}
		return nil
	}
	var resumedWith []string
	service.Operations.Resume = func(_ context.Context, _ state.TaskMeta, prior *state.Lifecycle) error {
		resumedWith = append(resumedWith, prior.GateRun)
		if len(resumedWith) == 1 {
			return errors.New("harness failed to start")
		}
		return nil
	}
	if _, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-1", Action: "pause", Reason: "overlord"}); err != nil {
		t.Fatal(err)
	}
	failed, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-1", Action: "resume"})
	// The relaunch started nothing, so the task is left paused as it was.
	if err == nil || failed.Phase != "paused" || failed.GateRun != "run-1" {
		t.Fatalf("failed resume lost its interrupted gate: %+v %v", failed, err)
	}
	if _, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-2", Action: "resume"}); err != nil {
		t.Fatal(err)
	}
	isGateOpen = false
	paused, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-2", Action: "pause", Reason: "overlord"})
	if err != nil || paused.GateRun != "" || paused.GateIntent != "" || paused.GateHead != "" {
		t.Fatalf("pause without an open gate kept stale restart instructions: %+v %v", paused, err)
	}
	if !reflect.DeepEqual(resumedWith, []string{"run-1", "run-1"}) {
		t.Fatalf("resume gates = %v", resumedWith)
	}
}

func TestLifecycleOutcomesNeverHideTheTasksOwnReport(t *testing.T) {
	service, meta := lifecycleFixture(t)
	if err := state.AppendStatus(service.StateDir, meta.ID, "needs-decision: pick a schema"); err != nil {
		t.Fatal(err)
	}
	service.Operations.Resume = func(context.Context, state.TaskMeta, *state.Lifecycle) error {
		return errors.New("harness failed to start")
	}
	for _, request := range []Request{{Operation: "pause-1", Action: "pause", Reason: "overlord"}, {Operation: "resume-1", Action: "resume"}} {
		request.ID, request.Generation = meta.ID, meta.SpawnGen
		_, _ = service.Run(t.Context(), request)
		lines, err := state.TailStatus(service.StateDir, meta.ID, 200)
		if err != nil {
			t.Fatal(err)
		}
		if verb, _ := crewstate.LatestVerb(lines); verb != "needs-decision" {
			t.Fatalf("after %s the task's latest report reads %q: %v", request.Action, verb, lines)
		}
	}
	if err := state.AppendStatus(service.StateDir, meta.ID, "failed: build broke"); err != nil {
		t.Fatal(err)
	}
	lines, err := state.TailStatus(service.StateDir, meta.ID, 200)
	if err != nil {
		t.Fatal(err)
	}
	if verb, _ := crewstate.LatestVerb(lines); verb != "failed" {
		t.Fatalf("the task's own failure report is hidden: %q", verb)
	}
}

func TestPauseInstructionPublishesTheHandoffAfterThePush(t *testing.T) {
	handoff := filepath.Join(t.TempDir(), "pause-1.md")
	instruction := PauseInstruction(handoff)
	push := strings.Index(instruction, "push your branch")
	draft := strings.Index(instruction, handoff+".partial")
	publish := strings.LastIndex(instruction, "rename it to "+handoff)
	if push < 0 || draft < push || publish < draft {
		t.Fatalf("handoff is not published last, after the push: %q", instruction)
	}
}

// Pausing or stopping a parent pauses or stops its helpers first, through
// the same operation, and a helper whose own operation fails never holds its
// parent back: the parent's sweep ends what the helper left. Resume reaches
// no helper, since each start needs its own memory.
func TestPauseAndStopReachTheHelpersBeforeTheParentsOwnProcesses(t *testing.T) {
	for _, test := range []struct{ action, reason, phase, want string }{
		{"pause", "overlord", "paused", "helpers pause pausing"},
		{"stop", "Requested by the operator", "stopped", "helpers stop stopping"},
	} {
		t.Run(test.action, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			var order []string
			service.Operations.Helpers = func(_ context.Context, parent state.TaskMeta, record *state.Lifecycle) ([]string, error) {
				order = append(order, "helpers "+record.Action+" "+record.Phase)
				return []string{"helper task-h2 " + test.phase}, errors.New("helper task-h1: its terminal did not answer")
			}
			prepare, stop := service.Operations.Prepare, service.Operations.Stop
			service.Operations.Prepare = func(ctx context.Context, meta state.TaskMeta, path string) error {
				order = append(order, "prepare")
				return prepare(ctx, meta, path)
			}
			service.Operations.Stop = func(ctx context.Context, meta state.TaskMeta, record *state.Lifecycle) ([]string, error) {
				order = append(order, "stop")
				return stop(ctx, meta, record)
			}

			// Act
			record, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "op-1", Action: test.action, Reason: test.reason})

			// Assert
			if err != nil || record.Phase != test.phase {
				t.Fatalf("%s = %+v, %v; want %s despite the helper", test.action, record, err, test.phase)
			}
			if len(order) == 0 || order[0] != test.want || order[len(order)-1] != "stop" {
				t.Errorf("order = %v, want the helpers first and the parent's own stop last", order)
			}
			if !slices.ContainsFunc(record.Problems, func(problem string) bool { return strings.Contains(problem, "helper task-h1") }) {
				t.Errorf("problems = %v, want the helper's failure named", record.Problems)
			}
			if !slices.Contains(record.Stopped, "fixture process") || !slices.Contains(record.Stopped, "helper task-h2 "+test.phase) {
				t.Errorf("stopped = %v, want the parent's processes and what became of the helper", record.Stopped)
			}
		})
	}
	t.Run("resume", func(t *testing.T) {
		service, meta := lifecycleFixture(t)
		isReached := false
		service.Operations.Helpers = func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
			isReached = true
			return nil, nil
		}
		if _, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "op-1", Action: "pause", Reason: "overlord"}); err != nil {
			t.Fatal(err)
		}
		isReached = false
		if _, err := service.Run(context.Background(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "op-2", Action: "resume"}); err != nil {
			t.Fatal(err)
		}
		if isReached {
			t.Error("Resume reached the helpers")
		}
	})
}

func TestAMemoryPauseInheritsOnlyItsOwnGateRecovery(t *testing.T) {
	for _, test := range []struct {
		name, action, phase                     string
		isSameGeneration, ownsResume, wantsGate bool
	}{
		{name: "same generation paused gate", action: "pause", phase: "paused", isSameGeneration: true, wantsGate: true},
		{name: "manual switch after pause", action: "pause", phase: "paused"},
		{name: "same generation failed resume", action: "resume", phase: "failed", isSameGeneration: true, wantsGate: true},
		{name: "manual switch after failed resume", action: "resume", phase: "failed"},
		{name: "interrupted resume published its generation", action: "resume", phase: "resuming", ownsResume: true, wantsGate: true},
		{name: "failed resume published its generation", action: "resume", phase: "failed", ownsResume: true, wantsGate: true},
		{name: "successful resume finished its recovery", action: "resume", phase: "running", isSameGeneration: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, meta := lifecycleFixture(t)
			prior := state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: "old-recovery", Action: test.action, Phase: test.phase, GateRun: "run-a", GateIntent: "earlier validation", GateHead: strings.Repeat("a", 40)}
			if !test.isSameGeneration {
				meta.SpawnGen = "generation-2"
			}
			if test.ownsResume {
				meta.ResumeOperation = prior.Operation
			}
			if err := state.WriteTaskMeta(service.StateDir, meta); err != nil {
				t.Fatal(err)
			}
			if err := state.WriteLifecycle(service.StateDir, prior); err != nil {
				t.Fatal(err)
			}
			service.Operations.Prepare = func(_ context.Context, _ state.TaskMeta, handoff string) error {
				return os.WriteFile(handoff, []byte("retained work"), 0o600)
			}

			// Act
			paused, err := service.Run(t.Context(), Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "new-memory-pause", Action: "pause", Reason: "memory"})

			// Assert
			if err != nil || paused.Phase != "paused" || paused.Generation != meta.SpawnGen {
				t.Fatalf("memory pause = %+v, %v", paused, err)
			}
			wantRun, wantIntent, wantHead := "", "", ""
			if test.wantsGate {
				wantRun, wantIntent, wantHead = prior.GateRun, prior.GateIntent, prior.GateHead
			}
			if paused.GateRun != wantRun || paused.GateIntent != wantIntent || paused.GateHead != wantHead {
				t.Fatalf("inherited gate = %q, %q, %q; want %q, %q, %q", paused.GateRun, paused.GateIntent, paused.GateHead, wantRun, wantIntent, wantHead)
			}
		})
	}
}

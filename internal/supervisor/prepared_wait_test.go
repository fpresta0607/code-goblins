package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/lifecycle"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/nativehook"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

type preparedGit struct{ head, branch, dirty string }

func (git *preparedGit) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	switch request.Args[0] {
	case "rev-parse":
		// The branch was never pushed.
		if strings.HasPrefix(request.Args[len(request.Args)-1], "refs/remotes/") {
			return execx.Result{ExitCode: 1}, nil
		}
		return execx.Result{Stdout: []byte(git.head)}, nil
	case "symbolic-ref":
		if slices.Contains(request.Args, "--short") {
			return execx.Result{Stdout: []byte(git.branch)}, nil
		}
		return execx.Result{Stdout: []byte("refs/heads/" + git.branch)}, nil
	case "status":
		return execx.Result{Stdout: []byte(git.dirty)}, nil
	}
	return execx.Result{}, errors.New("unexpected prepared source read")
}

type preparedGate struct {
	progress     pipeline.Progress
	err, custody error
}

func (gate *preparedGate) Progress(context.Context, string, string) (pipeline.Progress, error) {
	return gate.progress, gate.err
}
func (gate *preparedGate) CanSteer(context.Context, string, string, string) error {
	return gate.custody
}
func (*preparedGate) CanTypeFreshDetached(context.Context, string) error { return nil }

type preparedFixture struct {
	service *Service
	home    home.Home
	meta    state.TaskMeta
	record  state.PreparedWait
	git     *preparedGit
	gate    *preparedGate
	spawner *spawnRecorder
	tree    fleettree.Tree
	now     time.Time
}

func preparedPackage(t *testing.T) *preparedFixture {
	t.Helper()
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	now := time.Now().UTC()
	meta := state.TaskMeta{ID: "rex-package", SpawnGen: "generation-rex", Backend: "native", Worktree: h.Root, Project: h.Root, TaskTmp: filepath.Join(h.State, "tasktmp", "rex-package")}
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "package-delivery", SpawnGen: "generation-package"}); err != nil {
		t.Fatal(err)
	}
	condition, err := state.NewPauseCondition("dependency", "task:package-delivery", now.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	handoff := filepath.Join(h.Data, meta.ID, "handoff.md")
	writeFile(t, handoff, "Prepared package; waiting for the named delivery.\n")
	digest := sha256.Sum256([]byte("Prepared package; waiting for the named delivery.\n"))
	record := state.PreparedWait{ID: meta.ID, Generation: meta.SpawnGen, Project: h.Root, Worktree: h.Root, Session: "saved-rex", Branch: "feat/rex", Head: strings.Repeat("a", 40), Handoff: handoff, Digest: hex.EncodeToString(digest[:]), Condition: condition, PreparedAt: condition.At, Phase: "prepared"}
	record.Operation = record.OperationID()
	fixture := &preparedFixture{service: handler.Service, home: h, meta: meta, record: record, git: &preparedGit{head: record.Head, branch: record.Branch}, gate: &preparedGate{err: pipeline.ErrNoProgress}, spawner: spawner, now: now, tree: fleettree.Tree{TaskID: meta.ID, Generation: meta.SpawnGen, Session: record.Session, FetchedAt: now}}
	fixture.save(t)
	if err := state.WriteConversation(h.State, state.Conversation{ID: meta.ID, Generation: meta.SpawnGen, Session: record.Session}); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendStatus(h.State, meta.ID, record.Report()); err != nil {
		t.Fatal(err)
	}
	if err := monitor.WriteObservation(h.State, monitor.Observation{TaskID: meta.ID, Endpoint: ":", EndpointVerdict: monitor.ProbePresent, LastObserved: now, LastSeen: now, LastProgress: now, Digest: "idle", Health: monitor.HealthIdle, Reason: monitor.None}); err != nil {
		t.Fatal(err)
	}
	fixture.service.Options.Progress = fixture.git
	fixture.service.Options.Gate = fixture.gate
	fixture.service.Options.PreparedOwnership = func(context.Context, state.TaskMeta) (fleettree.Tree, error) { return fixture.tree, nil }
	fixture.service.Options.Dispatch.Idle = func(context.Context, state.TaskMeta) (bool, error) { return true, nil }
	spawner.during = func(args []string) {
		request := lifecycle.Request{ID: meta.ID, Action: args[0], Generation: valueAfter(args, "--generation"), Operation: valueAfter(args, "--operation"), Reason: valueAfter(args, "--reason"), Until: valueAfter(args, "--until"), Session: record.Session}
		operations := lifecycle.Operations{
			Notify:  func(state.Lifecycle) error { return nil },
			Prepare: func(context.Context, state.TaskMeta, string) error { return nil },
			Stop: func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) {
				return []string{"synthetic terminal"}, nil
			},
			Resume: func(_ context.Context, current state.TaskMeta, _ *state.Lifecycle) error {
				current.SpawnGen, current.ResumeOperation = "generation-resumed-rex", request.Operation
				return state.WriteTaskMeta(h.State, current)
			},
		}
		if _, err := (lifecycle.Service{StateDir: h.State, Operations: operations}).Run(context.Background(), request); err != nil {
			t.Errorf("synthetic lifecycle: %v", err)
		}
	}
	return fixture
}

func valueAfter(args []string, flag string) string {
	for index, value := range args {
		if value == flag && index+1 < len(args) {
			return args[index+1]
		}
	}
	return ""
}

func (fixture *preparedFixture) save(t *testing.T) {
	t.Helper()
	fixture.record.Operation = fixture.record.OperationID()
	if err := state.WritePreparedWait(fixture.home.State, fixture.record); err != nil {
		t.Fatal(err)
	}
}

func (fixture *preparedFixture) reconcile(t *testing.T) state.PreparedWait {
	t.Helper()
	if err := fixture.service.reconcilePreparedWaits(t.Context(), &fleetWakes{}, fixture.now); err != nil {
		t.Fatal(err)
	}
	record, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func (fixture *preparedFixture) reopen(t *testing.T) {
	t.Helper()
	store, err := Open(fixture.home)
	if err != nil {
		t.Fatal(err)
	}
	fixture.service = &Service{Store: store, Options: fixture.service.Options}
}

func TestPreparedPackageWaitReproducesRetainedTerminal(t *testing.T) {
	fixture := preparedPackage(t)
	if err := fixture.service.checkFleet(t.Context(), fixture.now); err != nil {
		t.Fatal(err)
	}
	for scan := 0; scan < 3; scan++ {
		if scan == 2 {
			fixture.reopen(t)
		}
		if record := fixture.reconcile(t); record.Phase != "paused" {
			t.Fatalf("phase=%s, problem=%s", record.Phase, record.Problem)
		}
	}
	calls := fixture.spawner.recorded()
	if len(calls) != 1 || calls[0][0] != "pause" || valueAfter(calls[0], "--operation") != fixture.record.Operation || valueAfter(calls[0], "--until") != "task:package-delivery" {
		t.Fatalf("lifecycle calls=%v, want one stable dependency pause", calls)
	}
	paused, err := state.ReadLifecycle(fixture.home.State, fixture.meta.ID)
	if err != nil || !paused.HandoffSaved || paused.Session != "saved-rex" || !slices.Contains(paused.Kept, "task session and branch") || !slices.Contains(paused.Kept, "worktree "+fixture.meta.Worktree) {
		t.Fatalf("preserved lifecycle=%+v, err=%v", paused, err)
	}
	if data, err := os.ReadFile(paused.Handoff); err != nil || string(data) != "Prepared package; waiting for the named delivery.\n" {
		t.Fatalf("saved handoff=%q, err=%v", data, err)
	}
}

func TestPreparedWaitReportsReplayWithoutRenewingAuthorization(t *testing.T) {
	fixture := preparedPackage(t)
	if err := os.Remove(filepath.Join(fixture.home.State, "prepared-waits", fixture.meta.ID+".json")); err != nil {
		t.Fatal(err)
	}
	for report := 0; report < 2; report++ {
		if err := publishPreparedWait(t.Context(), fixture.home, fixture.meta, fixture.record.Condition.Until, fixture.record.Handoff, fixture.git); err != nil {
			t.Fatal(err)
		}
	}
	record, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
	if err != nil || record.Operation != fixture.record.Operation {
		t.Fatalf("record=%+v, error=%v", record, err)
	}
	record.Phase, record.Problem = "invalid", "newer activity"
	if err := state.WritePreparedWait(fixture.home.State, record); err != nil {
		t.Fatal(err)
	}
	if err := publishPreparedWait(t.Context(), fixture.home, fixture.meta, fixture.record.Condition.Until, fixture.record.Handoff, fixture.git); err != nil {
		t.Fatal(err)
	}
	replayed, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
	if err != nil || replayed != record {
		t.Fatalf("replay renewed invalid authorization: %+v, %v", replayed, err)
	}
}

func TestPreparedWaitRequiresKnownPullRequestMergeEvidence(t *testing.T) {
	for _, phase := range []string{"OPEN", "MERGED", "CLOSED", "unknown", "unreadable", "unavailable"} {
		t.Run(phase, func(t *testing.T) {
			fixture := preparedPackage(t)
			fixture.record.Condition.Until = "pr:https://github.com/owner/repo/pull/7"
			fixture.save(t)
			if err := state.AppendStatus(fixture.home.State, fixture.meta.ID, fixture.record.Report()); err != nil {
				t.Fatal(err)
			}
			if phase != "unavailable" {
				fixture.service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) {
					if phase == "unreadable" {
						return PullRequestInfo{}, errors.New("PR lookup failed")
					}
					return PullRequestInfo{State: phase}, nil
				}
			}
			record := fixture.reconcile(t)
			calls := fixture.spawner.recorded()
			if phase == "OPEN" {
				if len(calls) != 1 || record.Phase != "paused" {
					t.Fatalf("record=%+v, calls=%v", record, calls)
				}
			} else if len(calls) != 0 {
				t.Fatalf("non-open PR authorized pause: %v", calls)
			}
			if phase == "MERGED" && record.Phase != "cleared" {
				t.Fatalf("merged PR not reconciled: %+v", record)
			}
			if phase != "OPEN" && phase != "MERGED" && record.Problem == "" {
				t.Fatalf("unreadable PR has no visible reason: %+v", record)
			}
		})
	}
}

func TestPreparedWaitAdmitsOnlyAfterWorkerSettles(t *testing.T) {
	fixture := preparedPackage(t)
	fixture.service.Options.Dispatch.Idle = func(context.Context, state.TaskMeta) (bool, error) { return false, nil }
	if record := fixture.reconcile(t); record.Phase != "prepared" || record.Problem == "" {
		t.Fatalf("record=%+v", record)
	}
	fixture.service.Options.Dispatch.Idle = func(context.Context, state.TaskMeta) (bool, error) { return true, nil }
	observation, err := monitor.ReadObservation(fixture.home.State, fixture.meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	observation.Health, observation.Reason = monitor.HealthParked, monitor.AwaitingDecision
	if err := monitor.WriteObservation(fixture.home.State, observation); err != nil {
		t.Fatal(err)
	}
	if record := fixture.reconcile(t); record.Phase != "paused" {
		t.Fatalf("record=%+v", record)
	}
}

func TestPreparedResumeFailureAndInterruptedAdmissionDoNotRetry(t *testing.T) {
	for _, test := range []struct {
		name, output  string
		isInterrupted bool
	}{
		{name: "failure"},
		{name: "spawn lock", output: "another task is starting: " + lock.ErrHeld.Error()},
		{name: "lifecycle lock", output: "lifecycle admission: " + lock.ErrHeld.Error()},
		{name: "interrupted admission", isInterrupted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := preparedPackage(t)
			fixture.reconcile(t)
			fixture.deliver(t)
			paused, err := state.ReadLifecycle(fixture.home.State, fixture.meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			if test.isInterrupted {
				if _, isAdmitted, err := fixture.service.admitPreparedResume(paused); err != nil || !isAdmitted {
					t.Fatalf("admitted=%t, error=%v", isAdmitted, err)
				}
			} else {
				fixture.spawner.err, fixture.spawner.during = errors.New("resume failed"), nil
				fixture.spawner.output = test.output
				if _, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, ""); err != nil {
					t.Fatal(err)
				}
				awaitDispatch(t, fixture.service, fixture.spawner, 2)
				record, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
				if err != nil || record.Phase != "failed" || !strings.Contains(record.Problem, "resume failed") {
					t.Fatalf("resume failure not preserved: %+v, %v", record, err)
				}
			}
			for scan := 0; scan < 2; scan++ {
				fixture.reopen(t)
				fixture.reconcile(t)
				if _, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, ""); err != nil {
					t.Fatal(err)
				}
			}
			want := 2
			if test.isInterrupted {
				want = 1
			}
			if calls := fixture.spawner.recorded(); len(calls) != want {
				t.Fatalf("uncertain resume retried: %v", calls)
			}
		})
	}
}

func TestPreparedResumeUpdatesRespectPublicationLock(t *testing.T) {
	for _, transition := range []string{"admission", "completion", "resume failure", "missing transition"} {
		t.Run(transition, func(t *testing.T) {
			fixture := preparedPackage(t)
			fixture.reconcile(t)
			paused, err := state.ReadLifecycle(fixture.home.State, fixture.meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			operation := "resume-" + paused.Operation
			if transition != "admission" {
				if _, isAdmitted, err := fixture.service.admitPreparedResume(paused); err != nil || !isAdmitted {
					t.Fatalf("admitted=%t, error=%v", isAdmitted, err)
				}
			}
			if transition == "completion" {
				current := paused
				current.Operation, current.Action, current.Phase = operation, "resume", "running"
				if err := state.WriteLifecycle(fixture.home.State, current); err != nil {
					t.Fatal(err)
				}
			}
			var resumeErr error
			if transition == "resume failure" {
				resumeErr = errors.New("resume failed")
			}
			before, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
			if err != nil {
				t.Fatal(err)
			}

			func() {
				name := ".prepared-wait-" + fixture.meta.ID + ".lock"
				if _, err := lock.AcquireExclusiveNamed(fixture.home.State, name); err != nil {
					t.Fatal(err)
				}
				defer lock.ReleaseExclusiveNamed(fixture.home.State, name)
				if transition == "admission" {
					if _, isAdmitted, err := fixture.service.admitPreparedResume(paused); !errors.Is(err, lock.ErrHeld) || isAdmitted {
						t.Fatalf("admission bypassed publication: admitted=%t, error=%v", isAdmitted, err)
					}
				} else if err := fixture.service.finishPreparedResume(paused, operation, resumeErr); !errors.Is(err, lock.ErrHeld) {
					t.Fatalf("resume update bypassed publication: %v", err)
				}
				after, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
				if err != nil || after != before {
					t.Fatalf("contended update changed authorization: %+v, %v", after, err)
				}
			}()

			wantPhase := "failed"
			if transition == "admission" {
				if admittedOperation, isAdmitted, err := fixture.service.admitPreparedResume(paused); err != nil || !isAdmitted || admittedOperation != operation {
					t.Fatalf("admission after publication: operation=%s, admitted=%t, error=%v", admittedOperation, isAdmitted, err)
				}
				wantPhase = "resume-requested"
			} else {
				if err := fixture.service.finishPreparedResume(paused, operation, resumeErr); err != nil {
					t.Fatal(err)
				}
				if transition == "completion" {
					wantPhase = "cleared"
				}
			}
			after, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
			if err != nil || after.Phase != wantPhase {
				t.Fatalf("update after publication: %+v, %v; want %s", after, err, wantPhase)
			}
		})
	}
}

func TestPreparedResumePreservesReplacementGenerationWait(t *testing.T) {
	for _, isFailed := range []bool{false, true} {
		t.Run(map[bool]string{false: "completion", true: "failure"}[isFailed], func(t *testing.T) {
			fixture := preparedPackage(t)
			fixture.reconcile(t)
			paused, err := state.ReadLifecycle(fixture.home.State, fixture.meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, isAdmitted, err := fixture.service.admitPreparedResume(paused); err != nil || !isAdmitted {
				t.Fatalf("admitted=%t, error=%v", isAdmitted, err)
			}
			fixture.meta.SpawnGen = "replacement-generation"
			if err := state.WriteTaskMeta(fixture.home.State, fixture.meta); err != nil {
				t.Fatal(err)
			}
			if err := state.WriteConversation(fixture.home.State, state.Conversation{ID: fixture.meta.ID, Generation: fixture.meta.SpawnGen, Session: "replacement-session"}); err != nil {
				t.Fatal(err)
			}
			if err := publishPreparedWait(t.Context(), fixture.home, fixture.meta, fixture.record.Condition.Until, fixture.record.Handoff, fixture.git); err != nil {
				t.Fatal(err)
			}
			replacement, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			var resumeErr error
			if isFailed {
				resumeErr = errors.New("resume acknowledgement lost")
			}

			if err := fixture.service.finishPreparedResume(paused, "resume-"+paused.Operation, resumeErr); err != nil {
				t.Fatal(err)
			}
			fixture.reopen(t)
			after, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
			if err != nil || after != replacement || after.Generation != "replacement-generation" || after.Phase != "prepared" {
				t.Fatalf("old resume overwrote replacement authorization: %+v, %v", after, err)
			}
		})
	}
}

func TestPreparedSchedulerEvaluatesEachPullRequestPauseOnce(t *testing.T) {
	const pullURL = "https://github.com/owner/repo/pull/7"
	for _, mode := range []string{"prepared", "ordinary", "unrelated prepared", "unreadable prepared"} {
		for _, phase := range []string{"OPEN", "MERGED"} {
			t.Run(mode+"/"+phase, func(t *testing.T) {
				fixture := preparedPackage(t)
				fixture.record.Condition.Until = "pr:" + pullURL
				fixture.save(t)
				if err := state.AppendStatus(fixture.home.State, fixture.meta.ID, fixture.record.Report()); err != nil {
					t.Fatal(err)
				}
				fixture.service.Options.PullRequestState = func(context.Context, string) (PullRequestInfo, error) { return PullRequestInfo{State: "OPEN"}, nil }
				fixture.reconcile(t)
				switch mode {
				case "ordinary":
					if err := os.Remove(filepath.Join(fixture.home.State, "prepared-waits", fixture.meta.ID+".json")); err != nil {
						t.Fatal(err)
					}
				case "unrelated prepared":
					fixture.record.Generation = "another-generation"
					fixture.save(t)
				case "unreadable prepared":
					writeFile(t, filepath.Join(fixture.home.State, "prepared-waits", fixture.meta.ID+".json"), "invalid JSON")
				}
				reads := 0
				fixture.service.Options.PullRequestState = func(_ context.Context, target string) (PullRequestInfo, error) {
					reads++
					if target != pullURL {
						t.Errorf("evaluated %s, want %s", target, pullURL)
					}
					return PullRequestInfo{State: phase}, nil
				}

				scheduling, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, "test slot held")
				if err != nil {
					t.Fatal(err)
				}
				wantReads := 1
				if mode == "unreadable prepared" {
					wantReads = 0
				}
				if reads != wantReads {
					t.Fatalf("PR lookups=%d, want %d", reads, wantReads)
				}
				isReady := phase == "MERGED" && mode != "unreadable prepared"
				if strings.Contains(scheduling.Text, "test slot held") != isReady {
					t.Fatalf("scheduler readiness for %s: %+v", phase, scheduling)
				}
			})
		}
	}
}

func TestPreparedWaitOwnershipCannotRenewAfterItDisappears(t *testing.T) {
	for _, ownership := range []string{"working job", "silent job", "waiting shell", "working child", "finished child", "failed child", "helper", "active gate", "parked gate", "gate custody", "unreturned custody", "lifecycle"} {
		t.Run(ownership, func(t *testing.T) {
			fixture := preparedPackage(t)
			switch ownership {
			case "working job", "silent job", "waiting shell", "working child", "finished child", "failed child":
				child := fleettree.Node{Kind: fleettree.KindSubagent, State: fleettree.Working, Started: fixture.now, LastActivity: fixture.now}
				switch ownership {
				case "working job":
					child.Kind = fleettree.KindProcess
				case "silent job":
					child.Kind, child.State = fleettree.KindProcess, fleettree.Silent
				case "waiting shell":
					child.Kind, child.State = fleettree.KindShell, fleettree.Waiting
				case "finished child":
					child.State, child.Finished = fleettree.Done, fixture.now
				case "failed child":
					child.State, child.Finished = fleettree.Failed, fixture.now
				}
				fixture.tree.Children = []fleettree.Node{child}
			case "helper":
				if err := state.WriteTaskMeta(fixture.home.State, state.TaskMeta{ID: "helper", Parent: fixture.meta.ID, SpawnGen: "helper-generation"}); err != nil {
					t.Fatal(err)
				}
			case "active gate", "parked gate":
				fixture.gate.err = nil
				fixture.gate.progress.Status = "running"
				if ownership == "parked gate" {
					fixture.gate.progress.Status = "awaiting_agent"
				}
			case "gate custody":
				fixture.gate.custody = pipeline.ErrCustodyHeld
			case "unreturned custody":
				fixture.gate.custody = pipeline.ErrCustodyNotReturned
			case "lifecycle":
				if err := state.WriteLifecycle(fixture.home.State, state.Lifecycle{ID: fixture.meta.ID, Generation: fixture.meta.SpawnGen, Operation: "other", Action: "pause", Phase: "paused"}); err != nil {
					t.Fatal(err)
				}
			}

			record := fixture.reconcile(t)
			if record.Phase != "invalid" || record.Problem == "" {
				t.Fatalf("ownership did not invalidate authorization: %+v", record)
			}
			fixture.tree.Children = nil
			fixture.gate.err, fixture.gate.custody = pipeline.ErrNoProgress, nil
			if ownership == "helper" {
				if err := os.Remove(state.TaskMetaPath(fixture.home.State, "helper")); err != nil {
					t.Fatal(err)
				}
			}
			if ownership == "lifecycle" {
				if err := os.Remove(state.LifecyclePath(fixture.home.State, fixture.meta.ID)); err != nil {
					t.Fatal(err)
				}
			}
			fixture.reopen(t)
			if after := fixture.reconcile(t); after != record {
				t.Fatalf("authorization changed after ownership disappeared: %+v", after)
			}
			if calls := fixture.spawner.recorded(); len(calls) != 0 {
				t.Fatalf("obsolete authorization paused the worker: %v", calls)
			}
		})
	}
}

func TestPreparedWaitRejectsNewPromptsAcrossEvidenceReads(t *testing.T) {
	for _, arrival := range []string{"spool", "store", "first ownership read", "second ownership read", "first idle read", "second idle read", "older prompt", "another generation", "another task"} {
		t.Run(arrival, func(t *testing.T) {
			fixture := preparedPackage(t)
			fixture.meta.Harness = "codex"
			if err := state.WriteTaskMeta(fixture.home.State, fixture.meta); err != nil {
				t.Fatal(err)
			}
			prompt := event(t, fixture.home, "UserPromptSubmit", fixture.record.Session, "new-turn", fixture.now)
			prompt.TaskID, prompt.Generation, prompt.CWD = fixture.meta.ID, fixture.meta.SpawnGen, fixture.meta.Worktree
			isNewPrompt := true
			switch arrival {
			case "older prompt":
				prompt.OccurredAt, isNewPrompt = fixture.record.PreparedAt.Add(-time.Second), false
			case "another generation":
				prompt.Generation, isNewPrompt = "older-generation", false
			case "another task":
				prompt.TaskID, isNewPrompt = "another-task", false
			}
			spool := func() {
				if err := nativehook.Spool(fixture.home.State, prompt); err != nil {
					t.Fatal(err)
				}
			}
			switch arrival {
			case "spool", "older prompt", "another generation", "another task":
				spool()
			case "store":
				start := event(t, fixture.home, "SessionStart", fixture.record.Session, "", fixture.record.PreparedAt.Add(-time.Second))
				start.TaskID, start.Generation, start.CWD = fixture.meta.ID, fixture.meta.SpawnGen, fixture.meta.Worktree
				if err := fixture.service.Store.Accept(start); err != nil {
					t.Fatal(err)
				}
				if err := fixture.service.Store.Accept(prompt); err != nil {
					t.Fatal(err)
				}
			default:
				reads := 0
				if strings.Contains(arrival, "ownership") {
					fixture.service.Options.PreparedOwnership = func(context.Context, state.TaskMeta) (fleettree.Tree, error) {
						reads++
						if reads == 1 && arrival == "first ownership read" || reads == 2 && arrival == "second ownership read" {
							spool()
						}
						return fixture.tree, nil
					}
				} else {
					fixture.service.Options.Dispatch.Idle = func(context.Context, state.TaskMeta) (bool, error) {
						reads++
						if reads == 1 && arrival == "first idle read" || reads == 2 && arrival == "second idle read" {
							spool()
						}
						return true, nil
					}
				}
			}

			record := fixture.reconcile(t)
			if !isNewPrompt {
				if calls := fixture.spawner.recorded(); record.Phase != "paused" || len(calls) != 1 {
					t.Fatalf("unrelated prompt prevented pause: %+v, calls=%v", record, calls)
				}
				return
			}
			if record.Phase != "invalid" || !strings.Contains(record.Problem, "newer prompt") {
				t.Fatalf("new prompt did not invalidate authorization: %+v", record)
			}
			fixture.reopen(t)
			fixture.reconcile(t)
			if calls := fixture.spawner.recorded(); len(calls) != 0 {
				t.Fatalf("new prompt allowed obsolete pause: %v", calls)
			}
		})
	}
}

func TestPreparedWaitRefusesUnreadablePromptEvidence(t *testing.T) {
	for _, isDuringRead := range []bool{false, true} {
		t.Run(map[bool]string{false: "before evidence", true: "during idle read"}[isDuringRead], func(t *testing.T) {
			fixture := preparedPackage(t)
			corrupt := func() { writeFile(t, filepath.Join(fixture.home.State, ".supervisor.json"), "invalid JSON") }
			if isDuringRead {
				fixture.service.Options.Dispatch.Idle = func(context.Context, state.TaskMeta) (bool, error) {
					corrupt()
					return true, nil
				}
			} else {
				corrupt()
			}

			record := fixture.reconcile(t)
			if calls := fixture.spawner.recorded(); len(calls) != 0 || !strings.Contains(record.Problem, "prompt evidence is unreadable") {
				t.Fatalf("unreadable prompts authorized pause: %+v, calls=%v", record, calls)
			}
		})
	}
}

func TestPreparedWaitRefusesUnsafeEvidence(t *testing.T) {
	for _, test := range []struct {
		name, reason string
		change       func(*testing.T, *preparedFixture)
	}{
		{"generation", "generation or source changed", func(t *testing.T, f *preparedFixture) {
			f.meta.SpawnGen = "new"
			if err := state.WriteTaskMeta(f.home.State, f.meta); err != nil {
				t.Fatal(err)
			}
		}},
		{"commit", "commit changed", func(_ *testing.T, f *preparedFixture) { f.git.head = strings.Repeat("b", 40) }},
		{"branch", "branch or commit changed", func(_ *testing.T, f *preparedFixture) { f.git.branch = "feat/new" }},
		{"pending source", "pending worker-owned changes", func(_ *testing.T, f *preparedFixture) { f.git.dirty = " M pending.go" }},
		{"handoff", "handoff changed", func(t *testing.T, f *preparedFixture) { writeFile(t, f.record.Handoff, "new handoff") }},
		{"working report", "newer worker activity", func(t *testing.T, f *preparedFixture) {
			if err := state.AppendStatus(f.home.State, f.meta.ID, "working: still preparing"); err != nil {
				t.Fatal(err)
			}
		}},
		{"unknown dependency", "unknown", func(t *testing.T, f *preparedFixture) {
			if err := os.Remove(state.TaskMetaPath(f.home.State, "package-delivery")); err != nil {
				t.Fatal(err)
			}
		}},
		{"unread ownership", "ownership is unreadable", func(_ *testing.T, f *preparedFixture) { f.tree.Unread = []string{"process ownership"} }},
		{"stale ownership", "ownership is unreadable or stale", func(_ *testing.T, f *preparedFixture) { f.tree.FetchedAt = f.now.Add(-3 * time.Minute) }},
		{"owned shell", "owned shell remains", func(_ *testing.T, f *preparedFixture) {
			f.tree.Children = []fleettree.Node{{Kind: fleettree.KindShell, State: fleettree.Waiting}}
		}},
		{"active gate", "active or parked gate", func(_ *testing.T, f *preparedFixture) {
			f.gate.err = nil
			f.gate.progress = pipeline.Progress{RunID: "protected", Status: "running"}
		}},
		{"parked gate", "active or parked gate", func(_ *testing.T, f *preparedFixture) {
			f.gate.err = nil
			f.gate.progress = pipeline.Progress{RunID: "protected", Status: "awaiting_agent"}
		}},
		{"unread gate", "gate ownership", func(_ *testing.T, f *preparedFixture) { f.gate.err = errors.New("database unreadable") }},
		{"custody", "custody", func(_ *testing.T, f *preparedFixture) { f.gate.custody = pipeline.ErrCustodyHeld }},
		{"not idle", "not idle", func(_ *testing.T, f *preparedFixture) {
			f.service.Options.Dispatch.Idle = func(context.Context, state.TaskMeta) (bool, error) { return false, nil }
		}},
		{"cycle", "cyclic", func(t *testing.T, f *preparedFixture) {
			condition, err := state.NewPauseCondition("dependency", "task:"+f.meta.ID, f.now)
			if err != nil {
				t.Fatal(err)
			}
			if err := state.WriteLifecycle(f.home.State, state.Lifecycle{ID: "package-delivery", Generation: "generation-package", Operation: "pause-delivery", Action: "pause", Phase: "paused", Pause: &condition}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := preparedPackage(t)
			test.change(t, fixture)
			record := fixture.reconcile(t)
			fixture.reopen(t)
			fixture.reconcile(t)
			if calls := fixture.spawner.recorded(); len(calls) != 0 || !strings.Contains(record.Problem, test.reason) {
				t.Fatalf("calls=%v, phase=%s, reason=%q; want %q", calls, record.Phase, record.Problem, test.reason)
			}
			if wakes := fleetWakeRecords(t, fixture.home, "check"); len(wakes) != 1 {
				t.Fatalf("visible refusals=%v, want one durable explanation", wakes)
			}
		})
	}
}

func TestPreparedWaitRechecksBeforeLifecycleAdmission(t *testing.T) {
	for _, change := range []string{"handoff", "ownership", "gate", "dependency finished"} {
		t.Run(change, func(t *testing.T) {
			fixture := preparedPackage(t)
			reads := 0
			fixture.service.Options.PreparedOwnership = func(context.Context, state.TaskMeta) (fleettree.Tree, error) {
				reads++
				if reads == 1 {
					switch change {
					case "handoff":
						writeFile(t, fixture.record.Handoff, "changed while reading")
					case "gate":
						fixture.gate.err = nil
						fixture.gate.progress.Status = "running"
					case "dependency finished":
						fixture.deliver(t)
					}
				}
				tree := fixture.tree
				if reads == 2 && change == "ownership" {
					tree.Children = []fleettree.Node{{Kind: fleettree.KindSubagent, State: fleettree.Working}}
				}
				return tree, nil
			}
			record := fixture.reconcile(t)
			if calls := fixture.spawner.recorded(); len(calls) != 0 {
				t.Fatalf("stale admission called lifecycle: %v, record=%+v", calls, record)
			}
			if change != "dependency finished" && record.Phase != "invalid" {
				t.Fatalf("changed evidence did not invalidate authorization: %+v", record)
			}
		})
	}
}

func (fixture *preparedFixture) deliver(t *testing.T) {
	t.Helper()
	if err := state.WriteOutcome(fixture.home.State, state.Outcome{ID: "package-delivery", Generation: "generation-package", Phase: "done", Evidence: "synthetic delivery", At: fixture.now}); err != nil {
		t.Fatal(err)
	}
}

func TestPreparedWaitClearedBeforePauseRemainsRunning(t *testing.T) {
	fixture := preparedPackage(t)
	fixture.deliver(t)
	for scan := 0; scan < 3; scan++ {
		fixture.reopen(t)
		if record := fixture.reconcile(t); record.Phase != "cleared" {
			t.Fatalf("record=%+v", record)
		}
	}
	if calls := fixture.spawner.recorded(); len(calls) != 0 {
		t.Fatalf("already delivered dependency parked a worker: %v", calls)
	}
}

func TestPreparedWaitFailureIsDurableWithoutRetry(t *testing.T) {
	fixture := preparedPackage(t)
	fixture.spawner.err, fixture.spawner.during = errors.New("synthetic lifecycle failure"), nil
	for scan := 0; scan < 3; scan++ {
		fixture.reopen(t)
		if record := fixture.reconcile(t); record.Phase != "failed" || !strings.Contains(record.Problem, "synthetic lifecycle failure") {
			t.Fatalf("record=%+v", record)
		}
	}
	if calls := fixture.spawner.recorded(); len(calls) != 1 {
		t.Fatalf("failed admission retried: %v", calls)
	}
}

func TestPreparedPauseResumesOnceAfterDependencyDeliveryAndRestart(t *testing.T) {
	for _, isRestarted := range []bool{false, true} {
		t.Run(map[bool]string{false: "live supervisor", true: "reopened supervisor"}[isRestarted], func(t *testing.T) {
			fixture := preparedPackage(t)
			fixture.reconcile(t)
			fixture.deliver(t)
			if isRestarted {
				fixture.reopen(t)
				fixture.reconcile(t)
			}
			for scan := 0; scan < 2; scan++ {
				if _, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, ""); err != nil {
					t.Fatal(err)
				}
				awaitDispatch(t, fixture.service, fixture.spawner, 2)
			}
			calls := fixture.spawner.recorded()
			if len(calls) != 2 || calls[1][0] != "resume" || valueAfter(calls[1], "--operation") != "resume-"+fixture.record.Operation {
				t.Fatalf("calls=%v", calls)
			}
		})
	}
}

func TestPreparedRexCleanupDoesNotInventDelivery(t *testing.T) {
	fixture := preparedPackage(t)
	fixture.deliver(t)
	if err := state.WriteOutcome(fixture.home.State, state.Outcome{ID: "package-delivery", Generation: "generation-package", Phase: "stopped", Reason: "Worktree returned by cleanup", At: fixture.now}); err != nil {
		t.Fatal(err)
	}
	fixture.reconcile(t)
	fixture.reopen(t)
	fixture.reconcile(t)
	if _, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, ""); err != nil {
		t.Fatal(err)
	}
	if calls := fixture.spawner.recorded(); len(calls) != 1 || calls[0][0] != "pause" {
		t.Fatalf("cleanup invented delivery: %v", calls)
	}
	outcome, err := state.ReadOutcome(fixture.home.State, "package-delivery")
	if err != nil || outcome.Phase != "stopped" || outcome.Reason != "Worktree returned by cleanup" {
		t.Fatalf("truthful cleanup outcome overwritten: %+v, %v", outcome, err)
	}
}

func TestPreparedWaitPreservesAdmittedPhaseAcrossLifecycleReadErrors(t *testing.T) {
	for _, phase := range []string{"pause-requested", "paused", "resume-requested"} {
		t.Run(phase, func(t *testing.T) {
			fixture := preparedPackage(t)
			before := fixture.reconcile(t)
			before.Phase = phase
			if err := state.WritePreparedWait(fixture.home.State, before); err != nil {
				t.Fatal(err)
			}
			path := state.LifecyclePath(fixture.home.State, fixture.meta.ID)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, "{")

			for range 2 {
				fixture.reopen(t)
				after := fixture.reconcile(t)
				if after.Problem == "" {
					t.Fatal("unreadable lifecycle was not reported")
				}
				after.Problem = before.Problem
				if after != before {
					t.Fatalf("read error changed admitted state: got %+v, want %+v", after, before)
				}
			}

			writeFile(t, path, string(data))
			fixture.deliver(t)
			wantCalls := 2
			if phase == "resume-requested" {
				wantCalls = 1
			}
			for range 2 {
				fixture.reopen(t)
				fixture.reconcile(t)
				if _, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, ""); err != nil {
					t.Fatal(err)
				}
				if wantCalls == 2 {
					awaitDispatch(t, fixture.service, fixture.spawner, wantCalls)
				}
			}
			if calls := fixture.spawner.recorded(); len(calls) != wantCalls {
				t.Fatalf("calls after evidence recovered=%v, want %d", calls, wantCalls)
			}
		})
	}
}

func TestPreparedResumeAdmissionBlocksRebootComeback(t *testing.T) {
	for _, phase := range []string{"resume-requested", "failed"} {
		for _, isPublished := range []bool{false, true} {
			for _, isQueued := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/published=%t/queued=%t", phase, isPublished, isQueued), func(t *testing.T) {
					fixture := preparedPackage(t)
					record := fixture.reconcile(t)
					record.Phase = phase
					if err := state.WritePreparedWait(fixture.home.State, record); err != nil {
						t.Fatal(err)
					}
					if err := state.WriteLifecycle(fixture.home.State, state.Lifecycle{ID: fixture.meta.ID, Generation: fixture.meta.SpawnGen, Operation: "resume-" + record.Operation, Action: "resume", Phase: "resuming"}); err != nil {
						t.Fatal(err)
					}
					if isPublished {
						fixture.meta.SpawnGen, fixture.meta.ResumeOperation = "resumed-generation", "resume-"+record.Operation
						if err := state.WriteTaskMeta(fixture.home.State, fixture.meta); err != nil {
							t.Fatal(err)
						}
					}
					recorder := &comebackRecorder{}
					fixture.service.Options.Comeback = &Comeback{SignedIn: func() (time.Time, error) { return thisSignIn, nil }, Goblin: recorder.goblin}
					comeback := state.Comeback{SignedIn: lastSignIn}
					if isQueued {
						comeback.SignedIn = thisSignIn
						comeback.Goblins = []state.ComebackEntry{{ID: fixture.meta.ID, Generation: fixture.meta.SpawnGen, State: state.ComebackWaiting}}
					}
					if err := state.WriteComeback(fixture.home.State, comeback); err != nil {
						t.Fatal(err)
					}

					for range 2 {
						fixture.reopen(t)
						if _, _, err := fixture.service.planComeback(fixture.now); err != nil {
							t.Fatal(err)
						}
						if isQueued {
							fixture.service.bringGoblinBack(fixture.service.Options.Comeback, fixture.meta.ID, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte})
						}
					}

					comeback, err := state.ReadComeback(fixture.home.State)
					if err != nil || len(comeback.Goblins) != 1 || comeback.Goblins[0].State != state.ComebackStopped || !strings.Contains(comeback.Goblins[0].Reason, "prepared") {
						t.Fatalf("uncertain prepared admission not held visibly: %+v, %v", comeback, err)
					}
					if calls := recorder.came(); len(calls) != 0 {
						t.Fatalf("reboot retried admitted prepared resume: %v", calls)
					}
				})
			}
		}
	}
}

// A restart that finds an admitted pause or resume still running leaves the
// admission to the controller that holds it, so its completed record is
// recognized for the one next state the dependency delivers.
func TestPreparedTransitionInFlightIsLeftToItsController(t *testing.T) {
	for _, test := range []struct {
		prepared, lifecycle, action string
		isLive                      bool
	}{
		{prepared: "pause-requested", lifecycle: "pausing", action: "pause", isLive: true},
		{prepared: "resume-requested", lifecycle: "resuming", action: "resume", isLive: true},
		{prepared: "pause-requested", lifecycle: "pausing", action: "pause"},
		{prepared: "resume-requested", lifecycle: "resuming", action: "resume"},
	} {
		t.Run(test.prepared+"/"+map[bool]string{true: "controller alive", false: "cut short"}[test.isLive], func(t *testing.T) {
			fixture := preparedPackage(t)
			record := fixture.reconcile(t)
			record.Phase = test.prepared
			if err := state.WritePreparedWait(fixture.home.State, record); err != nil {
				t.Fatal(err)
			}
			transition, err := state.ReadLifecycle(fixture.home.State, fixture.meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			if test.prepared == "resume-requested" {
				transition.Operation = "resume-" + record.Operation
			}
			transition.Action, transition.Phase = test.action, test.lifecycle
			if err := state.WriteLifecycle(fixture.home.State, transition); err != nil {
				t.Fatal(err)
			}
			name := state.LifecycleLockName(fixture.meta.ID)
			if test.isLive {
				if _, err := lock.AcquireExclusiveNamed(fixture.home.State, name); err != nil {
					t.Fatal(err)
				}
			}

			want := test.prepared
			if !test.isLive {
				want = "failed"
			}
			for range 2 {
				fixture.reopen(t)
				got := fixture.reconcile(t)
				if got.Phase != want || (got.Problem == "") != test.isLive {
					t.Fatalf("in-flight transition was not left to its controller: %+v, want %s", got, want)
				}
			}
			if calls := fixture.spawner.recorded(); len(calls) != 1 || calls[0][0] != "pause" {
				t.Fatalf("in-flight transition was retried or stopped: %v", calls)
			}
			if !test.isLive {
				if record, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID); err != nil || record.Phase != "failed" || !strings.Contains(record.Problem, "no completed matching transition") {
					t.Fatalf("cut-short transition is not durable: %+v, %v", record, err)
				}
				return
			}
			if err := lock.ReleaseExclusiveNamed(fixture.home.State, name); err != nil {
				t.Fatal(err)
			}
			transition.Phase = map[string]string{"pause": "paused", "resume": "running"}[test.action]
			if err := state.WriteLifecycle(fixture.home.State, transition); err != nil {
				t.Fatal(err)
			}
			fixture.reopen(t)
			completed := map[string]string{"paused": "paused", "running": "cleared"}[transition.Phase]
			if got := fixture.reconcile(t); got.Phase != completed || got.Problem != "" {
				t.Fatalf("completed transition was not recognized: %+v, want %s", got, completed)
			}
			if test.prepared != "pause-requested" {
				if calls := fixture.spawner.recorded(); len(calls) != 1 {
					t.Fatalf("completed resume dispatched again: %v", calls)
				}
				return
			}
			fixture.deliver(t)
			if _, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, ""); err != nil {
				t.Fatal(err)
			}
			if calls := awaitDispatch(t, fixture.service, fixture.spawner, 2); len(calls) != 2 || calls[1][0] != "resume" || valueAfter(calls[1], "--operation") != "resume-"+record.Operation {
				t.Fatalf("completed pause did not resume once: %v", calls)
			}
		})
	}
}

// An unreadable lifecycle record after an admitted call keeps the admission,
// so a transient read error never spends it: the next scan reconciles the
// outcome the controller published.
func TestPreparedAdmittedTransitionSurvivesUnreadableOutcome(t *testing.T) {
	t.Run("pause", func(t *testing.T) {
		fixture := preparedPackage(t)
		path := state.LifecyclePath(fixture.home.State, fixture.meta.ID)
		admit := fixture.spawner.during
		fixture.spawner.during = func(args []string) {
			admit(args)
			writeFile(t, path, "{")
		}

		record := fixture.reconcile(t)
		if record.Phase != "pause-requested" || !strings.Contains(record.Problem, "unreadable") {
			t.Fatalf("unreadable outcome spent the pause admission: %+v", record)
		}

		transition := state.Lifecycle{ID: fixture.meta.ID, Generation: fixture.meta.SpawnGen, Operation: record.Operation, Action: "pause", Phase: "paused"}
		if err := state.WriteLifecycle(fixture.home.State, transition); err != nil {
			t.Fatal(err)
		}
		if got := fixture.reconcile(t); got.Phase != "paused" || got.Problem != "" {
			t.Fatalf("recovered pause outcome was not recognized: %+v", got)
		}
		if calls := fixture.spawner.recorded(); len(calls) != 1 {
			t.Fatalf("unreadable outcome retried the pause: %v", calls)
		}
	})

	t.Run("resume", func(t *testing.T) {
		fixture := preparedPackage(t)
		fixture.reconcile(t)
		paused, err := state.ReadLifecycle(fixture.home.State, fixture.meta.ID)
		if err != nil {
			t.Fatal(err)
		}
		operation, isAdmitted, err := fixture.service.admitPreparedResume(paused)
		if err != nil || !isAdmitted {
			t.Fatalf("admitted=%t, error=%v", isAdmitted, err)
		}
		writeFile(t, state.LifecyclePath(fixture.home.State, fixture.meta.ID), "{")
		if err := fixture.service.finishPreparedResume(paused, operation, nil); err != nil {
			t.Fatal(err)
		}
		record, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
		if err != nil || record.Phase != "resume-requested" || !strings.Contains(record.Problem, "unreadable") {
			t.Fatalf("unreadable outcome spent the resume admission: %+v, %v", record, err)
		}

		current := paused
		current.Operation, current.Action, current.Phase = operation, "resume", "running"
		if err := state.WriteLifecycle(fixture.home.State, current); err != nil {
			t.Fatal(err)
		}
		if err := fixture.service.finishPreparedResume(paused, operation, nil); err != nil {
			t.Fatal(err)
		}
		if got, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID); err != nil || got.Phase != "cleared" || got.Problem != "" {
			t.Fatalf("recovered resume outcome was not recognized: %+v, %v", got, err)
		}
		if calls := fixture.spawner.recorded(); len(calls) != 1 {
			t.Fatalf("unreadable outcome retried the resume: %v", calls)
		}
	})
}

func assertNoPreparedFailureWake(t *testing.T, directory string) {
	t.Helper()
	pending, err := wake.Pending(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range pending {
		if strings.Contains(record.Detail, "inspect before retrying") {
			t.Fatalf("false prepared failure woke the CEO: %+v", record)
		}
	}
}

// A scan between the scheduler's resume admission and the lifecycle record
// the resume controller writes sees the pause still in place, and must leave
// the admission to the controller rather than call it failed.
func TestPreparedResumeBeforeItsLifecycleRecordIsLeftInFlight(t *testing.T) {
	t.Run("supervisor still dispatching", func(t *testing.T) {
		fixture := preparedPackage(t)
		fixture.reconcile(t)
		fixture.deliver(t)
		admit := fixture.spawner.during
		var during state.PreparedWait
		var duringErr error
		fixture.spawner.during = func(args []string) {
			if args[0] == "resume" {
				duringErr = fixture.service.reconcilePreparedWaits(context.Background(), &fleetWakes{}, fixture.now)
				during, _ = state.ReadPreparedWait(fixture.home.State, fixture.meta.ID)
			}
			admit(args)
		}

		if _, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, ""); err != nil {
			t.Fatal(err)
		}
		calls := awaitDispatch(t, fixture.service, fixture.spawner, 2)

		if duringErr != nil || during.Phase != "resume-requested" || during.Problem != "" {
			t.Fatalf("dispatching resume was not left in flight: %+v, %v", during, duringErr)
		}
		if record, err := state.ReadPreparedWait(fixture.home.State, fixture.meta.ID); err != nil || record.Phase != "cleared" || record.Problem != "" {
			t.Fatalf("completed resume was not recognized: %+v, %v", record, err)
		}
		if len(calls) != 2 || calls[1][0] != "resume" {
			t.Fatalf("resume was not dispatched once: %v", calls)
		}
		assertNoPreparedFailureWake(t, fixture.home.State)
	})

	t.Run("controller holds the lifecycle lock after a restart", func(t *testing.T) {
		fixture := preparedPackage(t)
		fixture.reconcile(t)
		paused, err := state.ReadLifecycle(fixture.home.State, fixture.meta.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, isAdmitted, err := fixture.service.admitPreparedResume(paused); err != nil || !isAdmitted {
			t.Fatalf("admitted=%t, error=%v", isAdmitted, err)
		}
		name := state.LifecycleLockName(fixture.meta.ID)
		if _, err := lock.AcquireExclusiveNamed(fixture.home.State, name); err != nil {
			t.Fatal(err)
		}

		fixture.reopen(t)
		got := fixture.reconcile(t)

		if got.Phase != "resume-requested" || got.Problem != "" {
			t.Fatalf("resume its controller still runs was called failed: %+v", got)
		}
		assertNoPreparedFailureWake(t, fixture.home.State)
		if err := lock.ReleaseExclusiveNamed(fixture.home.State, name); err != nil {
			t.Fatal(err)
		}
		fixture.reopen(t)
		if got := fixture.reconcile(t); got.Phase != "failed" || !strings.Contains(got.Problem, "no completed matching transition") {
			t.Fatalf("cut-short resume is not durable: %+v", got)
		}
		if calls := fixture.spawner.recorded(); len(calls) != 1 {
			t.Fatalf("cut-short resume was retried: %v", calls)
		}
	})
}

// The operator's own Resume of a prepared-paused goblin runs it under another
// lifecycle operation; the prepared signal then governs nothing and must not
// read as a failed admission that blocks recovery.
func TestPreparedPauseSupersededByAnotherLifecycleOperationIsNotFailed(t *testing.T) {
	fixture := preparedPackage(t)
	fixture.reconcile(t)
	fixture.spawner.during([]string{"resume", fixture.meta.ID, "--generation", fixture.meta.SpawnGen, "--operation", "operator-resume", "--reason", "Requested by the operator"})
	if current, err := state.ReadLifecycle(fixture.home.State, fixture.meta.ID); err != nil || current.Operation != "operator-resume" || current.Phase != "running" {
		t.Fatalf("operator resume did not run: %+v, %v", current, err)
	}

	for range 2 {
		fixture.reopen(t)
		got := fixture.reconcile(t)
		if got.Phase != "invalid" || !strings.Contains(got.Problem, "operator-resume") {
			t.Fatalf("superseded prepared pause: %+v", got)
		}
	}

	fixture.deliver(t)
	if _, err := fixture.service.schedule(t.Context(), fixture.now, &fleetWakes{}, Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, Room{Floor: 4 * gigabyte}, ""); err != nil {
		t.Fatal(err)
	}
	if calls := fixture.spawner.recorded(); len(calls) != 1 || calls[0][0] != "pause" {
		t.Fatalf("superseded prepared pause dispatched again: %v", calls)
	}
	meta, err := state.ReadTaskMeta(fixture.home.State, fixture.meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.CheckPreparedComeback(fixture.home.State, meta); err != nil {
		t.Fatalf("superseded prepared pause blocks recovery: %v", err)
	}
	assertNoPreparedFailureWake(t, fixture.home.State)
}

// A line goblins send typed that the board types again (#3337) is input for
// the worker as his message is, so a prepared worker with either waiting on
// the board is not paused.
func TestPreparedWaitHoldsWhileInputWaitsOnTheBoard(t *testing.T) {
	for _, kind := range []string{"message", "send"} {
		t.Run(kind, func(t *testing.T) {
			// Arrange
			fixture := preparedPackage(t)
			fixture.service.Options.Dispatch.Idle = func(context.Context, state.TaskMeta) (bool, error) { return true, nil }
			observation, err := monitor.ReadObservation(fixture.home.State, fixture.meta.ID)
			if err != nil {
				t.Fatal(err)
			}
			observation.Health, observation.Reason = monitor.HealthParked, monitor.AwaitingDecision
			if err := monitor.WriteObservation(fixture.home.State, observation); err != nil {
				t.Fatal(err)
			}
			store, now := fixture.service.Store, time.Now().UTC()
			store.mu.Lock()
			store.db.Actions = append(store.db.Actions, Action{ID: "line-1", Kind: kind, TaskID: fixture.meta.ID, Text: "CEO: merge main first", Status: "queued", CreatedAt: now, UpdatedAt: now})
			saved := store.save()
			store.mu.Unlock()
			if saved != nil {
				t.Fatal(saved)
			}

			// Act
			record := fixture.reconcile(t)

			// Assert
			if record.Phase == "paused" || !strings.Contains(record.Problem, "pending input") {
				t.Errorf("record = %+v; want the worker not paused while its input waits on the board", record)
			}
		})
	}
}

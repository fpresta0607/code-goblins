package train

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/githubtest"
)

func TestARiderKeepsOnlyTheWorkflowsItsPullRequestRunsStarted(t *testing.T) {
	t.Parallel()
	// Arrange: a rider's head holds jobs of two pull_request workflows, a push
	// run's job, the native attestation and an outside app's check.
	job := func(name, workflow, event string) map[string]any {
		return map[string]any{"__typename": "CheckRun", "name": name, "status": "COMPLETED", "conclusion": "SUCCESS", "workflowName": workflow, "event": event}
	}
	data, err := json.Marshal(githubtest.PullRequestNode(map[string]any{"number": 7, "url": "https://github.com/o/r/pull/7", "headRefName": "fix/x", "headRefOid": "c0ffee07", "statusCheckRollup": []any{
		job("lint", "Lint", "pull_request"), job("go (rest)", "CI", "pull_request"), job("plan", "CI", "pull_request"),
		job("deploy", "Deploy", "push"), job(nativeAttestationName, nativeAttestationWorkflow, "pull_request"),
		map[string]any{"__typename": "CheckRun", "name": "GitGuardian Security Checks", "status": "COMPLETED", "conclusion": "SUCCESS"},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	var graph GraphPullRequest
	if err := json.Unmarshal(data, &graph); err != nil {
		t.Fatal(err)
	}

	// Act
	workflows := graph.PullRequest().Workflows

	// Assert
	if !slices.Equal(workflows, []string{"CI", "Lint"}) {
		t.Fatalf("workflows %q, want CI and Lint alone", workflows)
	}
}

// ciJob is a job of the CI workflow run w, as the check rollup lists it.
func ciJob(w *workflow, name, conclusion string) Check {
	return Check{Kind: "CheckRun", Name: name, Status: "COMPLETED", Conclusion: conclusion, WorkflowName: "CI", DetailsURL: fmt.Sprintf("https://github.com/o/r/actions/runs/%d/job/%d", w.id, w.id*100+len(name))}
}

// startGreenProofTrain starts a train of one rider, pull request 11, whose
// own run carried the CI workflow when hasWorkflow is set, as a rider of a
// record from before riders kept their workflows did not. The fake's own
// check plays an outside app's, such as GitGuardian's, which no workflow
// run stands behind.
func startGreenProofTrain(t *testing.T, hasWorkflow bool) (*scratch, *fakeGitHub, Engine, Train) {
	t.Helper()
	s := newScratch(t)
	gh := newFakeGitHub(s)
	rider := gh.open(11, "feat/a", s.branch("feat/a", "a.txt", "a\n"))
	if hasWorkflow {
		rider.Checks = append(rider.Checks, Check{Kind: "CheckRun", Name: "go (rest)", Status: "COMPLETED", Conclusion: "SUCCESS", WorkflowName: "CI"})
		rider.Workflows = []string{"CI"}
	}
	riders, _ := Riders([]PullRequest{rider}, "main", fleetAccount, goblinsFor(rider), nil)
	engine := s.engine(gh)
	started, err := engine.Start(context.Background(), s.repository(), riders)
	if err != nil {
		t.Fatal(err)
	}
	gh.readiness = "BLOCKED"
	return s, gh, engine, started
}

// stepUntilFinished steps the train id at most times times, until it is over.
func stepUntilFinished(s *scratch, engine Engine, id string, times int) Train {
	var stepped Train
	for range times {
		if stepped = s.step(engine, id); stepped.IsFinished() {
			break
		}
	}
	return stepped
}

func TestATrainLandsOnceItsWorkflowChecksRegisterAfterAnOutsideAppCheck(t *testing.T) {
	t.Parallel()
	// Arrange: seconds after the push only the outside app's check has
	// finished, and no job of the riders' CI workflow exists yet (#2612, #2741).
	s, gh, engine, started := startGreenProofTrain(t, true)
	early := s.step(engine, started.ID)
	w := gh.workflowOf(started.Head)
	w.extra = []Check{ciJob(w, "plan", "SUCCESS"), ciJob(w, "go (rest)", "SUCCESS")}
	gh.readiness = "CLEAN"

	// Act
	landed := stepUntilFinished(s, engine, started.ID, 3)

	// Assert
	if run := early.History[0]; len(run.Passed) != 0 || run.MergeHold != "" {
		t.Fatalf("run %+v: an outside app's check alone was kept as the green proof", run)
	}
	if landed.State != StateLanded || len(landed.History[0].Passed) != 3 || len(gh.merged) != 1 {
		t.Fatalf("train %+v, merged %v: want it landed on its whole green CI", landed, gh.merged)
	}
}

func TestATrainReadsAPlanJobAloneAsPendingAndItsFailedMatrixJobAsAFailure(t *testing.T) {
	t.Parallel()
	// Arrange: CI's plan job finished, and its run has yet to create the
	// matrix jobs the plan decides.
	s, gh, engine, started := startGreenProofTrain(t, true)
	w := gh.workflowOf(started.Head)
	w.extra, w.running = []Check{ciJob(w, "plan", "SUCCESS")}, []string{"CI"}
	early := s.step(engine, started.ID)
	w.extra, w.running, w.isRunRed = append(w.extra, ciJob(w, "go (rest)", "FAILURE")), nil, true

	// Act
	failed := stepUntilFinished(s, engine, started.ID, 4)

	// Assert
	if run := early.History[0]; len(run.Passed) != 0 || run.MergeHold != "" {
		t.Fatalf("run %+v: a plan job alone was kept as the green proof", run)
	}
	if run := failed.History[0]; run.Result != RunFailed || run.MergeHold != "" || len(gh.rerunCalls()) != 1 || len(gh.mergeCalls()) != 0 {
		t.Fatalf("run %+v, reruns %v, merges %v: want a red run tried again once and then failed", run, gh.rerunCalls(), gh.mergeCalls())
	}
}

func TestAHeldTrainTakesALargerSetOverItsGreenProof(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		conclusion string
		state      string
		result     string
	}{
		{"all green lands", "SUCCESS", StateLanded, RunLanded},
		{"a red one fails the run", "FAILURE", StateStopped, RunFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			// Arrange: a rider whose record names no workflow lets the outside
			// app's check alone become the green proof, held while GitHub
			// waits on the checks it requires.
			s, gh, engine, started := startGreenProofTrain(t, false)
			held := s.step(engine, started.ID)
			if len(held.History[0].Passed) != 1 || held.History[0].MergeHold == "" {
				t.Fatalf("run %+v: want a held one-check proof to start from", held.History[0])
			}
			w := gh.workflowOf(started.Head)
			w.extra, w.isRunRed = []Check{ciJob(w, "go (rest)", test.conclusion)}, test.conclusion == "FAILURE"
			gh.readiness = "CLEAN"

			// Act
			ended := stepUntilFinished(s, engine, started.ID, 4)

			// Assert
			if ended.State != test.state || ended.History[0].Result != test.result {
				t.Fatalf("train %s, run %+v: want %s with its run %s", ended.State, ended.History[0], test.state, test.result)
			}
		})
	}
}

func TestAHeldTrainMergedByHandWhileItsEarlyProofIsJudgedAfreshLands(t *testing.T) {
	t.Parallel()
	// Arrange: the early proof is dropped while a workflow job still runs,
	// and the CEO merges the held train's pull request by hand meanwhile.
	s, gh, engine, started := startGreenProofTrain(t, false)
	s.step(engine, started.ID)
	w := gh.workflowOf(started.Head)
	running := ciJob(w, "go (rest)", "")
	running.Status = "IN_PROGRESS"
	w.extra = []Check{running}
	judged := s.step(engine, started.ID)
	if _, err := gh.mergeTrain([]string{"pr", "merge", started.PR, "--merge", "--match-head-commit", started.Head}); err != nil {
		t.Fatal(err)
	}

	// Act
	landed := s.step(engine, started.ID)

	// Assert
	if len(judged.History[0].Passed) != 0 || judged.History[0].MergeHold == "" {
		t.Fatalf("run %+v: want the early proof dropped and the hold kept", judged.History[0])
	}
	if landed.State != StateLanded || landed.Cars[0].State != CarLanded || len(gh.closed) != 0 || len(gh.mergeCalls()) != 0 {
		t.Fatalf("train %s, cars %+v, closed %v, merges %v: want the hand merge reconciled as a landing", landed.State, landed.Cars, gh.closed, gh.mergeCalls())
	}
}

func TestANativeTrainTakesALargerGreenSetAndItsPROnlyCheckAgain(t *testing.T) {
	t.Parallel()
	// Arrange: a native train held at BLOCKED on a proof taken before a
	// source check registered.
	s, gh, engine, started, _ := nativeTrain(t)
	gh.readiness = "BLOCKED"
	held := s.step(engine, started.ID)
	if len(held.History[0].Passed) != 1 || len(held.History[0].PRChecks) != 1 || held.History[0].MergeHold == "" {
		t.Fatalf("run %+v: want a held proof with its excluded PR-only check", held.History[0])
	}
	w := gh.workflowOf(started.Head)
	w.extra = append(w.extra, Check{Kind: "CheckRun", Name: "late", Status: "COMPLETED", Conclusion: "SUCCESS"})
	gh.readiness = "UNSTABLE"

	// Act
	landed := s.step(engine, started.ID)

	// Assert
	if run := landed.History[0]; landed.State != StateLanded || len(run.Passed) != 2 || len(run.PRChecks) != 1 || len(gh.merged) == 0 {
		t.Fatalf("train %s, run %+v: want the larger proof with its PR-only check taken again and landed", landed.State, run)
	}
}

func TestAHoldNoteCountsWhatDiffersBetweenTheGreenProofAndTheChecks(t *testing.T) {
	t.Parallel()
	// Arrange: the proof's one check ran again, and a workflow job joined it.
	s, gh, engine, started := startGreenProofTrain(t, false)
	s.step(engine, started.ID)
	w := gh.workflowOf(started.Head)
	w.id++
	w.extra = []Check{ciJob(w, "go (rest)", "SUCCESS")}

	// Act
	held := s.step(engine, started.ID)

	// Assert
	want := "the checks no longer match the green proof: it holds 1, the head 2, with 1 of its own changed or gone and 2 new"
	if !strings.Contains(held.Note, want) || held.IsFinished() || len(gh.mergeCalls()) != 0 {
		t.Fatalf("note %q: want it held, saying %q", held.Note, want)
	}
}

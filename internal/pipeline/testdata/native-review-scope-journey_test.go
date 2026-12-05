package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kunchenguid/no-mistakes/internal/agent"
	"github.com/kunchenguid/no-mistakes/internal/config"
	"github.com/kunchenguid/no-mistakes/internal/db"
	"github.com/kunchenguid/no-mistakes/internal/git"
	"github.com/kunchenguid/no-mistakes/internal/ipc"
	"github.com/kunchenguid/no-mistakes/internal/paths"
	"github.com/kunchenguid/no-mistakes/internal/pipeline"
	"github.com/kunchenguid/no-mistakes/internal/pipeline/steps"
	"github.com/kunchenguid/no-mistakes/internal/types"
)

// Overlay this fixture into native's internal/daemon package at the installed
// CLI's commit and pass the compiled test to TestPipelineScopeDecisionNativeFixture.
func TestControllerMixedReviewScopeJourney(t *testing.T) {
	ready := os.Getenv("GOBLINS_REVIEW_SCOPE_FIXTURE_READY")
	if ready == "" {
		t.Fatal("requires the managed Review fixture's readiness path")
	}
	root, err := os.MkdirTemp("", "scope")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	p := paths.WithRoot(root)
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(p.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	repo, base := setupTestGitRepo(t, p, database, "mixed-review")
	gitCmd(t, repo.WorkingPath, "config", "url."+filepath.ToSlash(p.RepoDir(repo.ID))+".insteadOf", repo.UpstreamURL)
	worktree := filepath.Join(t.TempDir(), "feature")
	gitCmd(t, repo.WorkingPath, "worktree", "add", "-b", "feature", worktree, base)
	gitCmd(t, worktree, "commit", "--allow-empty", "-m", "feature")
	head := gitOutput(t, worktree, "rev-parse", "HEAD")
	run, err := database.InsertRun(repo.ID, "feature", head, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateRunStatus(run.ID, types.RunRunning); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{TrustedConfigSHA: "fixture-trusted", Commands: config.Commands{Test: "git diff --check HEAD^ HEAD"}}
	parked := make(chan struct{}, 1)
	manager := NewRunManager(database, p, nil)
	executor := pipeline.NewExecutor(database, p, cfg, mixedScopeTestAgent{}, []pipeline.Step{mixedScopeReview{}, &steps.TestStep{}}, func(event ipc.Event) {
		manager.broadcast(event)
		if event.Type == ipc.EventStepCompleted && event.StepName != nil && *event.StepName == types.StepReview && event.Status != nil && *event.Status == string(types.StepStatusAwaitingApproval) {
			parked <- struct{}{}
		}
	})
	manager.executors[run.ID] = executor
	server := ipc.NewServer()
	registerHandlers(server, manager, database, func() {})
	if err := server.Listen(p.Socket()); err != nil {
		t.Fatal(err)
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.ServeReady() }()
	defer func() { server.Close(); <-serverDone }()
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	done := make(chan error, 1)
	exited := make(chan struct{})
	go func() { defer close(exited); done <- executor.Execute(ctx, run, repo, worktree) }()
	defer func() { cancel(); <-exited }()
	select {
	case <-parked:
	case err := <-done:
		t.Fatalf("Review did not park: %v", err)
	case <-ctx.Done():
		t.Fatal("Review did not park before timeout")
	}
	binding, err := json.Marshal(map[string]string{"root": root, "project": repo.WorkingPath, "worktree": worktree, "run": run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ready+".tmp", binding, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(ready+".tmp", ready); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("verification did not finish")
	}
	decisions, err := database.GetReviewScopeDecisions(run.ID)
	if err != nil || len(decisions) != 1 || decisions[0].Finding.ID != "bug" || decisions[0].DecisionID != "notify-task-7" || decisions[0].SourceHeadSHA != head || decisions[0].SourceBaseSHA != base || decisions[0].TrustedConfigSHA != "fixture-trusted" {
		t.Fatalf("durable scope decisions: %+v, %v", decisions, err)
	}
	results, err := database.GetStepsByRun(run.ID)
	if err != nil || len(results) != 2 || results[1].StepName != types.StepTest || results[1].Status != types.StepStatusCompleted {
		t.Fatalf("independent Test did not complete: %+v, %v", results, err)
	}
	rounds, err := database.GetRoundsByStep(results[0].ID)
	var selected []string
	if err != nil || len(rounds) != 2 || rounds[0].SelectedFindingIDs == nil || json.Unmarshal([]byte(*rounds[0].SelectedFindingIDs), &selected) != nil || !slices.Equal(selected, []string{"bug", "scrollback", "retry"}) {
		t.Fatalf("Review did not spend exactly one repair on the full selection: %v, %v", selected, err)
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("controller did not confirm the native receipt")
		case <-ticker.C:
			if _, err := os.Stat(ready + ".confirmed"); err == nil {
				return
			} else if !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
	}
}

type mixedScopeTestAgent struct{}

func (mixedScopeTestAgent) Name() string { return "fixture" }
func (mixedScopeTestAgent) Close() error { return nil }

func (mixedScopeTestAgent) Run(ctx context.Context, opts agent.RunOpts) (*agent.Result, error) {
	if !strings.Contains(opts.Prompt, "Repair exactly the retained Review requirement.") {
		return nil, fmt.Errorf("verification did not receive the accepted scope")
	}
	for _, id := range []string{"bug", "scrollback", "retry"} {
		got, err := git.Run(ctx, opts.CWD, "show", "HEAD:"+id+".txt")
		if err != nil || strings.TrimSpace(got) != "repaired "+id {
			return nil, fmt.Errorf("missing committed repair for %s: %v", id, err)
		}
	}
	return &agent.Result{Output: json.RawMessage(`{"findings":[],"summary":"","tested":["git show HEAD"],"testing_summary":"Read every committed repair","artifacts":[],"scenarios":[{"name":"Every selected finding is repaired","result":"pass","live":true,"evidence":"Read bug.txt, scrollback.txt and retry.txt from the repaired commit","reason":""}],"verdict":"go"}`)}, nil
}

type mixedScopeReview struct{}

func (mixedScopeReview) Name() types.StepName { return types.StepReview }

func (mixedScopeReview) Execute(step *pipeline.StepContext) (*pipeline.StepOutcome, error) {
	if !step.Fixing {
		const findings = `{"findings":[{"id":"bug","file":"bug.txt","severity":"error","action":"ask-user","description":"Restore approved scope."},{"id":"scrollback","file":"scrollback.txt","severity":"error","action":"auto-fix","description":"Repair scrollback."},{"id":"retry","file":"retry.txt","severity":"error","action":"auto-fix","description":"Repair retry."}]}`
		return &pipeline.StepOutcome{NeedsApproval: true, Findings: findings, ReviewApprovedHeadSHA: step.Run.HeadSHA}, nil
	}
	selected, err := types.ParseFindingsJSON(step.PreviousFindings)
	if err != nil {
		return nil, err
	}
	var reviewedPaths []string
	for _, finding := range selected.Items {
		path := finding.File
		if err := os.WriteFile(filepath.Join(step.WorkDir, path), []byte(fmt.Sprintf("repaired %s\n", finding.ID)), 0o600); err != nil {
			return nil, err
		}
		if _, err := git.Run(step.Ctx, step.WorkDir, "add", path); err != nil {
			return nil, err
		}
		reviewedPaths = append(reviewedPaths, path)
	}
	if _, err := git.Run(step.Ctx, step.WorkDir, "commit", "-m", "repair selected findings"); err != nil {
		return nil, err
	}
	head, err := git.HeadSHA(step.Ctx, step.WorkDir)
	return &pipeline.StepOutcome{Findings: `{"findings":[]}`, ReviewApprovedHeadSHA: head, ReviewedPaths: reviewedPaths, ReviewablePaths: reviewedPaths}, err
}

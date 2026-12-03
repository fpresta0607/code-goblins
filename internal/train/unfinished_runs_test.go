package train

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/githubtest"
)

// unfinishedPull is pull request 7 at head d6e1d19c, whose CI run 42671310647
// concluded suite with two jobs created, both green, as gh pr view printed it.
func unfinishedPull(suite string) map[string]any {
	job := func(name string) map[string]any {
		return map[string]any{"__typename": "CheckRun", "name": name, "status": "COMPLETED", "conclusion": "SUCCESS", "detailsUrl": "https://github.com/o/r/actions/runs/42671310647/job/1", "workflowName": "CI", "workflowId": 5, "workflowRunId": 42671310647, "event": "pull_request", "branch": "fix/x", "suiteStatus": "COMPLETED", "suiteConclusion": suite, "workflowRunUrl": "https://github.com/o/r/actions/runs/42671310647"}
	}
	checks := []any{job("lint"), job("test (ubuntu-latest)")}
	return githubtest.PullRequestNode(map[string]any{"number": 7, "url": "https://github.com/o/r/pull/7", "state": "OPEN", "headRefName": "fix/x", "headRefOid": "d6e1d19c", "baseRefName": "main", "mergeable": "MERGEABLE", "author": map[string]any{"login": "fleet"}, "associatedPullRequests": []any{7}, "statusCheckRollup": checks})
}

// A CI run that GitHub concluded failure, cancelled or startup_failure while
// every job it created passed never created the rest, as in the GitHub
// Actions outage of 2026-11-09 (#2229): its pull request does not ride, the
// train's CI reads as still pending, so the train waits for a rerun or its
// deadline, and its own run proves nothing. A run that concluded success is
// no such run.
func TestARunThatDidNotCreateEveryJobProvesNothingToATrain(t *testing.T) {
	for _, test := range []struct {
		name         string
		suite        string
		isUnfinished bool
	}{
		{"a run that concluded failure", "FAILURE", true},
		{"a run that was cancelled", "CANCELLED", true},
		{"a run that failed to start some jobs", "STARTUP_FAILURE", true},
		{"a run that concluded success", "SUCCESS", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			node := unfinishedPull(test.suite)
			data, err := json.Marshal(node)
			if err != nil {
				t.Fatal(err)
			}
			var raw GraphPullRequest
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			client := githubtest.Client(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query, _, err := githubtest.Query(r)
				if err != nil {
					t.Fatal(err)
				}
				repository := map[string]any{"pullRequest": raw}
				if strings.Contains(query, "pullRequests(") {
					repository = map[string]any{"pullRequests": map[string]any{"nodes": []GraphPullRequest{raw}}}
				}
				githubtest.Answer(w, map[string]any{"repository": repository})
			}))

			// Act
			listed, err := ListPullRequests(context.Background(), client, "o/r", "main", "")
			if err != nil || len(listed) != 1 {
				t.Fatalf("listed %v, %v", listed, err)
			}
			pr := listed[0].PullRequest()
			riders, left := Riders([]PullRequest{pr}, "main", "fleet", goblinsFor(pr), nil)
			outcome, _, _, _, ciErr := (Engine{GitHub: client}).ci(context.Background(), Train{PR: raw.URL, Head: raw.HeadRefOid})

			// Assert
			if !test.isUnfinished {
				if len(pr.UnfinishedRuns) != 0 || len(riders) != 1 || outcome != "passed" || ciErr != nil {
					t.Fatalf("unfinished %q, riders %v, left %q, CI %s %v, want a green head that rides", pr.UnfinishedRuns, riders, left, outcome, ciErr)
				}
				return
			}
			if len(pr.UnfinishedRuns) != 1 || !strings.Contains(pr.UnfinishedRuns[0], "CI run CI did not create every job") || !strings.Contains(pr.UnfinishedRuns[0], "actions/runs/42671310647") {
				t.Fatalf("unfinished runs = %q, want CI run 42671310647 named", pr.UnfinishedRuns)
			}
			if len(riders) != 0 || len(left) != 1 || !strings.Contains(left[0], "did not create every job") {
				t.Fatalf("riders %v, left %q, want it left out because its run did not create every job", riders, left)
			}
			if outcome != "pending" || ciErr != nil {
				t.Fatalf("the train's CI read %s, %v, want it pending because the run did not create every job", outcome, ciErr)
			}
			if proof, _, _ := (Engine{GitHub: client}).ownRun(context.Background(), Train{}, Car{URL: raw.URL, Head: raw.HeadRefOid}, raw.HeadRefOid); proof != "" {
				t.Fatalf("own run proof %q, want none", proof)
			}
		})
	}
}

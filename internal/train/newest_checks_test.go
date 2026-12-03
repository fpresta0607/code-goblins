package train

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/githubtest"
)

// trainCheck is a check run of pull request 7's head branch fix/x, in the
// shape gh pr view printed it, from pull_request run of the workflow of
// workflowID.
func trainCheck(name string, workflowID, run int, conclusion string) map[string]any {
	return map[string]any{"__typename": "CheckRun", "name": name, "status": "COMPLETED", "conclusion": conclusion, "workflowName": "go", "workflowId": workflowID, "workflowRunId": run, "event": "pull_request", "branch": "fix/x", "suiteStatus": "COMPLETED", "suiteConclusion": conclusion}
}

// The merge train judges each check by its newest pull_request run, as the
// merge gate and ci_finished do (#3156): a run cancelled once a newer one
// started on the same head, as #3195's run 46936447674 was, kept a green
// pull request off nine trains. A run cancelled before any job began keeps
// its matrix jobs' names unexpanded, such as go (${{ matrix.shard }}), as
// #3268's did, so a later run's job of that name, expanded, replaces it, and
// none of that run's other jobs does. A
// newer run's failure still keeps a pull request off, and so does an older
// run's while the head branch is not this pull request's alone, or while no
// later run of a cancelled run's workflow ran.
func TestATrainJudgesEachCheckByItsNewestRun(t *testing.T) {
	for _, test := range []struct {
		name       string
		associated []any
		checks     []any
		isGreen    bool
	}{
		{"a cancelled older run beside a green newer run", []any{7},
			[]any{trainCheck("test", 5, 100, "CANCELLED"), trainCheck("test", 5, 200, "SUCCESS")}, true},
		{"a failed older run beside a green newer run", []any{7},
			[]any{trainCheck("test", 5, 100, "FAILURE"), trainCheck("test", 5, 200, "SUCCESS")}, true},
		{"a run cancelled before any job began beside a green newer run", []any{7},
			[]any{trainCheck("go (${{ matrix.shard }})", 5, 100, "CANCELLED"), trainCheck("go (rest)", 5, 200, "SUCCESS"), trainCheck("go (supervisor-1)", 5, 200, "SUCCESS")}, true},
		{"a green older run beside a failed newer run", []any{7},
			[]any{trainCheck("test", 5, 100, "SUCCESS"), trainCheck("test", 5, 200, "FAILURE")}, false},
		{"a run cancelled before any job began beside a later run whose matrix jobs have not registered", []any{7},
			[]any{trainCheck("go (${{ matrix.shard }})", 5, 100, "CANCELLED"), trainCheck("lint", 5, 200, "SUCCESS")}, false},
		{"a run cancelled before any job began with no later run of its workflow", []any{7},
			[]any{trainCheck("go (${{ matrix.shard }})", 5, 100, "CANCELLED"), trainCheck("lint", 6, 200, "SUCCESS")}, false},
		{"a cancelled older run while another pull request shares the head branch", []any{7, 8},
			[]any{trainCheck("test", 5, 100, "CANCELLED"), trainCheck("test", 5, 200, "SUCCESS")}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			data, err := json.Marshal(githubtest.PullRequestNode(map[string]any{"number": 7, "url": "https://github.com/o/r/pull/7", "state": "OPEN", "headRefName": "fix/x", "headRefOid": "c0ffee07", "baseRefName": "main", "mergeable": "MERGEABLE", "author": map[string]any{"login": "fleet"}, "associatedPullRequests": test.associated, "statusCheckRollup": test.checks}))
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
			if ciErr != nil {
				t.Fatal(ciErr)
			}
			if test.isGreen && (len(riders) != 1 || outcome != "passed") {
				t.Fatalf("riders %v, left %q, train CI %s, want a green head that rides", riders, left, outcome)
			}
			if !test.isGreen && (len(riders) != 0 || len(left) != 1 || !strings.Contains(left[0], "its checks failed") || outcome != "failed") {
				t.Fatalf("riders %v, left %q, train CI %s, want it left off because its checks failed", riders, left, outcome)
			}
		})
	}
}

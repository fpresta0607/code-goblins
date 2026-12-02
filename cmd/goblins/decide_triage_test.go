package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/decide"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
	"github.com/fpresta0607/code-goblins/internal/triage"
)

// triageGitHub answers the triage case of acme/widgets#7, with one merged
// pull request and one open neighbour, and keeps every query asked.
func triageGitHub(t *testing.T, queries *[]string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		query, _, err := githubtest.Query(request)
		if err != nil {
			t.Error(err)
			return
		}
		*queries = append(*queries, query)
		if strings.Contains(query, "search(") {
			githubtest.Answer(w, map[string]any{"search": map[string]any{"nodes": []map[string]any{{"number": 3, "title": "Sort the list by name", "state": "OPEN"}}}})
			return
		}
		pull := map[string]any{"number": 9, "title": "fix(list): sort by name", "body": "sorts by name", "merged": true, "mergedAt": "2026-11-30T10:00:00Z", "repository": map[string]string{"nameWithOwner": "acme/widgets"}, "files": map[string]any{"nodes": []any{}}}
		githubtest.Answer(w, map[string]any{"repository": map[string]any{"issue": map[string]any{
			"number": 7, "title": "The list sorts by id", "body": "It should sort by name.", "state": "OPEN",
			"closedByPullRequestsReferences": map[string]any{"nodes": []any{}},
			"timelineItems":                  map[string]any{"nodes": []any{map[string]any{"source": pull}}},
		}}})
	})
}

func TestDecideTriageProposesWhatToReadAndChangesNothing(t *testing.T) {
	for _, test := range []struct {
		name       string
		value      string
		certainty  float64
		wantExit   int
		wantOutput string
	}{
		{name: "already fixed", value: "already_fixed", certainty: 0.9, wantExit: 0, wantOutput: "triage: already_fixed (test/model-served, certainty 0.90): a proposal only, read #9 against the issue before closing it\n"},
		{name: "a duplicate", value: "duplicate", certainty: 0.85, wantExit: 0, wantOutput: "triage: duplicate (test/model-served, certainty 0.85): a proposal only, read #3 against the issue before closing it\n"},
		{name: "still open", value: "open", certainty: 0.95, wantExit: 0, wantOutput: "triage: open (test/model-served, certainty 0.95)\n"},
		{name: "below the triage floor", value: "already_fixed", certainty: 0.7, wantExit: 3, wantOutput: "triage: none, test/model-served's already_fixed at certainty 0.70 is below 0.80\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			model, calls := decideStub(t, test.value, test.certainty)
			t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
			writeTestFile(t, filepath.Join(h.Data, "routing.json"), `{"decide":{"model":"test/model","key_env":"GOBLINS_DECIDE_TEST_KEY","base_url":"`+model.URL+`"}}`)
			var queries []string
			runtime := testCommandRuntimeForHome(h)
			runtime.githubAPI = githubtest.Client(triageGitHub(t, &queries))

			// Act
			exit, stdout, stderr := runDecideCommand(t, runtime, "triage", "acme/widgets#7")

			// Assert
			if exit != test.wantExit || stdout != test.wantOutput || stderr != "" || len(*calls) != 1 {
				t.Errorf("exit %d, stdout %q, stderr %q after %d calls; want %d and %q", exit, stdout, stderr, len(*calls), test.wantExit, test.wantOutput)
			}
			for _, query := range queries {
				if strings.Contains(query, "mutation") {
					t.Errorf("query %q changes GitHub, want reads only", query)
				}
			}
		})
	}
}

func TestDecideTriageRefusesWhatIsNoIssueReference(t *testing.T) {
	for _, args := range [][]string{{"triage"}, {"triage", "widgets#7"}, {"triage", "acme/widgets#0"}, {"triage", "acme/widgets"}, {"triage", "acme/widgets#7", "extra"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			// Arrange
			h := testHome(t)

			// Act
			exit, _, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), args...)

			// Assert
			if exit != 2 || !strings.Contains(stderr, "usage: goblins decide") {
				t.Errorf("exit %d, stderr %q; want the usage", exit, stderr)
			}
		})
	}
}

func TestSayTriageSendsTheReaderToTheHistoryWhenNothingWasListed(t *testing.T) {
	for _, value := range []string{triage.AlreadyFixed, triage.Duplicate} {
		t.Run(value, func(t *testing.T) {
			// Arrange
			answer := decide.Answer{Outcome: decide.Answered, Value: value, Proposed: value, Certainty: 0.9, Model: "test/model"}

			// Act
			said := sayTriage(triage.Case{Repository: "acme/widgets", Number: 7}, answer)

			// Assert
			if want := "triage: " + value + " (test/model, certainty 0.90): a proposal only, with nothing listed to read against the issue, so read its history before closing it"; said != want {
				t.Errorf("said %q, want %q", said, want)
			}
		})
	}
}

package main

import (
	"encoding/json"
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

// triageSent is what goblins decide triage sends about acme/widgets#7 as
// triageGitHub answers it.
const triageSent = "Issue acme/widgets#7: The list sorts by id\n\nIt should sort by name.\n\n" +
	"Merged pull requests that mention it:\n\n#9, merged 2026-11-30T10:00:00Z: fix(list): sort by name\nsorts by name\n\n" +
	"Issues nearest it by its words:\n#3 (open): Sort the list by name\n"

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
			records, err := decide.ReadRecords(filepath.Join(h.State, "decide", "calls.jsonl"))

			// Assert
			if exit != test.wantExit || stdout != test.wantOutput || stderr != "" || len(*calls) != 1 {
				t.Fatalf("exit %d, stdout %q, stderr %q after %d calls; want %d and %q", exit, stdout, stderr, len(*calls), test.wantExit, test.wantOutput)
			}
			if (*calls)[0] != triageSent {
				t.Errorf("sent %q, want the case %q", (*calls)[0], triageSent)
			}
			if err != nil || len(records) != 1 || records[0].Use != "triage" || records[0].Item != "acme/widgets#7" || records[0].Input != decide.InputHash(triage.Question(), triageSent) {
				t.Errorf("records = %+v, %v; want one triage record of acme/widgets#7 with the hash of what was sent", records, err)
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

func TestDecideScoreTriageSendsEachCaseAsTriageWouldAndHoldsARecordedAnswerToTheTriageFloor(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, asked := decideStub(t, "open", 0.9)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	fixedCase := `{"repository":"acme/widgets","number":7,"title":"The list sorts by id","body":"It should sort by name.","merged_pull_requests":[{"number":9,"title":"fix(list): sort by name","merged_at":"2026-11-30T10:00:00Z","body":"Fixes #7 by sorting on the name.","files":["list.go"]}],"similar_issues":[]}`
	fixedSent := "Issue acme/widgets#7: The list sorts by id\n\nIt should sort by name.\n\n" +
		"Merged pull requests that mention it:\n\n#9, merged 2026-11-30T10:00:00Z: fix(list): sort by name\nFiles: list.go\n[closing reference removed] by sorting on the name.\n\n" +
		"Issues nearest it by its words:\nnone\n"
	openCase := `{"repository":"acme/widgets","number":8,"title":"The list loses its filter","body":"It forgets the filter on reload."}`
	openSent := "Issue acme/widgets#8: The list loses its filter\n\nIt forgets the filter on reload.\n\n" +
		"Merged pull requests that mention it:\nnone\n\n" +
		"Issues nearest it by its words:\nnone\n"
	var lines []string
	for _, item := range []decide.Item{{ID: "fixed", Input: fixedCase, Label: triage.AlreadyFixed}, {ID: "open", Input: openCase, Label: triage.Open}} {
		line, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(line))
	}
	set := filepath.Join(h.Root, "triage.jsonl")
	writeTestFile(t, set, strings.Join(lines, "\n")+"\n")
	record := filepath.Join(h.Root, "calls.jsonl")
	recorded := decide.Answer{Outcome: decide.Abstained, Proposed: triage.AlreadyFixed, Certainty: 0.7, Model: "test/model"}
	if err := decide.Append(record, decide.Record{Use: "triage", Input: decide.InputHash(triage.Question(), fixedSent), Item: "fixed", Asked: "test/model", Answer: recorded}); err != nil {
		t.Fatal(err)
	}

	// Act
	exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "score", "triage", "--set", set, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--budget-usd", "1", "--worst-usd", "0.25", "--base-url", server.URL)

	// Assert
	if exit != 0 || stderr != "" || len(*asked) != 1 {
		t.Fatalf("exit %d, stderr %q after %d calls; want only the unrecorded case asked", exit, stderr, len(*asked))
	}
	if (*asked)[0] != openSent {
		t.Errorf("sent %q, want the case as triage sends it %q", (*asked)[0], openSent)
	}
	for _, want := range []string{"triage, test/model, 2 items\n", "answered 1 (right 1, 100%), abstained 1, failed 0\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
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

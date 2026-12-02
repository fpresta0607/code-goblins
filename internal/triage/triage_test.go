package triage

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStateShowsTheIssueItsMergedPullRequestsAndItsNeighboursWithClosingKeywordsRemoved(t *testing.T) {
	// Arrange
	c := Case{
		Repository: "acme/widgets", Number: 7, Title: "The list sorts by id", Body: "It should sort by name.",
		MergedPullRequests: []PullRequest{{Number: 9, Title: "fix(list): sort by name", MergedAt: "2026-11-30T10:00:00Z", Body: "Fixes #7 by sorting on the name.", Files: []string{"list.go", "list_test.go"}}},
		SimilarIssues:      []Issue{{Number: 3, Title: "Sort the list by name", State: "OPEN"}},
	}

	// Act
	state := c.State()

	// Assert
	for _, want := range []string{
		"Issue acme/widgets#7: The list sorts by id\n\nIt should sort by name.\n",
		"#9, merged 2026-11-30T10:00:00Z: fix(list): sort by name\nFiles: list.go, list_test.go\n[closing reference removed] by sorting on the name.\n",
		"#3 (open): Sort the list by name\n",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("state = %q, want it to hold %q", state, want)
		}
	}
	if strings.Contains(state, "Fixes #7") {
		t.Errorf("state = %q, want the closing keyword removed", state)
	}
}

func TestStateCutsWhatADecisionDoesNotNeed(t *testing.T) {
	// Arrange
	var pulls []PullRequest
	for number := 1; number <= maxPulls+2; number++ {
		pulls = append(pulls, PullRequest{Number: 100 + number, Title: "a pull request", Body: strings.Repeat("b", pullBodyLimit+10)})
	}
	var similar []Issue
	for number := 1; number <= maxSimilar+2; number++ {
		similar = append(similar, Issue{Number: 200 + number, Title: "an issue", State: "OPEN"})
	}
	c := Case{Repository: "acme/widgets", Number: 7, Title: "t", Body: strings.Repeat("a", bodyLimit+10), MergedPullRequests: pulls, SimilarIssues: similar}

	// Act
	state := c.State()

	// Assert
	if strings.Contains(state, strings.Repeat("a", bodyLimit+1)) || strings.Contains(state, strings.Repeat("b", pullBodyLimit+1)) || !strings.Contains(state, " [cut]") {
		t.Error("state keeps a body past its limit")
	}
	if strings.Contains(state, "#101,") || strings.Contains(state, "#102,") || !strings.Contains(state, "#108,") {
		t.Errorf("state = %q, want the latest %d pull requests only", state, maxPulls)
	}
	if strings.Contains(state, "#206 ") || !strings.Contains(state, "#205 ") {
		t.Errorf("state = %q, want the first %d neighbours only", state, maxSimilar)
	}
}

func TestStateSaysNoneWhereACaseHasNoPullRequestOrNeighbour(t *testing.T) {
	// Act
	state := Case{Repository: "acme/widgets", Number: 7, Title: "t", Body: "b"}.State()

	// Assert
	if !strings.Contains(state, "Merged pull requests that mention it:\nnone\n") || !strings.Contains(state, "Issues nearest it by its words:\nnone\n") {
		t.Errorf("state = %q, want none said for each", state)
	}
}

func TestStateOfReadsACaseFromItsJSONAndRefusesOtherText(t *testing.T) {
	// Arrange
	c := Case{Repository: "acme/widgets", Number: 7, Title: "t", Body: "b"}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	state, stateErr := StateOf(string(data))
	_, refusedErr := StateOf("# a brief, not a case")

	// Assert
	if stateErr != nil || state != c.State() {
		t.Errorf("StateOf = %q, %v; want the case's state", state, stateErr)
	}
	if refusedErr == nil || !strings.Contains(refusedErr.Error(), "not a triage case") {
		t.Errorf("err = %v, want text that is no case refused", refusedErr)
	}
}

func TestQuestionAsksForAProposalAtTheFloorOnly(t *testing.T) {
	// Act
	question := Question()

	// Assert
	var values []string
	for _, option := range question.Options {
		values = append(values, option.Value)
	}
	if question.Use != "triage" || question.Floor != 0.8 || strings.Join(values, ",") != "already_fixed,duplicate,open" {
		t.Errorf("question = %+v, want triage's three answers at 0.8", question)
	}
}

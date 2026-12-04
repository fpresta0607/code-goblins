package overlap

import (
	"fmt"
	"strings"
	"testing"
)

func TestStateNamesBothTasksTheirIssuesAndTheFilesBothChange(t *testing.T) {
	// Arrange
	c := Case{
		Repository: "acme/widgets",
		New:        Task{Task: "w-sort", Summary: "Sort the list by name", Files: []string{"list.go", "list_test.go"}, Issues: []Issue{{Number: 7, Title: "The list sorts by id"}}},
		Running:    Task{Task: "w-filter", Summary: "Filter the list by owner", Files: []string{"filter.go", "list.go"}},
	}

	// Act
	state := c.State()

	// Assert
	for _, want := range []string{
		"Repository: acme/widgets\n",
		"New task w-sort: Sort the list by name\nIssues: #7 The list sorts by id\nFiles it changes: list.go, list_test.go\n",
		"Running task w-filter: Filter the list by owner\nIssues: none\nFiles it changes: filter.go, list.go\n",
		"Files both change: list.go\n",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("state = %q, want it to hold %q", state, want)
		}
	}
}

func TestStateSaysWhenATaskHasChangedNoFileYet(t *testing.T) {
	// Arrange
	c := Case{Repository: "acme/widgets", New: Task{Task: "a", Summary: "s"}, Running: Task{Task: "b", Summary: "t", Files: []string{"x.go"}}}

	// Act
	state := c.State()

	// Assert
	if !strings.Contains(state, "Files it changes: none yet\n") || !strings.Contains(state, "Files both change: none\n") {
		t.Errorf("state = %q, want a task with no files said as none yet and no shared file", state)
	}
}

func TestStateCutsWhatADecisionDoesNotNeed(t *testing.T) {
	// Arrange
	var files []string
	for number := range maxFiles + 5 {
		files = append(files, fmt.Sprintf("file%02d.go", number))
	}
	var issues []Issue
	for number := range maxIssues + 2 {
		issues = append(issues, Issue{Number: 100 + number, Title: strings.Repeat("i", titleLimit+10)})
	}
	c := Case{
		Repository: "acme/widgets",
		New:        Task{Task: "a", Summary: strings.Repeat("s", summaryLimit+10), Files: files, Issues: issues},
		Running:    Task{Task: "b", Summary: "t"},
	}

	// Act
	state := c.State()

	// Assert
	if strings.Contains(state, strings.Repeat("s", summaryLimit+1)) || strings.Contains(state, strings.Repeat("i", titleLimit+1)) || !strings.Contains(state, " [cut]") {
		t.Error("state keeps a summary or a title past its limit")
	}
	if strings.Contains(state, fmt.Sprintf("file%02d.go", maxFiles)) || !strings.Contains(state, fmt.Sprintf("file%02d.go", maxFiles-1)) {
		t.Errorf("state = %q, want the first %d files only", state, maxFiles)
	}
	if strings.Contains(state, fmt.Sprintf("#%d", 100+maxIssues)) || !strings.Contains(state, fmt.Sprintf("#%d", 100+maxIssues-1)) {
		t.Errorf("state = %q, want the first %d issues only", state, maxIssues)
	}
}

func TestStateOfReadsACaseAndRefusesWhatIsNotOne(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantError bool
	}{
		{name: "a whole case", input: `{"repository":"acme/widgets","new":{"task":"a","summary":"s","files":["x.go"],"issues":[{"number":1,"title":"t"}]},"running":{"task":"b","summary":"u","files":[],"issues":[]}}`},
		{name: "an unknown key", input: `{"repository":"acme/widgets","new":{"task":"a","summary":"s"},"running":{"task":"b","summary":"u"},"body":"x"}`, wantError: true},
		{name: "no repository", input: `{"new":{"task":"a","summary":"s"},"running":{"task":"b","summary":"u"}}`, wantError: true},
		{name: "a task without its id", input: `{"repository":"acme/widgets","new":{"summary":"s"},"running":{"task":"b","summary":"u"}}`, wantError: true},
		{name: "more after the case", input: `{"repository":"acme/widgets","new":{"task":"a","summary":"s"},"running":{"task":"b","summary":"u"}} {}`, wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Act
			state, err := StateOf(test.input)

			// Assert
			if test.wantError {
				if err == nil {
					t.Fatalf("StateOf = %q, want an error", state)
				}
				return
			}
			if err != nil || !strings.Contains(state, "New task a: s\n") {
				t.Fatalf("StateOf = %q, %v, want the case's state", state, err)
			}
		})
	}
}

func TestQuestionOffersTheFiveAnswersAtItsFloor(t *testing.T) {
	// Act
	question := Question()

	// Assert
	var values []string
	for _, option := range question.Options {
		values = append(values, option.Value)
	}
	if question.Use != "overlap" || question.Floor != Floor || strings.Join(values, ",") != "none,same_files,same_feature,same_issue,duplicate" {
		t.Errorf("Question = %+v, want use overlap at Floor with the five answers", question)
	}
}

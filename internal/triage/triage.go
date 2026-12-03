// Package triage is goblins decide's second use (#3034): it asks the small
// model whether one open issue is already fixed by a merged pull request
// that mentions it, or a duplicate of another open issue, so the reader
// reads those first. A proposal is never applied alone: nothing here closes
// or labels an issue.
package triage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/decide"
)

const (
	// Floor is the certainty a proposal needs, the one at which #2375 found a
	// small model reliable on these two answers.
	Floor = 0.8
	// AlreadyFixed, Duplicate and Open are the question's answers.
	AlreadyFixed = "already_fixed"
	Duplicate    = "duplicate"
	Open         = "open"

	bodyLimit     = 3000
	pullBodyLimit = 1200
	maxPulls      = 6
	maxFiles      = 25
	maxSimilar    = 5
)

// closingReference is a closing keyword before an issue reference, #N,
// owner/name#N or the issue's address, which a pull request's body loses
// before the model reads it: an open issue's merged pull requests never
// closed it, so the keyword would mislead.
var closingReference = regexp.MustCompile(`(?i)\b(close[sd]?|fix(e[sd])?|resolve[sd]?)\b(\s*:)?\s+(https://github\.com/[\w.-]+/[\w.-]+/issues/\d+|[\w./-]*#\d+)`)

// PullRequest is one merged pull request that mentions the issue.
type PullRequest struct {
	Number   int      `json:"number"`
	Title    string   `json:"title"`
	MergedAt string   `json:"merged_at"`
	Body     string   `json:"body"`
	Files    []string `json:"files"`
}

// Issue is one other issue near the case's by its words.
type Issue struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
}

// Case is what the triage question reads about one open issue.
type Case struct {
	Repository         string        `json:"repository"`
	Number             int           `json:"number"`
	Title              string        `json:"title"`
	Body               string        `json:"body"`
	MergedPullRequests []PullRequest `json:"merged_pull_requests"`
	SimilarIssues      []Issue       `json:"similar_issues"`
}

// Question is the triage question: the issue's state, already fixed or a
// duplicate, answered only at Floor or above.
func Question() decide.Question {
	return decide.Question{
		Use: "triage",
		Instructions: "You read one open issue of a software repository, the merged pull requests that mention it, and the issues nearest it by its words, and say whether it still needs work. " +
			"Say already_fixed only when a merged pull request listed does what the issue asks, and duplicate only when another issue listed asks for the same change.",
		Options: []decide.Option{
			{Value: AlreadyFixed, Meaning: "a merged pull request listed already does what the issue asks"},
			{Value: Duplicate, Meaning: "another issue listed asks for the same change"},
			{Value: Open, Meaning: "neither: the issue still needs work of its own"},
		},
		Floor: Floor,
	}
}

// State is the case as the text the question is asked about, cut to the
// limits a decision needs.
func (c Case) State() string {
	var text strings.Builder
	fmt.Fprintf(&text, "Issue %s#%d: %s\n\n%s\n", c.Repository, c.Number, c.Title, cut(c.Body, bodyLimit))
	pulls := c.MergedPullRequests[max(0, len(c.MergedPullRequests)-maxPulls):]
	text.WriteString("\nMerged pull requests that mention it:\n")
	if len(pulls) == 0 {
		text.WriteString("none\n")
	}
	for _, pull := range pulls {
		fmt.Fprintf(&text, "\n#%d, merged %s: %s\n", pull.Number, pull.MergedAt, pull.Title)
		if len(pull.Files) > 0 {
			fmt.Fprintf(&text, "Files: %s\n", strings.Join(pull.Files[:min(len(pull.Files), maxFiles)], ", "))
		}
		text.WriteString(cut(closingReference.ReplaceAllString(pull.Body, "[closing reference removed]"), pullBodyLimit) + "\n")
	}
	text.WriteString("\nIssues nearest it by its words:\n")
	if len(c.SimilarIssues) == 0 {
		text.WriteString("none\n")
	}
	for _, issue := range c.SimilarIssues[:min(len(c.SimilarIssues), maxSimilar)] {
		fmt.Fprintf(&text, "#%d (%s): %s\n", issue.Number, strings.ToLower(issue.State), issue.Title)
	}
	return text.String()
}

// StateOf reads a case from its JSON, as a scoring set holds it, and is its
// State. It refuses a key a case does not hold, and a case without the
// repository, number and title Fetch always reads.
func StateOf(input string) (string, error) {
	decoder := json.NewDecoder(strings.NewReader(input))
	decoder.DisallowUnknownFields()
	var c Case
	if err := decoder.Decode(&c); err != nil {
		return "", fmt.Errorf("not a triage case: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return "", errors.New("not a triage case: more follows the case")
	}
	if c.Repository == "" || c.Number < 1 || c.Title == "" {
		return "", errors.New("not a triage case: a case names its repository, number and title")
	}
	return c.State(), nil
}

func cut(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + " [cut]"
}

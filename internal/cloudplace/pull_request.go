package cloudplace

import (
	"context"
	"fmt"
	"strings"
)

// Marker is the line a cloud task's pull request holds, by which the
// supervisor ties the pull request to its task. Its closing arrow keeps the
// marker of a task named a from being found in the pull request of one named
// ab.
func Marker(task string) string {
	return "<!-- goblins-task " + task + " -->"
}

// listedPullRequest is the part of GitHub's pull request a watch reads.
type listedPullRequest struct {
	URL      string  `json:"html_url"`
	Body     string  `json:"body"`
	State    string  `json:"state"`
	MergedAt *string `json:"merged_at"`
	Head     struct {
		Repository *struct {
			Name string `json:"full_name"`
		} `json:"repo"`
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
}

// FindPullRequest is the pull request of repository, "owner/name", whose
// body holds task's marker, or nil when none does. known is the pull
// request's URL once a pass found it, which is then read by its number,
// since a busy repository moves more than a page of others past it; before
// that the hundred most recently updated are searched, an open one winning
// over a closed one. For an open one it also reads whether its head's checks
// or commit status failed.
func FindPullRequest(ctx context.Context, github Getter, repository, task, known string) (*PullRequest, error) {
	var candidates []listedPullRequest
	if number := known[strings.LastIndex(known, "/")+1:]; known != "" {
		var pull listedPullRequest
		if err := github.Get(ctx, "repos/"+repository+"/pulls/"+number, &pull); err != nil {
			return nil, fmt.Errorf("reading pull request %s: %w", known, err)
		}
		candidates = append(candidates, pull)
	} else if err := github.Get(ctx, "repos/"+repository+"/pulls?state=all&sort=updated&direction=desc&per_page=100", &candidates); err != nil {
		return nil, fmt.Errorf("reading the pull requests of %s: %w", repository, err)
	}
	marker := Marker(task)
	var chosen *listedPullRequest
	for i, pull := range candidates {
		// Every cloud place pushes its branch to the repository itself, so a
		// pull request from a fork is never a task's, whatever its body says.
		isOwnBranch := pull.Head.Repository != nil && strings.EqualFold(pull.Head.Repository.Name, repository)
		if !isOwnBranch || !strings.Contains(pull.Body, marker) {
			continue
		}
		if chosen == nil || pull.State == "open" && chosen.State != "open" {
			chosen = &candidates[i]
		}
	}
	if chosen == nil {
		return nil, nil
	}
	found := &PullRequest{
		URL:      chosen.URL,
		Branch:   chosen.Head.Ref,
		Head:     chosen.Head.SHA,
		IsOpen:   chosen.State == "open",
		IsMerged: chosen.MergedAt != nil,
	}
	if !found.IsOpen {
		return found, nil
	}
	var checks struct {
		Runs []struct {
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if err := github.Get(ctx, "repos/"+repository+"/commits/"+found.Head+"/check-runs?per_page=100", &checks); err != nil {
		return nil, fmt.Errorf("reading the check runs of %s at %s: %w", repository, found.Head, err)
	}
	for _, run := range checks.Runs {
		switch run.Conclusion {
		case "failure", "timed_out", "startup_failure":
			found.HasFailedChecks = true
		}
	}
	// A check may report through a commit status rather than a check run.
	var status struct {
		State string `json:"state"`
	}
	if err := github.Get(ctx, "repos/"+repository+"/commits/"+found.Head+"/status", &status); err != nil {
		return nil, fmt.Errorf("reading the commit status of %s at %s: %w", repository, found.Head, err)
	}
	if status.State == "failure" || status.State == "error" {
		found.HasFailedChecks = true
	}
	return found, nil
}

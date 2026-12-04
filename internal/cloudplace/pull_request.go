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

// FindPullRequest is the most recently updated pull request of repository,
// "owner/name", whose body holds task's marker, or nil when none does. For an
// open one it also reads whether any of its head's checks failed.
func FindPullRequest(ctx context.Context, github Getter, repository, task string) (*PullRequest, error) {
	var listed []struct {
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
	if err := github.Get(ctx, "repos/"+repository+"/pulls?state=all&sort=updated&direction=desc&per_page=100", &listed); err != nil {
		return nil, fmt.Errorf("reading the pull requests of %s: %w", repository, err)
	}
	marker := Marker(task)
	for _, pull := range listed {
		// Every cloud place pushes its branch to the repository itself, so a
		// pull request from a fork is never a task's, whatever its body says.
		isOwnBranch := pull.Head.Repository != nil && strings.EqualFold(pull.Head.Repository.Name, repository)
		if !isOwnBranch || !strings.Contains(pull.Body, marker) {
			continue
		}
		found := &PullRequest{
			URL:      pull.URL,
			Branch:   pull.Head.Ref,
			Head:     pull.Head.SHA,
			IsOpen:   pull.State == "open",
			IsMerged: pull.MergedAt != nil,
		}
		if found.IsOpen {
			var checks struct {
				Runs []struct {
					Conclusion string `json:"conclusion"`
				} `json:"check_runs"`
			}
			if err := github.Get(ctx, "repos/"+repository+"/commits/"+pull.Head.SHA+"/check-runs?per_page=100", &checks); err != nil {
				return nil, fmt.Errorf("reading the check runs of %s at %s: %w", repository, pull.Head.SHA, err)
			}
			for _, run := range checks.Runs {
				switch run.Conclusion {
				case "failure", "timed_out", "startup_failure":
					found.HasFailedChecks = true
				}
			}
		}
		return found, nil
	}
	return nil, nil
}

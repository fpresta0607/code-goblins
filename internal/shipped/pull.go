package shipped

import (
	"context"
	"fmt"
)

// PullRequest is what the card reads of a pull request: its title and body,
// which hold the plain line, and the commit GitHub made of its merge.
type PullRequest struct {
	Title       string `json:"title"`
	Body        string `json:"body"`
	MergeCommit string `json:"merge_commit_sha"`
}

// ReadPullRequest reads pull request number of repository.
func ReadPullRequest(ctx context.Context, github Getter, repository string, number int) (PullRequest, error) {
	var pull PullRequest
	if err := github.Get(ctx, fmt.Sprintf("repos/%s/pulls/%d", repository, number), &pull); err != nil {
		return PullRequest{}, fmt.Errorf("read pull request %d of %s: %w", number, repository, err)
	}
	return pull, nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/train"
)

// mergeQueueQuery asks GitHub whether a pull request's base requires a merge
// queue and whether the pull request is in it. GitHub answers for a queue a
// ruleset requires and for one classic branch protection requires alike. It
// also reads the pull request's labels and their history, for whether it ever
// carried the hold label.
const mergeQueueQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) { isMergeQueueEnabled isInMergeQueue labels(first:100){nodes{name}} timelineItems(itemTypes:[LABELED_EVENT],last:100){nodes{...on LabeledEvent{label{name}}}} }
  }
}`

// mergeQueue is what GitHub says of a pull request and its base's merge queue.
type mergeQueue struct {
	// IsRequired says the base merges only through its queue, which tests a
	// pull request on the base's current tip with the ones ahead of it and
	// merges it when that passes.
	IsRequired bool
	// IsQueued says the pull request is in the queue already.
	IsQueued bool
	// HasCarriedHold says the pull request carries the hold label or once did.
	HasCarriedHold bool
}

// readMergeQueue reads whether pullRequest's base requires a merge queue. An
// answer that cannot be read is an error and never a direct merge: merging
// around a queue the base requires is not a fallback. github asks it, and gh
// does while it is nil, as apiFor leaves it for a pull request on another host.
func readMergeQueue(ctx context.Context, pullRequest string, commands execx.Runner, github *githubapi.Client) (mergeQueue, error) {
	var data struct {
		Repository struct {
			PullRequest *struct {
				IsMergeQueueEnabled bool `json:"isMergeQueueEnabled"`
				IsInMergeQueue      bool `json:"isInMergeQueue"`
				train.GraphPullRequest
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := queryPullRequest(ctx, pullRequest, mergeQueueQuery, "", commands, github, &data); err != nil {
		return mergeQueue{}, fmt.Errorf("GitHub did not say whether %s's base requires a merge queue: %w", pullRequest, err)
	}
	found := data.Repository.PullRequest
	if found == nil {
		return mergeQueue{}, errors.New("GitHub did not find " + pullRequest + " to say whether its base requires a merge queue")
	}
	return mergeQueue{IsRequired: found.IsMergeQueueEnabled, IsQueued: found.IsInMergeQueue, HasCarriedHold: found.PullRequest().HasCarriedHold}, nil
}

// queryPullRequest asks query, which takes $owner, $name and $number, and
// $after when after is not empty, of the pull request at pullRequest and
// decodes the answer's data into data. github asks it, and gh does, of the pull
// request's host, while it is nil, as apiFor leaves it for a pull request on
// another host.
func queryPullRequest(ctx context.Context, pullRequest, query, after string, commands execx.Runner, github *githubapi.Client, data any) error {
	repository, err := pullRequestRepository(pullRequest)
	if err != nil {
		return err
	}
	owner, name, _ := strings.Cut(repository, "/")
	parsed, err := url.Parse(pullRequest)
	if err != nil {
		return err
	}
	number, err := strconv.Atoi(path.Base(strings.Trim(parsed.Path, "/")))
	if err != nil {
		return fmt.Errorf("%s is not a pull request's URL, so its number cannot be read", pullRequest)
	}
	if github != nil {
		variables := map[string]any{"owner": owner, "name": name, "number": number}
		if after != "" {
			variables["after"] = after
		}
		return github.GraphQL(ctx, query, variables, data)
	}
	args := []string{"api", "graphql", "--hostname", parsed.Host, "-f", "query=" + query, "-f", "owner=" + owner, "-f", "name=" + name, "-F", "number=" + strconv.Itoa(number)}
	if after != "" {
		args = append(args, "-f", "after="+after)
	}
	answer, err := ghText(ctx, commands, args...)
	if err != nil {
		return err
	}
	var read struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(answer), &read); err != nil {
		return err
	}
	return json.Unmarshal(read.Data, data)
}

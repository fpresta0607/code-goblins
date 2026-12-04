package cloudplace

import (
	"context"
	"net/http"
	"net/url"

	"github.com/fpresta0607/code-goblins/internal/githubapi"
)

// The runner's workflow, on a repository's default branch, and the
// repository secret its Claude sign-in is (#3400).
const (
	RunnerWorkflow = ".github/workflows/goblins-task.yml"
	RunnerSecret   = "CLAUDE_CODE_OAUTH_TOKEN"
)

// Getter reads one path of GitHub's API into a value, as a githubapi.Client
// does.
type Getter interface {
	Get(ctx context.Context, path string, into any) error
}

// ReadRepository reads what GitHub says of repository name, "owner/name":
// whether it is public, its default branch, and whether a ruleset or the
// branch's classic protection requires a pull request to change it, which
// is what stops a cloud place pushing to it.
func ReadRepository(ctx context.Context, github Getter, name string) (Repository, error) {
	var about struct {
		IsPrivate     bool   `json:"private"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := github.Get(ctx, "repos/"+name, &about); err != nil {
		return Repository{}, err
	}
	repository := Repository{Name: name, IsPublic: !about.IsPrivate, DefaultBranch: about.DefaultBranch}
	branch := url.PathEscape(about.DefaultBranch)
	var rules []struct {
		Type string `json:"type"`
	}
	if err := github.Get(ctx, "repos/"+name+"/rules/branches/"+branch, &rules); err != nil {
		return Repository{}, err
	}
	for _, rule := range rules {
		if rule.Type == "pull_request" {
			repository.IsProtected = true
			return repository, nil
		}
	}
	var protection struct {
		Reviews *struct{} `json:"required_pull_request_reviews"`
	}
	// Classic protection answers 404 for a branch with none, and 403 to an
	// account that may not read it or on a plan that has none, so either is
	// no classic protection this read can count on.
	err := github.Get(ctx, "repos/"+name+"/branches/"+branch+"/protection", &protection)
	if status := githubapi.StatusOf(err); status == http.StatusNotFound || status == http.StatusForbidden {
		return repository, nil
	}
	if err != nil {
		return Repository{}, err
	}
	repository.IsProtected = protection.Reviews != nil
	return repository, nil
}

// RunnerRoom is whether a GitHub-hosted runner can take a task of
// repository: once the runner's workflow is on its default branch, since a
// workflow_dispatch workflow must be there to start, and its Claude sign-in
// is a repository secret.
func RunnerRoom(ctx context.Context, github Getter, repository Repository) Room {
	var found struct{}
	err := github.Get(ctx, "repos/"+repository.Name+"/contents/"+RunnerWorkflow+"?ref="+url.QueryEscape(repository.DefaultBranch), &found)
	if githubapi.StatusOf(err) == http.StatusNotFound {
		return Room{Why: "its workflow " + RunnerWorkflow + " is not on " + repository.DefaultBranch}
	}
	if err != nil {
		return Room{Why: "its workflow cannot be read: " + err.Error()}
	}
	err = github.Get(ctx, "repos/"+repository.Name+"/actions/secrets/"+RunnerSecret, &found)
	if githubapi.StatusOf(err) == http.StatusNotFound {
		return Room{Why: "its secret " + RunnerSecret + " is not set"}
	}
	if err != nil {
		return Room{Why: "its secret cannot be read: " + err.Error()}
	}
	return Room{IsOpen: true, Why: "its workflow and secret are installed"}
}

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/train"
)

type prProof struct {
	HeadRefOID string
	// Checks counts the checks that completed green, and RateLimited names
	// the deploys the host rate limited, which never built the head and count
	// as not run.
	Checks      int
	RateLimited []string
	// Author is the login that opened the pull request, BaseRefName the branch
	// it merges into, and CrossRepository whether its head is in another
	// repository; a merge word given while AFK mode is on reads them.
	Author          string
	BaseRefName     string
	CrossRepository bool
	// Title is the pull request's title, which the shipped card's line falls
	// back on.
	Title string
}

type prProofCheck struct {
	Name          string
	Status        string
	Conclusion    string
	IsRateLimited bool
}

// verifyPRReady turns a human convention ("make sure CI is green") into a
// fail-closed delivery invariant. It returns the exact verified head commit so
// the merge can be pinned to the evidence that was inspected. It reads the pull
// request through GitHub's GraphQL API, which names the workflow run and its
// event behind each check run, and github asks it, and gh does while it is nil,
// as apiFor leaves it for a pull request on another host.
func verifyPRReady(ctx context.Context, url string, commands execx.Runner, github *githubapi.Client) (prProof, error) {
	var data struct {
		Repository struct {
			PullRequest *train.GraphPullRequest `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := queryPullRequest(ctx, url, train.ViewPullRequestQuery, "", commands, github, &data); err != nil {
		return prProof{}, fmt.Errorf("production gate: inspect PR: %w", err)
	}
	view := data.Repository.PullRequest
	if view == nil {
		return prProof{}, errors.New("production gate: GitHub did not find the PR")
	}
	if err := readRollupPages(ctx, url, view, commands, github); err != nil {
		return prProof{}, err
	}
	if view.State != "OPEN" {
		return prProof{}, fmt.Errorf("production gate: PR state is %s, want OPEN", emptyAs(view.State, "unknown"))
	}
	if view.IsDraft {
		return prProof{}, errors.New("production gate: PR is still a draft")
	}
	if view.Mergeable == "CONFLICTING" {
		return prProof{}, errors.New("production gate: PR has merge conflicts")
	}
	if view.Mergeable == "UNKNOWN" || view.Mergeable == "" {
		return prProof{}, errors.New("production gate: mergeability is not yet known")
	}
	if view.ReviewDecision == "CHANGES_REQUESTED" {
		return prProof{}, errors.New("production gate: review changes are still requested")
	}
	if view.ReviewDecision == "REVIEW_REQUIRED" {
		return prProof{}, errors.New("production gate: required review is still pending")
	}
	if strings.TrimSpace(view.HeadRefOid) == "" {
		return prProof{}, errors.New("production gate: PR head commit is missing")
	}
	if view.PullRequest().IsCheckRollupIncomplete {
		return prProof{}, errors.New("production gate: the PR's check rollup is incomplete, so a failing check may be unread; refusing an unverified merge")
	}
	checks := view.NewestChecks()
	if len(checks) == 0 {
		return prProof{}, errors.New("production gate: PR exposes no status checks; refusing an unverified merge")
	}

	hasRun := false
	var rateLimited []string
	for _, check := range checks {
		normalized, err := normalizePRCheck(check)
		if err != nil {
			return prProof{}, err
		}
		name := normalized.Name
		if name == "" {
			name = "unnamed check"
		}
		status := strings.ToUpper(normalized.Status)
		conclusion := strings.ToUpper(normalized.Conclusion)
		if status != "COMPLETED" {
			return prProof{}, fmt.Errorf("production gate: %s is %s, not completed", name, emptyAs(status, "pending"))
		}
		if normalized.IsRateLimited {
			rateLimited = append(rateLimited, name)
			continue
		}
		switch conclusion {
		case "SUCCESS":
			hasRun = true
		case "NEUTRAL", "SKIPPED":
			// GitHub treats these as terminal non-failing conclusions.
		default:
			return prProof{}, fmt.Errorf("production gate: %s concluded %s", name, emptyAs(conclusion, "unknown"))
		}
	}
	if unfinished := view.UnfinishedRuns(); len(unfinished) > 0 {
		return prProof{}, fmt.Errorf("production gate: %s; refusing an unverified merge", unfinished[0])
	}
	// A draft's run skips its jobs, so a pull request just marked ready
	// shows them until its ready run registers: skipped and neutral checks
	// alone tested nothing, and neither did a deploy the host rate limited.
	if !hasRun && len(rateLimited) > 0 {
		return prProof{}, fmt.Errorf("production gate: no check ran on the PR's head, every one was skipped or neutral, and the host rate limited the deploy of %s; refusing an unverified merge", strings.Join(rateLimited, ", "))
	}
	if !hasRun {
		return prProof{}, errors.New("production gate: no check ran on the PR's head, every one was skipped or neutral; refusing an unverified merge")
	}

	return prProof{HeadRefOID: view.HeadRefOid, Checks: len(checks) - len(rateLimited), RateLimited: rateLimited, Author: view.Author.Login, BaseRefName: view.BaseRefName, CrossRepository: view.IsCrossRepository, Title: view.Title}, nil
}

// maxRollupPages bounds how many pages of a head's check rollup the gate
// reads, 100 entries each: a rollup longer than that stays incomplete, so the
// gate refuses it.
const maxRollupPages = 10

// readRollupPages adds to view every later page of its head's check rollup,
// up to maxRollupPages in all, so a reopened pull request whose superseded
// runs fill more than one page is judged whole. A page read of another head
// refuses, since a push between the reads mixes two heads' checks.
func readRollupPages(ctx context.Context, url string, view *train.GraphPullRequest, commands execx.Runner, github *githubapi.Client) error {
	for pages := 1; pages < maxRollupPages; pages++ {
		after, hasNext := view.NextRollupPage()
		if !hasNext {
			return nil
		}
		var data struct {
			Repository struct {
				PullRequest *train.GraphPullRequest `json:"pullRequest"`
			} `json:"repository"`
		}
		if err := queryPullRequest(ctx, url, train.RollupPageQuery, after, commands, github, &data); err != nil {
			return fmt.Errorf("production gate: inspect PR checks: %w", err)
		}
		page := data.Repository.PullRequest
		if page == nil || page.HeadRefOid != view.HeadRefOid {
			return errors.New("production gate: the PR's head moved while its checks were read; refusing an unverified merge")
		}
		view.AddRollupPage(*page)
		if next, _ := view.NextRollupPage(); next == after {
			return nil
		}
	}
	return nil
}

func normalizePRCheck(check train.GraphCheck) (prProofCheck, error) {
	switch check.Kind {
	case "CheckRun":
		return prProofCheck{Name: check.Name, Status: check.Status, Conclusion: check.Conclusion}, nil
	case "StatusContext":
		state := strings.ToUpper(check.State)
		normalized := prProofCheck{Name: emptyAs(check.Context, "unnamed status context"), IsRateLimited: train.IsRateLimitedDeploy(state, check.TargetURL)}
		switch state {
		case "SUCCESS", "FAILURE", "ERROR":
			normalized.Status = "COMPLETED"
			normalized.Conclusion = state
		case "PENDING", "EXPECTED":
			normalized.Status = state
		default:
			normalized.Status = emptyAs(state, "UNKNOWN")
		}
		return normalized, nil
	case "":
		return prProofCheck{}, fmt.Errorf("production gate: status check rollup entry is missing __typename (%s)", rollupEvidence(check))
	default:
		return prProofCheck{}, fmt.Errorf("production gate: unsupported status check type %q (%s)", check.Kind, rollupEvidence(check))
	}
}

func rollupEvidence(check train.GraphCheck) string {
	return fmt.Sprintf("name=%q context=%q status=%q state=%q conclusion=%q", check.Name, check.Context, check.Status, check.State, check.Conclusion)
}

func emptyAs(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

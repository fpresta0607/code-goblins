package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
}

// prProofChecks is a head's check rollup less the workflows' draft job's
// check, which reads whether the pull request is a draft and tests nothing
// (train.DraftStateCheck): it neither proves a head nor refuses one. It is
// also less every check run that a newer pull_request run of the same check
// supersedes: a reopened pull request, or one whose merge ref GitHub recomputed
// after the base moved, starts a new run on the same head, and the older run's
// jobs stay in the rollup (#2228).
//
// Only pull_request runs order each other. The newest one tested the newest
// merge ref, while a push or a workflow_dispatch run on the same head tested
// something else, so its green says nothing of a pull_request run's failure.
// Two jobs of one run can share a name, as matrix jobs do, so a run is never
// compared with itself. A check run that does not meet all of that stays
// judged.
//
// The rollup is the head commit's, so it holds the pull_request runs of every
// pull request that has this head, such as one branch opened into two bases,
// even after that other pull request is closed. Only the runs of view's own
// head branch order each other, and only while view is the one pull request,
// in any state, that branch has ever been the head of: another pull request's
// newer green run says nothing of this one's failure.
func prProofChecks(view train.GraphPullRequest) []train.GraphCheck {
	rollup := slices.DeleteFunc(view.Rollup(), func(check train.GraphCheck) bool {
		return check.Kind == "CheckRun" && check.Name == train.DraftStateCheck
	})
	branch := ""
	if view.HeadRef != nil {
		associated := view.HeadRef.AssociatedPullRequests.Nodes
		if len(associated) == 1 && associated[0].Number == view.Number {
			branch = view.HeadRefName
		}
	}
	all := slices.Clone(rollup)
	return slices.DeleteFunc(rollup, func(check train.GraphCheck) bool {
		return slices.ContainsFunc(all, func(other train.GraphCheck) bool { return isSupersededBy(check, other, branch) })
	})
}

// isSupersededBy reports whether other is a later pull_request run of the same
// check as check, which a workflow and a job name identify. The workflow is its
// id, not its name, because two workflow files can share a name and one's green
// job must not hide the other's failed one; an id of zero is unknown and
// matches nothing. Both suites must have run for branch, the pull request's own
// head branch, which is empty when it cannot be told apart from another pull
// request's; a suite of no branch or another one is neither superseded nor
// superseding. Run ids grow in creation order, so a strictly higher one is a
// later run. A later run that skipped the job, or concluded it neutral, tested
// nothing, so it hides no failure; a pending one still supersedes, since the
// gate refuses it.
func isSupersededBy(check, other train.GraphCheck, branch string) bool {
	run, otherRun := check.CheckSuite.WorkflowRun, other.CheckSuite.WorkflowRun
	if check.Kind != "CheckRun" || other.Kind != "CheckRun" || run == nil || otherRun == nil {
		return false
	}
	conclusion := strings.ToUpper(other.Conclusion)
	return conclusion != "SKIPPED" && conclusion != "NEUTRAL" &&
		run.Event == "pull_request" && otherRun.Event == "pull_request" &&
		run.Workflow.DatabaseID != 0 && run.Workflow.DatabaseID == otherRun.Workflow.DatabaseID &&
		check.Name == other.Name && otherRun.DatabaseID > run.DatabaseID &&
		ranFor(check, branch) && ranFor(other, branch)
}

// ranFor reports whether check's suite ran for branch, which is not empty.
func ranFor(check train.GraphCheck, branch string) bool {
	suite := check.CheckSuite.Branch
	return branch != "" && suite != nil && suite.Name == branch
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
	checks := prProofChecks(*view)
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
	// A draft's run skips its jobs, so a pull request just marked ready
	// shows them until its ready run registers: skipped and neutral checks
	// alone tested nothing, and neither did a deploy the host rate limited.
	if !hasRun && len(rateLimited) > 0 {
		return prProof{}, fmt.Errorf("production gate: no check ran on the PR's head, every one was skipped or neutral, and the host rate limited the deploy of %s; refusing an unverified merge", strings.Join(rateLimited, ", "))
	}
	if !hasRun {
		return prProof{}, errors.New("production gate: no check ran on the PR's head, every one was skipped or neutral; refusing an unverified merge")
	}

	return prProof{HeadRefOID: view.HeadRefOid, Checks: len(checks) - len(rateLimited), RateLimited: rateLimited, Author: view.Author.Login, BaseRefName: view.BaseRefName, CrossRepository: view.IsCrossRepository}, nil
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

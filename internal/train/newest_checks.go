package train

import (
	"slices"
	"strings"
)

// NewestChecks is the head's check rollup less the workflows' draft job's
// check, which reads whether the pull request is a draft and tests nothing
// (DraftStateCheck): it neither proves a head nor refuses one. It is also
// less every check run that a newer pull_request run of the same check
// supersedes: a reopened pull request, one whose merge ref GitHub recomputed
// after the base moved, or a draft marked ready, starts a new run on the same
// head, and the older run's jobs stay in the rollup (#2228).
//
// Only pull_request runs order each other. The newest one tested the newest
// merge ref, while a push or a workflow_dispatch run on the same head tested
// something else, so its green says nothing of a pull_request run's failure.
// Two jobs of one run can share a name, as matrix jobs do, so a run is never
// compared with itself. A check run that does not meet all of that stays.
//
// The rollup is the head commit's, so it holds the pull_request runs of every
// pull request that has this head, such as one branch opened into two bases,
// even after that other pull request is closed. Only the runs of the pull
// request's own head branch order each other, and only while it is the one
// pull request, in any state, that branch has ever been the head of: another
// pull request's newer green run says nothing of this one's failure.
func (p GraphPullRequest) NewestChecks() []GraphCheck {
	rollup := slices.DeleteFunc(p.Rollup(), func(check GraphCheck) bool {
		return check.Kind == "CheckRun" && check.Name == DraftStateCheck
	})
	branch := ""
	if p.HeadRef != nil {
		associated := p.HeadRef.AssociatedPullRequests.Nodes
		if len(associated) == 1 && associated[0].Number == p.Number {
			branch = p.HeadRefName
		}
	}
	all := slices.Clone(rollup)
	return slices.DeleteFunc(rollup, func(check GraphCheck) bool {
		return slices.ContainsFunc(all, func(other GraphCheck) bool { return isSupersededBy(check, other, branch) })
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
// nothing, so it hides no failure; a pending one still supersedes, since a
// pending check finishes nothing. A job of a run cancelled before any job
// began keeps its matrix name unexpanded (sameCheck), so no later job carries
// its name.
func isSupersededBy(check, other GraphCheck, branch string) bool {
	run, otherRun := check.CheckSuite.WorkflowRun, other.CheckSuite.WorkflowRun
	if check.Kind != "CheckRun" || other.Kind != "CheckRun" || run == nil || otherRun == nil {
		return false
	}
	conclusion := strings.ToUpper(other.Conclusion)
	return conclusion != "SKIPPED" && conclusion != "NEUTRAL" &&
		run.Event == "pull_request" && otherRun.Event == "pull_request" &&
		run.Workflow.DatabaseID != 0 && run.Workflow.DatabaseID == otherRun.Workflow.DatabaseID &&
		sameCheck(check, other) && otherRun.DatabaseID > run.DatabaseID &&
		ranFor(check, branch) && ranFor(other, branch)
}

// sameCheck reports whether other is a job of the same name as check, in its
// own or another run of the same workflow. A job of a run cancelled before any
// of its jobs began keeps its matrix name unexpanded, such as
// go (${{ matrix.shard }}), as #3268, #3271 and #3274 each did: it is the same
// check as each job whose name starts as its own does before the expression,
// such as go (rest), and as no other, so a later run's other jobs, registered
// before its matrix ones, do not replace it.
func sameCheck(check, other GraphCheck) bool {
	if check.Name == other.Name {
		return true
	}
	template, _, isTemplate := strings.Cut(check.Name, "${{")
	return isTemplate && strings.ToUpper(check.Conclusion) == "CANCELLED" && strings.HasPrefix(other.Name, template)
}

// ranFor reports whether check's suite ran for branch, which is not empty.
func ranFor(check GraphCheck, branch string) bool {
	suite := check.CheckSuite.Branch
	return branch != "" && suite != nil && suite.Name == branch
}

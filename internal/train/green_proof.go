package train

import (
	"fmt"
	"slices"
)

// A train's green proof is the checks on its head once they all passed. A
// check list is not complete just because every check on it finished: an
// outside app's check, such as GitGuardian's, can finish seconds after a
// push, before GitHub starts the pull request's workflows, and a workflow's
// plan job can finish before its run creates the matrix jobs the plan
// decides (#2612, #2741). So a head stays pending while a workflow its
// riders' own runs carried has no check on it, or while a workflow run behind
// its checks has not completed.

// sourceWorkflows names, sorted, the GitHub Actions workflows whose
// pull_request runs gave the head its newest checks: those a train's pull
// request runs too. The native attestation's attests the live pull request
// rather than its source (nativeAttestation), so it is left out.
func (p GraphPullRequest) sourceWorkflows() []string {
	var workflows []string
	for _, check := range p.NewestChecks() {
		run := check.CheckSuite.WorkflowRun
		if check.Kind == "CheckRun" && run != nil && run.Event == "pull_request" && run.Workflow.Name != nativeAttestationWorkflow && !slices.Contains(workflows, run.Workflow.Name) {
			workflows = append(workflows, run.Workflow.Name)
		}
	}
	slices.Sort(workflows)
	return workflows
}

// awaitedWorkflows names the workflows the riding cars' own runs carried that
// have no check among checks, the head's, yet.
func (t Train) awaitedWorkflows(checks Checks) []string {
	var awaited []string
	for _, i := range t.carsIn(CarRiding) {
		for _, workflow := range t.Cars[i].Workflows {
			if !slices.ContainsFunc(checks, func(check Check) bool { return check.WorkflowName == workflow }) && !slices.Contains(awaited, workflow) {
				awaited = append(awaited, workflow)
			}
		}
	}
	return awaited
}

// hasRunningWorkflow says whether a GitHub Actions run behind the head's
// newest checks has not completed: such a run creates a job only once the
// jobs it needs finish, so the jobs it shows are not all it tests.
func (p GraphPullRequest) hasRunningWorkflow() bool {
	return slices.ContainsFunc(p.NewestChecks(), func(check GraphCheck) bool {
		return check.Kind == "CheckRun" && check.CheckSuite.WorkflowRun != nil && check.CheckSuite.Status != "COMPLETED"
	})
}

// keptChecks counts the checks of proof that checks still holds unchanged.
func keptChecks(proof, checks Checks) int {
	counts := make(map[Check]int, len(checks))
	for _, check := range checks {
		counts[check]++
	}
	kept := 0
	for _, check := range proof {
		if counts[check] > 0 {
			counts[check]--
			kept++
		}
	}
	return kept
}

// isPrematureProof says whether proof was taken before the head had all its
// checks: checks holds every one of them unchanged and more besides. Such a
// proof is not one, and the head's checks are judged afresh.
func isPrematureProof(proof, checks Checks) bool {
	return len(checks) > len(proof) && keptChecks(proof, checks) == len(proof)
}

// proofDifference is why a train holds its merge when checks no longer match
// its green proof, counting what differs. Checks equal to the proof differ
// only in that a workflow run behind them runs again.
func proofDifference(proof, checks Checks) string {
	kept := keptChecks(proof, checks)
	if kept == len(proof) && kept == len(checks) {
		return fmt.Sprintf("the checks no longer match the green proof: a workflow run behind its %d runs again", kept)
	}
	return fmt.Sprintf("the checks no longer match the green proof: it holds %d, the head %d, with %d of its own changed or gone and %d new", len(proof), len(checks), len(proof)-kept, len(checks)-kept)
}

package train

import (
	"fmt"
	"slices"
	"strings"
)

// UnfinishedRun is a workflow run on a head that GitHub concluded otherwise
// than successfully while none of its jobs in the head's rollup failed.
type UnfinishedRun struct {
	Workflow   string
	Conclusion string
	URL        string
}

// String says what went wrong with the run in a few words.
func (r UnfinishedRun) String() string {
	return fmt.Sprintf("CI run %s did not create every job: it concluded %s though none of its jobs that reported failed (%s)", r.Workflow, strings.ToLower(r.Conclusion), r.URL)
}

// UnfinishedRuns names the workflow runs behind the head's newest checks
// (NewestChecks) that concluded failure, cancelled, timed out or failed to
// start though none of their jobs failed: a run that never created some of
// its jobs, as in a GitHub Actions outage, shows only the jobs it made, and
// those passed (#2229). On 2026-11-09 no-mistakes run 42671310647 concluded
// failure with 10 of its 24 jobs created, all green, and read as "all 12
// passed". A head with such a run is not green, whatever its checks say.
//
// A run's failed jobs are looked for in the whole rollup, since a run that
// failed for a reason a newer run fixed has its failure superseded, and that
// run did create its jobs. A run counts only with a job that passed among the
// newest checks: one whose jobs were all skipped or neutral, as a cancelled
// draft run's are, tested nothing, which the readers already say.
func (p GraphPullRequest) UnfinishedRuns() []UnfinishedRun {
	var runs []UnfinishedRun
	var judged []int64
	all, checks := p.Rollup(), p.NewestChecks()
	for _, check := range checks {
		run := check.CheckSuite.WorkflowRun
		if check.Kind != "CheckRun" || run == nil || slices.Contains(judged, run.DatabaseID) {
			continue
		}
		judged = append(judged, run.DatabaseID)
		switch strings.ToUpper(check.CheckSuite.Conclusion) {
		case "FAILURE", "CANCELLED", "TIMED_OUT", "STARTUP_FAILURE":
		default:
			continue
		}
		ofRun := func(job GraphCheck) bool {
			return job.CheckSuite.WorkflowRun != nil && job.CheckSuite.WorkflowRun.DatabaseID == run.DatabaseID
		}
		if slices.ContainsFunc(all, func(job GraphCheck) bool {
			conclusion := strings.ToUpper(job.Conclusion)
			return ofRun(job) && conclusion != "SUCCESS" && conclusion != "NEUTRAL" && conclusion != "SKIPPED"
		}) || !slices.ContainsFunc(checks, func(job GraphCheck) bool {
			return ofRun(job) && strings.ToUpper(job.Conclusion) == "SUCCESS"
		}) {
			continue
		}
		runs = append(runs, UnfinishedRun{Workflow: run.Workflow.Name, Conclusion: check.CheckSuite.Conclusion, URL: run.URL})
	}
	return runs
}

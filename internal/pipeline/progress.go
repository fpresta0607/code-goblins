package pipeline

import (
	"context"
	"errors"
	"path/filepath"
	"time"
)

// Progress is read-only, task-branch-bound gate evidence for the supervisor.
// It never changes custody, budgets, findings, or the native run.
type Progress struct {
	RunID            string         `json:"run_id"`
	RepoID           string         `json:"repo_id"`
	SubmittedHead    string         `json:"submitted_head"`
	CustodyReturned  int64          `json:"custody_returned"`
	Status           string         `json:"status"`
	Head             string         `json:"head"`
	ReviewedHead     string         `json:"reviewed_head"`
	PushedHead       string         `json:"pushed_head"`
	PR               string         `json:"pr"`
	PRState          string         `json:"pr_state"`
	CIReady          int64          `json:"ci_ready"`
	TerminalVerified int64          `json:"terminal_verified"`
	Steps            []ProgressStep `json:"steps"`
}

type ProgressStep struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	// Findings is the step's findings document, which HandedBackFindings
	// reads; it is empty for a step that recorded none.
	Findings string `json:"findings"`
	// MovedAt is when the step last moved, in Unix seconds: its last
	// activity, else when its round or the step started. A step that waits on
	// a decision has not moved since it parked. Progress reads these columns
	// directly: every gate build it supports writes them, started_at and
	// last_activity_at since no-mistakes v1.34.0 and round_started_at since
	// v1.70.0, and gate starts require v1.80.0.
	MovedAt int64 `json:"moved_at"`
}

var ErrNoProgress = errors.New("no gate evidence for this task branch")

func (r Reader) Progress(ctx context.Context, project, branch string) (Progress, error) {
	p, err := r.latestRun(ctx, project, branch)
	if err != nil {
		return Progress{}, err
	}
	return r.withSteps(ctx, p)
}

// RunProgress is the run with this ID with its steps, as Progress reads a
// branch's latest run: a run the CEO names, the latest of its branch or not.
func (r Reader) RunProgress(ctx context.Context, runID string) (Progress, error) {
	p, err := r.Run(ctx, runID)
	if err != nil {
		return Progress{}, err
	}
	return r.withSteps(ctx, p)
}

// withSteps is p with its steps in their order.
func (r Reader) withSteps(ctx context.Context, p Progress) (Progress, error) {
	if err := r.query(ctx, `SELECT step_name AS name,status,COALESCE(findings_json,'') AS findings,COALESCE(NULLIF(last_activity_at,0),NULLIF(round_started_at,0),started_at,0) AS moved_at FROM step_results WHERE run_id=`+sqlString(p.RunID)+` ORDER BY step_order`, &p.Steps); err != nil {
		return Progress{}, err
	}
	return p, nil
}

// Run is the run with this ID without its steps, which StepDetails reads:
// a gate run its goblin names, wherever it runs.
func (r Reader) Run(ctx context.Context, runID string) (Progress, error) {
	return r.newestRun(ctx, `runs.id=`+sqlString(runID))
}

// latestRun is the branch's newest run without its steps: each query reads
// the gate's database, and custody needs only the run.
func (r Reader) latestRun(ctx context.Context, project, branch string) (Progress, error) {
	return r.newestRun(ctx, `lower(replace(repos.working_path,char(92),'/'))=lower(`+sqlString(filepath.ToSlash(project))+`) AND runs.branch=`+sqlString(branch))
}

// newestRun is the newest run that where matches, without its steps.
func (r Reader) newestRun(ctx context.Context, where string) (Progress, error) {
	var rows []Progress
	q := `SELECT runs.id AS run_id,runs.repo_id,COALESCE(runs.submitted_head_sha,'') AS submitted_head,COALESCE(runs.custody_returned_at,0) AS custody_returned,runs.status,runs.head_sha AS head,COALESCE(runs.review_approved_head_sha,'') AS reviewed_head,COALESCE(runs.last_pushed_sha,'') AS pushed_head,COALESCE(runs.pr_url,'') AS pr,COALESCE(runs.pr_state,'') AS pr_state,COALESCE(runs.ci_ready_at,0) AS ci_ready,COALESCE(runs.terminal_head_verified_at,0) AS terminal_verified FROM runs JOIN repos ON repos.id=runs.repo_id WHERE ` + where + ` ORDER BY runs.created_at DESC,runs.id DESC LIMIT 1`
	if err := r.query(ctx, q, &rows); err != nil {
		return Progress{}, err
	}
	if len(rows) != 1 {
		return Progress{}, ErrNoProgress
	}
	return rows[0], nil
}

// ErrCustodyHeld and ErrCustodyNotReturned are the two ways a gate refuses
// steering because it still owns its branch. They are a hold, which is a
// different thing from a custody nobody could read: a caller that cannot read
// custody must fail closed and say so, never claim a hold it did not see.
var (
	ErrCustodyHeld        = errors.New("pipeline owns this task; use goblins pipeline respond or inspect its delivery evidence")
	ErrCustodyNotReturned = errors.New("pipeline custody has not been returned; use goblins pipeline recover")
)

// CanSteer is a read-only custody check. A failed or cancelled unpublished
// run remains owned until native branch-sync evidence proves user ownership,
// which r.Custody keeps for each record of the run. It never invokes recovery
// or repairs a branch as a side effect of feedback.
func (r Reader) CanSteer(ctx context.Context, project, worktree, branch string) error {
	p, err := r.latestRun(ctx, project, branch)
	if errors.Is(err, ErrNoProgress) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.Status == "completed" {
		return nil
	}
	if (p.Status != "failed" && p.Status != "cancelled") || p.PushedHead != "" {
		return ErrCustodyHeld
	}
	run := recoveryRecord{RunID: p.RunID, RepoID: p.RepoID, Branch: branch, Status: p.Status, RecordedHead: p.Head, SubmittedHead: p.SubmittedHead, PushedHead: p.PushedHead, CustodyReturnedAt: p.CustodyReturned}
	return r.Custody.read(worktree, run, p.TerminalVerified, func() error {
		status, _, err := r.readRecoverySync(ctx, worktree, nil)
		if err != nil {
			return err
		}
		switch {
		case status.released(run, "user_owned"):
			return nil
		case !status.released(run, "custody_returned"):
			return ErrCustodyNotReturned
		}
		bare := filepath.Join(r.Root, "repos", run.RepoID+".git")
		return r.requireNativeRecoveryHead(ctx, worktree, bare, "refs/no-mistakes/recover/"+run.RunID, run.RecordedHead)
	})
}

// IsTerminal reports whether the run has finished, so none of its steps runs
// or waits on a decision any longer.
func (p Progress) IsTerminal() bool {
	return terminalRunStatus[p.Status]
}

func (p Progress) Ready(head string) bool {
	if head == "" || p.Head != head || p.ReviewedHead != head || p.PushedHead != head || p.PR == "" || p.CIReady == 0 || p.Status == "failed" || p.Status == "cancelled" {
		return false
	}
	required := map[string]bool{"review": false, "test": false, "lint": false, "document": false, "push": false, "pr": false}
	for _, step := range p.Steps {
		if _, ok := required[step.Name]; ok {
			if step.Status != "completed" {
				return false
			}
			required[step.Name] = true
		}
		if step.Status == "awaiting_approval" || step.Status == "fix_review" || step.Status == "failed" || step.Status == "fixing" {
			return false
		}
	}
	for _, done := range required {
		if !done {
			return false
		}
	}
	return true
}

// StepDetail is one step of a run with what it is doing: when it started,
// when its latest round started (a fix round runs the step again), its last
// activity and when, and the agent working it.
type StepDetail struct {
	Name           string `json:"name"`
	Status         string `json:"status"`
	StartedAt      int64  `json:"started_at"`
	RoundStartedAt int64  `json:"round_started_at"`
	LastActivityAt int64  `json:"last_activity_at"`
	LastActivity   string `json:"last_activity"`
	AgentPID       int    `json:"agent_pid"`
}

// StepDetails reads a run's steps in order with what each is doing. It is a
// query of its own so Progress, which the supervisor reads for every task,
// carries none of what each step last did or which agent works it.
func (r Reader) StepDetails(ctx context.Context, runID string) ([]StepDetail, error) {
	var steps []StepDetail
	q := `SELECT step_name AS name,status,COALESCE(started_at,0) AS started_at,COALESCE(round_started_at,0) AS round_started_at,COALESCE(last_activity_at,0) AS last_activity_at,COALESCE(last_activity,'') AS last_activity,COALESCE(agent_pid,0) AS agent_pid FROM step_results WHERE run_id=` + sqlString(runID) + ` ORDER BY step_order`
	if err := r.query(ctx, q, &steps); err != nil {
		return nil, err
	}
	return steps, nil
}

// UsualStepTimes is how long a round of each step usually runs on this
// machine: the time nine in ten of its completed rounds finished within. A
// step that has never completed has none.
func (r Reader) UsualStepTimes(ctx context.Context) (map[string]time.Duration, error) {
	var rows []struct {
		Name    string `json:"name"`
		Seconds int64  `json:"seconds"`
	}
	q := `SELECT name,MAX(seconds) AS seconds FROM (SELECT step_name AS name,completed_at-COALESCE(NULLIF(round_started_at,0),started_at) AS seconds,PERCENT_RANK() OVER (PARTITION BY step_name ORDER BY completed_at-COALESCE(NULLIF(round_started_at,0),started_at)) AS ranked FROM step_results WHERE status='completed' AND started_at>0 AND completed_at>=COALESCE(NULLIF(round_started_at,0),started_at)) WHERE ranked<=0.9 GROUP BY name`
	if err := r.query(ctx, q, &rows); err != nil {
		return nil, err
	}
	usual := map[string]time.Duration{}
	for _, row := range rows {
		usual[row.Name] = time.Duration(row.Seconds) * time.Second
	}
	return usual, nil
}

// StepHarness is a gate step on the harness its run's agents ran on.
type StepHarness struct {
	Step    string
	Harness string
}

// UsualRoundTimes is how long a round of each step usually runs on this
// machine on each harness: the time nine in ten of its recorded rounds took,
// the shortest that at least nine in ten of them took no longer than, a fix
// round counted as a round of its own. A run's harness is the one its
// agents ran on, kimi's recorded as acp:kimi read as kimi, and a run whose
// agents ran on none has no harness to measure it by. A step that has no
// round on record on a harness has no time for it.
func (r Reader) UsualRoundTimes(ctx context.Context) (map[StepHarness]time.Duration, error) {
	var rows []struct {
		Step    string `json:"step"`
		Harness string `json:"harness"`
		Seconds int64  `json:"seconds"`
	}
	q := `WITH harnesses AS (SELECT run_id,MAX(CASE WHEN instr(agent,':')>0 THEN substr(agent,instr(agent,':')+1) ELSE agent END) AS harness FROM agent_invocations GROUP BY run_id),
rounds AS (SELECT s.step_name AS step,h.harness,d.duration_ms AS ms FROM step_rounds d JOIN step_results s ON s.id=d.step_result_id JOIN harnesses h ON h.run_id=s.run_id WHERE d.duration_ms>0)
SELECT step,harness,ms/1000 AS seconds FROM (SELECT step,harness,ms,ROW_NUMBER() OVER (PARTITION BY step,harness ORDER BY ms) AS position,COUNT(*) OVER (PARTITION BY step,harness) AS counted FROM rounds) WHERE position=(9*counted+9)/10`
	if err := r.query(ctx, q, &rows); err != nil {
		return nil, err
	}
	usual := map[StepHarness]time.Duration{}
	for _, row := range rows {
		usual[StepHarness{Step: row.Step, Harness: row.Harness}] = time.Duration(row.Seconds) * time.Second
	}
	return usual, nil
}

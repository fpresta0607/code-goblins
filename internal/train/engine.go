package train

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/lock"
)

const (
	// noCIWithin bounds the wait for GitHub to show the expected head and a
	// check on a published pull request before green proof is recorded.
	noCIWithin = 20 * time.Minute
	// RunDeadline bounds a run whose checks never finish, as when the
	// repository's runners are down.
	RunDeadline = 3 * time.Hour
	// maxMoved is how many runs in a row the base may move during before the
	// train stops: on a main that never holds still nothing it tests lands.
	maxMoved = 3
	// maxErrors bounds transient failures before green proof and ordinary
	// merge attempts; green proof and interrupted landings stay recoverable.
	maxErrors = 5
	// mergedReads bounds how often GitHub is read for the pull requests a run
	// landed to show as merged, and mergedReadAfter is the pause between.
	mergedReads     = 3
	mergedReadAfter = 5 * time.Second
	// callWithin bounds one command and one request to GitHub.
	callWithin = 3 * time.Minute
)

var (
	// ErrRunning says a train is already running on the repository.
	ErrRunning = errors.New("a merge train is already running on this repository")
	// ErrBusy says another process is taking the train's next step.
	ErrBusy          = errors.New("another process is moving this merge train")
	errMergeRefused  = errors.New("the tested pull request did not merge")
	errBranchCustody = errors.New("the train branch identity must be reconciled")
)

// Repository is where a train runs: the GitHub repository as owner/name, a
// local clone of it whose origin is that repository, and the branch pull
// requests merge into.
//
// LandsLoneRider lets a train of one pull request land it on its own CI run
// when that run tested the tree that would land (own_run.go). It holds only
// where a pull request's own run starts every job a train's run would: a
// repository whose workflows test less on a pull request's own run, as
// code-goblins' do, leaves it off.
//
// LoneRiderWait is how long one finished pull request waits for a second to
// share a train run with before it rides alone, which the supervisor reads.
type Repository struct {
	Slug           string
	Checkout       string
	Base           string
	LandsLoneRider bool
	LoneRiderWait  time.Duration
	// LandsHeld says the repository's pull requests land held
	// (project.DeliveryPolicy.PullRequestsLandHeld).
	LandsHeld bool
}

// Engine builds trains and takes them a step at a time. Every git command
// runs in the repository's checkout and touches neither its working tree nor
// its branches: a train is built from commits alone and pushed by commit.
// Each step records what is due before it acts, so a step cut short, by a
// restart or a network, is taken on by the next one.
type Engine struct {
	// Commands runs git, and gh for what the train writes to GitHub: its pull
	// request, its label, a rerun and a merge. GitHub is what it reads there.
	Commands execx.Runner
	GitHub   *githubapi.Client
	StateDir string
	Now      func() time.Time
	// Wait pauses before GitHub is read again for what a run landed.
	Wait func(time.Duration)
	// TellGoblin types text into a goblin's terminal, and TellCEO reaches
	// the CEO. A nonempty identity denotes a durable one-time notice.
	TellGoblin func(ctx context.Context, task, text string) error
	TellCEO    func(ctx context.Context, identity, text string) error
	// Landed, when set, hears of each pull request the train merged, once it
	// is recorded: AFK mode's log keeps what merged while he is away.
	Landed func(ctx context.Context, t Train, car Car)
	// FailedOnce, when set, hears of the tests a run of the train that
	// passed saw fail once and pass on their second try, once a run: each
	// is a root issue to file.
	FailedOnce func(ctx context.Context, t Train, tests []string)
}

// Start records a train of riders, which Riders put in queue order, builds
// them onto repo's base, pushes them and opens the train's pull request. A
// train already running on repo is refused with ErrRunning. A train none of
// whose riders merges cleanly onto the base stops at once without CI. A
// start cut short is kept, and its next step resumes the recorded build or
// publication.
func (e Engine) Start(ctx context.Context, repo Repository, riders []Car) (Train, error) {
	if len(riders) == 0 {
		return Train{}, errors.New("merge train: no pull request rides")
	}
	unlock, err := e.lock(repo.Slug)
	if err != nil {
		return Train{}, err
	}
	defer unlock()
	trains, err := List(e.StateDir)
	if err != nil {
		return Train{}, err
	}
	if running, isRunning := Running(trains, repo.Slug); isRunning {
		return running, fmt.Errorf("%w: %s (%s)", ErrRunning, running.ID, running.PR)
	}
	now := e.Now().UTC()
	// A train is named by the second it started, and one started in a second
	// a recorded train of the repository is named by takes the next free one,
	// so it never takes that train's record or branch.
	stamp := now.Format("20060102-150405")
	for named := now; slices.ContainsFunc(trains, func(other Train) bool { return other.ID == filepath.Base(repo.Slug)+"-"+stamp }); {
		named = named.Add(time.Second)
		stamp = named.Format("20060102-150405")
	}
	t := Train{
		ID:             filepath.Base(repo.Slug) + "-" + stamp,
		Repository:     repo.Slug,
		Checkout:       repo.Checkout,
		Base:           repo.Base,
		Branch:         BranchPrefix + stamp,
		State:          StateTesting,
		LandsLoneRider: repo.LandsLoneRider,
		Started:        now,
	}
	for _, car := range riders {
		car.State = CarRiding
		t.Cars = append(t.Cars, car)
	}
	if err := e.rebuild(ctx, &t, ""); err != nil {
		// What cut the start short is the kept train's first failed step,
		// counted as Advance counts each later one.
		if ctx.Err() == nil && !t.IsFinished() {
			t.Errors = 1
			if errors.Is(err, errBranchCustody) {
				err = e.holdBranch(ctx, &t, err)
				return t, err
			}
			err = errors.Join(err, e.save(&t))
		}
		return t, err
	}
	switch run := t.openRun(); {
	case t.IsFinished():
	case run != nil && run.OwnRun != "":
		e.tellCEO(ctx, fmt.Sprintf("merge_train: %s train %s lands %s on its own CI run (%s), which tested it merged onto %s at %s, the tree that lands, so no train run tests it again; hold other merges to %s until it lands", t.Repository, t.ID, t.numbers(t.carsIn(CarRiding)), run.OwnRun, t.Base, short(t.BaseSHA), t.Base))
	default:
		e.tellCEO(ctx, fmt.Sprintf("merge_train: %s started train %s with %s onto %s, testing them together in one CI run (%s); hold other merges to %s until it lands", t.Repository, t.ID, t.numbers(t.carsIn(CarRiding)), t.Base, t.PR, t.Base))
	}
	return t, nil
}

// Advance takes the running train id one step under its repository lock.
// A failed step resumes from the persisted record. Green merge holds,
// interrupted landings and unknown branch identities preserve custody
// instead of ending the train at the ordinary transient-error limit.
// Another process taking the train's step is ErrBusy.
func (e Engine) Advance(ctx context.Context, id string) (Train, error) {
	t, err := Read(e.StateDir, id)
	if err != nil || t.IsFinished() {
		return t, err
	}
	unlock, err := e.lock(t.Repository)
	if err != nil {
		return t, err
	}
	defer unlock()
	if t, err = Read(e.StateDir, id); err != nil || t.IsFinished() {
		return t, err
	}
	if err := e.notifyMergeHold(ctx, &t); err != nil {
		return t, err
	}
	stepErr := e.step(ctx, &t)
	if stepErr == nil {
		if run := t.openRun(); t.Errors > 0 && (run == nil || run.MergeHold == "") {
			t.Errors = 0
			return t, e.save(&t)
		}
		return t, nil
	}
	if ctx.Err() != nil {
		return t, stepErr
	}
	// The record is what the failed step left saved, not what it changed in
	// memory before it failed.
	kept, err := Read(e.StateDir, id)
	if err != nil || kept.IsFinished() {
		return kept, errors.Join(stepErr, err)
	}
	if errors.Is(stepErr, errBranchCustody) {
		kept.Errors++
		err = e.holdBranch(ctx, &kept, stepErr)
		return kept, err
	}
	kept.Errors++
	if kept.Landing {
		return kept, errors.Join(stepErr, e.save(&kept))
	}
	if run := kept.openRun(); run != nil && len(run.Passed) > 0 && (kept.Errors >= maxErrors || errors.Is(stepErr, errMergeRefused) && strings.Contains(stepErr.Error(), "base branch policy prohibits the merge")) {
		err = e.holdMerge(ctx, &kept, stepErr.Error(), run.MergeReadiness)
		return kept, err
	}
	if kept.Errors < maxErrors {
		return kept, errors.Join(stepErr, e.save(&kept))
	}
	note := fmt.Sprintf("its step failed %d times in a row, last: %v", kept.Errors, stepErr)
	err = e.finish(ctx, &kept, StateFailed, note)
	if errors.Is(err, errBranchCustody) {
		err = e.holdBranch(ctx, &kept, err)
	}
	return kept, err
}

// step takes the train's next step from what its record says.
func (e Engine) step(ctx context.Context, t *Train) error {
	run := t.openRun()
	if t.Landing && len(t.carsIn(CarRiding)) == 0 {
		return e.recordLanding(ctx, t)
	}
	// A held run whose early proof is being judged afresh (green_proof.go)
	// still reads a hand merge as its landing.
	if t.Landing || run != nil && (len(run.Passed) > 0 || run.MergeHold != "") {
		commit := t.Head
		if run != nil && run.OwnRun != "" {
			commit = t.Cars[t.carsIn(CarRiding)[0]].Head
		}
		onBase, err := e.isOnBase(ctx, *t, commit)
		if err != nil {
			return err
		}
		if onBase {
			t.Landing = true
			if err := e.save(t); err != nil {
				return err
			}
			return e.recordLanding(ctx, t)
		}
		t.Landing = false
	}
	if run != nil && run.OwnRun == "" && run.PR == "" {
		changed, _, err := e.recheck(ctx, t)
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			t.endRun(RunChanged, "")
			return e.rebuild(ctx, t, strings.Join(changed, "; "))
		}
		if err := e.publish(ctx, t); err != nil {
			return err
		}
	}
	if run == nil || t.Head == "" || t.PR == "" && run.OwnRun == "" {
		return e.rebuild(ctx, t, "")
	}
	outcome, checks, prChecks, readiness, ciErr := e.ci(ctx, *t)
	if ciErr != nil && outcome != "unproven" {
		return ciErr
	}
	if run.OwnRun == "" && len(run.Passed) > 0 && isPrematureProof(run.Passed, checks) && sameChecks(run.PRChecks, prChecks) {
		// A proof taken before the head had all its checks is none: the
		// checks are judged afresh, as a step that read them. A changed
		// PR-only check still holds the proof, as below. The hold and its
		// notice stay, but the readiness it was held at, unless a merge was
		// tried on it, no longer stands, so a ready one may merge the new
		// proof once.
		t.Note = fmt.Sprintf("its green proof of %d checks was taken before the head had all its checks, so the %d it has now are judged afresh", len(run.Passed), len(checks))
		run.Passed, run.PRChecks, t.Errors = nil, nil, 0
		if run.MergeAttempts == 0 {
			run.MergeReadiness = ""
		}
		if err := e.save(t); err != nil {
			return err
		}
	}
	if ciErr == nil && run != nil && len(run.Passed) == 0 {
		run.PRChecks = prChecks
	}
	if outcome != "passed" && t.DeployHold != nil {
		t.DeployHold, t.Note = nil, ""
		if err := e.save(t); err != nil {
			return err
		}
	}
	if run != nil && (len(run.Passed) > 0 || ciErr != nil) {
		if outcome == "stale" && run.OwnRun == "" {
			return e.holdMerge(ctx, t, "the train head no longer matches the green proof", readiness)
		}
		if outcome != "stale" && outcome != "closed" {
			base, err := e.baseSHA(ctx, *t)
			if err != nil {
				return err
			}
			if base != t.BaseSHA {
				return e.rebuildOnMovedBase(ctx, t, base)
			}
		}
	}
	if outcome != "closed" && (ciErr != nil || run != nil && len(run.Passed) > 0 && (outcome != "passed" || !sameChecks(run.PRChecks, prChecks))) {
		changed, _, err := e.recheck(ctx, t)
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			t.endRun(RunChanged, "")
			return e.rebuild(ctx, t, "the run no longer applies, since "+strings.Join(changed, "; "))
		}
		if ciErr != nil {
			return ciErr
		}
		return e.holdMerge(ctx, t, proofDifference(slices.Concat(run.Passed, run.PRChecks), slices.Concat(checks, prChecks)), readiness)
	}
	if outcome == "failed" {
		_, failed := checksOutcome(checks)
		if run != nil {
			run.Failed = failedChecks(failed)
			if len(run.FailedOnce) > 0 {
				run.RetryChecks = checks
			}
			if err := e.save(t); err != nil {
				return err
			}
		}
		retriedOutcome, err := e.secondTry(ctx, t, failed)
		if err != nil {
			return err
		}
		outcome = retriedOutcome
	}
	waited := e.Now().Sub(t.Pushed)
	switch {
	case outcome == "closed":
		return e.finish(ctx, t, StateFailed, "its pull request "+t.PR+" was closed or merged by hand")
	case outcome == "stale" && waited >= noCIWithin:
		return e.rebuild(ctx, t, fmt.Sprintf("GitHub did not show the train's head %s within %s of its push, so it was built and pushed again", short(t.Head), noCIWithin))
	case outcome == "none" && waited >= noCIWithin:
		return e.finish(ctx, t, StateFailed, fmt.Sprintf("no CI ran on its pull request %s within %s of the push, or every check was skipped: check the repository's workflows run on pull requests", t.PR, noCIWithin))
	case outcome == "pending" && waited >= RunDeadline:
		note := fmt.Sprintf("CI on its pull request %s did not finish within %s of the push", t.PR, RunDeadline)
		if awaited := t.awaitedWorkflows(checks); len(awaited) > 0 {
			note += ", and no check of " + strings.Join(awaited, ", ") + ", which its riders' own runs carried, ever appeared on it"
		}
		return e.finish(ctx, t, StateFailed, note)
	case outcome == "passed":
		if run != nil {
			if len(run.Passed) == 0 {
				run.Passed = checks
				run.Failed = nil
				if err := e.save(t); err != nil {
					return err
				}
			} else if !sameChecks(run.Passed, checks) {
				return e.holdMerge(ctx, t, proofDifference(run.Passed, checks), readiness)
			}
		}
		if err := e.noteFailedOnce(ctx, t); err != nil {
			return err
		}
		return e.land(ctx, t, readiness)
	case outcome == "failed":
		_, failed := checksOutcome(checks)
		return e.halve(ctx, t, failed)
	case outcome == "changed":
		return e.rebuild(ctx, t, t.Note)
	}
	return nil
}

// ci reads the CI of the train's pull request at its head: "stale" until
// GitHub shows the head, "none" while no check on it ran, "pending" until
// every check on it concluded, "closed" once the pull request is not open,
// else "passed" or "failed", with the observed checks.
// Proof errors return "unproven" so step reconciles lifecycle changes before
// refusing incomplete checks or unproven native attestation provenance.
// It also returns GitHub's current merge readiness.
func (e Engine) ci(ctx context.Context, t Train) (string, []Check, []Check, string, error) {
	url, head := t.PR, t.Head
	if run := t.openRun(); run != nil && run.OwnRun != "" {
		url, head = run.PR, t.Cars[t.carsIn(CarRiding)[0]].Head
	}
	read, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	view, err := viewPullRequest(read, e.GitHub, url)
	if err != nil {
		return "", nil, nil, "", fmt.Errorf("merge train %s: read its CI: %w", t.ID, err)
	}
	if view.State != "OPEN" && view.State != "CLOSED" && view.State != "MERGED" || view.HeadRefOid == "" {
		return "", nil, nil, view.MergeStateStatus, fmt.Errorf("merge train %s: GitHub did not identify its pull request state and head", t.ID)
	}
	if view.State != "OPEN" {
		return "closed", nil, nil, view.MergeStateStatus, nil
	}
	if view.HeadRefOid != head {
		return "stale", nil, nil, view.MergeStateStatus, nil
	}
	if !view.completeChecks() {
		return "unproven", nil, nil, view.MergeStateStatus, fmt.Errorf("merge train %s: GitHub returned an incomplete check rollup for %s", t.ID, url)
	}
	// A run that did not create every job (UnfinishedRuns) has not finished
	// testing the head: the train waits, as for checks still running, until a
	// rerun finishes it or RunDeadline passes.
	if len(view.UnfinishedRuns()) > 0 {
		return "pending", view.Checks(), nil, view.MergeStateStatus, nil
	}
	checks := view.Checks()
	var prChecks []Check
	attestation, _ := nativeAttestation(checks)
	if run := t.openRun(); (run == nil || run.OwnRun == "") && attestation != nil && attestation.Status == "COMPLETED" && attestation.Conclusion == "FAILURE" {
		isNative, err := e.isNativePRCheck(ctx, t, *attestation, t.Head)
		if err != nil {
			return "unproven", nil, nil, view.MergeStateStatus, err
		}
		if isNative {
			for _, i := range t.carsIn(CarRiding) {
				car := t.Cars[i]
				if !successfulAttestation(car.NativeAttestation) {
					return "unproven", nil, nil, view.MergeStateStatus, fmt.Errorf("merge train %s: #%d has no admitted native attestation", t.ID, t.Cars[i].Number)
				}
				isNative, err := e.isNativePRCheck(ctx, t, *car.NativeAttestation, car.Head)
				if err != nil {
					return "unproven", nil, nil, view.MergeStateStatus, err
				}
				if !isNative {
					return "unproven", nil, nil, view.MergeStateStatus, fmt.Errorf("merge train %s: #%d's native attestation provenance does not match the required PR-only workflow", t.ID, car.Number)
				}
			}
			prChecks = []Check{*attestation}
			for i, check := range checks {
				if check == *attestation {
					checks = append(checks[:i:i], checks[i+1:]...)
					break
				}
			}
		}
	}
	outcome, _ := checksOutcome(checks)
	// A head is green only once it has all its checks (green_proof.go).
	if view.hasRunningWorkflow() || outcome == "passed" && len(t.awaitedWorkflows(checks)) > 0 {
		outcome = "pending"
	}
	return outcome, checks, prChecks, view.MergeStateStatus, nil
}

// isNativePRCheck binds the exact job/workflow pair to the native PR-only
// workflow file, event and PR head. A same-named foreign job or workflow
// is ordinary CI and receives no exception.
func (e Engine) isNativePRCheck(ctx context.Context, t Train, check Check, head string) (bool, error) {
	if !check.isNativePRCheck(t.Repository, head) {
		return false, nil
	}
	var run struct {
		ID          int64  `json:"id"`
		NodeID      string `json:"node_id"`
		SuiteID     int64  `json:"check_suite_id"`
		SuiteNodeID string `json:"check_suite_node_id"`
		WorkflowID  int64  `json:"workflow_id"`
		Attempt     int    `json:"run_attempt"`
		Path        string `json:"path"`
		Event       string `json:"event"`
		Head        string `json:"head_sha"`
		Repository  struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := e.get(ctx, fmt.Sprintf("repos/%s/actions/runs/%d", t.Repository, check.RunID), &run); err != nil {
		return false, err
	}
	if run.ID != check.RunID || run.NodeID != check.RunNodeID || run.SuiteID != check.SuiteID || run.SuiteNodeID != check.SuiteNodeID || run.WorkflowID != check.WorkflowID || run.Attempt != check.RunAttempt || run.Path != nativeAttestationPath || run.Event != "pull_request" || run.Head != head || run.Repository.FullName != t.Repository {
		return false, nil
	}
	var workflow struct {
		ID     int64  `json:"id"`
		NodeID string `json:"node_id"`
		Name   string `json:"name"`
		Path   string `json:"path"`
	}
	if err := e.get(ctx, fmt.Sprintf("repos/%s/actions/workflows/%d", t.Repository, check.WorkflowID), &workflow); err != nil {
		return false, err
	}
	return workflow.ID == check.WorkflowID && workflow.NodeID == check.WorkflowNodeID && workflow.Name == nativeAttestationWorkflow && workflow.Path == nativeAttestationPath, nil
}

func (e Engine) save(t *Train) error {
	t.Updated = e.Now().UTC()
	return write(e.StateDir, *t)
}

// lock takes the repository's train lock for this process, or says another
// process holds it.
func (e Engine) lock(repository string) (func(), error) {
	dir := Dir(e.StateDir)
	name := strings.ToLower(strings.ReplaceAll(repository, "/", "-")) + ".lock"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if _, err := lock.AcquireExclusiveNamed(dir, name); err != nil {
		if errors.Is(err, lock.ErrHeld) {
			return nil, fmt.Errorf("%w: %v", ErrBusy, err)
		}
		return nil, err
	}
	return func() { _ = lock.ReleaseExclusiveNamed(dir, name) }, nil
}

// run runs name in dir and returns its trimmed output, or an error naming
// what it printed to stderr.
func (e Engine) run(ctx context.Context, dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	result, err := e.Commands.Run(ctx, execx.Request{Dir: dir, Name: name, Args: args})
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, args[0], err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("%s %s exited %d: %s", name, strings.Join(args[:min(2, len(args))], " "), result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

// get reads path, relative to the root of GitHub's API, into into, bounded
// as a command is.
func (e Engine) get(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	return e.GitHub.Get(ctx, path, into)
}

// ask reads path, relative to the root of GitHub's API, as GitHub answers it,
// bounded as a command is.
func (e Engine) ask(ctx context.Context, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callWithin)
	defer cancel()
	return e.GitHub.Do(ctx, http.MethodGet, path, nil)
}

// runWithBody runs gh in dir with args and body, which gh reads from the
// file --body-file names. A body is prose of many lines, and prose on a
// command line is what Microsoft Defender reads as a lure pasted into a
// terminal, so it never goes there.
func (e Engine) runWithBody(ctx context.Context, dir, body string, args ...string) (string, error) {
	file, err := os.CreateTemp("", "goblins-train-body-*.md")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(body)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	return e.run(ctx, dir, "gh", append(args, "--body-file", file.Name())...)
}

func short(sha string) string {
	return sha[:min(len(sha), 7)]
}

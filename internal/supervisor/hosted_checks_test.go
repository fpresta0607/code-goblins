package supervisor

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/githubtest"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// hostedRollup is goblin cg-wakes's pull request 209 with the given checks and
// review decision, as gh pr list reports it.
func hostedRollup(review string, checks ...string) string {
	return `[{"number":209,"url":"https://github.com/o/r/pull/209","headRefName":"feat/wakes","headRefOid":"3d7072f8aa","reviewDecision":"` + review + `","statusCheckRollup":[` + strings.Join(checks, ",") + `]}]`
}

const (
	testRunning   = `{"__typename":"CheckRun","name":"test","status":"IN_PROGRESS","conclusion":"","startedAt":"2026-09-30T12:01:00Z","detailsUrl":"https://github.com/o/r/actions/runs/5/job/50"}`
	testFailed    = `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"FAILURE","completedAt":"2026-09-30T12:30:00Z","detailsUrl":"https://github.com/o/r/actions/runs/5/job/50"}`
	testCancelled = `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"CANCELLED","completedAt":"2026-09-30T12:30:00Z","detailsUrl":"https://github.com/o/r/actions/runs/5/job/50"}`
	testPassed    = `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-09-30T12:30:00Z","detailsUrl":"https://github.com/o/r/actions/runs/5/job/50"}`
	lintRunning   = `{"__typename":"CheckRun","name":"lint","status":"QUEUED","conclusion":"","detailsUrl":"https://github.com/o/r/actions/runs/5/job/51"}`
	lintPassed    = `{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-09-30T12:03:00Z","detailsUrl":"https://github.com/o/r/actions/runs/5/job/51"}`
	scanFailed    = `{"__typename":"StatusContext","context":"GitGuardian Security Checks","state":"FAILURE","targetUrl":"https://dashboard.gitguardian.com/workspace/1/incidents"}`
	scanPassed    = `{"__typename":"StatusContext","context":"GitGuardian Security Checks","state":"SUCCESS","targetUrl":"https://dashboard.gitguardian.com/workspace/1"}`
	// deployLimited is the Vercel entry gh returned live for a head the host
	// rate limited, but for the team's name: no description, only the target
	// of its upgrade page for that limit (#1194).
	deployLimited = `{"__typename":"StatusContext","context":"Vercel","startedAt":"2026-10-19T05:10:00Z","state":"FAILURE","targetUrl":"https://vercel.com/acme-projects?upgradeToPro=build-rate-limit"}`
	deployFailed  = `{"__typename":"StatusContext","context":"Vercel","startedAt":"2026-10-19T05:10:00Z","state":"FAILURE","targetUrl":"https://vercel.com/acme-projects/app/9xYzBuildFailed"}`
)

// cardChecks reads the hosted checks the board's snapshot shows on a task's
// card after the poll at now, as the JSON the board reads.
func cardChecks(t *testing.T, s *Service, id string, now time.Time) map[string]any {
	t.Helper()
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	s.cycle(context.Background(), false)
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(snapshot.Tasks, func(task Task) bool { return task.ID == id })
	if index < 0 {
		t.Fatalf("tasks = %+v, want %s", snapshot.Tasks, id)
	}
	data, err := json.Marshal(snapshot.Tasks[index])
	if err != nil {
		t.Fatal(err)
	}
	var card map[string]any
	if err := json.Unmarshal(data, &card); err != nil {
		t.Fatal(err)
	}
	checks, _ := card["hosted_checks"].(map[string]any)
	return checks
}

func TestHostedChecksDoNotReportAnIncompleteRollupAsPassed(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	if err := state.AppendStatus(h.State, "cg-wakes", "done: PR https://github.com/o/r/pull/209"); err != nil {
		t.Fatal(err)
	}
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs = "feat/wakes", "[]"
	forge.pulls = strings.Replace(hostedRollup("", testPassed), `"number":209,`, `"number":209,"isCheckRollupIncomplete":true,`, 1)
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	card := cardChecks(t, s, "cg-wakes", now)
	if card["state"] != "incomplete" {
		t.Fatalf("hosted checks = %v, want incomplete", card)
	}
}

func TestHostedChecksRecoverFromAnIncompleteRollupWhileWaitingForRunners(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	runsWorkflows(t, project)
	liveGoblin(t, h, "cg-wakes", project)
	if err := state.AppendStatus(h.State, "cg-wakes", "done: PR https://github.com/o/r/pull/209"); err != nil {
		t.Fatal(err)
	}
	forge := forgeFor(project, "cg-wakes")
	forge.branch = "feat/wakes"
	forge.runs = `[{"databaseId":5,"workflowName":"go","status":"queued","headSha":"3d7072f8aa","url":"https://github.com/o/r/actions/runs/5"}]`
	complete := hostedRollup("", scanPassed)
	forge.pulls = complete
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if err := s.checkFleet(t.Context(), now); err != nil {
		t.Fatal(err)
	}

	incomplete := strings.Replace(complete, `"number":209,`, `"number":209,"isCheckRollupIncomplete":true,`, 1)
	for poll, step := range []struct{ pulls, state string }{
		{complete, "waiting"},
		{incomplete, "incomplete"},
		{complete, "waiting"},
	} {
		forge.pulls = step.pulls
		card := cardChecks(t, s, "cg-wakes", now.Add(workflowStartGrace+time.Duration(poll)*ciPollEvery))
		if card["state"] != step.state {
			t.Fatalf("poll %d hosted checks = %v, want %s", poll, card, step.state)
		}
	}
	if wakes := fleetWakeRecords(t, h, "ci"); len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "check rollup is incomplete") {
		t.Fatalf("CI wakes while queued = %+v, want only the incomplete rollup", wakes)
	}
}

// A live goblin's pull request carries its hosted checks onto its card from
// each CI poll: pending while one runs and none has failed, with the first
// running one's page linked, failed as soon as one has, with the failed
// checks named and the first one's page linked, cancelled when they ended
// with one cancelled, and passed when all passed, with the reviewer's
// approval beside it. A status context's page is its target.
func TestHostedChecksReachTheCardOfTheGoblinWhosePullRequestTheyAreOn(t *testing.T) {
	for _, test := range []struct {
		name   string
		review string
		checks []string
		want   map[string]any
	}{
		{"one still running", "", []string{testRunning, lintPassed}, map[string]any{"state": "pending", "head": "3d7072f8aa", "checks": float64(2), "done": float64(1), "started": "2026-09-30T12:01:00Z", "link": "https://github.com/o/r/actions/runs/5/job/50"}},
		{"one still running after one was cancelled", "", []string{testCancelled, lintRunning}, map[string]any{"state": "pending", "head": "3d7072f8aa", "checks": float64(2), "done": float64(1), "failed": []any{"test"}, "link": "https://github.com/o/r/actions/runs/5/job/51"}},
		{"one failed while another runs", "REVIEW_REQUIRED", []string{testFailed, lintRunning}, map[string]any{"state": "failed", "ended": "2026-09-30T12:30:00Z", "head": "3d7072f8aa", "checks": float64(2), "failed": []any{"test"}, "link": "https://github.com/o/r/actions/runs/5/job/50"}},
		{"a status context failed", "", []string{testPassed, scanFailed}, map[string]any{"state": "failed", "ended": "2026-09-30T12:30:00Z", "head": "3d7072f8aa", "checks": float64(2), "failed": []any{"GitGuardian Security Checks"}, "link": "https://dashboard.gitguardian.com/workspace/1/incidents"}},
		{"one was cancelled", "", []string{testCancelled, lintPassed}, map[string]any{"state": "cancelled", "ended": "2026-09-30T12:30:00Z", "head": "3d7072f8aa", "checks": float64(2), "failed": []any{"test"}, "link": "https://github.com/o/r/actions/runs/5/job/50"}},
		{"all passed and approved", "APPROVED", []string{testPassed, lintPassed, scanPassed}, map[string]any{"state": "passed", "ended": "2026-09-30T12:30:00Z", "head": "3d7072f8aa", "checks": float64(3), "approved": true}},
		{"a rate-limited deploy among passing checks", "", []string{testPassed, deployLimited}, map[string]any{"state": "passed", "ended": "2026-09-30T12:30:00Z", "head": "3d7072f8aa", "checks": float64(1), "rate_limited": []any{"Vercel"}}},
		{"a rate-limited deploy beside a real failure", "", []string{testFailed, deployLimited}, map[string]any{"state": "failed", "ended": "2026-09-30T12:30:00Z", "head": "3d7072f8aa", "checks": float64(1), "failed": []any{"test"}, "rate_limited": []any{"Vercel"}, "link": "https://github.com/o/r/actions/runs/5/job/50"}},
		{"a deploy that failed for another reason", "", []string{testPassed, deployFailed}, map[string]any{"state": "failed", "ended": "2026-09-30T12:30:00Z", "head": "3d7072f8aa", "checks": float64(2), "failed": []any{"Vercel"}, "link": "https://vercel.com/acme-projects/app/9xYzBuildFailed"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, h := fleetService(t)
			project := t.TempDir()
			liveGoblin(t, h, "cg-wakes", project)
			if err := state.AppendStatus(h.State, "cg-wakes", "done: PR https://github.com/o/r/pull/209"); err != nil {
				t.Fatal(err)
			}
			forge := forgeFor(project, "cg-wakes")
			forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", hostedRollup(test.review, test.checks...)
			s.Options.CI = forge
			s.Options.GitHub = githubtest.Client(forge)

			// Act
			checks := cardChecks(t, s, "cg-wakes", time.Date(2026, 9, 30, 12, 31, 0, 0, time.UTC))

			// Assert
			delete(checks, "at")
			got, _ := json.Marshal(checks)
			want, _ := json.Marshal(test.want)
			if string(got) != string(want) {
				t.Errorf("the card's hosted checks = %s, want %s", got, want)
			}
		})
	}
}

// A pull request with no checks has nothing to show, and a goblin's card
// shows no other pull request's checks.
func TestHostedChecksShowNothingForAPullRequestWithoutChecksOrAnotherGoblins(t *testing.T) {
	// Arrange
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	liveGoblin(t, h, "cg-other", project)
	if err := state.AppendStatus(h.State, "cg-wakes", "done: PR https://github.com/o/r/pull/209"); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendStatus(h.State, "cg-other", "done: PR https://github.com/o/r/pull/210"); err != nil {
		t.Fatal(err)
	}
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", hostedRollup("")
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 31, 0, 0, time.UTC)

	// Act
	none := cardChecks(t, s, "cg-wakes", now)
	other := cardChecks(t, s, "cg-other", now)

	// Assert
	if none != nil || other != nil {
		t.Errorf("hosted checks = %v on the pull request with none, %v on another goblin's card; want neither", none, other)
	}
}

// A draft's run skips its jobs, and a check that was skipped tested
// nothing, so a pull request whose every check was skipped shows no result
// on its card, as one with no checks does, never that its checks passed.
func TestHostedChecksShowNothingForAPullRequestWhoseEveryCheckWasSkipped(t *testing.T) {
	// Arrange
	const testSkipped = `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SKIPPED","completedAt":"2026-09-30T12:30:00Z"}`
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	if err := state.AppendStatus(h.State, "cg-wakes", "done: PR https://github.com/o/r/pull/209"); err != nil {
		t.Fatal(err)
	}
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs = "feat/wakes", "[]"
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 31, 0, 0, time.UTC)

	// Act
	forge.pulls = hostedRollup("", testPassed)
	ran := cardChecks(t, s, "cg-wakes", now)
	forge.pulls = hostedRollup("", testSkipped)
	skipped := cardChecks(t, s, "cg-wakes", now.Add(ciPollEvery))
	// A draft's run, whose draft job succeeded while every other job was
	// skipped: that job reads whether the pull request is a draft and tests
	// nothing (#963).
	forge.pulls = hostedRollup("", draftStatePassed, testSkipped)
	drafted := cardChecks(t, s, "cg-wakes", now.Add(2*ciPollEvery))
	// A deploy the host rate limited never built the head either.
	forge.pulls = hostedRollup("", testSkipped, deployLimited)
	limited := cardChecks(t, s, "cg-wakes", now.Add(3*ciPollEvery))

	// Assert
	if ran == nil || ran["state"] != "passed" {
		t.Fatalf("hosted checks = %v for a pull request whose check passed, want passed, so the card shows checks at all", ran)
	}
	if skipped != nil {
		t.Errorf("hosted checks = %v for a pull request whose every check was skipped, want none", skipped)
	}
	if drafted != nil {
		t.Errorf("hosted checks = %v for a pull request whose only other check than the draft job's was skipped, want none", drafted)
	}
	if limited != nil {
		t.Errorf("hosted checks = %v for a pull request whose checks were skipped or a rate-limited deploy, want none", limited)
	}
}

// Once a pull request has not been read for as long as finished checks are
// kept, its record goes with them.
func TestHostedChecksAreForgottenWithTheChecksTheyCameFrom(t *testing.T) {
	// Arrange
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	if err := state.AppendStatus(h.State, "cg-wakes", "done: PR https://github.com/o/r/pull/209"); err != nil {
		t.Fatal(err)
	}
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", hostedRollup("", testPassed)
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 31, 0, 0, time.UTC)
	if cardChecks(t, s, "cg-wakes", now) == nil {
		t.Fatal("the first poll left no hosted checks on the card")
	}
	forge.pulls = "[]"

	// Act
	kept := cardChecks(t, s, "cg-wakes", now.Add(ciRecordFor-time.Hour))
	forgotten := cardChecks(t, s, "cg-wakes", now.Add(ciRecordFor+time.Hour))

	// Assert
	if kept == nil || forgotten != nil {
		t.Errorf("hosted checks = %v within the record's life, %v after it; want the last reading kept, then gone", kept, forgotten)
	}
}

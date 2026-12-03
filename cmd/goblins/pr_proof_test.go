package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
	"github.com/fpresta0607/code-goblins/internal/train"
)

type proofRunner struct {
	stdout string
	exit   int
	err    error
}

// proofPullRequest answers GitHub's GraphQL read of a pull request with stdout,
// a pull request in the shape gh pr view printed it, as GraphQL gives it.
type proofPullRequest struct {
	stdout string
}

// proofGHRunner answers gh api graphql with the same, for a pull request read
// without a GitHub client.
type proofGHRunner struct {
	stdout string
	args   [][]string
}

const vercelStatusContextJSON = `{"__typename":"StatusContext","context":"Vercel","startedAt":"2026-09-12T21:54:33Z","state":"SUCCESS","targetUrl":"https://vercel.com/siqstack-llc/siqshift/HmkjwsSpLBbfinmpmLtU9arpEUFf"}`

func (r proofRunner) Run(_ context.Context, req execx.Request) (execx.Result, error) {
	if req.Name != "gh" || len(req.Args) < 2 || req.Args[0] != "pr" || req.Args[1] != "view" {
		return execx.Result{}, errors.New("unexpected command")
	}
	return execx.Result{ExitCode: r.exit, Stdout: []byte(r.stdout), Stderr: []byte("gh failed")}, r.err
}

func (r proofPullRequest) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	githubtest.Answer(w, r.answer())
}

func (r proofPullRequest) answer() map[string]any {
	var view map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &view); err != nil {
		panic(err)
	}
	return map[string]any{"repository": map[string]any{"pullRequest": githubtest.PullRequestNode(view)}}
}

func (r *proofGHRunner) Run(_ context.Context, req execx.Request) (execx.Result, error) {
	if req.Name != "gh" || len(req.Args) < 2 || req.Args[0] != "api" || req.Args[1] != "graphql" {
		return execx.Result{}, errors.New("unexpected command")
	}
	r.args = append(r.args, req.Args)
	answer, err := json.Marshal(map[string]any{"data": proofPullRequest{stdout: r.stdout}.answer()})
	return execx.Result{Stdout: answer}, err
}

func TestVerifyPRReadyAcceptsOnlyGreenTerminalEvidence(t *testing.T) {
	r := proofPullRequest{stdout: readyPRView(`{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"},{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"NEUTRAL"},{"__typename":"CheckRun","name":"docs","status":"COMPLETED","conclusion":"SKIPPED"}`)}
	proof, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(r))
	if err != nil {
		t.Fatal(err)
	}
	if proof.HeadRefOID != "abc123" || proof.Checks != 3 {
		t.Fatalf("proof=%+v", proof)
	}
}

func TestVerifyPRReadyAcceptsObservedVercelStatusContext(t *testing.T) {
	proof, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: readyPRView(vercelStatusContextJSON)}))
	if err != nil {
		t.Fatal(err)
	}
	if proof.HeadRefOID != "abc123" || proof.Checks != 1 {
		t.Fatalf("proof=%+v", proof)
	}
}

func TestVerifyPRReadyAcceptsMixedCheckRunsAndStatusContexts(t *testing.T) {
	checks := `{"__typename":"CheckRun","name":"verify","status":"COMPLETED","conclusion":"SUCCESS"},` + vercelStatusContextJSON
	proof, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: readyPRView(checks)}))
	if err != nil {
		t.Fatal(err)
	}
	if proof.Checks != 2 {
		t.Fatalf("proof=%+v", proof)
	}
}

func TestVerifyPRReadyRefusesNonSuccessfulCheckRuns(t *testing.T) {
	cases := []struct {
		name  string
		check string
		want  string
	}{
		{"pending", `{"__typename":"CheckRun","name":"test","status":"IN_PROGRESS","conclusion":""}`, "test is IN_PROGRESS, not completed"},
		{"cancelled", `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"CANCELLED"}`, "test concluded CANCELLED"},
		{"timed out", `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"TIMED_OUT"}`, "test concluded TIMED_OUT"},
		{"failed", `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"FAILURE"}`, "test concluded FAILURE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := proofPullRequest{stdout: readyPRView(tc.check)}
			_, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(r))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
		})
	}
}

func TestVerifyPRReadyRefusesNonSuccessfulStatusContexts(t *testing.T) {
	cases := []struct {
		name  string
		state string
		want  string
	}{
		{"pending", "PENDING", "Vercel is PENDING, not completed"},
		{"failed", "FAILURE", "Vercel concluded FAILURE"},
		{"error", "ERROR", "Vercel concluded ERROR"},
		{"unknown", "STALE", "Vercel is STALE, not completed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check := `{"__typename":"StatusContext","context":"Vercel","state":"` + tc.state + `"}`
			_, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: readyPRView(check)}))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
		})
	}
}

func TestVerifyPRReadyValidatesEveryMixedRollupEntry(t *testing.T) {
	checks := vercelStatusContextJSON + `,{"__typename":"CheckRun","name":"verify","status":"COMPLETED","conclusion":"FAILURE"}`
	_, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: readyPRView(checks)}))
	if err == nil || !strings.Contains(err.Error(), "verify concluded FAILURE") {
		t.Fatalf("err=%v", err)
	}
}

func TestVerifyPRReadyRefusesUnknownRollupShapes(t *testing.T) {
	cases := []struct {
		name  string
		check string
		want  string
	}{
		{"missing type", `{"context":"Vercel","state":"SUCCESS"}`, `missing __typename (name="" context="Vercel" status="" state="SUCCESS" conclusion="")`},
		{"unsupported type", `{"__typename":"DeploymentStatus","name":"deploy","status":"COMPLETED","conclusion":"SUCCESS"}`, `unsupported status check type "DeploymentStatus" (name="deploy" context="" status="COMPLETED" state="" conclusion="SUCCESS")`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: readyPRView(tc.check)}))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
		})
	}
}

func TestVerifyPRReadyRefusesUnverifiedPR(t *testing.T) {
	r := proofPullRequest{stdout: `{"state":"OPEN","isDraft":false,"mergeable":"MERGEABLE","reviewDecision":"","headRefOid":"abc123","statusCheckRollup":[]}`}
	_, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(r))
	if err == nil || !strings.Contains(err.Error(), "no status checks") {
		t.Fatalf("err=%v", err)
	}
}

func TestVerifyPRReadyRefusesDraftConflictAndRequestedChanges(t *testing.T) {
	views := []string{
		`{"state":"OPEN","isDraft":true,"mergeable":"MERGEABLE","headRefOid":"abc","statusCheckRollup":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}]}`,
		`{"state":"OPEN","isDraft":false,"mergeable":"CONFLICTING","headRefOid":"abc","statusCheckRollup":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}]}`,
		`{"state":"OPEN","isDraft":false,"mergeable":"MERGEABLE","reviewDecision":"CHANGES_REQUESTED","headRefOid":"abc","statusCheckRollup":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}]}`,
	}
	for _, view := range views {
		if _, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: view})); err == nil {
			t.Fatalf("expected refusal for %s", view)
		}
	}
}

// A draft's run skips its jobs, and GitHub counts a skipped check as
// passing, so a pull request marked ready reads green on its draft run's
// checks until its ready run registers. A rollup in which no check ran tested
// nothing, and nothing merges on it.
func TestVerifyPRReadyRefusesARollupInWhichNoCheckRan(t *testing.T) {
	for name, checks := range map[string]string{
		"every check skipped":        `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SKIPPED"},{"__typename":"CheckRun","name":"plan","status":"COMPLETED","conclusion":"SKIPPED"}`,
		"skipped and neutral checks": `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SKIPPED"},{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"NEUTRAL"}`,
		// The workflows' draft job reads whether the pull request is a draft
		// and tests nothing: on a draft it succeeds while every other job is
		// skipped (#963).
		"a draft's run, whose draft job succeeded": `{"__typename":"CheckRun","name":"draft state","status":"COMPLETED","conclusion":"SUCCESS"},{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SKIPPED"}`,
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: readyPRView(checks)}))

			// Assert
			if err == nil || !strings.Contains(err.Error(), "no check ran") {
				t.Fatalf("err=%v, want a refusal saying no check ran", err)
			}
		})
	}
}

// The workflows' draft job tests nothing, so how it concluded neither proves
// a head nor refuses one: a read of the draft state that failed ran every job
// all the same, and those passed (#963).
func TestVerifyPRReadyPassesOverTheDraftStateCheck(t *testing.T) {
	// Arrange
	checks := `{"__typename":"CheckRun","name":"draft state","status":"COMPLETED","conclusion":"FAILURE"},{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}`

	// Act
	proof, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: readyPRView(checks)}))

	// Assert
	if err != nil || proof.Checks != 1 {
		t.Fatalf("proof=%+v err=%v, want the head proved by its one check that tested it", proof, err)
	}
}

// A CI run that concluded failure while every job it created passed never
// created the rest, as in the GitHub Actions outage of 2026-11-09, so the gate
// refuses its head however green its checks read (#2229). A run that concluded
// success proves the head, and neither a cancelled draft run the ready run
// superseded, nor one whose jobs were all skipped, nor a run whose failure a
// newer run fixed is such a run.
func TestVerifyPRReadyRefusesARunThatDidNotCreateEveryJob(t *testing.T) {
	job := func(name string, run int, conclusion, suite string) string {
		return fmt.Sprintf(`{"__typename":"CheckRun","name":%q,"workflowName":"CI","workflowId":5,"workflowRunId":%d,"event":"pull_request","branch":"fix/x","status":"COMPLETED","conclusion":%q,"suiteStatus":"COMPLETED","suiteConclusion":%q,"workflowRunUrl":"https://github.com/o/r/actions/runs/%d"}`, name, run, conclusion, suite, run)
	}
	for _, tc := range []struct {
		name, checks, want string
	}{
		{"a run that concluded failure with only green jobs", job("lint", 42671310647, "SUCCESS", "FAILURE") + "," + job("test", 42671310647, "SUCCESS", "FAILURE"), "CI run CI did not create every job: it concluded failure"},
		{"a run that failed to start some jobs", job("lint", 42671310647, "SUCCESS", "STARTUP_FAILURE"), "did not create every job"},
		{"a run that concluded success", job("lint", 42671310647, "SUCCESS", "SUCCESS") + "," + job("test", 42671310647, "SUCCESS", "SUCCESS"), ""},
		{"a run that concluded success after a cancelled draft run", job("lint", 42671300000, "CANCELLED", "CANCELLED") + "," + job("lint", 42671310647, "SUCCESS", "SUCCESS"), ""},
		{"a cancelled run whose jobs were all skipped", job("lint", 42671300000, "SKIPPED", "CANCELLED") + "," + job("test", 42671310647, "SUCCESS", "SUCCESS"), ""},
		{"a run that failed for a reason a newer run fixed", job("test", 42671300000, "FAILURE", "FAILURE") + "," + job("lint", 42671300000, "SUCCESS", "FAILURE") + "," + job("test", 42671310647, "SUCCESS", "SUCCESS") + "," + job("lint", 42671310647, "SKIPPED", "SUCCESS"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			view := strings.Replace(readyPRView(tc.checks), `"number":1,`, `"number":1,"headRefName":"fix/x","associatedPullRequests":[1],`, 1)

			// Act
			_, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: view}))

			// Assert
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
		})
	}
}

// A reopened pull request, or one whose merge ref GitHub recomputed after the
// base moved, starts a new pull_request run on the same head, and the older
// run's jobs stay in the head's rollup. Only each check's newest pull_request
// run judges the head (#2228). A push or a workflow_dispatch run tested
// something else, and sibling jobs of one run can share a name, so neither
// hides another run's or job's failure. A workflow is its id, because two
// workflow files can share a name, and the runs are of this pull request's head
// branch alone, while no other pull request in any state has that branch as its
// head, because the head's rollup also holds the runs of every other pull
// request on that head.
func TestVerifyPRReadyJudgesOnlyEachCheckNewestRun(t *testing.T) {
	// Arrange
	workflowIDs := map[string]int{"go": 10, "install": 20}
	suited := func(workflow string, workflowID int, name, event string, run int, conclusion, branch string) string {
		return fmt.Sprintf(`{"__typename":"CheckRun","name":%q,"workflowName":%q,"workflowId":%d,"workflowRunId":%d,"event":%q,"branch":%q,"status":"COMPLETED","conclusion":%q}`, name, workflow, workflowID, run, event, branch, conclusion)
	}
	check := func(workflow, name, event string, run int, conclusion string) string {
		return suited(workflow, workflowIDs[workflow], name, event, run, conclusion, "fix/x")
	}
	const (
		job         = "test (macos-latest)"
		ownHead     = `"headRefName":"fix/x","associatedPullRequests":[1]`
		sharedHead  = `"headRefName":"fix/x","associatedPullRequests":[1,2]`
		othersHead  = `"headRefName":"fix/x","associatedPullRequests":[2]`
		deletedHead = `"headRefName":"fix/x"`
	)
	reopened := check("go", job, "pull_request", 100, "FAILURE") + "," + check("go", job, "pull_request", 200, "SUCCESS")
	cases := []struct {
		name   string
		head   string
		checks string
		want   string
	}{
		{"a newer pull_request run's success supersedes an older one's failure", ownHead, reopened, ""},
		{"a newer pull_request run's failure is not hidden by an older one's success", ownHead, check("go", job, "pull_request", 100, "SUCCESS") + "," + check("go", job, "pull_request", 200, "FAILURE"), job + " concluded FAILURE"},
		{"a newer pull_request run that skipped the job does not hide an older one's failure", ownHead, check("go", job, "pull_request", 100, "FAILURE") + "," + check("go", job, "pull_request", 200, "SKIPPED") + "," + check("go", "lint", "pull_request", 200, "SUCCESS"), job + " concluded FAILURE"},
		{"a newer pull_request run whose job was neutral does not hide an older one's failure", ownHead, check("go", job, "pull_request", 100, "FAILURE") + "," + check("go", job, "pull_request", 200, "NEUTRAL") + "," + check("go", "lint", "pull_request", 200, "SUCCESS"), job + " concluded FAILURE"},
		{"a newer push run's success does not hide an older pull_request run's failure", ownHead, check("go", job, "pull_request", 100, "FAILURE") + "," + check("go", job, "push", 200, "SUCCESS"), job + " concluded FAILURE"},
		{"a newer workflow_dispatch run's success does not hide an older pull_request run's failure", ownHead, check("go", job, "pull_request", 100, "FAILURE") + "," + check("go", job, "workflow_dispatch", 200, "SUCCESS"), job + " concluded FAILURE"},
		{"an older push run's failure is not hidden by a newer pull_request run's success", ownHead, check("go", job, "push", 100, "FAILURE") + "," + check("go", job, "pull_request", 200, "SUCCESS"), job + " concluded FAILURE"},
		{"sibling jobs of one run with one name are both judged, the failed one first", ownHead, check("go", job, "pull_request", 100, "FAILURE") + "," + check("go", job, "pull_request", 100, "SUCCESS"), job + " concluded FAILURE"},
		{"sibling jobs of one run with one name are both judged, the failed one last", ownHead, check("go", job, "pull_request", 100, "SUCCESS") + "," + check("go", job, "pull_request", 100, "FAILURE"), job + " concluded FAILURE"},
		{"the same job name in another workflow is another check", ownHead, check("go", "test", "pull_request", 100, "FAILURE") + "," + check("install", "test", "pull_request", 200, "SUCCESS"), "test concluded FAILURE"},
		{"two workflows of one name are two checks, the older one's failure is not hidden", ownHead, suited("CI", 11, job, "pull_request", 100, "FAILURE", "fix/x") + "," + suited("CI", 12, job, "pull_request", 200, "SUCCESS", "fix/x"), job + " concluded FAILURE"},
		{"a workflow of no id supersedes nothing", ownHead, suited("go", 0, job, "pull_request", 100, "FAILURE", "fix/x") + "," + suited("go", 0, job, "pull_request", 200, "SUCCESS", "fix/x"), job + " concluded FAILURE"},
		{"a newer run does not hide a failure while a closed sibling pull request shares the head branch", sharedHead, reopened, job + " concluded FAILURE"},
		{"a newer run does not hide a failure while the head branch is only another pull request's", othersHead, reopened, job + " concluded FAILURE"},
		{"a newer run does not hide a failure while the head branch is deleted", deletedHead, reopened, job + " concluded FAILURE"},
		{"a newer run of a suite on another branch does not hide a failure", ownHead, check("go", job, "pull_request", 100, "FAILURE") + "," + suited("go", 10, job, "pull_request", 200, "SUCCESS", "copy/x"), job + " concluded FAILURE"},
		{"a newer run of a suite of no branch does not hide a failure", ownHead, check("go", job, "pull_request", 100, "FAILURE") + "," + suited("go", 10, job, "pull_request", 200, "SUCCESS", ""), job + " concluded FAILURE"},
		{"an older run of a suite on another branch is judged beside a newer run of this pull request's", ownHead, suited("go", 10, job, "pull_request", 100, "FAILURE", "copy/x") + "," + check("go", job, "pull_request", 200, "SUCCESS"), job + " concluded FAILURE"},
		{"a check run of no workflow is never superseded", ownHead, `{"__typename":"CheckRun","name":"scan","status":"COMPLETED","conclusion":"FAILURE"},{"__typename":"CheckRun","name":"scan","status":"COMPLETED","conclusion":"SUCCESS"}`, "scan concluded FAILURE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view := strings.Replace(readyPRView(tc.checks), `"number":1,`, `"number":1,`+tc.head+`,`, 1)

			// Act
			proof, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: view}))

			// Assert
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err=%v, want %q", err, tc.want)
				}
				return
			}
			if err != nil || proof.Checks != 1 {
				t.Fatalf("proof=%+v err=%v, want the head proved by the one check's newest run", proof, err)
			}
		})
	}
}

// A rollup GitHub gave only a page of may hold a failed check on a page not
// read, so the gate fails closed on one, and on one that does not say whether
// it is complete.
func TestVerifyPRReadyRefusesAnIncompleteRollup(t *testing.T) {
	// Arrange
	view := strings.Replace(readyPRView(`{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}`), `"state":"OPEN"`, `"state":"OPEN","isCheckRollupIncomplete":true`, 1)
	cases := map[string]func(contexts map[string]any){
		"more pages follow":        func(map[string]any) {},
		"the page info is missing": func(contexts map[string]any) { delete(contexts, "pageInfo") },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				answer := proofPullRequest{stdout: view}.answer()
				node := answer["repository"].(map[string]any)["pullRequest"].(map[string]any)
				commit := node["commits"].(map[string]any)["nodes"].([]any)[0].(map[string]any)["commit"].(map[string]any)
				change(commit["statusCheckRollup"].(map[string]any)["contexts"].(map[string]any))
				githubtest.Answer(w, answer)
			})

			// Act
			_, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(handler))

			// Assert
			if err == nil || !strings.Contains(err.Error(), "production gate: the PR's check rollup is incomplete") {
				t.Fatalf("err=%v, want a refusal of the incomplete rollup", err)
			}
		})
	}
}

// A head whose rollup fills more than one page, as a reopened pull request's
// superseded runs can, is judged whole: every later page is read, of the same
// head, before any check is judged.
func TestVerifyPRReadyReadsEveryPageOfTheRollup(t *testing.T) {
	// Arrange
	run := func(id int, conclusion string) string {
		return fmt.Sprintf(`{"__typename":"CheckRun","name":"test","workflowName":"go","workflowId":10,"workflowRunId":%d,"event":"pull_request","branch":"fix/x","status":"COMPLETED","conclusion":%q}`, id, conclusion)
	}
	const ownHead = `"headRefName":"fix/x","associatedPullRequests":[1],`
	contexts := func(answer map[string]any) map[string]any {
		pull := answer["repository"].(map[string]any)["pullRequest"].(map[string]any)
		commit := pull["commits"].(map[string]any)["nodes"].([]any)[0].(map[string]any)["commit"].(map[string]any)
		return commit["statusCheckRollup"].(map[string]any)["contexts"].(map[string]any)
	}
	cases := []struct {
		name      string
		first     string
		second    string
		secondOID string
		isLast    bool
		want      string
	}{
		{"a failure on the second page refuses", run(100, "SUCCESS"), `{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"FAILURE"}`, "abc123", true, "lint concluded FAILURE"},
		{"a newer green run on the second page supersedes an older failure on the first", run(100, "FAILURE"), run(200, "SUCCESS"), "abc123", true, ""},
		{"a second page of another head refuses", run(100, "SUCCESS"), run(200, "SUCCESS"), "def456", true, "head moved while its checks were read"},
		{"a second page that names no next page although more follow refuses", run(100, "SUCCESS"), run(200, "SUCCESS"), "abc123", false, "check rollup is incomplete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var afters []string
			handler := http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				var asked struct {
					Variables map[string]any `json:"variables"`
				}
				if err := json.NewDecoder(request.Body).Decode(&asked); err != nil {
					t.Fatal(err)
				}
				after, _ := asked.Variables["after"].(string)
				afters = append(afters, after)
				if after == "" {
					answer := proofPullRequest{stdout: strings.Replace(readyPRView(tc.first), `"number":1,`, `"number":1,`+ownHead, 1)}.answer()
					contexts(answer)["pageInfo"] = map[string]any{"hasNextPage": true, "endCursor": "page-2"}
					githubtest.Answer(w, answer)
					return
				}
				answer := proofPullRequest{stdout: strings.Replace(readyPRView(tc.second), `"headRefOid":"abc123"`, `"headRefOid":"`+tc.secondOID+`"`, 1)}.answer()
				contexts(answer)["pageInfo"] = map[string]any{"hasNextPage": !tc.isLast}
				githubtest.Answer(w, answer)
			})

			// Act
			proof, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(handler))

			// Assert
			if !slices.Equal(afters, []string{"", "page-2"}) {
				t.Fatalf("pages asked after %q, want the first page and then the one after page-2", afters)
			}
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err=%v, want %q", err, tc.want)
				}
				return
			}
			if err != nil || proof.Checks != 1 {
				t.Fatalf("proof=%+v err=%v, want the head proved by the newest run on the second page", proof, err)
			}
		})
	}
}

// A pull request on another host has no GitHub client, so gh asks the same
// query of the pull request's host, not of gh's default one, and its answer is
// judged the same.
func TestVerifyPRReadyReadsThroughGHWhenThereIsNoGitHubClient(t *testing.T) {
	for _, host := range []string{"github.com", "github.example.com"} {
		t.Run(host, func(t *testing.T) {
			// Arrange
			runner := &proofGHRunner{stdout: readyPRView(`{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}`)}

			// Act
			proof, err := verifyPRReady(context.Background(), "https://"+host+"/o/r/pull/7", runner, nil)

			// Assert
			if err != nil || proof.HeadRefOID != "abc123" || proof.Checks != 1 {
				t.Fatalf("proof=%+v err=%v", proof, err)
			}
			if len(runner.args) != 1 {
				t.Fatalf("gh ran %v, want one gh api graphql", runner.args)
			}
			arguments := runner.args[0]
			if flag := slices.Index(arguments, "--hostname"); flag < 0 || flag+1 == len(arguments) || arguments[flag+1] != host {
				t.Fatalf("gh ran %v, want --hostname %s", arguments, host)
			}
			for _, want := range []string{"query=" + train.ViewPullRequestQuery, "owner=o", "name=r", "number=7"} {
				if !slices.Contains(arguments, want) {
					t.Fatalf("gh ran %v, want %q among its arguments", arguments, want)
				}
			}
		})
	}
}

func readyPRView(checks string) string {
	return `{"number":1,"state":"OPEN","isDraft":false,"mergeable":"MERGEABLE","reviewDecision":"APPROVED","headRefOid":"abc123","statusCheckRollup":[` + checks + `]}`
}

func TestVerifyPRReadyCountsARateLimitedDeployAsNotRunNeverAsFailed(t *testing.T) {
	const (
		passed  = `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}`
		failed  = `{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"FAILURE"}`
		skipped = `{"__typename":"CheckRun","name":"e2e","status":"COMPLETED","conclusion":"SKIPPED"}`
		// limited is the Vercel entry gh returned live for a head the host
		// rate limited, but for the team's name: no description, only the
		// target of its upgrade page for that limit (#1194).
		limited = `{"__typename":"StatusContext","context":"Vercel","startedAt":"2026-10-19T05:10:00Z","state":"FAILURE","targetUrl":"https://vercel.com/acme-projects?upgradeToPro=build-rate-limit"}`
		broken  = `{"__typename":"StatusContext","context":"Vercel","startedAt":"2026-10-19T05:10:00Z","state":"FAILURE","targetUrl":"https://vercel.com/acme-projects/app/9xYzBuildFailed"}`
	)
	cases := []struct {
		name   string
		checks string
		want   string
	}{
		{"a rate-limited deploy alone among passing checks passes", passed + "," + limited, ""},
		{"a rate-limited deploy beside a real failure does not", passed + "," + failed + "," + limited, "lint concluded FAILURE"},
		{"a failed deploy with another target does not", passed + "," + broken, "Vercel concluded FAILURE"},
		{"only rate-limited and skipped checks do not", skipped + "," + limited, "no check ran on the PR's head, every one was skipped or neutral, and the host rate limited the deploy of Vercel"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			proof, err := verifyPRReady(context.Background(), "https://github.com/o/r/pull/1", nil, githubtest.Client(proofPullRequest{stdout: readyPRView(tc.checks)}))

			// Assert
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err=%v, want %q", err, tc.want)
				}
				return
			}
			if err != nil || proof.Checks != 1 || len(proof.RateLimited) != 1 || proof.RateLimited[0] != "Vercel" {
				t.Fatalf("proof=%+v err=%v, want one green check and Vercel's deploy named rate limited", proof, err)
			}
		})
	}
}

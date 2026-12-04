package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
	"github.com/fpresta0607/code-goblins/internal/goblinname"
	"github.com/fpresta0607/code-goblins/internal/shipped"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// A new brief names no service, so its task carries none until its author
// names one, and it lists the manifest's services to name from. goblins spawn
// reads what goblins brief wrote.
func TestBriefScaffoldNamesNoServiceAndListsTheManifests(t *testing.T) {
	// Arrange
	home := t.TempDir()
	t.Setenv("GOBLINS_HOME", home)
	manifest := auth.ManifestPath(filepath.Join(home, "data"), "demo")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(`{"project": "demo", "services": [{"name": "github", "method": "cli"}, {"name": "stripe", "method": "env", "env": ["STRIPE_SECRET_KEY"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := runBrief([]string{"t1", "--project", "projects/demo"}, &stdout, &stderr, commandRuntime{})

	// Assert
	if exit != 0 {
		t.Fatalf("runBrief exit=%d stderr=%s", exit, stderr.String())
	}
	body, err := os.ReadFile(strings.TrimSpace(stdout.String()))
	if err != nil {
		t.Fatal(err)
	}
	need, err := auth.NeedFromBrief(string(body))
	if err != nil || need.IsUnstated || len(need.Services) != 0 {
		t.Errorf("the scaffold asks for %+v, %v, want it to say none in the form goblins spawn reads", need, err)
	}
	for _, want := range []string{"credentials: none", "It declares: github, stripe.", "never a value"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("brief scaffold is missing %q:\n%s", want, body)
		}
	}
}

// A new brief names no MCP server either, and lists the servers of the
// project's .mcp.json whose entry holds a value, by name, to name from.
func TestBriefScaffoldNamesNoMCPServerAndListsTheOnesThatHoldAValue(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_HOME", t.TempDir())
	checkout := filepath.Join(t.TempDir(), "demo")
	if err := os.MkdirAll(checkout, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, ".mcp.json"), []byte(standInCmdMCP), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := runBrief([]string{"t1", "--project", checkout}, &stdout, &stderr, commandRuntime{})

	// Assert
	if exit != 0 {
		t.Fatalf("runBrief exit=%d stderr=%s", exit, stderr.String())
	}
	body, err := os.ReadFile(strings.TrimSpace(stdout.String()))
	if err != nil {
		t.Fatal(err)
	}
	need, err := auth.NeedFromBrief(string(body))
	if err != nil || len(need.MCPServers) != 0 || len(need.Services) != 0 {
		t.Errorf("the scaffold asks for %+v, %v, want it to name no server in the form goblins spawn reads", need, err)
	}
	for _, want := range []string{"mcp: none", "They are: literal-env."} {
		if !strings.Contains(string(body), want) {
			t.Errorf("brief scaffold is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(string(body), "stand-in-mcp-env-value") {
		t.Error("the brief scaffold holds a value of a server's entry")
	}
}

// Every goblin reads its brief before it writes a commit, so the brief is
// where a standing authorship rule has to live: a goblin that never sees it
// signs the fleet's history with an author that does not exist.
func TestBriefScaffoldCarriesTheCommitAuthorshipRule(t *testing.T) {
	t.Setenv("GOBLINS_HOME", t.TempDir())

	var stdout, stderr bytes.Buffer
	if exit := runBrief([]string{"t1", "--project", "projects/demo"}, &stdout, &stderr, commandRuntime{}); exit != 0 {
		t.Fatalf("runBrief exit=%d stderr=%s", exit, stderr.String())
	}

	body, err := os.ReadFile(strings.TrimSpace(stdout.String()))
	if err != nil {
		t.Fatal(err)
	}
	// Collapsed to one space so the assertions pin the rule's presence rather
	// than where the template happens to wrap: the first version of this test
	// failed only because the rendered phrase straddled a line break.
	brief := strings.Join(strings.Fields(string(body)), " ")
	for _, want := range []string{
		"## Commits",
		"Never name an AI product",
		"Co-Authored-By",
		"pull request body",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief scaffold is missing %q:\n%s", want, brief)
		}
	}
}

// The scaffold tells its author how to give the goblin's title, and its own
// words give none, so a brief left without the line has its title fitted.
func TestBriefScaffoldSaysHowToGiveTheGoblinsTitleAndGivesNone(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer

	// Act
	exit := runBrief([]string{"t1", "--project", "projects/demo"}, &stdout, &stderr, commandRuntime{})

	// Assert
	if exit != 0 {
		t.Fatalf("runBrief exit=%d stderr=%s", exit, stderr.String())
	}
	body, err := os.ReadFile(strings.TrimSpace(stdout.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "goblin title: Estimate Elf") {
		t.Errorf("brief scaffold does not say how to give the goblin's title:\n%s", body)
	}
	if title, err := goblinname.GivenTitle(string(body)); title != "" || err != nil {
		t.Errorf("the scaffold gives the title %q, %v, want none", title, err)
	}
}

func TestRecordPRDoesNotReplaceTemporarilyUnavailableMetadata(t *testing.T) {
	stateDir := t.TempDir()
	metaPath := filepath.Join(stateDir, "task.meta")
	unavailablePath := metaPath + ".unavailable"
	original := map[string]string{
		"project":        "demo",
		"pipeline_class": "ordinary",
		"pipeline_hash":  "frozen-policy-hash",
	}
	if err := state.WriteMeta(metaPath, original); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(metaPath, unavailablePath); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Remove(metaPath)
		_ = os.Rename(unavailablePath, metaPath)
	}()

	if err := recordPR(stateDir, "task", "https://example.test/pull/1", "abc123"); err == nil {
		t.Fatal("recordPR succeeded while task metadata was unavailable")
	}
	if _, err := os.Stat(metaPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recordPR created replacement metadata: %v", err)
	}
	preserved, err := state.ReadMeta(unavailablePath)
	if err != nil {
		t.Fatal(err)
	}
	if preserved["project"] != original["project"] || preserved["pipeline_class"] != original["pipeline_class"] || preserved["pipeline_hash"] != original["pipeline_hash"] {
		t.Fatalf("task identity or policy changed: %v", preserved)
	}
}

// The commit gh reports as the PR's head, and the one an unrelated local
// branch of the same name in some other checkout happens to sit on.
const (
	prMergeHeadOID  = "3f1a9c0d5e8b47216a0d9c3f1b2e4a67d8c05f93"
	prMergeOtherOID = "aa11bb22cc33dd44ee55ff66aa77bb88cc99dd00"
)

// The gh pr view payload this code parses, in the shape gh 2.86 emits.
const prMergeHeadJSON = `{"number":13,"state":"OPEN","isDraft":false,"mergeable":"MERGEABLE","reviewDecision":"APPROVED","headRefName":"fix/x","headRefOid":"` + prMergeHeadOID + `","headRepository":{"name":"code-goblins"},"headRepositoryOwner":{"login":"fpresta0607"},"statusCheckRollup":[{"__typename":"CheckRun","name":"go","status":"COMPLETED","conclusion":"SUCCESS"}]}`

// gh's message for a DELETE of a ref that is not there, which is what a
// repository with "Automatically delete head branches" enabled produces.
const prMergeRefGone = "gh: Reference does not exist (HTTP 422)"

// git's actual refusal, copied from a reproduction: a branch checked out
// in a worktree cannot be deleted, and -D does not override it either.
const prMergeWorktreeRefusal = "error: cannot delete branch 'fix/x' used by worktree at 'C:/dev/code-goblins/.worktrees/gb-x'"

// prMergeRunner scripts the commands a branch-deleting merge makes and records
// every one of them, so a test can assert what was NOT run as easily as what
// was.
type prMergeRunner struct {
	requests []execx.Request

	mergeExit    int
	viewStdout   string
	deleteExit   int
	deleteStderr string
	// localOid is the commit `git rev-parse` resolves the local branch to; an
	// empty one is a branch that is not there. localStderr with a non-zero
	// localExit is the shape git produces for a branch held by a worktree.
	localOid    string
	localExit   int
	localStderr string
	// queue and queued are what GitHub's API says of the base's merge queue
	// and of the pull request in it; queueExit fails that read. asked records
	// each request of the API.
	queue, queued bool
	queueExit     int
	asked         []string
	// labels are the labels the pull request carries and labelled the ones
	// its history says were put on it.
	labels, labelled []string
	// origins are the origin URLs of checkouts, by folder; a folder with
	// none has no origin.
	origins map[string]string
}

// ServeHTTP answers the two GraphQL reads of a pull request the merge makes,
// the production gate's and the merge queue's, with one pull request that holds
// the fields of both.
func (r *prMergeRunner) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	path := strings.TrimPrefix(request.URL.RequestURI(), "/")
	r.asked = append(r.asked, request.Method+" "+path)
	if request.Method != http.MethodPost || path != "graphql" {
		githubtest.Refuse(w, http.StatusNotFound, "Not Found")
		return
	}
	query, _, err := githubtest.Query(request)
	switch {
	case err != nil:
		githubtest.Refuse(w, http.StatusBadRequest, err.Error())
	case r.queueExit != 0 && query == mergeQueueQuery:
		githubtest.Refuse(w, http.StatusBadGateway, "Bad Gateway")
	default:
		labels, labelled := []any{}, []any{}
		for _, name := range r.labels {
			labels = append(labels, map[string]any{"name": name})
		}
		for _, name := range r.labelled {
			labelled = append(labelled, map[string]any{"label": map[string]any{"name": name}})
		}
		body := r.viewStdout
		if body == "" {
			body = prMergeHeadJSON
		}
		var view map[string]any
		if err := json.Unmarshal([]byte(body), &view); err != nil {
			githubtest.Refuse(w, http.StatusInternalServerError, err.Error())
			return
		}
		pullRequest := githubtest.PullRequestNode(view)
		pullRequest["isMergeQueueEnabled"], pullRequest["isInMergeQueue"] = r.queue, r.queued
		pullRequest["labels"], pullRequest["timelineItems"] = map[string]any{"nodes": labels}, map[string]any{"nodes": labelled}
		githubtest.Answer(w, map[string]any{"repository": map[string]any{"pullRequest": pullRequest}})
	}
}

func (r *prMergeRunner) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	r.requests = append(r.requests, request)
	switch {
	case request.Name == "gh" && request.Args[0] == "pr" && request.Args[1] == "merge":
		if r.mergeExit != 0 {
			return execx.Result{ExitCode: r.mergeExit, Stderr: []byte("gh: merge refused")}, nil
		}
		return execx.Result{Stdout: []byte("Merged pull request #13")}, nil
	case request.Name == "gh" && request.Args[0] == "pr" && request.Args[1] == "view":
		body := r.viewStdout
		if body == "" {
			body = prMergeHeadJSON
		}
		return execx.Result{Stdout: []byte(body)}, nil
	case request.Name == "gh" && request.Args[0] == "api" && request.Args[1] == "graphql":
		return execx.Result{}, errors.New("gh started for a read GitHub's API answers: gh " + strings.Join(request.Args, " "))
	case request.Name == "gh" && request.Args[0] == "api":
		if r.deleteExit != 0 {
			reason := r.deleteStderr
			if reason == "" {
				reason = "HTTP 403: Resource not accessible"
			}
			return execx.Result{ExitCode: r.deleteExit, Stderr: []byte(reason)}, nil
		}
		return execx.Result{}, nil
	case request.Name == "git" && request.Args[0] == "rev-parse":
		if r.localOid == "" {
			return execx.Result{ExitCode: 1}, nil
		}
		return execx.Result{Stdout: []byte(r.localOid + "\n")}, nil
	case request.Name == "git" && request.Args[0] == "branch":
		return execx.Result{ExitCode: r.localExit, Stderr: []byte(r.localStderr)}, nil
	case request.Name == "git" && slices.Equal(request.Args, []string{"config", "--get", "remote.origin.url"}):
		origin, ok := r.origins[request.Dir]
		if !ok {
			return execx.Result{ExitCode: 1}, nil
		}
		return execx.Result{Stdout: []byte(origin + "\n")}, nil
	}
	return execx.Result{}, errors.New("unexpected command: " + request.Name)
}

func (r *prMergeRunner) ran(name string, args ...string) bool {
	for _, request := range r.requests {
		if request.Name != name || len(request.Args) < len(args) {
			continue
		}
		match := true
		for i, want := range args {
			if request.Args[i] != want {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// The defect: git refuses to delete a branch checked out in a worktree, and
// every goblin branch is checked out in one. gh's --delete-branch does both
// deletions as a single step, so that guaranteed local failure decided whether
// the remote ref survived, leaving the fork littered with the branches of
// merged work.
func TestPRMergeDeletesTheRemoteRefEvenWhenTheLocalBranchIsHeldByAWorktree(t *testing.T) {
	runner := &prMergeRunner{
		localOid:    prMergeHeadOID,
		localExit:   1,
		localStderr: prMergeWorktreeRefusal,
	}

	var stdout, stderr bytes.Buffer
	exit := runPRMerge([]string{"https://github.com/o/r/pull/13", "--delete-branch"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", "")

	if exit != 0 {
		t.Fatalf("exit=%d, want 0 - the merge landed, so a leftover local branch is not a failure; stderr=%s", exit, stderr.String())
	}
	if !runner.ran("gh", "api", "--method", "DELETE", "repos/fpresta0607/code-goblins/git/refs/heads/fix/x") {
		t.Error("the remote ref was not deleted, which is the whole point of doing it independently")
	}
	// Premise: the local deletion really was attempted and really did fail.
	// Without this the test would pass on a build that stopped deleting local
	// branches at all, proving nothing about independence.
	if !runner.ran("git", "branch", "-D", "fix/x") {
		t.Error("no local deletion was attempted, so this does not test the local failure path")
	}
	if !strings.Contains(stderr.String(), "the local branch fix/x was left in place") {
		t.Errorf("stderr = %q, want the local failure reported as a warning", stderr.String())
	}
	if !strings.Contains(stderr.String(), "used by worktree") {
		t.Errorf("stderr = %q, want git's own reason carried through", stderr.String())
	}
	if !strings.Contains(stdout.String(), "deleted remote branch fix/x") {
		t.Errorf("stdout = %q, want the remote deletion reported", stdout.String())
	}
}

// gh's flag is what couples the two deletions, so not passing it is the fix.
// Asserting its absence is asserting the defect is gone.
func TestPRMergeNeverForwardsDeleteBranchToGH(t *testing.T) {
	runner := &prMergeRunner{localOid: prMergeHeadOID}

	var stdout, stderr bytes.Buffer
	if exit := runPRMerge([]string{"https://github.com/o/r/pull/13", "--delete-branch"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", ""); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	for _, request := range runner.requests {
		if request.Name != "gh" || len(request.Args) < 2 || request.Args[1] != "merge" {
			continue
		}
		for _, arg := range request.Args {
			if arg == "--delete-branch" {
				t.Fatalf("gh pr merge was given --delete-branch (%v), which recouples the two deletions", request.Args)
			}
		}
	}
}

func TestPRMergeDeletesBothWhenNoWorktreeHoldsTheBranch(t *testing.T) {
	runner := &prMergeRunner{localOid: prMergeHeadOID}

	var stdout, stderr bytes.Buffer
	if exit := runPRMerge([]string{"https://github.com/o/r/pull/13", "--delete-branch"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", ""); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	if !strings.Contains(stdout.String(), "deleted remote branch fix/x") || !strings.Contains(stdout.String(), "deleted local branch fix/x") {
		t.Errorf("stdout = %q, want both deletions reported", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want silence when nothing failed", stderr.String())
	}
}

// With "Automatically delete head branches" enabled the ref is already gone by
// the time the DELETE runs, and gh exits non-zero saying so. The end state the
// flag asks for was reached, so warning that the branch was left in place is
// both false and the kind of noise that trains the reader to ignore the
// warning that matters.
func TestPRMergeStaysSilentWhenTheRemoteRefIsAlreadyGone(t *testing.T) {
	runner := &prMergeRunner{deleteExit: 1, deleteStderr: prMergeRefGone, localOid: prMergeHeadOID}

	var stdout, stderr bytes.Buffer
	if exit := runPRMerge([]string{"https://github.com/o/r/pull/13", "--delete-branch"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", ""); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want silence - the ref is gone, which is what was asked for", stderr.String())
	}
	if strings.Contains(stdout.String(), "deleted remote branch") {
		t.Errorf("stdout = %q, want no claim that ceo deleted a ref it did not", stdout.String())
	}
	if !strings.Contains(stdout.String(), "remote branch fix/x was already gone") {
		t.Errorf("stdout = %q, want the branch reported as gone", stdout.String())
	}
}

// A failed remote deletion must not be reported as a success, and must not
// stop the local cleanup either - the two are independent in both directions.
func TestPRMergeReportsAFailedRemoteDeletionWithoutClaimingIt(t *testing.T) {
	runner := &prMergeRunner{deleteExit: 1, localOid: prMergeHeadOID}

	var stdout, stderr bytes.Buffer
	if exit := runPRMerge([]string{"https://github.com/o/r/pull/13", "--delete-branch"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", ""); exit != 0 {
		t.Fatalf("exit=%d, want 0 - the merge still landed; stderr=%s", exit, stderr.String())
	}
	if strings.Contains(stdout.String(), "deleted remote branch") {
		t.Errorf("stdout = %q, want no claim that the remote ref was deleted", stdout.String())
	}
	if !strings.Contains(stderr.String(), "the remote branch fix/x was left in place") {
		t.Errorf("stderr = %q, want the remote failure reported", stderr.String())
	}
	if !runner.ran("git", "branch", "-D", "fix/x") {
		t.Error("the local cleanup was skipped because the remote one failed; they are independent")
	}
}

// Nothing is deleted for a merge that did not happen.
func TestPRMergeDeletesNothingWhenTheMergeFails(t *testing.T) {
	runner := &prMergeRunner{mergeExit: 1, localOid: prMergeHeadOID}

	var stdout, stderr bytes.Buffer
	if exit := runPRMerge([]string{"https://github.com/o/r/pull/13", "--delete-branch"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", ""); exit != 1 {
		t.Fatalf("exit=%d, want 1 for a refused merge", exit)
	}
	if runner.ran("gh", "api", "--method", "DELETE") || runner.ran("git", "branch") {
		t.Errorf("a branch was deleted for a merge that never landed: %v", runner.requests)
	}
}

// Without the flag the command must stay exactly what it was: one merge.
func TestPRMergeWithoutDeleteBranchRunsOnlyTheMerge(t *testing.T) {
	runner := &prMergeRunner{localOid: prMergeHeadOID}

	var stdout, stderr bytes.Buffer
	if exit := runPRMerge([]string{"https://github.com/o/r/pull/13"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", ""); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	if len(runner.requests) != 1 || !slices.Equal(runner.asked, []string{"POST graphql", "POST graphql"}) {
		t.Errorf("ran %v and asked GitHub's API %q, want the merge run and the proof and the merge queue asked", runner.requests, runner.asked)
	}
	if !runner.ran("gh", "pr", "merge", "https://github.com/o/r/pull/13", "--merge", "--match-head-commit", prMergeHeadOID) {
		t.Errorf("merge was not SHA-pinned: %v", runner.requests)
	}
}

// A reopened pull request's head keeps its older run's jobs in the rollup
// beside its newer run's: goblins pr merge merges on the newer run's success
// and refuses on its failure, whatever the older run concluded (#2228). While
// a closed pull request shares its head branch, that one's runs are on the
// head too, so every run is judged.
func TestPRMergeJudgesEachCheckByItsNewestRun(t *testing.T) {
	job := func(run int, conclusion string) string {
		return fmt.Sprintf(`{"__typename":"CheckRun","name":"test (macos-latest)","workflowName":"go","workflowId":10,"workflowRunId":%d,"event":"pull_request","branch":"fix/x","status":"COMPLETED","conclusion":%q}`, run, conclusion)
	}
	cases := []struct {
		name       string
		associated string
		rollup     string
		wantExit   int
		wantMerge  bool
	}{
		{"an older failed run and a newer green run merge", "[13]", job(100, "FAILURE") + "," + job(200, "SUCCESS"), 0, true},
		{"an older green run and a newer failed run do not", "[13]", job(100, "SUCCESS") + "," + job(200, "FAILURE"), 1, false},
		{"an older failed run and a newer green run do not while a closed pull request shares the head branch", "[13,14]", job(100, "FAILURE") + "," + job(200, "SUCCESS"), 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			view := strings.Replace(prMergeHeadJSON, `{"__typename":"CheckRun","name":"go","status":"COMPLETED","conclusion":"SUCCESS"}`, tc.rollup, 1)
			view = strings.Replace(view, `"number":13,`, `"number":13,"associatedPullRequests":`+tc.associated+`,`, 1)
			runner := &prMergeRunner{viewStdout: view, localOid: prMergeHeadOID}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runPRMerge([]string{"https://github.com/o/r/pull/13"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", "")

			// Assert
			if exit != tc.wantExit || runner.ran("gh", "pr", "merge") != tc.wantMerge {
				t.Fatalf("exit=%d merged=%t stderr=%s, want exit %d and merged %t", exit, runner.ran("gh", "pr", "merge"), stderr.String(), tc.wantExit, tc.wantMerge)
			}
			if !tc.wantMerge && !strings.Contains(stderr.String(), "production gate: test (macos-latest) concluded FAILURE") {
				t.Errorf("stderr=%q, want the newer run's failure named", stderr.String())
			}
		})
	}
}

// goblins pr merge reads a github.com pull request's merge queue through the
// command's GitHub API client, not through a gh it starts.
func TestPRMergeCommandReadsGitHubThroughTheRuntimesAPI(t *testing.T) {
	// Arrange
	runner := &prMergeRunner{localOid: prMergeHeadOID}
	runtime := commandRuntime{githubAPI: githubtest.Client(runner)}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runPR("merge", []string{"https://github.com/o/r/pull/13"}, &stdout, &stderr, runner, runtime)

	// Assert
	if exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	if !slices.Equal(runner.asked, []string{"POST graphql", "POST graphql"}) {
		t.Errorf("asked GitHub's API %q, want the proof and the merge queue asked through it", runner.asked)
	}
	if !runner.ran("gh", "pr", "merge", "https://github.com/o/r/pull/13", "--merge", "--match-head-commit", prMergeHeadOID) {
		t.Errorf("the merge did not run: %v", runner.requests)
	}
}

// A branch name is not an identity. goblins is run from whatever checkout the
// operator's shell is in, goblin names like fix/x collide across projects, and
// -D force-deletes: a same-named local branch on a different commit is
// somebody else's unmerged, unpushed work.
func TestPRMergeLeavesALocalBranchOnADifferentCommitAlone(t *testing.T) {
	runner := &prMergeRunner{localOid: prMergeOtherOID}

	var stdout, stderr bytes.Buffer
	if exit := runPRMerge([]string{"https://github.com/o/r/pull/13", "--delete-branch"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", ""); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	if runner.ran("git", "branch", "-D", "fix/x") {
		t.Error("force-deleted a local branch that is not the merged commit, destroying whatever it carried")
	}
	if strings.Contains(stdout.String(), "local branch") || stderr.Len() != 0 {
		t.Errorf("stdout = %q stderr = %q, want nothing said - this checkout's branch is not the merged one", stdout.String(), stderr.String())
	}
}

// A local branch that was never there is not a warning. goblins runs from
// checkouts that never held the goblin's branch, and a warning about a branch
// that does not exist trains the reader to ignore the one that matters.
func TestPRMergeStaysSilentWhenThereIsNoLocalBranch(t *testing.T) {
	runner := &prMergeRunner{localOid: ""}

	var stdout, stderr bytes.Buffer
	if exit := runPRMerge([]string{"https://github.com/o/r/pull/13", "--delete-branch"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", "", ""); exit != 0 {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
	if runner.ran("git", "branch", "-D", "fix/x") {
		t.Error("tried to delete a local branch that does not exist")
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want silence - there was nothing local to clean up", stderr.String())
	}
}

// Every goblin reads its brief, so the brief is where it learns what to run
// before each push: the project's own check, by the command the CEO runs it
// by, in place of tests it would pick by name.
func TestBriefScaffoldAssignsStrictChecksToThePipeline(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_HOME", t.TempDir())

	// Act
	var stdout, stderr bytes.Buffer
	if exit := runBrief([]string{"t1", "--project", "projects/demo"}, &stdout, &stderr, commandRuntime{}); exit != 0 {
		t.Fatalf("runBrief exit=%d stderr=%s", exit, stderr.String())
	}

	// Assert
	body, err := os.ReadFile(strings.TrimSpace(stdout.String()))
	if err != nil {
		t.Fatal(err)
	}
	brief := strings.Join(strings.Fields(string(body)), " ")
	for _, want := range []string{
		"## Verification",
		"pipeline Test step",
		"runs its baseline once",
		"Do not start a separate goblins verify or prepush baseline",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief scaffold is missing %q:\n%s", want, brief)
		}
	}
	if verification, constraints := strings.Index(brief, "## Verification"), strings.Index(brief, "## Constraints"); verification < constraints {
		t.Errorf("the scaffold puts Verification at %d and Constraints at %d, want Verification after the sections its author fills in", verification, constraints)
	}
}

// Every brief says in its Constraints what the Overlord asked on
// 2026-10-11: browsers headless and terminals hidden in tests, every start
// tracked and ended by its pid, and no retry without a cap.
func TestBriefScaffoldSaysWhatItsGoblinStartsIsItsOwnToEnd(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer

	// Act
	if exit := runBrief([]string{"t1", "--project", "projects/demo"}, &stdout, &stderr, commandRuntime{}); exit != 0 {
		t.Fatalf("runBrief exit=%d stderr=%s", exit, stderr.String())
	}

	// Assert
	body, err := os.ReadFile(strings.TrimSpace(stdout.String()))
	if err != nil {
		t.Fatal(err)
	}
	brief := strings.Join(strings.Fields(string(body)), " ")
	constraints, verification := strings.Index(brief, "## Constraints"), strings.Index(brief, "## Verification")
	if at := strings.Index(brief, fleet.BriefProcesses()); at < constraints || at > verification {
		t.Errorf("the scaffold's Constraints do not say %q:\n%s", fleet.BriefProcesses(), brief)
	}
	if at := strings.Index(brief, fleet.BriefRootIssues()); at < constraints || at > verification {
		t.Errorf("the scaffold's Constraints do not say %q:\n%s", fleet.BriefRootIssues(), brief)
	}
	authentication, commits := strings.Index(brief, "## Authentication"), strings.Index(brief, "## Commits")
	if at := strings.Index(brief, fleet.BriefStepCards()); at < authentication || at > commits {
		t.Errorf("the scaffold's Authentication does not say %q:\n%s", fleet.BriefStepCards(), brief)
	}
}

// The Command Center's shipped card starts from a pull request merged on its
// own: goblins pr merge files the landing for the supervisor, which reads the
// pull request and its deploy.
func TestPRMergeFilesTheLandingOfADirectMergeForTheShippedCard(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	view := strings.Replace(prMergeHeadJSON, `"number":13,`, `"number":13,"title":"fix(ui): center the copied pill",`, 1)
	runner := &prMergeRunner{viewStdout: view, localOid: prMergeHeadOID}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runPRMerge([]string{"https://github.com/o/r/pull/13"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", stateDir, "")
	filed, readErr := shipped.ReadInbox(stateDir)

	// Assert
	want := shipped.Landing{Repository: "o/r", Number: 13, URL: "https://github.com/o/r/pull/13", Title: "fix(ui): center the copied pill"}
	if exit != 0 || readErr != nil || len(filed) != 1 || filed[0].Landing != want {
		t.Errorf("exit=%d inbox=%+v (%v) stderr=%s, want one landing %+v", exit, filed, readErr, stderr.String(), want)
	}
}

func TestPRMergeFilesNoLandingForAPullRequestAddedToTheMergeQueueOrRefused(t *testing.T) {
	for _, test := range []struct {
		name   string
		runner *prMergeRunner
		want   int
	}{
		{"added to the merge queue", &prMergeRunner{queue: true, localOid: prMergeHeadOID}, 0},
		{"a merge gh refused", &prMergeRunner{mergeExit: 1, localOid: prMergeHeadOID}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			stateDir := t.TempDir()
			var stdout, stderr bytes.Buffer

			// Act
			exit := runPRMerge([]string{"https://github.com/o/r/pull/13"}, &stdout, &stderr, test.runner, githubtest.Client(test.runner), nil, "", stateDir, "")
			filed, readErr := shipped.ReadInbox(stateDir)

			// Assert
			if exit != test.want || readErr != nil || len(filed) != 0 {
				t.Errorf("exit=%d inbox=%+v (%v), want exit %d and no landing", exit, filed, readErr, test.want)
			}
		})
	}
}

func TestPRMergeSaysAFailureToFileTheLandingAndStillSucceeds(t *testing.T) {
	// Arrange: the landing's folder is a file, so nothing can be written there.
	stateDir := t.TempDir()
	if err := os.WriteFile(shipped.Inbox(stateDir), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &prMergeRunner{localOid: prMergeHeadOID}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runPRMerge([]string{"https://github.com/o/r/pull/13"}, &stdout, &stderr, runner, githubtest.Client(runner), nil, "", stateDir, "")

	// Assert
	if exit != 0 || !runner.ran("gh", "pr", "merge") {
		t.Errorf("exit=%d stderr=%s, want the merge to stand", exit, stderr.String())
	}
	if !strings.Contains(stderr.String(), "shipped card") {
		t.Errorf("stderr = %q, want it to say the landing for the shipped card was not filed", stderr.String())
	}
}

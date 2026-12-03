package careful

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// scriptedRunner answers git as a worktree on branch would, at head, left
// the default branch at base, base1 when empty, with status as its changes
// not committed and diff as every change, and Pi with its findings and exit
// code, and keeps every request it was given.
type scriptedRunner struct {
	branch, head, base, status, diff string
	findings                         string
	piExit                           int
	requests                         []execx.Request
}

func (r *scriptedRunner) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	r.requests = append(r.requests, request)
	if request.Name == "pi" {
		return execx.Result{Stdout: []byte(r.findings), Stderr: []byte("the provider refused the call"), ExitCode: r.piExit}, nil
	}
	switch {
	case slices.Equal(request.Args, []string{"rev-parse", "--abbrev-ref", "HEAD"}):
		return execx.Result{Stdout: []byte(r.branch + "\n")}, nil
	case slices.Equal(request.Args, []string{"rev-parse", "HEAD"}):
		return execx.Result{Stdout: []byte(r.head + "\n")}, nil
	case slices.Equal(request.Args, []string{"status", "--porcelain"}):
		return execx.Result{Stdout: []byte(r.status)}, nil
	case slices.Equal(request.Args, []string{"merge-base", "HEAD", "origin/HEAD"}):
		if r.base == "" {
			return execx.Result{Stdout: []byte("base1\n")}, nil
		}
		return execx.Result{Stdout: []byte(r.base + "\n")}, nil
	case request.Args[0] == "diff" || request.Args[0] == "range-diff":
		return execx.Result{Stdout: []byte(r.diff)}, nil
	}
	return execx.Result{ExitCode: 1, Stderr: []byte("unexpected git " + strings.Join(request.Args, " "))}, nil
}

// piRuns are the requests that started Pi.
func (r *scriptedRunner) piRuns() []execx.Request {
	var runs []execx.Request
	for _, request := range r.requests {
		if request.Name == "pi" {
			runs = append(runs, request)
		}
	}
	return runs
}

// lastDiff is the git command that read the last diff.
func (r *scriptedRunner) lastDiff() []string {
	for _, request := range slices.Backward(r.requests) {
		if request.Name == "git" && (request.Args[0] == "diff" || request.Args[0] == "range-diff") {
			return request.Args
		}
	}
	return nil
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A careful task's review gives Pi, read-only and with no MCP server, the
// branch's whole change since it left the default branch, on the careful
// lane's model and thinking level, keeps what it found and records where the
// branch left the default branch and the commit it read.
func TestAReviewGivesPiTheBranchsWholeChangeReadOnly(t *testing.T) {
	// Arrange
	dir, worktree := t.TempDir(), t.TempDir()
	runner := &scriptedRunner{branch: "feat/x", head: "c1", diff: "+the change", findings: "no defects found\n"}

	// Act
	findings, err := Run(t.Context(), runner, Request{Worktree: worktree, Dir: dir, Model: "openrouter/some/model", Effort: "high"})

	// Assert
	if err != nil || findings != "no defects found" {
		t.Fatalf("Run = %q, %v; want Pi's findings", findings, err)
	}
	if got := runner.lastDiff(); !slices.Equal(got, []string{"diff", "base1", "c1"}) {
		t.Errorf("git read %q, want diff base1 c1", got)
	}
	diffPath := filepath.Join(dir, "careful-review.diff")
	want := []string{"--print", "--no-session", "--no-approve", "--no-mcp", "--tools", "read,grep,find,ls", "--model", "openrouter/some/model", "--thinking", "high", "@" + diffPath, reviewPrompt}
	if runs := runner.piRuns(); len(runs) != 1 || !slices.Equal(runs[0].Args, want) || runs[0].Dir != worktree {
		t.Errorf("pi ran %+v, want once in the worktree with %q", runs, want)
	}
	if got := readFile(t, diffPath); got != "+the change\n" {
		t.Errorf("diff file = %q, want the branch's change", got)
	}
	if got := readFile(t, filepath.Join(dir, "careful-review.md")); got != "no defects found\n" {
		t.Errorf("findings file = %q, want Pi's findings", got)
	}
	if got := readFile(t, filepath.Join(dir, recordName)); got != `{"feat/x":{"base":"base1","reviewed":"c1"}}` {
		t.Errorf("record = %s, want the base and the reviewed commit", got)
	}
}

// After the fixes the reread gives Pi only what changed since the review,
// beside the review's findings, and records the commit it read. A branch
// that took in the default branch since compares its own commits then and
// now, so the reread reads none of the default branch's changes.
func TestARereadGivesPiOnlyWhatChangedBesideTheReviewsFindings(t *testing.T) {
	for _, test := range []struct {
		name, base string
		want       []string
	}{
		{name: "fixes alone", want: []string{"diff", "c1", "c2"}},
		{name: "fixes and the default branch taken in", base: "base2", want: []string{"range-diff", "--no-color", "base1..c1", "base2..c2"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			runner := &scriptedRunner{branch: "feat/x", head: "c1", diff: "+the change", findings: "main.go:3 reads past the end"}
			if _, err := Run(t.Context(), runner, Request{Worktree: t.TempDir(), Dir: dir, Model: "m"}); err != nil {
				t.Fatal(err)
			}
			runner.head, runner.base, runner.diff, runner.findings = "c2", test.base, "+the fix", "the finding is fixed"

			// Act
			findings, err := Run(t.Context(), runner, Request{Worktree: t.TempDir(), Dir: dir, Model: "m", IsReread: true})

			// Assert
			if err != nil || findings != "the finding is fixed" {
				t.Fatalf("Run = %q, %v; want the reread's findings", findings, err)
			}
			if got := runner.lastDiff(); !slices.Equal(got, test.want) {
				t.Errorf("git read %q, want %q", got, test.want)
			}
			runs := runner.piRuns()
			if want := []string{"@" + filepath.Join(dir, "careful-review.md"), "@" + filepath.Join(dir, "careful-reread.diff"), rereadPrompt}; len(runs) != 2 || !slices.Equal(runs[1].Args[len(runs[1].Args)-3:], want) {
				t.Errorf("pi ran %+v, want the reread with %q", runs, want)
			}
			if got := readFile(t, filepath.Join(dir, "careful-reread.md")); got != "the finding is fixed\n" {
				t.Errorf("reread file = %q, want its findings", got)
			}
			if got := readFile(t, filepath.Join(dir, recordName)); got != `{"feat/x":{"base":"base1","reviewed":"c1","reread":"c2"}}` {
				t.Errorf("record = %s, want the review's base and both commits", got)
			}
		})
	}
}

// A pass a branch cannot have is refused before Pi starts, so nothing is
// spent: a second review, a reread before a review or after one, a reread
// of nothing new, a change of nothing, a worktree with changes not
// committed, and a worktree on no branch.
func TestAPassABranchCannotHaveIsRefusedBeforePiRuns(t *testing.T) {
	for _, test := range []struct {
		name, branch, head, status, diff, record string
		isReread, hasFindings                    bool
		want                                     string
	}{
		{name: "a second review", branch: "feat/x", head: "c2", diff: "+x", record: `{"feat/x":{"base":"base1","reviewed":"c1"}}`, want: "reviewed at c1 already"},
		{name: "a reread before a review", branch: "feat/x", head: "c1", diff: "+x", isReread: true, want: "has no review to reread"},
		{name: "a second reread", branch: "feat/x", head: "c3", diff: "+x", record: `{"feat/x":{"base":"base1","reviewed":"c1","reread":"c2"}}`, isReread: true, hasFindings: true, want: "reread at c2 already"},
		{name: "a reread of nothing new", branch: "feat/x", head: "c1", diff: "+x", record: `{"feat/x":{"base":"base1","reviewed":"c1"}}`, isReread: true, hasFindings: true, want: "nothing changed on branch feat/x"},
		{name: "a reread of a review that left no findings", branch: "feat/x", head: "c2", diff: "+x", record: `{"feat/x":{"base":"base1","reviewed":"c1"}}`, isReread: true, want: "left no findings"},
		{name: "a change of nothing", branch: "feat/x", head: "c1", want: "branch feat/x has no change to review"},
		{name: "changes not committed", branch: "feat/x", head: "c1", status: " M main.go\n", diff: "+x", want: "changes that are not committed"},
		{name: "a worktree on no branch", branch: "HEAD", head: "c1", diff: "+x", want: "on no branch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			if test.record != "" {
				if err := os.WriteFile(filepath.Join(dir, recordName), []byte(test.record), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if test.hasFindings {
				if err := os.WriteFile(filepath.Join(dir, "careful-review.md"), []byte("a finding\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			runner := &scriptedRunner{branch: test.branch, head: test.head, status: test.status, diff: test.diff, findings: "spent"}

			// Act
			_, err := Run(t.Context(), runner, Request{Worktree: t.TempDir(), Dir: dir, Model: "m", IsReread: test.isReread})

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("Run error = %v, want one that says %q", err, test.want)
			}
			if runs := runner.piRuns(); len(runs) != 0 {
				t.Errorf("pi ran %+v, want no run", runs)
			}
			if got, err := os.ReadFile(filepath.Join(dir, recordName)); string(got) != test.record && !(err != nil && test.record == "") {
				t.Errorf("record = %s, want it as it was: %s", got, test.record)
			}
		})
	}
}

// A review whose Pi fails is spent all the same, so a retry cannot spend a
// second one: the goblin reports the failure instead.
func TestAFailedReviewIsSpent(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	runner := &scriptedRunner{branch: "feat/x", head: "c1", diff: "+x", piExit: 1}

	// Act
	_, failed := Run(t.Context(), runner, Request{Worktree: t.TempDir(), Dir: dir, Model: "m"})
	_, retried := Run(t.Context(), runner, Request{Worktree: t.TempDir(), Dir: dir, Model: "m"})

	// Assert
	if failed == nil || !strings.Contains(failed.Error(), "pi exited 1 with no findings: the provider refused the call") {
		t.Errorf("first Run error = %v, want Pi's failure", failed)
	}
	if retried == nil || !strings.Contains(retried.Error(), "reviewed at c1 already") {
		t.Errorf("retry error = %v, want the spent review refused", retried)
	}
	if runs := runner.piRuns(); len(runs) != 1 {
		t.Errorf("pi ran %d times, want once", len(runs))
	}
}

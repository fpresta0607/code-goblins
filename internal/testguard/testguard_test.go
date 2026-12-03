package testguard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

func TestScanFindsDeletedTests(t *testing.T) {
	cases := []struct {
		name string
		diff string
		want []string
	}{
		{
			name: "a Go test removed",
			diff: "diff --git a/internal/a_test.go b/internal/a_test.go\n--- a/internal/a_test.go\n+++ b/internal/a_test.go\n@@ -10,4 +9,0 @@\n-func TestKeepsSecrets(t *testing.T) {\n-\tcheck(t)\n-}\n",
			want: []string{"internal/a_test.go: removed the test TestKeepsSecrets"},
		},
		{
			name: "the whole test file deleted",
			diff: "diff --git a/app/tests/test_macros.py b/app/tests/test_macros.py\ndeleted file mode 100644\n--- a/app/tests/test_macros.py\n+++ /dev/null\n@@ -1,3 +0,0 @@\n-def test_document_macros_are_disabled_during_real_index_update():\n-    assert disabled()\n",
			want: []string{"app/tests/test_macros.py: deleted the test file"},
		},
		{
			name: "a test file renamed out of the runner's pattern is deleted",
			diff: "diff --git a/x_test.go b/x_test.go.disabled\nsimilarity index 100%\nrename from x_test.go\nrename to x_test.go.disabled\n",
			want: []string{"x_test.go: deleted the test file, renaming it to x_test.go.disabled"},
		},
		{
			name: "a test moved between files is not a removal",
			diff: "diff --git a/a_test.go b/a_test.go\n--- a/a_test.go\n+++ b/a_test.go\n@@ -1 +0,0 @@\n-func TestMoved(t *testing.T) {}\ndiff --git a/b_test.go b/b_test.go\n--- a/b_test.go\n+++ b/b_test.go\n@@ -0,0 +1 @@\n+func TestMoved(t *testing.T) {}\n",
			want: nil,
		},
		{
			name: "a test description reworded in place is a rename",
			diff: "diff --git a/src/boardUpdate.test.ts b/src/boardUpdate.test.ts\n--- a/src/boardUpdate.test.ts\n+++ b/src/boardUpdate.test.ts\n@@ -9 +9 @@\n-test(\"reloads only while hidden and idle\", () => {\n+test(\"reloads only while hidden, idle and live\", () => {\n",
			want: nil,
		},
		{
			name: "a Go test renamed in place is a rename",
			diff: "diff --git a/guard_test.go b/guard_test.go\n--- a/guard_test.go\n+++ b/guard_test.go\n@@ -4 +4 @@\n-func TestGuardRefusesTheCEO(t *testing.T) {\n+func TestGuardRefusesTheRegisteredCEO(t *testing.T) {\n",
			want: nil,
		},
		{
			// PrecisionDocs, 2026-09-26: a review fix renamed one test, and in
			// another file dropped a test while adding an unrelated one.
			name: "a deleted test swapped for an unrelated one is still a deletion",
			diff: "diff --git a/app/tests/test_openrouter_usage.py b/app/tests/test_openrouter_usage.py\n--- a/app/tests/test_openrouter_usage.py\n+++ b/app/tests/test_openrouter_usage.py\n@@ -40 +40 @@\n-def test_application_identity_exception_is_exclusive_to_images(endpoint):\n+def test_application_identity_exception_is_exclusive_to_attempt_keyed_endpoints(endpoint):\ndiff --git a/app/tests/test_v1_route.py b/app/tests/test_v1_route.py\n--- a/app/tests/test_v1_route.py\n+++ b/app/tests/test_v1_route.py\n@@ -90,0 +91 @@\n+async def test_an_unrecordable_cost_still_returns_the_answer(monkeypatch, ledger):\n@@ -120 +120,0 @@\n-def test_the_app_image_ships_the_intents_file_the_router_reads():\n",
			want: []string{"app/tests/test_v1_route.py: removed the test test_the_app_image_ships_the_intents_file_the_router_reads"},
		},
		{
			name: "a removed function outside a test file",
			diff: "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +0,0 @@\n-func TestLooking(x int) {}\n",
			want: nil,
		},
		{
			name: "tests that share only an acronym are not a rename",
			diff: "diff --git a/pr_test.go b/pr_test.go\n--- a/pr_test.go\n+++ b/pr_test.go\n@@ -4 +4 @@\n-func TestPRMergeNeverForwardsDeleteBranchToGH(t *testing.T) {\n+func TestPRMergeDeletesNothingWhenTheMergeFails(t *testing.T) {\n",
			want: []string{"pr_test.go: removed the test TestPRMergeNeverForwardsDeleteBranchToGH"},
		},
		{
			name: "a JavaScript name holding an apostrophe is read whole",
			diff: "diff --git a/src/a.test.ts b/src/a.test.ts\n--- a/src/a.test.ts\n+++ b/src/a.test.ts\n@@ -3 +2,0 @@\n-it(\"doesn't crash on an empty board\", () => {\n",
			want: []string{"src/a.test.ts: removed the test doesn't crash on an empty board"},
		},
		{
			name: "a Pester name holding an apostrophe is read whole",
			diff: "diff --git a/a.Tests.ps1 b/a.Tests.ps1\n--- a/a.Tests.ps1\n+++ b/a.Tests.ps1\n@@ -3 +2,0 @@\n-    It \"doesn't write outside the worktree\" {\n",
			want: []string{"a.Tests.ps1: removed the test doesn't write outside the worktree"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, finding := range Scan(tc.diff) {
				got = append(got, finding.File+": "+finding.What)
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("Scan = %q, want %q", got, tc.want)
			}
		})
	}
}

// scratchRepo is a repository whose main holds guard_test.go with the given
// content, recorded as origin/main, and a feature branch checked out off it.
func scratchRepo(t *testing.T, content string) (string, func(args ...string), func(name, content string)) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "--initial-branch=main")
	git("config", "user.email", "t@example.invalid")
	git("config", "user.name", "t")
	write("guard_test.go", content)
	git("add", ".")
	git("commit", "-qm", "base")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("switch", "-qc", "feature")
	return dir, git, write
}

// The PrecisionDocs #1272 shape end to end: a gate's test step deletes a
// failing test in a commit of its own. The goblin's own deletion on the same
// branch is its author's call and is not reported.
func TestCheckReportsOnlyTheGatesOwnDeletions(t *testing.T) {
	dir, git, write := scratchRepo(t, "package x\n\nfunc TestGuardHolds(t *testing.T) {}\n\nfunc TestOldBehaviour(t *testing.T) {}\n")
	write("guard_test.go", "package x\n\nfunc TestGuardHolds(t *testing.T) {}\n")
	git("commit", "-qam", "feat: retire the old behaviour and its test")
	write("guard_test.go", "package x\n")
	git("commit", "-qam", "no-mistakes(test): fix failing live test")

	result, err := Check(context.Background(), execx.OSRunner{}, dir, nil, CallLimit)
	if err != nil {
		t.Fatal(err)
	}
	if result.Commits != 1 {
		t.Errorf("gate commits read = %d, want the one no-mistakes commit", result.Commits)
	}
	if len(result.Removals) != 1 || result.Removals[0].What != "removed the test TestGuardHolds" || !strings.HasPrefix(result.Removals[0].Subject, "no-mistakes(test)") {
		t.Fatalf("removals = %+v, want only the gate's deletion of TestGuardHolds", result.Removals)
	}

	// The gate's fix turn puts the test back in a commit of its own, and the
	// check must then pass, or the gate could never be satisfied.
	write("guard_test.go", "package x\n\nfunc TestGuardHolds(t *testing.T) {}\n")
	git("commit", "-qam", "no-mistakes(gate): restore the deleted test")
	restored, err := Check(context.Background(), execx.OSRunner{}, dir, nil, CallLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Removals) != 0 || restored.Commits != 2 {
		t.Fatalf("after the restore: %d gate commits, removals %+v; want both read and nothing standing", restored.Commits, restored.Removals)
	}
}

func TestCheckReportsARemovedTestWhoseNameAnotherTestExtends(t *testing.T) {
	dir, git, write := scratchRepo(t, "package x\n\nfunc TestParse(t *testing.T) {}\n\nfunc TestParseFails(t *testing.T) {}\n")
	write("guard_test.go", "package x\n\nfunc TestParseFails(t *testing.T) {}\n")
	git("commit", "-qam", "no-mistakes(test): fix failing parse test")

	result, err := Check(context.Background(), execx.OSRunner{}, dir, nil, CallLimit)

	if err != nil {
		t.Fatal(err)
	}
	if len(result.Removals) != 1 || result.Removals[0].What != "removed the test TestParse" {
		t.Fatalf("removals = %+v, want the deletion of TestParse, which TestParseFails does not stand in for", result.Removals)
	}
}

// A gate commit that moves a test into a table row or a subtest under the
// same name keeps the test, so the check reports nothing, while a test that
// no longer runs under any name is still reported (#3169). The TypeScript row
// is the shape of 6288f6e8, which the check reported on 2026-12-01.
func TestCheckTellsAMovedTestFromARemovedOne(t *testing.T) {
	for _, test := range []struct {
		name   string
		file   string
		before string
		after  string
		want   string
	}{
		{
			name:   "a TypeScript test moved into a table row",
			file:   "a.test.ts",
			before: "test(\"thinking before a call goes into its steps\", () => {})\n",
			after:  "for (const [name, want] of [\n  [\"thinking before a call goes into its steps\", 1],\n  [\"thinking after the last call stays apart\", 2],\n] as const) {\n  test(name, () => {})\n}\n",
		},
		{
			name:   "a Go test moved into a subtest",
			file:   "guard_test.go",
			before: "package x\n\nfunc TestRefusesAnEmptyName(t *testing.T) {}\n",
			after:  "package x\n\nfunc TestNames(t *testing.T) {\n\tfor _, name := range []string{\"TestRefusesAnEmptyName\"} {\n\t\tt.Run(name, func(t *testing.T) {})\n\t}\n}\n",
		},
		{
			name:   "a TypeScript test moved into a single-quoted table row",
			file:   "a.test.ts",
			before: "test('thinking before a call goes into its steps', () => {})\n",
			after:  "for (const [name, want] of [\n  ['thinking before a call goes into its steps', 1],\n] as const) {\n  test(name, () => {})\n}\n",
		},
		{
			name:   "a Go test moved into a backtick-quoted subtest",
			file:   "guard_test.go",
			before: "package x\n\nfunc TestRefusesAnEmptyName(t *testing.T) {}\n",
			after:  "package x\n\nfunc TestNames(t *testing.T) {\n\tt.Run(`TestRefusesAnEmptyName`, func(t *testing.T) {})\n}\n",
		},
		{
			name:   "a Go test renamed in place",
			file:   "guard_test.go",
			before: "package x\n\nfunc TestGuardRefusesTheCEO(t *testing.T) {}\n",
			after:  "package x\n\nfunc TestGuardRefusesTheRegisteredCEO(t *testing.T) {}\n",
		},
		{
			name:   "a test deleted",
			file:   "a.test.ts",
			before: "test(\"keeps the board\", () => {})\n",
			after:  "\n",
			want:   "removed the test keeps the board",
		},
		{
			name:   "a TypeScript test deleted with a line comment that quotes its name",
			file:   "a.test.ts",
			before: "test(\"keeps the board\", () => {})\n",
			after:  "// 'keeps the board' was removed: it raced the clock\n",
			want:   "removed the test keeps the board",
		},
		{
			name:   "a Go test deleted with a block comment that quotes its name",
			file:   "guard_test.go",
			before: "package x\n\nfunc TestKeepsTheBoard(t *testing.T) {}\n",
			after:  "package x\n\n/* \"TestKeepsTheBoard\" raced the clock */\n",
			want:   "removed the test TestKeepsTheBoard",
		},
		{
			name:   "a test whose name runs on only inside a longer row",
			file:   "a.test.ts",
			before: "test(\"keeps the board\", () => {})\n",
			after:  "for (const [name] of [[\"keeps the board when it reloads\"]]) {\n  test(name, () => {})\n}\n",
			want:   "removed the test keeps the board",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir, git, write := scratchRepo(t, "package x\n")
			write(test.file, test.before)
			git("add", ".")
			git("commit", "-qm", "feat: cover it")
			write(test.file, test.after)
			git("commit", "-qam", "no-mistakes(review): fold the test into its table")

			// Act
			result, err := Check(context.Background(), execx.OSRunner{}, dir, nil, CallLimit)

			// Assert
			var got []string
			for _, removal := range result.Removals {
				got = append(got, removal.What)
			}
			if err != nil || strings.Join(got, "\n") != test.want {
				t.Fatalf("removals = %q, %v; want %q", got, err, test.want)
			}
		})
	}
}

func TestCheckReportsARemovedTestWhoseNameAnotherTestsNameContains(t *testing.T) {
	dir, git, write := scratchRepo(t, "package x\n")
	write("a.test.ts", "it(\"returns 404\", () => {})\n")
	write("b.test.ts", "it(\"returns 404 for a missing project\", () => {})\n")
	git("add", ".")
	git("commit", "-qm", "feat: cover the missing route")
	write("a.test.ts", "\n")
	git("commit", "-qam", "no-mistakes(test): fix the failing route test")

	result, err := Check(context.Background(), execx.OSRunner{}, dir, nil, CallLimit)

	if err != nil {
		t.Fatal(err)
	}
	if len(result.Removals) != 1 || result.Removals[0].What != "removed the test returns 404" {
		t.Fatalf("removals = %+v, want the deletion of \"returns 404\", which a longer test name does not stand in for", result.Removals)
	}
}

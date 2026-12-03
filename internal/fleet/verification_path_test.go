package fleet

import (
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/routing"
)

// The Verification section is boilerplate every generated brief carries: it
// says how the work is checked, never what the brief asks for. Its words on
// which findings a goblin may accept, correctness, security or regression
// defects among them, leave an ordinary task's class and risk as they are
// (#2049).
func TestGeneratedVerificationLeavesAnOrdinaryBriefOrdinary(t *testing.T) {
	// Arrange
	queued := QueuedTask{Row: BacklogRow{ID: "task", Repo: "demo", Title: "Add a sort control to the settings list", Mode: "no-mistakes"}}
	brief := QueuedBriefText(queued, nil)
	_, verification, _ := strings.Cut(brief, "## Verification\n\n")
	verification, _, _ = strings.Cut(verification, "\n\n## Authentication")
	if !strings.Contains(verification, "security") || !strings.Contains(verification, "regression") {
		t.Fatalf("premise: the generated Verification section no longer names the defects a goblin never accepts: %s", verification)
	}

	// Act
	got := routing.Classify(brief)

	// Assert
	if got.Class != routing.Implementation || got.Risk != "normal" {
		t.Fatalf("Classify = %+v, want an ordinary implementation task: the Verification boilerplate is not the ask", got)
	}
}

// A task that delivers without a gate checks its own change, as Infinitary's
// workers do: the tests it touched, run by name, each edited test 3 times and
// each new one seen failing without the change, its own audit for bugs with the
// self-review skill every harness reads, and the docs in the same commit. A
// direct-PR task then opens its pull request for GitHub's checks, and a
// local-only one, which no CI checks, runs the project's own checks before it
// is landed locally.
func TestUngatedVerificationIsTheWorkersOwnCheckAndNoGate(t *testing.T) {
	for _, test := range []struct {
		mode    string
		want    []string
		notWant []string
	}{
		{mode: "direct-PR", want: []string{"open the pull request yourself", "GitHub's checks judge it once", "wait in no line"}, notWant: []string{"landed locally", "goblins verify"}},
		{mode: "local-only", want: []string{"run `goblins verify task`", "landed locally and never pushed"}, notWant: []string{"open the pull request"}},
	} {
		t.Run(test.mode, func(t *testing.T) {
			// Act
			verification := BriefVerification("task", test.mode)

			// Assert
			for _, want := range append([]string{"default branch from origin", "Run by name the tests your change touches", "3 times in a row with no retry", "fail once against the code without your change", "audit it for bugs with the self-review skill", "docs your change makes stale", "Start no gate run", "Keep every test that was there before your change", "never use --yes", "merge no pull request yourself"}, test.want...) {
				if !strings.Contains(verification, want) {
					t.Errorf("verification lacks %q: %s", want, verification)
				}
			}
			for _, notWant := range append([]string{"goblins pipeline run", "origin/main", "code-review skill"}, test.notWant...) {
				if strings.Contains(verification, notWant) {
					t.Errorf("verification names %q: %s", notWant, verification)
				}
			}
		})
	}
}

func TestPipelineVerificationReusesTheProjectEnvironmentAndReportsMissingFixtures(t *testing.T) {
	// Act
	verification := BriefVerification("task", "no-mistakes")

	// Assert
	for _, want := range []string{"repository environment", "existing fixtures", "untested", "disposable full application"} {
		if !strings.Contains(verification, want) {
			t.Errorf("verification lacks %q", want)
		}
	}
}

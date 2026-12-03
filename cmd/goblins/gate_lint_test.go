package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// lintModule is a branch that changes package a, with a policy the plan reads,
// so goblins gate lint requires the affected level and vets what the test
// step's fast level vets: a and b, which imports it.
func lintModule(t *testing.T) string {
	t.Helper()
	dir := testStepModule(t, map[string]string{"config/verify.json": `{"version":1,"outside":[]}`}, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	t.Setenv("NO_MISTAKES_GATE", "")
	return dir
}

// gateTestFirst runs goblins gate test at its default level, as the gate's
// Test step does before its Lint step, and returns its report and its path.
func gateTestFirst(t *testing.T) (verify.Report, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if exit := gateTestWith(standIn(), &stdout, &stderr); exit != 0 {
		t.Fatalf("goblins gate test exit = %d; stdout=%s stderr=%s", exit, &stdout, &stderr)
	}
	return lastReport(t)
}

// lintRun is what a run of goblins gate lint did: its exit code, what it
// printed on each stream, every command it ran and how many times it read
// the source.
type lintRun struct {
	exit           int
	stdout, stderr string
	commands       [][]string
	reads          int
}

// runLint runs goblins gate lint with runtime.
func runLint(t *testing.T, runtime commandRuntime) lintRun {
	t.Helper()
	var run lintRun
	runtime.gateRun = func(command []string, _ string, _ []string, _, _ io.Writer) (int, error) {
		run.commands = append(run.commands, command)
		return 0, nil
	}
	readSource := runtime.gateReadSource
	runtime.gateReadSource = func(ctx context.Context, dir string) (verify.Source, error) {
		run.reads++
		return readSource(ctx, dir)
	}
	var stdout, stderr bytes.Buffer
	run.exit = runWithRuntime([]string{"gate", "lint"}, &stdout, &stderr, runtime)
	run.stdout, run.stderr = stdout.String(), stderr.String()
	return run
}

// Lint takes the test step's passing go vet of the same packages on the
// same source instead of vetting again in a turn of its own, says which
// report it took, reads the source once to compare it, and leaves the store
// as it was (#3061).
func TestGateLintTakesTheTestStepsVetPassOfTheSameSource(t *testing.T) {
	// Arrange
	lintModule(t)
	_, reportPath := gateTestFirst(t)
	runtime := standIn()
	// A machine whose memory cannot be read gives no run a turn, so a lint
	// that passes on it took none.
	runtime.availableMemory = nil

	// Act
	run := runLint(t, runtime)

	// Assert
	if run.exit != 0 || len(run.commands) != 0 || run.reads != 1 {
		t.Fatalf("exit = %d, ran %v, read the source %d time(s); want 0, nothing run and one read; stdout=%s stderr=%s", run.exit, run.commands, run.reads, run.stdout, run.stderr)
	}
	for _, want := range []string{"go vet example.com/m/a example.com/m/b passed on this same source", reportPath, "goblins gate lint: passed at level lint"} {
		if !strings.Contains(run.stdout, want) {
			t.Errorf("stdout %q lacks %q", run.stdout, want)
		}
	}
	if reports, err := filepath.Glob(filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "reports", "*", "*.json")); err != nil || len(reports) != 1 {
		t.Errorf("the store holds %v (%v); want only the test step's report", reports, err)
	}
}

// The store holds every worktree's reports for the project, the run that
// started last first, and another worktree's goblins gate test often ends
// between this worktree's Test and Lint steps. Lint looks past that newer
// report to the one from its own worktree, takes its pass and names it.
func TestGateLintTakesItsOwnWorktreesPassPastANewerReportFromAnother(t *testing.T) {
	// Arrange
	lintModule(t)
	report, reportPath := gateTestFirst(t)
	other := report
	other.Root, other.Start, other.Log = t.TempDir(), report.Start.Add(time.Minute), filepath.Join(filepath.Dir(reportPath), "another-worktree.log")
	if err := verify.Save(filepath.Join(filepath.Dir(reportPath), "another-worktree.json"), other); err != nil {
		t.Fatal(err)
	}
	if reports, err := verify.Reports(report.Project); err != nil || len(reports) != 2 || reports[0].Root != other.Root {
		t.Fatalf("the store gives %d report(s) (%v); want the other worktree's first", len(reports), err)
	}

	// Act
	run := runLint(t, standIn())

	// Assert
	if run.exit != 0 || len(run.commands) != 0 || run.reads != 1 || !strings.Contains(run.stdout, "passed on this same source") || !strings.Contains(run.stdout, reportPath) {
		t.Fatalf("exit = %d, ran %v, read the source %d time(s); want 0, nothing run, one read and %s named; stdout=%s stderr=%s", run.exit, run.commands, run.reads, reportPath, run.stdout, run.stderr)
	}
}

// A change that reaches no Go package, as a documentation-only branch's does,
// gives lint an empty plan. Lint then vets nothing, looks for no test run's
// pass and passes, as it did before it could take one.
func TestGateLintOfAChangeThatReachesNoPackageVetsNothingAndPasses(t *testing.T) {
	// Arrange
	dir := testStepModule(t, map[string]string{"config/verify.json": `{"version":1,"outside":[{"paths":["README.md"],"why":"docs"}]}`}, map[string]string{"README.md": "module, documented\n"})
	t.Chdir(dir)
	t.Setenv("NO_MISTAKES_GATE", "")
	gateTestFirst(t)

	// Act
	run := runLint(t, standIn())

	// Assert
	if run.exit != 0 || len(run.commands) != 0 || run.reads != 0 {
		t.Fatalf("exit = %d, ran %v, read the source %d time(s); want 0 with nothing run or read; stdout=%s stderr=%s", run.exit, run.commands, run.reads, run.stdout, run.stderr)
	}
	if strings.Contains(run.stdout, "on this same source") || strings.Contains(run.stderr, "no test run's vet can be taken") {
		t.Errorf("lint looked for a test run's vet with none to take; stdout=%s stderr=%s", run.stdout, run.stderr)
	}
}

// Lint vets again whenever the test step's pass does not show that the same
// vet passed on the same source with the same toolchain in the same worktree.
// It reads the source for itself only when a report ran that vet and passed,
// and its own vet reads it as it starts and as it ends.
func TestGateLintVetsAgainWhenTheTestStepsPassDoesNotMatch(t *testing.T) {
	for _, test := range []struct {
		name  string
		spoil func(t *testing.T, dir string, report *verify.Report)
		reads int
	}{
		{"the source changed since", func(t *testing.T, dir string, _ *verify.Report) {
			if err := os.WriteFile(filepath.Join(dir, "a", "a.go"), []byte("package a\n\nfunc A() int { return 3 }\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("git", "-C", dir, "commit", "-qam", "repair").CombinedOutput(); err != nil {
				t.Fatalf("git commit: %v\n%s", err, out)
			}
		}, 3},
		{"its vet failed", func(_ *testing.T, _ string, report *verify.Report) { report.Checks[0].Status = "failed" }, 2},
		{"it vetted other packages", func(_ *testing.T, _ string, report *verify.Report) {
			report.Checks[0].Command = []string{"go", "vet", "example.com/m/a"}
		}, 2},
		{"its source was not read", func(_ *testing.T, _ string, report *verify.Report) { report.Checks[0].Source = verify.SourceReads{} }, 2},
		{"another toolchain ran it", func(_ *testing.T, _ string, report *verify.Report) { report.Toolchain = "go1.0 windows/amd64" }, 2},
		{"it ran in another worktree", func(t *testing.T, _ string, report *verify.Report) { report.Root = t.TempDir() }, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := lintModule(t)
			report, reportPath := gateTestFirst(t)
			if len(report.Checks) == 0 || report.Checks[0].Command[1] != "vet" {
				t.Fatalf("the test step's first check is not its vet: %+v", report.Checks)
			}
			test.spoil(t, dir, &report)
			if err := verify.Save(reportPath, report); err != nil {
				t.Fatal(err)
			}

			// Act
			run := runLint(t, standIn())

			// Assert
			want := []string{"go", "vet", "example.com/m/a", "example.com/m/b"}
			if run.exit != 0 || len(run.commands) != 1 || !slices.Equal(run.commands[0], want) || strings.Contains(run.stdout, "on this same source") {
				t.Fatalf("exit = %d, ran %v; want 0 after running %v itself; stdout=%s stderr=%s", run.exit, run.commands, want, run.stdout, run.stderr)
			}
			if run.reads != test.reads {
				t.Errorf("lint read the source %d time(s), want %d", run.reads, test.reads)
			}
		})
	}
}

// A source lint cannot read shows no pass to take, so lint says why and vets
// as before, reading the source again for its own check.
func TestGateLintVetsAndSaysWhyWhenItCannotReadTheSource(t *testing.T) {
	// Arrange
	lintModule(t)
	gateTestFirst(t)
	runtime := standIn()
	reads := 0
	runtime.gateReadSource = func(ctx context.Context, dir string) (verify.Source, error) {
		reads++
		if reads == 1 {
			return verify.Source{}, errors.New("the index is locked")
		}
		return verify.ReadSource(ctx, execx.OSRunner{}, dir)
	}

	// Act
	run := runLint(t, runtime)

	// Assert
	if run.exit != 0 || len(run.commands) != 1 || !strings.Contains(run.stderr, "no test run's vet can be taken, so vet runs: the index is locked") {
		t.Fatalf("exit = %d, ran %v; want 0 after one vet and the reason it ran on stderr; stdout=%s stderr=%s", run.exit, run.commands, run.stdout, run.stderr)
	}
}

// A report store lint cannot read shows no pass to take, even beside a report
// whose vet would match, so lint says why on stderr and vets as before.
func TestGateLintVetsAndSaysWhyWhenItCannotReadTheReportStore(t *testing.T) {
	// Arrange
	lintModule(t)
	_, reportPath := gateTestFirst(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(reportPath), "broken.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	run := runLint(t, standIn())

	// Assert
	if run.exit != 0 || len(run.commands) != 1 || !strings.Contains(run.stderr, "goblins gate lint: no test run's vet can be taken, so vet runs: ") || !strings.Contains(run.stderr, "broken.json") {
		t.Fatalf("exit = %d, ran %v; want 0 after one vet and the unreadable report named on stderr; stdout=%s stderr=%s", run.exit, run.commands, run.stdout, run.stderr)
	}
}

// Only lint takes a test run's vet: a goblins gate test whose plan is a vet
// alone, as one at the changed level is for a change that edits no test,
// vets again and leaves a report of its own (#3061). It vets only the changed
// package and leaves the vet of b, which imports it, to CI.
func TestGateTestVetsAgainAndLeavesItsReportWhenItsPlanIsAVetAlone(t *testing.T) {
	// Arrange
	lintModule(t)
	runtime := standIn()
	var commands [][]string
	runtime.gateRun = func(command []string, _ string, _ []string, _, _ io.Writer) (int, error) {
		commands = append(commands, command)
		return 0, nil
	}
	var stdout, stderr bytes.Buffer
	if exit := gateTestWith(runtime, &stdout, &stderr, "--level", "changed"); exit != 0 {
		t.Fatalf("the first goblins gate test exit = %d; stdout=%s stderr=%s", exit, &stdout, &stderr)
	}

	// Act
	exit := gateTestWith(runtime, &stdout, &stderr, "--level", "changed")

	// Assert
	vet := []string{"go", "vet", "example.com/m/a"}
	if exit != 0 || len(commands) != 2 || !slices.Equal(commands[0], vet) || !slices.Equal(commands[1], vet) {
		t.Fatalf("exit = %d, the two runs ran %v; want 0 and %v run by each; stdout=%s stderr=%s", exit, commands, vet, &stdout, &stderr)
	}
	if want := "left to CI:\n"; !strings.Contains(stdout.String(), want) || !strings.Contains(stdout.String(), "\n- go vet of example.com/m/b (imports example.com/m/a)\n") {
		t.Errorf("stdout %q; want %q naming the vet of example.com/m/b, which imports example.com/m/a", stdout.String(), want)
	}
	if reports, err := filepath.Glob(filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "reports", "*", "*.json")); err != nil || len(reports) != 2 {
		t.Errorf("the store holds %v (%v); want a report from each run", reports, err)
	}
}

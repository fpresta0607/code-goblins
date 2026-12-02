package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/disk"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/gatetest"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// testStepModule is a branch off main in a repository holding a Go module:
// a leaf package a, a package b whose test imports a and fails when it sees
// the fleet's GOBLINS_HOME, and a package c nothing imports whose test fails.
// base adds files to the default branch, and the branch then changes what
// change names. The run's reports go to a store of the test's own, it
// takes turns one at a time whatever GOBLINS_VERIFY_SLOTS this machine has set,
// and it is no task's run, whatever task the terminal running the tests is,
// unless its test names one.
func testStepModule(t *testing.T, base, change map[string]string) string {
	t.Helper()
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())
	t.Setenv("GOBLINS_VERIFY_SLOTS", "")
	t.Setenv("GOBLINS_TASK_ID", "")
	dir := t.TempDir()
	write := func(files map[string]string) {
		for name, content := range files {
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write(map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.22\n",
		"a/a.go":      "package a\n\nfunc A() int { return 1 }\n",
		"b/b.go":      "package b\n",
		"b/b_test.go": "package b\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\t\"example.com/m/a\"\n)\n\nfunc TestB(t *testing.T) {\n\tif os.Getenv(\"GOBLINS_HOME\") != \"\" || a.A() == 0 {\n\t\tt.Fatal(\"the fleet's GOBLINS_HOME reached the test\")\n\t}\n}\n",
		"c/c.go":      "package c\n",
		"c/c_test.go": "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) { t.Fatal(\"c is never chosen\") }\n",
		"README.md":   "module\n",
	})
	write(base)
	git("init", "-q", "--initial-branch=main")
	git("config", "user.email", "t@example.invalid")
	git("config", "user.name", "t")
	git("add", ".")
	git("commit", "-qm", "base")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("switch", "-qc", "feature")
	write(change)
	git("add", ".")
	git("commit", "-qm", "change")
	return dir
}

// The step names each package it chose and why, tests only those (c, whose
// test always fails, is never run), and runs them without the fleet's home
// even when the gate step inherited it.
func TestGateTestRunsTheChangedPackagesAndTheirImportersWithoutTheFleetHome(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	t.Setenv("GOBLINS_HOME", filepath.Join(dir, "fleet"))

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--level", "affected")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{"- example.com/m/a (changed)", "- example.com/m/b (imports example.com/m/a)", "CI runs every package"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
	if strings.Contains(stdout.String(), "example.com/m/c") {
		t.Errorf("stdout %q names a package the branch neither changed nor feeds", stdout.String())
	}
}

// With no --level a run takes the fast level, because CI runs every package
// and so checks the level the change requires: it vets every package the
// change reaches and tests the changed ones, so b, which imports the changed
// a, is vetted and its tests are left to CI, and the run says so.
func TestGateTestRunsTheFastLevelWhenNoLevelIsGiven(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"goblins gate test: level fast, the default, since CI runs every package; the change requires affected: the default for a change",
		"goblins gate test: passed at level fast",
		"goblins gate test: the change requires the affected level before it merges, which CI's run of every package checks",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
	report, _ := lastReport(t)
	if report.Level != "fast" || report.RequiredLevel != "affected" || report.Status != "passed" {
		t.Errorf("the report says level %q, required %q, status %q; want fast, affected, passed", report.Level, report.RequiredLevel, report.Status)
	}
	wantCommands := [][]string{
		{"go", "vet", "example.com/m/a", "example.com/m/b"},
		{"go", "test", "-json", "-count=1", "-p", "2", "-timeout", "45m", "example.com/m/a"},
	}
	if len(report.Checks) != len(wantCommands) {
		t.Fatalf("the report holds %d check(s), want %d: %+v", len(report.Checks), len(wantCommands), report.Checks)
	}
	for index, check := range report.Checks {
		if !slices.Equal(check.Command, wantCommands[index]) {
			t.Errorf("check %d ran %q; want %q", index, check.Command, wantCommands[index])
		}
	}
}

// A branch that changed no Go package says so in one line and passes.
func TestGateTestSaysSoWhenNoPackageChanged(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"README.md": "more\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr)

	// Assert
	if exit != 0 || !strings.Contains(stdout.String(), "no Go package changed") {
		t.Fatalf("exit=%d stdout=%q stderr=%q, want a clear line and exit 0", exit, stdout.String(), stderr.String())
	}
}

// A failing test in a chosen package fails the step, which is what parks or
// fixes the gate's test step.
func TestGateTestFailsWhenAChosenPackageFails(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"c/c.go": "package c\n\n// changed\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr)

	// Assert
	if exit != 1 || !strings.Contains(stdout.String(), "- example.com/m/c (changed)") {
		t.Fatalf("exit=%d stdout=%q, want c chosen and the step failed", exit, stdout.String())
	}
	report, _ := lastReport(t)
	if report.Status != "failed" || len(report.Checks) != 2 || report.Checks[1].Status != "failed" || report.Checks[1].ExitCode != 1 {
		t.Errorf("the report says %s with checks %+v; want failed, with go test failed on exit code 1", report.Status, report.Checks)
	}
	if !strings.Contains(stdout.String(), "goblins gate test: failed at level fast") {
		t.Errorf("stdout %q lacks the verdict line", stdout.String())
	}
}

// lastReport reads the one report a run left in the test's store.
func lastReport(t *testing.T) (verify.Report, string) {
	t.Helper()
	reports, err := filepath.Glob(filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "reports", "*", "*.json"))
	if err != nil || len(reports) != 1 {
		t.Fatalf("the run left %d report(s) in the store (%v), want 1", len(reports), err)
	}
	data, err := os.ReadFile(reports[0])
	if err != nil {
		t.Fatal(err)
	}
	var report verify.Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	return report, reports[0]
}

func revision(t *testing.T, dir, name string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", name).Output()
	if err != nil {
		t.Fatalf("git rev-parse %s: %v", name, err)
	}
	return strings.TrimSpace(string(out))
}

// A run leaves a report of exactly what it verified: the commit and where
// the branch left the default branch, the level, each package with why, each
// command with what became of it, and a log of what the commands wrote.
func TestGateTestRecordsWhatItRanInAReport(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	t.Setenv("GOBLINS_TASK_ID", "cg-example")
	t.Setenv("NO_MISTAKES_GATE", "")

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--level", "affected")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	report, path := lastReport(t)
	if report.Project != "m" || report.Task != "cg-example" || report.Commit != revision(t, dir, "HEAD") || report.Base != revision(t, dir, "origin/main") || report.Uncommitted != 0 {
		t.Errorf("the report is of project %q, task %q, commit %q, base %q, %d uncommitted; want m, cg-example, the branch's head, origin/main and 0", report.Project, report.Task, report.Commit, report.Base, report.Uncommitted)
	}
	if report.Level != "affected" || report.RequiredLevel != "affected" || report.Status != "passed" {
		t.Errorf("the report says level %q, required %q, status %q; want affected, affected, passed", report.Level, report.RequiredLevel, report.Status)
	}
	if !fsx.SamePath(report.Root, dir) {
		t.Errorf("the report's root is %q; want the repository's top directory %q", report.Root, dir)
	}
	wantSelected := []verify.Selection{{Package: "example.com/m/a", Why: "changed"}, {Package: "example.com/m/b", Why: "imports example.com/m/a"}}
	if !slices.Equal(report.Selected, wantSelected) {
		t.Errorf("the report selected %+v; want %+v", report.Selected, wantSelected)
	}
	wantCommands := [][]string{
		{"go", "vet", "example.com/m/a", "example.com/m/b"},
		{"go", "test", "-json", "-count=1", "-p", "2", "-timeout", "45m", "example.com/m/a", "example.com/m/b"},
	}
	if len(report.Checks) != len(wantCommands) {
		t.Fatalf("the report holds %d check(s), want %d: %+v", len(report.Checks), len(wantCommands), report.Checks)
	}
	for index, check := range report.Checks {
		if !slices.Equal(check.Command, wantCommands[index]) || check.Status != "passed" || check.ExitCode != 0 || check.DurationSeconds <= 0 || check.Start.IsZero() {
			t.Errorf("check %d is %+v; want %q passed on exit code 0 with a start and a duration", index, check, wantCommands[index])
		}
	}
	log, err := os.ReadFile(report.Log)
	if err != nil || !strings.Contains(string(log), "ok  \texample.com/m/b") {
		t.Errorf("the log %s holds %q (%v); want the tests' own output", report.Log, log, err)
	}
	if want := "goblins gate test: passed at level affected"; !strings.Contains(stdout.String(), want) || !strings.Contains(stdout.String(), path) {
		t.Errorf("stdout %q lacks %q or the report's path %s", stdout.String(), want, path)
	}
}

// Each check of a run keeps the source it ran on, read once its turn was
// taken and once it had ended.
func TestGateTestRecordsTheSourceEachCheckRanOn(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	t.Setenv("NO_MISTAKES_GATE", "")

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(standIn(), &stdout, &stderr)

	// Assert
	report, _ := lastReport(t)
	if exit != 0 || len(report.Checks) != 2 || strings.Contains(stderr.String(), "source") {
		t.Fatalf("exit = %d, %d check(s), stderr = %q; want two checks that pass and nothing said of their source", exit, len(report.Checks), stderr.String())
	}
	want := verify.Source{Commit: revision(t, dir, "HEAD"), CommitTree: revision(t, dir, "HEAD^{tree}"), Tree: revision(t, dir, "HEAD^{tree}"), IsComplete: true}
	for index, check := range report.Checks {
		if tested, err := check.Source.Tested(); err != nil || tested != want {
			t.Errorf("check %d tested %+v (%v); want %+v", index, tested, err, want)
		}
	}
}

// A check whose source changed while it ran tested no one source, so it fails
// though its command exited 0.
func TestGateTestFailsACheckWhoseSourceChangedWhileItRan(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	t.Setenv("NO_MISTAKES_GATE", "")
	runtime := standIn()
	runtime.gateRun = func(command []string, dir string, _ []string, _, _ io.Writer) (int, error) {
		if command[1] == "vet" {
			return 0, os.WriteFile(filepath.Join(dir, "moved.txt"), []byte("moved\n"), 0o600)
		}
		return 0, nil
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	report, _ := lastReport(t)
	if exit == 0 || report.Status != "failed" || len(report.Checks) != 2 || report.Checks[0].Status != "failed" || report.Checks[0].ExitCode != 0 {
		t.Fatalf("exit = %d, report = %+v; want go vet to fail on its exit 0", exit, report)
	}
	if want := "goblins gate test: go vet: exit 0: verify: the source differed between the reads as the run started and once it ended"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q; want %q", stderr.String(), want)
	}
	if _, err := report.Checks[0].Source.Tested(); err == nil {
		t.Errorf("go vet's reads %+v name a tested source; want none", report.Checks[0].Source)
	}
}

// A step under the gate runs in the shared gate daemon's environment, which
// can be another goblin's, so only a goblin's own run names its task.
func TestOnlyAGoblinsOwnRunNamesItsTask(t *testing.T) {
	for name, test := range map[string]struct {
		environment map[string]string
		want        string
	}{
		"a goblin's own run":    {map[string]string{"GOBLINS_TASK_ID": "cg-example"}, "cg-example"},
		"a step under the gate": {map[string]string{"GOBLINS_TASK_ID": "cg-other", "NO_MISTAKES_GATE": "1"}, ""},
		"a run outside a fleet": {map[string]string{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := taskID(func(name string) string { return test.environment[name] }); got != test.want {
				t.Errorf("taskID = %q; want %q", got, test.want)
			}
		})
	}
}

// --plan prints what a run would do and does none of it: c's test always
// fails, and the plan for a change to c still exits 0 and leaves no report.
func TestGateTestPlanPrintsThePlanAndRunsNothing(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"c/c.go": "package c\n\n// changed\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--plan")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"goblins gate test: level fast, the default, since CI runs every package; the change requires affected: the default for a change",
		"- example.com/m/c (changed)",
		"policy: built-in defaults",
		"would run: go vet example.com/m/c",
		"would run: go test -json -count=1 -p 2 -timeout 45m example.com/m/c",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
	if reports, _ := filepath.Glob(filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "reports", "*", "*")); len(reports) != 0 {
		t.Errorf("a plan left %q in the store; want nothing", reports)
	}
}

// A plan that outlasts its limit says nothing about the change: for hours
// after a reboot a read of the disk can take seconds, and 19 plans ended so
// on 2026-10-27 and 28 read as failed checks. It says the plan stalled, as
// the last line of what it wrote for a gate and for goblins verify, which reads
// standard output, and exits 125, which a caller reads as no result.
func TestGateTestSaysAPlanThatOutlastsItsLimitStalledAndGivesNoResult(t *testing.T) {
	for _, args := range [][]string{{}, {"--plan"}} {
		t.Run(strings.Join(append([]string{"gate test"}, args...), " "), func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, nil, map[string]string{"c/c.go": "package c\n\n// changed\n"})
			t.Chdir(dir)
			runtime := standIn()
			runtime.gatePlanLimit = time.Nanosecond

			// Act
			var stdout, stderr bytes.Buffer
			exit := gateTestWith(runtime, &stdout, &stderr, args...)

			// Assert
			if exit != exitNoTurn {
				t.Fatalf("exit = %d, want %d, which says no test result; stdout=%s stderr=%s", exit, exitNoTurn, stdout.String(), stderr.String())
			}
			const want = "goblins gate test: nothing was tested, since the plan stalled"
			for name, said := range map[string]string{"stdout": stdout.String(), "stderr": stderr.String()} {
				lines := strings.Split(strings.TrimSpace(said), "\n")
				if !strings.HasPrefix(lines[len(lines)-1], want) {
					t.Errorf("the last line of %s is %q, want it to start %q", name, lines[len(lines)-1], want)
				}
			}
			if reports, _ := filepath.Glob(filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "reports", "*", "*")); len(reports) != 0 {
				t.Errorf("a plan that never finished left %q in the store; want nothing", reports)
			}
		})
	}
}

// A plan gets past what the disk made it wait: the slowest that finished took
// 255 seconds on 2026-10-11, and two minutes ended the plans of 2026-10-27.
func TestGateTestPlanLimitOutlastsAnEpisodeOfSlowReads(t *testing.T) {
	// Arrange
	const slowestSeen = 255 * time.Second

	// Act
	limit := defaultCommandRuntime().gatePlanLimit

	// Assert
	if limit < 2*slowestSeen {
		t.Errorf("a plan may read for %s, want at least twice the %s the slowest took", limit, slowestSeen)
	}
}

// The full level asked for takes every package whatever the change reaches,
// and the plan still says what the change itself requires.
func TestGateTestPlansEveryPackageAtTheFullLevel(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--level", "full", "--plan")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"goblins gate test: level full, asked for; the change requires affected: the default for a change",
		"goblins gate test: every package is tested",
		"would run: go vet ./...",
		"would run: go test -json -count=1 -p 2 -timeout 45m ./...",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
}

// classifyingPolicy is a policy that says what every changed file is: b's
// tests read the scripts, and no Go check reads the documentation.
const classifyingPolicy = `{
	"version": 1,
	"contracts": [{"paths": ["scripts/*.ps1"], "packages": ["b"], "why": "b's tests run the scripts"}],
	"outside": [{"paths": ["README.md", "docs/**"], "why": "documentation no Go check reads"}]
}`

// A file no package owns selects the packages a contract of the policy names
// for it, and the plan gives the contract's reason and the file: b, which no
// import leads to from a script.
func TestGateTestPlanNamesThePackagesAContractSelectsWithItsReason(t *testing.T) {
	// Arrange
	dir := testStepModule(t,
		map[string]string{"config/verify.json": classifyingPolicy, "scripts/setup.ps1": "exit 0\n"},
		map[string]string{"scripts/setup.ps1": "exit 1\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--plan")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"goblins gate test: level fast, the default, since CI runs every package; the change requires affected: the default for a change",
		"goblins gate test: the change since " + revision(t, dir, "origin/main")[:8] + " reaches 1 package(s); CI runs every package",
		"- example.com/m/b (b's tests run the scripts: scripts/setup.ps1)",
		"would run: go vet example.com/m/b",
		"would run: go test -json -count=1 -p 2 -timeout 45m example.com/m/b",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
}

// A changed file the policy puts outside the Go checks selects nothing, and
// the plan says so with the policy's reason, so what this step does not check
// is read here and not assumed.
func TestGateTestPlanSaysWhichChangedFilesAreOutsideTheGoChecks(t *testing.T) {
	// Arrange
	dir := testStepModule(t,
		map[string]string{"config/verify.json": classifyingPolicy},
		map[string]string{"README.md": "more\n", "docs/guide.md": "a guide\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--plan")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"goblins gate test: level fast, the default, since CI runs every package; the change requires affected: the default for a change",
		"no Go package changed",
		"changed files outside the Go checks:\n- README.md, docs/guide.md (documentation no Go check reads)\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
	if strings.Contains(stdout.String(), "would run") || strings.Contains(stdout.String(), "does not account for") {
		t.Errorf("stdout %q plans a command or names a file as unaccounted for; want neither for documentation", stdout.String())
	}
}

// A changed file that is in no package, under no contract and not listed as
// outside the Go checks is one nobody has said anything about, so the change
// requires every package, and the plan names the file.
func TestGateTestPlanRequiresEveryPackageForAFileThePolicyDoesNotAccountFor(t *testing.T) {
	// Arrange
	dir := testStepModule(t,
		map[string]string{"config/verify.json": classifyingPolicy},
		map[string]string{"tools/new.sh": "exit 0\n", "README.md": "more\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--level", "full", "--plan")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"goblins gate test: level full: tools/new.sh is in no package and not listed as outside the Go checks",
		"goblins gate test: every package is tested",
		"changed files outside the Go checks:\n- README.md (documentation no Go check reads)\n",
		"changed files the policy does not account for:\n- tools/new.sh\n",
		"would run: go vet ./...",
		"would run: go test -json -count=1 -p 2 -timeout 45m ./...",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
}

// Issue 2644: a changed Go file in a folder go list reports no package for
// passed the Test step with nothing tested. Whether such a file is still in
// the checkout, and so unaccounted for, or gone with a deleted package, is
// read under the root the step finds for the checkout, so both are planned
// here through the step itself.
func TestGateTestPlanTellsAnUnlistedGoFileFromADeletedPackage(t *testing.T) {
	for _, test := range []struct {
		name            string
		isDeleted       bool
		wantUnaccounted string
	}{
		{name: "still in the checkout", wantUnaccounted: "changed files the policy does not account for:\n- d/d.go\n"},
		{name: "gone with its package", isDeleted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := testStepModule(t,
				map[string]string{"d/d.go": "package d\n"},
				map[string]string{"d/d.go": "//go:build never\n\npackage d\n"})
			if test.isDeleted {
				for _, args := range [][]string{{"rm", "-q", "d/d.go"}, {"commit", "-qm", "delete d"}} {
					if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
						t.Fatalf("git %v: %v\n%s", args, err, out)
					}
				}
			}
			t.Chdir(dir)

			// Act
			var stdout, stderr bytes.Buffer
			exit := gateTest(&stdout, &stderr, "--level", "full", "--plan")

			// Assert
			if exit != 0 {
				t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
			}
			if isUnaccounted := strings.Contains(stdout.String(), "does not account for"); isUnaccounted != (test.wantUnaccounted != "") || !strings.Contains(stdout.String(), test.wantUnaccounted) {
				t.Errorf("stdout %q; want the policy's unaccounted files to be %q", stdout.String(), test.wantUnaccounted)
			}
		})
	}
}

// The plan names ten of the files the policy does not account for and counts
// the rest, so a change that adds a folder of them stays readable.
func TestGateTestPlanCountsTheUnaccountedFilesPastTen(t *testing.T) {
	// Arrange
	change := map[string]string{}
	for index := range 12 {
		change[fmt.Sprintf("tools/new-%02d.sh", index)] = "exit 0\n"
	}
	dir := testStepModule(t, map[string]string{"config/verify.json": classifyingPolicy}, change)
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--plan")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	if want := "- tools/new-09.sh\n- and 2 more\n"; !strings.Contains(stdout.String(), want) || strings.Contains(stdout.String(), "new-10.sh") {
		t.Errorf("stdout %q; want the first ten files named, then %q", stdout.String(), want)
	}
}

// A run records what the plan said of the change's files: the package a
// contract selected with the contract's reason, the files outside the Go
// checks, and the files the policy does not account for, which keep the
// change requiring the full level when a narrower one was asked for and
// passed.
func TestGateTestRecordsWhatIsOutsideAndWhatIsUnaccountedForInItsReport(t *testing.T) {
	// Arrange
	dir := testStepModule(t,
		map[string]string{"config/verify.json": classifyingPolicy, "scripts/setup.ps1": "exit 0\n"},
		map[string]string{"scripts/setup.ps1": "exit 1\n", "README.md": "more\n", "tools/new.sh": "exit 0\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(standIn(), &stdout, &stderr, "--level", "affected")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	report, _ := lastReport(t)
	if report.Level != "affected" || report.RequiredLevel != "full" || report.Status != "passed" {
		t.Errorf("the report says level %q, required %q, status %q; want affected, full, passed", report.Level, report.RequiredLevel, report.Status)
	}
	if want := []verify.Selection{{Package: "example.com/m/b", Why: "b's tests run the scripts: scripts/setup.ps1"}}; !slices.Equal(report.Selected, want) {
		t.Errorf("the report selected %+v; want %+v", report.Selected, want)
	}
	if len(report.Outside) != 1 || report.Outside[0].Why != "documentation no Go check reads" || !slices.Equal(report.Outside[0].Files, []string{"README.md"}) {
		t.Errorf("the report puts %+v outside the Go checks; want README.md, as documentation no Go check reads", report.Outside)
	}
	if !slices.Equal(report.Unknown, []string{"tools/new.sh"}) {
		t.Errorf("the report names %q as unaccounted for; want tools/new.sh", report.Unknown)
	}
	if want := "goblins gate test: the change requires the full level before it merges, which CI's run of every package checks"; !strings.Contains(stdout.String(), want) {
		t.Errorf("stdout %q lacks %q", stdout.String(), want)
	}
}

// A run records what became of each package's tests, prints what go test
// prints without -v, and keeps every line the tests wrote in its log, where
// each test's own time can be read.
func TestGateTestRecordsEachPackagesResultAndKeepsTheFullOutputInItsLog(t *testing.T) {
	// Arrange: the change reaches a, which has no tests, and b, whose test
	// passes.
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--level", "affected")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	report, _ := lastReport(t)
	if len(report.Checks) != 2 {
		t.Fatalf("the report holds %d check(s), want go vet and go test: %+v", len(report.Checks), report.Checks)
	}
	packages := report.Checks[1].Packages
	if len(packages) != 2 || packages[0].Package != "example.com/m/a" || packages[0].Status != "no_tests" ||
		packages[1].Package != "example.com/m/b" || packages[1].Status != "passed" || packages[1].Tests != 1 || packages[1].Seconds <= 0 {
		t.Errorf("the tests' packages are %+v; want a with no tests and b passed with its one test and its time", packages)
	}
	if len(report.Checks[0].Packages) != 0 {
		t.Errorf("go vet is recorded with packages %+v; want none, it runs no tests", report.Checks[0].Packages)
	}
	if !strings.Contains(stdout.String(), "ok  \texample.com/m/b") || strings.Contains(stdout.String(), "=== RUN") || strings.Contains(stdout.String(), `"Action"`) {
		t.Errorf("stdout %q; want b's summary line, and neither a passing test's lines nor an event", stdout.String())
	}
	if strings.Contains(stdout.String(), "go test did not pass in ") {
		t.Errorf("stdout %q reports a failure; want no failure summary for a successful run with a package that has no tests", stdout.String())
	}
	log, err := os.ReadFile(report.Log)
	if err != nil || !strings.Contains(string(log), "=== RUN   TestB\n") || !strings.Contains(string(log), "--- PASS: TestB") {
		t.Errorf("the log %s holds %q (%v); want every line the tests wrote", report.Log, log, err)
	}
}

// A failed run ends by naming each package that did not pass and the tests in
// it that failed, after the tests' own output, so the finding is read in one
// place.
func TestGateTestNamesTheFailedTestsOfEachPackageThatDidNotPass(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"c/c.go": "package c\n\n// changed\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr)

	// Assert
	if exit != 1 {
		t.Fatalf("exit = %d, want 1; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"--- FAIL: TestC",
		"c is never chosen",
		"goblins gate test: go test did not pass in 1 of 1 package(s):\n- example.com/m/c: TestC failed\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
	report, _ := lastReport(t)
	if packages := report.Checks[1].Packages; len(packages) != 1 || packages[0].Status != "failed" || !slices.Equal(packages[0].Failed, []string{"TestC"}) {
		t.Errorf("the tests' packages are %+v; want c failed in TestC", packages)
	}
}

// A package whose tests were still running when go test ended, as when the
// run was stopped, is recorded as unfinished with the test it was in, and the
// run says so: it is never left looking like a package that passed or was
// not there.
func TestGateTestRecordsAPackageWhoseTestsNeverEndedAsUnfinished(t *testing.T) {
	// Arrange: go test ends, failing, while b's TestHangs still runs.
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	runtime := standIn()
	runtime.gateRun = func(command []string, _ string, _ []string, stdout, _ io.Writer) (int, error) {
		if command[1] != "test" {
			return 0, nil
		}
		io.WriteString(stdout, `{"Action":"start","Package":"example.com/m/b"}`+"\n"+
			`{"Action":"run","Package":"example.com/m/b","Test":"TestHangs"}`+"\n"+
			`{"Action":"output","Package":"example.com/m/b","Test":"TestHangs","Output":"    b_test.go:9: about to hang\n"}`+"\n")
		return 1, errors.New("exit status 1")
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	if exit != 1 {
		t.Fatalf("exit = %d, want 1; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"    b_test.go:9: about to hang\n",
		"goblins gate test: go test did not pass in 1 of 1 package(s):\n- example.com/m/b: TestHangs did not finish\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
	report, _ := lastReport(t)
	if packages := report.Checks[1].Packages; report.Status != "failed" || len(packages) != 1 || packages[0].Status != "unfinished" || !slices.Equal(packages[0].Unfinished, []string{"TestHangs"}) {
		t.Errorf("the report says %s with packages %+v; want failed, with b unfinished in TestHangs", report.Status, packages)
	}
}

type gateOutputWriter func([]byte) (int, error)

func (write gateOutputWriter) Write(p []byte) (int, error) { return write(p) }

func TestGateTestDoesNotPassWhenItsTestOutputCannotBeWritten(t *testing.T) {
	for name, stream := range map[string]string{
		"immediate output": "ordinary test output\n",
		"last summary": `{"Action":"output","Package":"example.com/m/a","Output":"ok example.com/m/a\n"}` + "\n" +
			`{"Action":"pass","Package":"example.com/m/a","Elapsed":1}`,
		"unfinished package": `{"Action":"start","Package":"example.com/m/a"}` + "\n" +
			`{"Action":"run","Package":"example.com/m/a","Test":"TestWaits"}` + "\n" +
			`{"Action":"output","Package":"example.com/m/a","Test":"TestWaits","Output":"waiting\n"}` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
			t.Chdir(dir)
			failure := errors.New("test output unavailable")
			isFailing := false
			stdout := gateOutputWriter(func(p []byte) (int, error) {
				if isFailing {
					return 0, failure
				}
				return len(p), nil
			})
			runtime := standIn()
			runtime.gateRun = func(command []string, _ string, _ []string, output, _ io.Writer) (int, error) {
				if command[1] == "test" {
					isFailing = true
					io.WriteString(output, stream)
				}
				return 0, nil
			}

			// Act
			var stderr bytes.Buffer
			exit := gateTestWith(runtime, stdout, &stderr)

			// Assert
			if exit != 1 || !strings.Contains(stderr.String(), failure.Error()) {
				t.Errorf("exit=%d stderr=%q, want 1 and the output failure", exit, stderr.String())
			}
			report, _ := lastReport(t)
			if report.Status != "failed" || len(report.Checks) != 2 || report.Checks[0].Status != "passed" || report.Checks[1].Status != "failed" || report.Checks[1].ExitCode != 0 {
				t.Errorf("report status=%s checks=%+v, want failed test output despite process exit 0", report.Status, report.Checks)
			}
		})
	}
}

func TestGateTestKeepsProcessAndOutputFailures(t *testing.T) {
	for _, isSameFailure := range []bool{false, true} {
		t.Run(fmt.Sprintf("same_failure=%t", isSameFailure), func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
			t.Chdir(dir)
			outputFailure := errors.New("test output unavailable")
			processFailure := errors.New("test process failed")
			isFailing := false
			stdout := gateOutputWriter(func(p []byte) (int, error) {
				if isFailing {
					return 0, outputFailure
				}
				return len(p), nil
			})
			runtime := standIn()
			runtime.gateRun = func(command []string, _ string, _ []string, output, _ io.Writer) (int, error) {
				if command[1] != "test" {
					return 0, nil
				}
				isFailing = true
				_, err := io.WriteString(output, "last test output\n")
				if isSameFailure {
					return 1, err
				}
				return 1, processFailure
			}

			// Act
			var stderr bytes.Buffer
			exit := gateTestWith(runtime, stdout, &stderr)

			// Assert
			if exit != 1 || strings.Count(stderr.String(), outputFailure.Error()) != 1 {
				t.Errorf("exit=%d stderr=%q, want 1 with the output failure once", exit, stderr.String())
			}
			if !isSameFailure && !strings.Contains(stderr.String(), processFailure.Error()) {
				t.Errorf("stderr=%q, want the distinct process failure kept too", stderr.String())
			}
			report, _ := lastReport(t)
			if report.Status != "failed" || len(report.Checks) != 2 || report.Checks[1].Status != "failed" || report.Checks[1].ExitCode != 1 {
				t.Errorf("report status=%s checks=%+v, want the failed process exit kept", report.Status, report.Checks)
			}
		})
	}
}

// What each kind of package that did not pass is said to have done: a test
// failed, a test never finished, as one that hangs, or the package did not
// compile. Names past five are counted.
func TestNotPassedSaysWhatBecameOfAPackage(t *testing.T) {
	for name, test := range map[string]struct {
		result gatetest.PackageResult
		want   string
	}{
		"tests failed":       {gatetest.PackageResult{ImportPath: "m/a", Status: "failed", Failed: []string{"TestA", "TestB"}}, "m/a: TestA, TestB failed"},
		"a test hangs":       {gatetest.PackageResult{ImportPath: "m/a", Status: "failed", Unfinished: []string{"TestHangs"}}, "m/a: TestHangs did not finish"},
		"both":               {gatetest.PackageResult{ImportPath: "m/a", Status: "failed", Failed: []string{"TestA"}, Unfinished: []string{"TestB"}}, "m/a: TestA failed; TestB did not finish"},
		"did not compile":    {gatetest.PackageResult{ImportPath: "m/a", Status: "build_failed"}, "m/a: did not compile"},
		"stopped":            {gatetest.PackageResult{ImportPath: "m/a", Status: "unfinished"}, "m/a: did not finish"},
		"failed, no test":    {gatetest.PackageResult{ImportPath: "m/a", Status: "failed"}, "m/a: failed outside any test"},
		"more than it names": {gatetest.PackageResult{ImportPath: "m/a", Status: "failed", Failed: []string{"T1", "T2", "T3", "T4", "T5", "T6", "T7"}}, "m/a: T1, T2, T3, T4, T5 and 2 more failed"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := notPassed(test.result); got != test.want {
				t.Errorf("notPassed = %q, want %q", got, test.want)
			}
		})
	}
}

// While its tests run, a run says beside its turn how far they are: how many
// packages are done, which test is running, and the last line of output. A
// gate shows a step's output only once the step has ended, so this is where
// its progress is read.
func TestGateTestSaysHowFarItsTestsAreWhileItHoldsItsTurn(t *testing.T) {
	// Arrange: go test has finished a and is inside b's TestSlow, and stays
	// there until the test lets it go.
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	release := make(chan struct{})
	runtime := standIn()
	runtime.gateProgress = 10 * time.Millisecond
	runtime.gateRun = func(command []string, _ string, _ []string, stdout, _ io.Writer) (int, error) {
		if command[1] == "test" {
			io.WriteString(stdout, `{"Action":"start","Package":"example.com/m/a"}`+"\n"+
				`{"Action":"output","Package":"example.com/m/a","Output":"ok  \texample.com/m/a\t0.1s\n"}`+"\n"+
				`{"Action":"pass","Package":"example.com/m/a","Elapsed":0.1}`+"\n"+
				`{"Action":"start","Package":"example.com/m/b"}`+"\n"+
				`{"Action":"run","Package":"example.com/m/b","Test":"TestSlow"}`+"\n")
			<-release
			io.WriteString(stdout, `{"Action":"pass","Package":"example.com/m/b","Test":"TestSlow","Elapsed":1}`+"\n"+
				`{"Action":"output","Package":"example.com/m/b","Output":"ok  \texample.com/m/b\t1.0s\n"}`+"\n"+
				`{"Action":"pass","Package":"example.com/m/b","Elapsed":1}`+"\n")
		}
		return 0, nil
	}
	var stdout, stderr lockedBuffer
	done := make(chan int, 1)

	// Act
	go func() { done <- gateTestWith(runtime, &stdout, &stderr) }()
	slots := filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots")
	var now string
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if holding, _, err := verify.Line(slots); err == nil && len(holding) == 1 && strings.Contains(holding[0].Now, "TestSlow") {
			now = holding[0].Now
			break
		}
	}
	close(release)
	exit := <-done

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{"go test: 1 package(s) done", "running example.com/m/b TestSlow for ", "last output: ok  \texample.com/m/a\t0.1s"} {
		if !strings.Contains(now, want) {
			t.Errorf("the run said %q beside its turn; want it to hold %q", now, want)
		}
	}
	if report, _ := lastReport(t); len(report.Checks) != 2 || len(report.Checks[1].Packages) != 2 || report.Checks[1].Packages[1].Status != "passed" {
		t.Errorf("the report's checks are %+v; want both packages recorded as passed once the tests ended", report.Checks)
	}
}

// goblins gate turns shows what the run that holds the turn says it is doing.
func TestGateTurnsShowsWhatTheHolderSaysItIsDoing(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())
	turn := holdTheTurn(t)
	turn.Say("go test: 2 package(s) done; running example.com/m/b TestSlow for 40s")

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTurns(plenty, &stdout, &stderr)

	// Assert
	if want := "\n  now: go test: 2 package(s) done; running example.com/m/b TestSlow for 40s\n"; exit != 0 || !strings.Contains(stdout.String(), want) {
		t.Errorf("exit=%d stdout=%q stderr=%q; want the holder's line followed by %q", exit, stdout.String(), stderr.String(), want)
	}
}

// The fast level leaves a slow package's tests to the affected level and
// says so: c's test always fails and is not run, the run passes, and both
// its last line and its report say the change still requires affected.
func TestGateTestAtFastLeavesASlowPackagesTestsAndSaysWhatIsStillRequired(t *testing.T) {
	// Arrange
	dir := testStepModule(t,
		map[string]string{"config/verify.json": `{"version": 1, "slow_packages": ["c"]}`},
		map[string]string{"c/c.go": "package c\n\n// changed\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--level", "fast")

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"goblins gate test: level fast, asked for; the change requires affected: the default for a change",
		"left to the affected level:",
		"- tests of example.com/m/c (a slow package)",
		"goblins gate test: passed at level fast",
		"goblins gate test: the change requires the affected level before it merges, which CI's run of every package checks",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout %q lacks %q", stdout.String(), want)
		}
	}
	report, _ := lastReport(t)
	wantLeft := []verify.Left{{Check: "tests of example.com/m/c", Why: "a slow package"}}
	if report.Level != "fast" || report.RequiredLevel != "affected" || report.Status != "passed" || !slices.Equal(report.Left, wantLeft) {
		t.Errorf("the report says level %q, required %q, status %q, left %+v; want fast, affected, passed, %+v", report.Level, report.RequiredLevel, report.Status, report.Left, wantLeft)
	}
	if len(report.Checks) != 1 || !slices.Equal(report.Checks[0].Command, []string{"go", "vet", "example.com/m/c"}) {
		t.Errorf("the report's checks are %+v; want go vet on c alone", report.Checks)
	}
}

// A level that is none of the three is refused before anything runs.
func TestGateTestRefusesAnUnknownLevel(t *testing.T) {
	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr, "--level", "quick")

	// Assert
	if exit != 2 || !strings.Contains(stderr.String(), "fast, affected or full") {
		t.Fatalf("exit=%d stderr=%q, want 2 and a refusal naming fast, affected or full", exit, stderr.String())
	}
}

// When vet fails the tests do not run, and the report says exactly that
// rather than leaving a test run that never started looking like a pass.
func TestGateTestReportsTheTestsAsNotRunWhenVetFails(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nimport \"fmt\"\n\nfunc A() int {\n\tfmt.Printf(\"%d\", \"one\")\n\treturn 2\n}\n"})
	t.Chdir(dir)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr)

	// Assert
	if exit != 1 {
		t.Fatalf("exit = %d, want 1; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	_, path := lastReport(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Status string
		Checks []map[string]any
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if report.Status != "failed" || len(report.Checks) != 2 || report.Checks[0]["status"] != "failed" || report.Checks[0]["exit_code"] == float64(0) {
		t.Fatalf("the report says %s with checks %v; want failed, with go vet failed on a non-zero exit code", report.Status, report.Checks)
	}
	unrun := report.Checks[1]
	if _, started := unrun["start"]; unrun["status"] != "not_run" || unrun["exit_code"] != float64(-1) || started {
		t.Errorf("the go test check is %v; want not_run, exit code -1 and no start", unrun)
	}
}

// A run whose report cannot be written says so and keeps its verdict: the
// checks decide the exit code, never the store.
func TestGateTestKeepsItsVerdictWhenItCanLeaveNoReport(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"README.md": "more\n"})
	t.Chdir(dir)
	blocked := filepath.Join(t.TempDir(), "a-file-where-the-store-should-be")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBLINS_VERIFY_DIR", blocked)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTest(&stdout, &stderr)

	// Assert
	if exit != 0 || !strings.Contains(stdout.String(), "no Go package changed") || !strings.Contains(stderr.String(), "goblins gate test: this run leaves no report") {
		t.Fatalf("exit=%d stdout=%q stderr=%q, want 0, the plan's line and a line saying the run leaves no report", exit, stdout.String(), stderr.String())
	}
}

// plenty is the memory of a machine with memory to spare.
func plenty() (supervisor.Memory, error) {
	return supervisor.Memory{Available: 64 << 30, CommitAvailable: 64 << 30}, nil
}

// roomy is the disk of a machine with disk to spare.
func roomy(string) (supervisor.Disk, error) {
	return supervisor.Disk{Reading: disk.Reading{Drive: "C:", Free: 400 << 30, Total: 900 << 30}, Floor: 15 << 30, Wake: 10 << 30}, nil
}

// gateTest runs goblins gate test on a machine with memory and disk to spare, so
// that a run's turn never waits on what this machine happens to have free.
func gateTest(stdout, stderr io.Writer, args ...string) int {
	runtime := defaultCommandRuntime()
	runtime.availableMemory = plenty
	runtime.gateDisk = roomy
	return gateTestWith(runtime, stdout, stderr, args...)
}

func gateTestWith(runtime commandRuntime, stdout, stderr io.Writer, args ...string) int {
	return runWithRuntime(append([]string{"gate", "test"}, args...), stdout, stderr, runtime)
}

// standIn is a runtime on a machine with memory to spare whose go vet and go
// test are not processes: each says that it ran and passes. A test of a run's
// turn plans a real change with it and does not wait for the Go tool.
func standIn() commandRuntime {
	runtime := defaultCommandRuntime()
	runtime.availableMemory = plenty
	runtime.gateDisk = roomy
	runtime.gateRun = func(command []string, _ string, _ []string, stdout, _ io.Writer) (int, error) {
		fmt.Fprintf(stdout, "ran go %s\n", command[1])
		return 0, nil
	}
	return runtime
}

// A gate run under the disk floor runs nothing and says how much is free and
// what the floor is, before it takes a turn.
func TestGateTestUnderTheDiskFloorRunsNothing(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	t.Setenv("NO_MISTAKES_GATE", "")
	runtime := standIn()
	ran := false
	runtime.gateRun = func([]string, string, []string, io.Writer, io.Writer) (int, error) {
		ran = true
		return 0, nil
	}
	runtime.gateDisk = func(string) (supervisor.Disk, error) {
		return supervisor.Disk{Reading: disk.Reading{Drive: "C:", Free: 9 << 30, Total: 900 << 30}, Floor: 15 << 30}, nil
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	if exit == 0 || ran {
		t.Fatalf("exit=%d ran=%v, want a refusal that ran nothing", exit, ran)
	}
	if !strings.Contains(stderr.String(), "free disk on C: is 9.0 GB, under the 15 GB disk floor") {
		t.Errorf("stderr = %q, want the free space and the floor", stderr.String())
	}
}

// gateTurns runs goblins gate turns on a machine with the memory available says.
func gateTurns(available func() (supervisor.Memory, error), stdout, stderr io.Writer) int {
	runtime := defaultCommandRuntime()
	runtime.availableMemory = available
	return runWithRuntime([]string{"gate", "turns"}, stdout, stderr, runtime)
}

// lockedBuffer is a buffer a running command writes while the test reads it.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

// holdTheTurn takes the machine's one turn for test runs, as another
// verification run on the machine would.
func holdTheTurn(t *testing.T) verify.Turn {
	t.Helper()
	turn, err := verify.Admission{Dir: filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots"), Floor: 4 << 30, Available: func() (uint64, error) { return 64 << 30, nil }, Who: "another run", Budget: 90 * time.Minute, Limit: time.Minute, Poll: 10 * time.Millisecond}.Wait(context.Background())
	if err != nil {
		t.Fatalf("the test could not hold the turn: %v", err)
	}
	t.Cleanup(func() { _ = turn.Release() })
	return turn
}

// waitInLine starts a run that waits for a turn until the test ends, and
// returns once the run has said that it waits.
func waitInLine(t *testing.T, waiting verify.Admission) {
	t.Helper()
	said := make(chan struct{}, 1)
	waiting.Waiting = func(time.Duration, string) {
		select {
		case said <- struct{}{}:
		default:
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-stopped
	})
	go func() {
		defer close(stopped)
		waiting.Wait(ctx)
	}()
	select {
	case <-said:
	case <-time.After(30 * time.Second):
		t.Fatal("the waiting run had not joined the line after 30 seconds")
	}
}

// A run at the level a change requires waits for its turn before it starts
// its checks, one run at a time on the machine: while another run holds the
// turn it says which run holds the turn and where it stands in line,
// and runs no command, and once the turn is free it runs and reports how long it
// waited, which its verdict tells apart from the time its checks took.
func TestGateTestWaitsForItsTurnBeforeItRunsItsTests(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	turn := holdTheTurn(t)

	// Act
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)
	go func() { exited <- gateTestWith(standIn(), &stdout, &stderr) }()

	// Assert
	want := fmt.Sprintf("the turn is held by another run (pid %d), for ", os.Getpid())
	for deadline := time.Now().Add(2 * time.Minute); !strings.Contains(stdout.String(), want); time.Sleep(20 * time.Millisecond) {
		select {
		case exit := <-exited:
			t.Fatalf("the run exited %d without waiting for its turn; stdout=%s", exit, stdout.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("stdout %q lacks %q after two minutes", stdout.String(), want)
		}
	}
	// The wait has to reach a second to show in the verdict, which rounds it.
	time.Sleep(1200 * time.Millisecond)
	select {
	case exit := <-exited:
		t.Fatalf("the run exited %d while another run held the turn; stdout=%s", exit, stdout.String())
	default:
	}
	if before := stdout.String(); strings.Contains(before, "ran go ") {
		t.Fatalf("while another run held the turn the run printed %q; want no commands started", before)
	}
	for _, said := range []string{"goblins gate test: waiting for its turn (", " of its 1h30m0s budget; this run is next in line"} {
		if !strings.Contains(stdout.String(), said) {
			t.Errorf("stdout %q lacks %q", stdout.String(), said)
		}
	}
	released := time.Now()
	turn.Release()
	select {
	case exit := <-exited:
		if exit != 0 || !strings.Contains(stdout.String(), "ran go test") {
			t.Fatalf("exit = %d, want 0 with the tests run; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
		}
	case <-time.After(time.Minute):
		t.Fatalf("the run did not finish within a minute of the turn being free; stdout=%s", stdout.String())
	}
	for _, said := range []string{"goblins gate test: took its turn after ", "s of it waiting for its turn; report "} {
		if !strings.Contains(stdout.String(), said) {
			t.Errorf("stdout %q lacks %q", stdout.String(), said)
		}
	}
	report, _ := lastReport(t)
	if report.QueueSeconds < 1 || report.QueueNote != "" || report.Status != "passed" {
		t.Errorf("the report says the run waited %v seconds for its turn, notes %q and has status %q; want a second or more, no note and passed", report.QueueSeconds, report.QueueNote, report.Status)
	}
	if len(report.Checks) != 2 || report.Checks[0].Start.Before(released) || report.Checks[1].Start.Before(released) {
		t.Errorf("the report's checks are %+v; want every check to have started only once the turn was given up at %s", report.Checks, released)
	}
}

// While a run holds its turn the store names it, which is what a run waiting
// behind it reads: its project, commit, level and directory, the task when it
// is a goblin's own run, and the budget its level gives it.
func TestGateTestNamesItselfAndItsBudgetWhileItHoldsItsTurn(t *testing.T) {
	for name, test := range map[string]struct {
		args   []string
		level  string
		budget time.Duration
	}{
		"the default fast level": {nil, "fast", 90 * time.Minute},
		"the affected level":     {[]string{"--level", "affected"}, "affected", 90 * time.Minute},
		"the full level":         {[]string{"--level", "full"}, "full", 3 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
			t.Chdir(dir)
			t.Setenv("GOBLINS_TASK_ID", "cg-example")
			t.Setenv("NO_MISTAKES_GATE", "")
			slots := filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots")
			// The run's tests last until the test has looked at its turn.
			looked := make(chan struct{})
			runtime := standIn()
			runtime.gateRun = func(command []string, _ string, _ []string, _, _ io.Writer) (int, error) {
				if command[1] == "test" {
					<-looked
				}
				return 0, nil
			}

			// Act
			var stdout, stderr lockedBuffer
			exited := make(chan int, 1)
			go func() { exited <- gateTestWith(runtime, &stdout, &stderr, test.args...) }()
			// A run takes its turn and then leaves its card, so the test looks
			// until the holder has one.
			var holding []verify.Standing
			for deadline := time.Now().Add(30 * time.Second); (len(holding) == 0 || holding[0].Budget == 0) && len(exited) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				holding, _, _ = verify.Line(slots)
			}
			close(looked)

			// Assert
			select {
			case exit := <-exited:
				if exit != 0 {
					t.Errorf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
				}
			case <-time.After(time.Minute):
				t.Fatalf("the run had not finished a minute after its tests ended; stdout=%s", stdout.String())
			}
			if len(holding) != 1 {
				t.Fatalf("%d run(s) held a turn while the run's tests ran, want 1; stdout=%s stderr=%s", len(holding), stdout.String(), stderr.String())
			}
			who, task, _ := strings.Cut(holding[0].Who, ", task ")
			prefix := fmt.Sprintf("m at %.8s, %s level, in ", revision(t, dir, "HEAD"), test.level)
			if !strings.HasPrefix(who, prefix) || !fsx.SamePath(strings.TrimPrefix(who, prefix), dir) || task != "cg-example" {
				t.Errorf("the run named itself %q; want %q, the repository's directory %s, then the task cg-example", holding[0].Who, prefix, dir)
			}
			if holding[0].Budget != test.budget || holding[0].PID != os.Getpid() {
				t.Errorf("the run held its turn as pid %d under a budget of %s; want this process, %d, and %s", holding[0].PID, holding[0].Budget, os.Getpid(), test.budget)
			}
		})
	}
}

// A run whose tests ran past the budget of its level does not pass, even with
// every test passing: an exceeded budget never counts as a pass.
func TestGateTestDoesNotPassARunWhoseTestsRanPastTheirBudget(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	runtime := standIn()
	// Every check is held to its level's budget. go vet asks first and gets
	// an hour, so however the clock steps it passes; the tests get 1ms.
	budgets := []time.Duration{time.Hour, time.Millisecond}
	runtime.gateBudget = func(gatetest.Level) time.Duration {
		budget := budgets[0]
		budgets = budgets[1:]
		return budget
	}
	runtime.gateRun = func(command []string, _ string, _ []string, stdout, _ io.Writer) (int, error) {
		// Longer than the budget, by more than a clock's coarsest step.
		if command[1] == "test" {
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Fprintf(stdout, "ran go %s\n", command[1])
		return 0, nil
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	if exit != 1 || !strings.Contains(stdout.String(), "ran go test") {
		t.Fatalf("exit = %d, want 1 with the tests run to their end; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{"goblins gate test: go test passed but ran for ", ", past the 1ms budget of the fast level, so the run does not pass"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr %q lacks %q", stderr.String(), want)
		}
	}
	if !strings.Contains(stdout.String(), "goblins gate test: failed at level fast") {
		t.Errorf("stdout %q lacks the verdict line of a failed run", stdout.String())
	}
	report, _ := lastReport(t)
	if report.Status != "failed" || len(report.Checks) != 2 || report.Checks[0].Status != "passed" || report.Checks[1].Status != "over_budget" || report.Checks[1].ExitCode != 0 {
		t.Errorf("the report has status %q and checks %+v; want failed, with vet passed and the tests over_budget on exit code 0", report.Status, report.Checks)
	}
}

// An overdue holder keeps its turn until its command actually ends.
func TestGateTestWaitsForAnOverdueHolder(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	turn, err := verify.Admission{Dir: filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots"), Floor: 4 << 30, Available: func() (uint64, error) { return 64 << 30, nil }, Who: "an overdue run", Budget: time.Millisecond, Limit: time.Minute, Poll: 5 * time.Millisecond}.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Release()
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)

	// Act
	go func() { exited <- gateTestWith(standIn(), &stdout, &stderr) }()
	for deadline := time.Now().Add(30 * time.Second); !strings.Contains(stdout.String(), "the turn is held by an overdue run"); time.Sleep(10 * time.Millisecond) {
		select {
		case exit := <-exited:
			t.Fatalf("exited %d before owner release: %s %s", exit, stdout.String(), stderr.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the run did not join the line")
		}
	}

	// Assert
	if strings.Contains(stdout.String(), "ran go ") {
		t.Fatalf("overdue custody allowed commands: %s", stdout.String())
	}
	turn.Release()
	select {
	case exit := <-exited:
		if exit != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the run did not finish after owner release")
	}
	if report, _ := lastReport(t); report.QueueNote != "" || report.Status != "passed" {
		t.Fatalf("ordinary released turn reported %+v", report)
	}
}

// The fast level shares the ordinary line before either command starts.
func TestGateTestAtFastWaitsForTheSharedTurn(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	turn := holdTheTurn(t)
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)

	// Act
	go func() { exited <- gateTestWith(standIn(), &stdout, &stderr, "--level", "fast") }()
	for deadline := time.Now().Add(30 * time.Second); !strings.Contains(stdout.String(), "waiting for its turn"); time.Sleep(10 * time.Millisecond) {
		select {
		case exit := <-exited:
			t.Fatalf("fast run exited %d before admission: %s %s", exit, stdout.String(), stderr.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the fast run did not join the line")
		}
	}

	// Assert
	if strings.Contains(stdout.String(), "ran go ") {
		t.Fatalf("fast level bypassed custody: %s", stdout.String())
	}
	turn.Release()
	select {
	case exit := <-exited:
		if exit != 0 || !strings.Contains(stdout.String(), "ran go test") {
			t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the fast run did not finish after release")
	}
}

// A run waits while the machine's available memory is under the fleet's
// floor, says so, and runs once the memory is there.
func TestGateTestWaitsForTheMemoryFloorBeforeItRunsItsTests(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	var readings atomic.Int32
	runtime := standIn()
	runtime.availableMemory = func() (supervisor.Memory, error) {
		if readings.Add(1) <= 2 {
			return supervisor.Memory{Available: 1 << 30, CommitAvailable: 16 << 30}, nil
		}
		return supervisor.Memory{Available: 16 << 30, CommitAvailable: 16 << 30}, nil
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	waited := "goblins gate test: waiting for its turn (0s so far): 1.0 GB of memory is available and the floor is 4.0 GB; this run is next in line"
	took := "goblins gate test: took its turn after "
	if said := stdout.String(); !strings.Contains(said, waited) || !strings.Contains(said, took) || strings.Index(said, "ran go test") < strings.Index(said, took) {
		t.Errorf("stdout %q; want %q, then %q, and only then the tests run", said, waited, took)
	}
}

// A process cannot request a second pool while another owner holds the turn.
func TestGateTestRejectsAProcessCapacityOverride(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	holdTheTurn(t)
	slots := filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots")
	before, err := os.ReadFile(filepath.Join(slots, "slot-1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBLINS_VERIFY_SLOTS", "2")

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(standIn(), &stdout, &stderr)

	// Assert
	after, readErr := os.ReadFile(filepath.Join(slots, "slot-1"))
	if exit != 1 || strings.Contains(stdout.String(), "ran go ") || !strings.Contains(stderr.String(), "GOBLINS_VERIFY_SLOTS is unsupported") || readErr != nil || !bytes.Equal(before, after) {
		t.Fatalf("override displaced custody or started commands: exit=%d stdout=%s stderr=%s read=%v", exit, &stdout, &stderr, readErr)
	}
}

// The command's tests take turns one at a time on any machine: one that sets
// GOBLINS_VERIFY_SLOTS for itself, as the documentation tells its user to, does
// not hand a test's run a second turn behind the holder.
func TestGateTestsTakeTurnsOneAtATimeWhateverTheMachineSets(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_VERIFY_SLOTS", "2")
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	turn := holdTheTurn(t)

	// Act
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)
	go func() { exited <- gateTestWith(standIn(), &stdout, &stderr) }()

	// Assert
	want := fmt.Sprintf("the turn is held by another run (pid %d), for ", os.Getpid())
	for deadline := time.Now().Add(2 * time.Minute); !strings.Contains(stdout.String(), want); time.Sleep(20 * time.Millisecond) {
		select {
		case exit := <-exited:
			t.Fatalf("the run exited %d without waiting for its turn; stdout=%s", exit, stdout.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("stdout %q lacks %q after two minutes", stdout.String(), want)
		}
	}
	turn.Release()
	select {
	case exit := <-exited:
		if exit != 0 || !strings.Contains(stdout.String(), "ran go test") {
			t.Fatalf("exit = %d, want 0 with the tests run; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
		}
	case <-time.After(time.Minute):
		t.Fatalf("the run did not finish within a minute of the turn being free; stdout=%s", stdout.String())
	}
}

// A run whose wait fails starts no command, and the time it had waited stays
// on record apart from its checks' own: in the
// verdict line and in the report's queue_seconds.
func TestGateTestRecordsTheWaitOfATurnItCouldNotTake(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	holdTheTurn(t)
	var stdout, stderr lockedBuffer
	exited := make(chan int, 1)
	go func() { exited <- gateTestWith(standIn(), &stdout, &stderr) }()
	for deadline := time.Now().Add(2 * time.Minute); !strings.Contains(stdout.String(), "goblins gate test: waiting for its turn ("); time.Sleep(20 * time.Millisecond) {
		select {
		case exit := <-exited:
			t.Fatalf("the run exited %d without waiting for its turn; stdout=%s", exit, stdout.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("stdout %q lacks the run's waiting line after two minutes", stdout.String())
		}
	}
	// The wait has to reach a second to show in the verdict, which rounds it.
	time.Sleep(1200 * time.Millisecond)

	// Act
	if err := os.RemoveAll(filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots", "line")); err != nil {
		t.Fatal(err)
	}

	// Assert
	select {
	case exit := <-exited:
		if exit != 1 || strings.Contains(stdout.String(), "ran go ") || !strings.Contains(stderr.String(), "goblins gate test: this run takes no turn") {
			t.Fatalf("exit=%d stdout=%q stderr=%q, want 1 with no commands run and the admission error", exit, stdout.String(), stderr.String())
		}
	case <-time.After(time.Minute):
		t.Fatalf("the run did not go on within a minute of its line being gone; stdout=%s", stdout.String())
	}
	if said := "s of it waiting for its turn; report "; !strings.Contains(stdout.String(), said) {
		t.Errorf("stdout %q lacks %q", stdout.String(), said)
	}
	if report, _ := lastReport(t); report.QueueSeconds < 1 || report.Status != "failed" || len(report.Checks) != 2 || report.Checks[0].Status != "not_run" || report.Checks[1].Status != "not_run" {
		t.Errorf("the report lost its failed wait or unstarted scope: %+v", report)
	}
}

// goblins gate turns shows the line from outside a run: which run holds the
// turn, for how long and against what budget, and which runs wait, in order.
func TestGateTurnsShowsWhoHoldsTheTurnAndWhoWaits(t *testing.T) {
	// Arrange
	store := t.TempDir()
	t.Setenv("GOBLINS_VERIFY_DIR", store)
	holdTheTurn(t)
	waitInLine(t, verify.Admission{Dir: filepath.Join(store, "slots"), Floor: 4 << 30, Available: func() (uint64, error) { return 64 << 30, nil }, Who: "a run that waits", Budget: time.Hour, Limit: time.Minute, Poll: 10 * time.Millisecond})

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTurns(plenty, &stdout, &stderr)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	holder := fmt.Sprintf("turn: another run (pid %d), for ", os.Getpid())
	waiter := fmt.Sprintf("1. a run that waits (pid %d), for ", os.Getpid())
	if len(lines) != 3 || !strings.HasPrefix(lines[0], holder) || !strings.HasSuffix(lines[0], " of its 1h30m0s budget") || lines[1] != "waiting:" || !strings.HasPrefix(lines[2], waiter) {
		t.Errorf("goblins gate turns printed %q; want the holder with its time and budget, then the one waiting run", lines)
	}
}

// goblins gate turns says how long the oldest goblin's own turn has waited and
// how many runs that asked after it stand ahead of it, here a gate's Test
// step, and only then: a goblin's turn that waited over an hour behind Test
// steps said neither on 2026-11-12 (#2416).
func TestGateTurnsSaysHowManyLaterRunsStandAheadOfTheOldestGoblinTurn(t *testing.T) {
	// Arrange
	store := t.TempDir()
	t.Setenv("GOBLINS_VERIFY_DIR", store)
	holdTheTurn(t)
	run := verify.Admission{Dir: filepath.Join(store, "slots"), Floor: 4 << 30, Available: func() (uint64, error) { return 64 << 30, nil }, Budget: time.Hour, Limit: time.Minute, Poll: 10 * time.Millisecond}
	first, own, step := run, run, run
	first.Who, first.IsTestStep = "a gate's Test step that asked first", true
	own.Who = "a goblin's own turn"
	step.Who, step.IsTestStep = "a gate's Test step", true
	waitInLine(t, first)
	waitInLine(t, own)
	var before bytes.Buffer
	if exit := gateTurns(plenty, &before, io.Discard); exit != 0 || strings.Contains(before.String(), "oldest goblin turn") {
		t.Fatalf("with only a run that asked before it ahead of the goblin's turn, exit = %d and goblins gate turns printed %q; want 0 and no oldest goblin turn", exit, before.String())
	}
	waitInLine(t, step)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTurns(plenty, &stdout, &stderr)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 6 || !strings.HasPrefix(lines[2], "1. a gate's Test step that asked first") || !strings.HasPrefix(lines[3], "2. a gate's Test step") || !strings.HasPrefix(lines[4], "3. a goblin's own turn") || !strings.HasPrefix(lines[5], "oldest goblin turn: run 3 has waited ") || !strings.HasSuffix(lines[5], ", and 1 run that asked after it stands ahead of it") {
		t.Errorf("goblins gate turns printed %q; want both Test steps, then the goblin's turn, then how long it waited and the 1 run that asked after it ahead of it", lines)
	}
}

// A holder whose card cannot be read still shows, without a budget no one
// knows.
func TestGateTurnsShowsAHolderThatDidNotNameItself(t *testing.T) {
	// Arrange
	store := t.TempDir()
	t.Setenv("GOBLINS_VERIFY_DIR", store)
	holdTheTurn(t)
	if err := os.Remove(filepath.Join(store, "slots", "slot-1.run")); err != nil {
		t.Fatal(err)
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTurns(plenty, &stdout, &stderr)

	// Assert
	want := fmt.Sprintf("turn: a run that did not name itself (pid %d), for ", os.Getpid())
	if line := strings.TrimSpace(stdout.String()); exit != 0 || !strings.HasPrefix(line, want) || strings.Contains(line, "budget") || strings.Contains(line, "\n") {
		t.Errorf("exit=%d stdout=%q stderr=%q; want 0 and one line starting %q that names no budget", exit, stdout.String(), stderr.String(), want)
	}
}

// With the line's floor free but not the 1 GB a new goblin's session takes
// beside it, no run is short of memory, and goblins gate turns still says in plain
// words that no goblin starts or resumes by itself, to keep the test slots
// open, the Overlord's rule of 2026-11-02 (#1926).
func TestGateTurnsSaysGoblinsWaitToKeepTheTestSlotsOpen(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTurns(func() (supervisor.Memory, error) {
		return supervisor.Memory{Available: 9 << 29, CommitAvailable: 16 << 30}, nil
	}, &stdout, &stderr)

	// Assert
	want := "no run holds the turn and none waits\ngoblins: the supervisor starts and resumes none by itself, keeping the test slots open: 4.5 GB of memory and commit is free; the next test run needs 4.0 GB and a new goblin 1 GB\n"
	if exit != 0 || stdout.String() != want {
		t.Errorf("exit=%d stdout=%q stderr=%q; want 0 and %q", exit, stdout.String(), stderr.String(), want)
	}
}

// With no run testing and none waiting, goblins gate turns says so.
func TestGateTurnsSaysWhenTheLineIsEmpty(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTurns(plenty, &stdout, &stderr)

	// Assert
	if want := "no run holds the turn and none waits\n"; exit != 0 || stdout.String() != want {
		t.Errorf("exit=%d stdout=%q stderr=%q; want 0 and %q", exit, stdout.String(), stderr.String(), want)
	}
}

// A run that waits for memory waits with the turn free, so goblins gate turns
// says the turn is free, who waits, that the machine is short of the memory a
// run waits for, and that the supervisor starts and resumes no goblin by
// itself meanwhile (#1926).
func TestGateTurnsShowsARunWaitingForMemory(t *testing.T) {
	// Arrange
	store := t.TempDir()
	t.Setenv("GOBLINS_VERIFY_DIR", store)
	short := func() (uint64, error) { return 1 << 30, nil }
	waitInLine(t, verify.Admission{Dir: filepath.Join(store, "slots"), Floor: 4 << 30, Available: short, Who: "a run that waits", Budget: time.Hour, Limit: time.Minute, Poll: 10 * time.Millisecond})

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTurns(func() (supervisor.Memory, error) {
		return supervisor.Memory{Available: 1 << 30, CommitAvailable: 16 << 30}, nil
	}, &stdout, &stderr)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	waiter := fmt.Sprintf("1. a run that waits (pid %d), for ", os.Getpid())
	goblins := "goblins: the supervisor starts and resumes none by itself, keeping the test slots open: 1.0 GB of memory and commit is free; the next test run needs 4.0 GB and a new goblin 1 GB"
	if len(lines) != 5 || lines[0] != "turn: free" || lines[1] != "waiting:" || !strings.HasPrefix(lines[2], waiter) || lines[3] != "memory: 1.0 GB physical and 16.0 GB commit are available; both require the 4.0 GB floor" || lines[4] != goblins {
		t.Errorf("goblins gate turns printed %q; want the turn free, the one waiting run, the memory the machine is short of, then that no goblin starts by itself", lines)
	}
}

// At two slots each run's memory is weighed, so goblins gate turns shows what a
// holder uses of what it is expected to use, what a waiting run is expected
// to use, and the weighed floor the head waits for: here the holder's
// remaining 2 GiB, the head's 6 GiB and the 2 GiB desktop reserve. One
// slot shows no run's memory, and its floor weighs only the head's 6 GiB
// and the reserve, which the supervisor holds for (#3083).
func TestGateTurnsShowsEachRunsMemoryWhereItIsWeighed(t *testing.T) {
	for capacity, want := range map[int][]string{
		1: {
			`^turn: a holder \(pid \d+\), for \d+s$`,
			`^waiting:$`,
			`^1\. a run that waits \(pid \d+\), for \d+s$`,
			`^goblins: the supervisor starts and resumes none by itself, keeping the test slots open: 8\.0 GB of memory and commit is free; the next test run needs 8\.0 GB and a new goblin 1 GB$`,
		},
		2: {
			`^turn: a holder \(pid \d+\), for \d+s, using 1\.0 GB of the 3\.0 GB it is expected to use$`,
			`^waiting:$`,
			`^1\. a run that waits \(pid \d+\), for \d+s, expected to use 6\.0 GB$`,
			`^memory: 8\.0 GB physical and 8\.0 GB commit are available; both require the 10\.0 GB floor$`,
			`^goblins: the supervisor starts and resumes none by itself, keeping the test slots open: 8\.0 GB of memory and commit is free; the next test run needs 10\.0 GB and a new goblin 1 GB$`,
		},
	} {
		t.Run(fmt.Sprint(capacity), func(t *testing.T) {
			// Arrange
			store := t.TempDir()
			t.Setenv("GOBLINS_VERIFY_DIR", store)
			slots := filepath.Join(store, "slots")
			if err := os.MkdirAll(slots, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(slots, "capacity.json"), []byte(fmt.Sprintf(`{"capacity":%d}`, capacity)), 0o600); err != nil {
				t.Fatal(err)
			}
			holder, err := verify.Admission{Dir: slots, Floor: 4 << 30, Available: func() (uint64, error) { return 64 << 30, nil }, Who: "a holder", Estimate: 3 << 30, Limit: time.Minute, Poll: 10 * time.Millisecond}.Wait(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = holder.Release() })
			holder.Measure(1 << 30)
			waitInLine(t, verify.Admission{Dir: slots, Floor: 4 << 30, Available: func() (uint64, error) { return 8 << 30, nil }, Who: "a run that waits", Estimate: 6 << 30, Limit: time.Minute, Poll: 10 * time.Millisecond})

			// Act
			var stdout, stderr bytes.Buffer
			exit := gateTurns(func() (supervisor.Memory, error) {
				return supervisor.Memory{Available: 8 << 30, CommitAvailable: 8 << 30}, nil
			}, &stdout, &stderr)

			// Assert
			lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
			isShown := exit == 0 && len(lines) == len(want)
			for i := 0; isShown && i < len(want); i++ {
				isShown = regexp.MustCompile(want[i]).MatchString(lines[i])
			}
			if !isShown {
				t.Errorf("exit=%d, goblins gate turns printed %q, stderr %q; want lines matching %q", exit, lines, stderr.String(), want)
			}
		})
	}
}

// A waiting run's card carries only the memory it names (#3083), so at two
// slots goblins gate turns shows a waiting run that names none expected to
// use the published default of 2.5 GiB, in its text and as JSON.
func TestGateTurnsShowsTheDefaultMemoryOfAWaitingRunThatNamesNone(t *testing.T) {
	// Arrange
	store := t.TempDir()
	t.Setenv("GOBLINS_VERIFY_DIR", store)
	slots := filepath.Join(store, "slots")
	if err := os.MkdirAll(slots, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(slots, "capacity.json"), []byte(`{"capacity":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	waitInLine(t, verify.Admission{Dir: slots, Floor: 4 << 30, Available: func() (uint64, error) { return 1 << 30, nil }, Who: "a run that waits", Limit: time.Minute, Poll: 10 * time.Millisecond})
	short := func() (supervisor.Memory, error) {
		return supervisor.Memory{Available: 1 << 30, CommitAvailable: 16 << 30}, nil
	}
	var text, textErr, data, dataErr bytes.Buffer

	// Act
	textExit := gateTurns(short, &text, &textErr)
	dataExit := runGateTurnsJSON(&data, &dataErr, short)

	// Assert
	waiter := regexp.MustCompile(`(?m)^1\. a run that waits \(pid \d+\), for \d+s, expected to use 2\.5 GB$`)
	if textExit != 0 || !waiter.MatchString(text.String()) {
		t.Errorf("exit=%d, goblins gate turns printed %q, stderr %q; want the waiting run expected to use 2.5 GB", textExit, text.String(), textErr.String())
	}
	var report struct {
		Waiting []struct {
			EstimateBytes uint64 `json:"estimate_bytes"`
		} `json:"waiting"`
	}
	if err := json.Unmarshal(data.Bytes(), &report); dataExit != 0 || err != nil || len(report.Waiting) != 1 || report.Waiting[0].EstimateBytes != 5<<29 {
		t.Errorf("goblins gate turns --json exited %d, printing %q (%v), and said %q; want the waiting run's estimate_bytes at 2.5 GiB", dataExit, data.String(), err, dataErr.String())
	}
}

// Every nonempty legacy process setting is refused instead of falling back.
func TestGateTestRejectsLegacySlotSettings(t *testing.T) {
	for _, setting := range []string{"1", "3", "0", "-2", "two"} {
		t.Run(setting, func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
			t.Chdir(dir)
			t.Setenv("GOBLINS_VERIFY_SLOTS", setting)
			var stdout, stderr bytes.Buffer

			// Act
			exit := gateTestWith(standIn(), &stdout, &stderr)

			// Assert
			if exit != 1 || strings.Contains(stdout.String(), "ran go ") || !strings.Contains(stderr.String(), "GOBLINS_VERIFY_SLOTS is unsupported") {
				t.Fatalf("setting %q: exit=%d stdout=%s stderr=%s", setting, exit, &stdout, &stderr)
			}
		})
	}
}

// A store failure prevents both commands from starting.
func TestGateTestStartsNothingWhenItCanTakeNoTurn(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	blocked := filepath.Join(t.TempDir(), "a-file-where-the-store-should-be")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBLINS_VERIFY_DIR", blocked)
	runtime := standIn()
	runtime.gateRun = func(command []string, _ string, _ []string, stdout, _ io.Writer) (int, error) {
		fmt.Fprintf(stdout, "ran go %s\n", command[1])
		if command[1] == "test" {
			return 1, errors.New("exit status 1")
		}
		return 0, nil
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	if exit != 1 || strings.Contains(stdout.String(), "ran go ") || !strings.Contains(stderr.String(), "goblins gate test: this run takes no turn") {
		t.Fatalf("exit=%d stdout=%q stderr=%q, want failed admission before any command", exit, stdout.String(), stderr.String())
	}
}

// readStallingAt is the real source read, except that its stalledAt-th read
// runs under a context already past its limit, as a read on a loaded machine
// runs out its own.
func readStallingAt(stalledAt int) func(context.Context, string) (verify.Source, error) {
	reads := 0
	return func(ctx context.Context, dir string) (verify.Source, error) {
		reads++
		if reads == stalledAt {
			expired, cancel := context.WithTimeout(ctx, 0)
			defer cancel()
			return verify.ReadSource(expired, execx.OSRunner{}, dir)
		}
		return verify.ReadSource(ctx, execx.OSRunner{}, dir)
	}
}

// Issue 1960: a source read that runs out its time limit, as one under memory
// pressure did on 2026-11-03, judged nothing, yet the check it was read for
// was marked failed though go vet exited 0, and the step parked as a test
// failure. Such a check is unfinished, no check after it runs, a named failure
// left unrun is not reported missing, and the run exits with no result, saying
// why on its last line.
func TestGateTestCallsACheckWhoseSourceReadRanOutItsLimitUnfinished(t *testing.T) {
	for _, test := range []struct {
		name       string
		stalledAt  int
		isVetFirst bool
		isFocused  bool
	}{
		{name: "the read once go vet ended", stalledAt: 2, isVetFirst: true},
		{name: "the read as go vet started", stalledAt: 1},
		{name: "the read as go vet started in a focused run naming a failure", stalledAt: 1, isFocused: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
			t.Chdir(dir)
			t.Setenv("NO_MISTAKES_GATE", "")
			var args []string
			if test.isFocused {
				focus := filepath.Join(t.TempDir(), "focus.txt")
				if err := os.WriteFile(focus, []byte("test example.com/m/a --- FAIL: TestBroken (0.01s)\npath a/a.go\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("NO_MISTAKES_TEST_FOCUS", focus)
				args = []string{"--focused"}
			}
			runtime := standIn()
			var ran []string
			runtime.gateRun = func(command []string, _ string, _ []string, _, _ io.Writer) (int, error) {
				ran = append(ran, command[1])
				return 0, nil
			}
			runtime.gateReadSource = readStallingAt(test.stalledAt)

			// Act
			var stdout, stderr bytes.Buffer
			exit := gateTestWith(runtime, &stdout, &stderr, args...)

			// Assert
			report, _ := lastReport(t)
			if exit != exitNoTurn || report.Status != "unfinished" || len(report.Checks) != 2 || report.Checks[0].Status != "unfinished" || report.Checks[1].Status != "not_run" {
				t.Fatalf("exit = %d, report = %+v, stderr = %q; want exit %d, go vet unfinished and go test not run", exit, report, stderr.String(), exitNoTurn)
			}
			if wantRan := map[bool][]string{true: {"vet"}, false: nil}[test.isVetFirst]; !slices.Equal(ran, wantRan) {
				t.Errorf("ran %q, want %q: a check whose first read stalled runs nothing", ran, wantRan)
			}
			if strings.Contains(stderr.String(), "go vet: exit") || strings.Contains(stderr.String(), "was missing, skipped or unfinished") {
				t.Errorf("stderr = %q; want no failure said of go vet or of a named failure left unrun", stderr.String())
			}
			const want = "goblins gate test: go vet was not judged, since its source read did not finish within its time limit"
			for name, said := range map[string]string{"stdout": stdout.String(), "stderr": stderr.String()} {
				lines := strings.Split(strings.TrimSpace(said), "\n")
				if !strings.HasPrefix(lines[len(lines)-1], want) || !strings.Contains(lines[len(lines)-1], "context deadline exceeded") {
					t.Errorf("the last line of %s is %q, want it to start %q and name the read's error", name, lines[len(lines)-1], want)
				}
			}
		})
	}
}

// A command that itself failed is judged by its exit, whatever became of the
// source read once it ended (issue 1960).
func TestGateTestFailsACheckWhoseCommandFailedThoughItsEndReadRanOutItsLimit(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	t.Setenv("NO_MISTAKES_GATE", "")
	runtime := standIn()
	runtime.gateRun = func(command []string, _ string, _ []string, _, _ io.Writer) (int, error) {
		if command[1] == "vet" {
			return 1, nil
		}
		return 0, nil
	}
	runtime.gateReadSource = readStallingAt(2)

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	report, _ := lastReport(t)
	if exit != 1 || report.Status != "failed" || len(report.Checks) != 2 || report.Checks[0].Status != "failed" || report.Checks[1].Status != "not_run" {
		t.Fatalf("exit = %d, report = %+v; want exit 1, go vet failed and go test not run", exit, report)
	}
	if !strings.Contains(stderr.String(), "go vet: exit 1") || strings.Contains(stdout.String()+stderr.String(), "was not judged") {
		t.Errorf("stdout = %q, stderr = %q; want go vet's exit 1 said and nothing called not judged", stdout.String(), stderr.String())
	}
}

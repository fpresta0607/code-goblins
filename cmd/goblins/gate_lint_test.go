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

// runLint runs goblins gate lint with runtime and returns its exit code, its
// output and every command it ran.
func runLint(t *testing.T, runtime commandRuntime) (int, string, [][]string) {
	t.Helper()
	var commands [][]string
	runtime.gateRun = func(command []string, _ string, _ []string, _, _ io.Writer) (int, error) {
		commands = append(commands, command)
		return 0, nil
	}
	var stdout, stderr bytes.Buffer
	exit := runWithRuntime([]string{"gate", "lint"}, &stdout, &stderr, runtime)
	return exit, stdout.String() + stderr.String(), commands
}

// Lint takes the test step's passing go vet of the same packages on the
// same source instead of vetting again in a turn of its own, says which
// report it took, and leaves the store as it was (#3061).
func TestGateLintTakesTheTestStepsVetPassOfTheSameSource(t *testing.T) {
	// Arrange
	lintModule(t)
	_, reportPath := gateTestFirst(t)

	// Act
	exit, output, commands := runLint(t, standIn())

	// Assert
	if exit != 0 || len(commands) != 0 {
		t.Fatalf("exit = %d, ran %v; want 0 and nothing run; output=%s", exit, commands, output)
	}
	for _, want := range []string{"go vet example.com/m/a example.com/m/b passed on this same source", reportPath, "goblins gate lint: passed at level lint"} {
		if !strings.Contains(output, want) {
			t.Errorf("output %q lacks %q", output, want)
		}
	}
	if reports, err := filepath.Glob(filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "reports", "*", "*.json")); err != nil || len(reports) != 1 {
		t.Errorf("the store holds %v (%v); want only the test step's report", reports, err)
	}
}

// Lint vets again whenever the test step's pass does not show that the same
// vet passed on the same source with the same toolchain in the same worktree.
func TestGateLintVetsAgainWhenTheTestStepsPassDoesNotMatch(t *testing.T) {
	for _, test := range []struct {
		name  string
		spoil func(t *testing.T, dir string, report *verify.Report)
	}{
		{"the source changed since", func(t *testing.T, dir string, _ *verify.Report) {
			if err := os.WriteFile(filepath.Join(dir, "a", "a.go"), []byte("package a\n\nfunc A() int { return 3 }\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("git", "-C", dir, "commit", "-qam", "repair").CombinedOutput(); err != nil {
				t.Fatalf("git commit: %v\n%s", err, out)
			}
		}},
		{"its vet failed", func(_ *testing.T, _ string, report *verify.Report) { report.Checks[0].Status = "failed" }},
		{"it vetted other packages", func(_ *testing.T, _ string, report *verify.Report) {
			report.Checks[0].Command = []string{"go", "vet", "example.com/m/a"}
		}},
		{"its source was not read", func(_ *testing.T, _ string, report *verify.Report) { report.Checks[0].Source = verify.SourceReads{} }},
		{"another toolchain ran it", func(_ *testing.T, _ string, report *verify.Report) { report.Toolchain = "go1.0 windows/amd64" }},
		{"it ran in another worktree", func(t *testing.T, _ string, report *verify.Report) { report.Root = t.TempDir() }},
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
			exit, output, commands := runLint(t, standIn())

			// Assert
			want := []string{"go", "vet", "example.com/m/a", "example.com/m/b"}
			if exit != 0 || len(commands) != 1 || !slices.Equal(commands[0], want) || strings.Contains(output, "on this same source") {
				t.Fatalf("exit = %d, ran %v; want 0 after running %v itself; output=%s", exit, commands, want, output)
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
	exit, output, commands := runLint(t, runtime)

	// Assert
	if exit != 0 || len(commands) != 1 || !strings.Contains(output, "no test run's vet can be taken, so vet runs: the index is locked") {
		t.Fatalf("exit = %d, ran %v; want 0 after one vet and the reason it ran; output=%s", exit, commands, output)
	}
}

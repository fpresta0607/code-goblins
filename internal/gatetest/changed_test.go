package gatetest

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// baseTests is b's test file as the default branch has it: TestB with a
// comment, and TestKept, which no row edits.
const baseTests = "package b\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/a\"\n)\n\n// TestB checks b.\nfunc TestB(t *testing.T) { _ = a.A() }\n\nfunc TestKept(t *testing.T) {}\n"

// classifyingPolicy is a policy whose contract has c's tests read
// scripts/run.ps1 and that puts docs outside the Go checks, so any other file
// no package owns is unknown to it.
const classifyingPolicy = `{"version": 1, "contracts": [{"paths": ["scripts/run.ps1"], "packages": ["c"], "why": "its tests run the script"}], "outside": [{"paths": ["docs/**"], "why": "documentation no Go check reads"}]}`

// The changed level vets the packages that own a changed file or that a
// contract names for one and runs, by name and 3 times each, only the tests
// the change added or edited, each package's in a command of its own, and
// names every other vet and test it leaves to CI: the vet of a package that
// only imports a changed one, and the vet of every package when the change
// requires the full level.
func TestReadAtTheChangedLevelRunsOnlyTheTestsTheChangeAddedOrEdited(t *testing.T) {
	for _, row := range []struct {
		name     string
		policy   string
		files    map[string]string
		required Level
		vet      []string
		named    []string
		left     []string
	}{
		{
			name:     "an edited test and an added one",
			files:    map[string]string{"b/b_test.go": strings.Replace(baseTests, "_ = a.A() }", "_ = a.A() + 1 }", 1) + "\nfunc TestB2(t *testing.T) {}\n"},
			required: Affected,
			vet:      []string{"example.com/m/b"},
			named:    []string{"go test -json -count=3 -p 2 -timeout 45m -run ^(TestB|TestB2)$ example.com/m/b"},
			left:     []string{"the other tests of example.com/m/b (CI runs them before the merge)"},
		},
		{
			name:     "a new test file",
			files:    map[string]string{"a/a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n\nfunc TestMain(m *testing.M) { m.Run() }\n\nfunc Testable(t *testing.T) {}\n"},
			required: Affected,
			vet:      []string{"example.com/m/a"},
			named:    []string{"go test -json -count=3 -p 2 -timeout 45m -run ^(TestA)$ example.com/m/a"},
			left:     []string{"the other tests of example.com/m/a (CI runs them before the merge)", "tests of example.com/m/b (CI runs them before the merge)", "go vet of example.com/m/b (imports example.com/m/a)"},
		},
		{
			name:     "a comment and a helper alone",
			files:    map[string]string{"b/b_test.go": strings.Replace(baseTests, "// TestB checks b.", "// TestB checks b, as before.", 1) + "\nfunc helper() {}\n"},
			required: Affected,
			vet:      []string{"example.com/m/b"},
			left:     []string{"tests of example.com/m/b (CI runs them before the merge)"},
		},
		{
			name:     "a file a contract names",
			policy:   classifyingPolicy,
			files:    map[string]string{"scripts/run.ps1": "Write-Output run\n"},
			required: Affected,
			vet:      []string{"example.com/m/c"},
			left:     []string{"tests of example.com/m/c (CI runs them before the merge)"},
		},
		{
			name:     "go.mod",
			files:    map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n\n// changed\n"},
			required: Full,
			left:     []string{"tests of every package (CI runs them before the merge)", "go vet of every package (go.mod or go.sum changed)"},
		},
		{
			name:     "a file the policy does not account for",
			policy:   classifyingPolicy,
			files:    map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n", "tools/sign.ps1": "Write-Output sign\n"},
			required: Full,
			vet:      []string{"example.com/m/a"},
			left:     []string{"tests of every package (CI runs them before the merge)", "go vet of every package (tools/sign.ps1 is in no package and not listed as outside the Go checks)"},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			// Arrange
			dir := newModule(t)
			write(t, filepath.Join(dir, "b", "b_test.go"), baseTests)
			if row.policy != "" {
				write(t, filepath.Join(dir, filepath.FromSlash(PolicyPath)), row.policy)
			}
			git(t, dir, "add", ".")
			git(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "base tests")
			git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
			for name, content := range row.files {
				write(t, filepath.Join(dir, filepath.FromSlash(name)), content)
			}

			// Act
			plan, err := Read(context.Background(), execx.OSRunner{}, dir, Changed)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			var named []string
			for _, step := range plan.Named {
				named = append(named, strings.Join(step.Command, " "))
			}
			if plan.Level != Changed || plan.Required != row.required || len(plan.Tests) != 0 || len(plan.Alone) != 0 || !slices.Equal(named, row.named) {
				t.Errorf("plan at %s requiring %s tests %q, alone %q, named %q; want changed requiring %s, only %q", plan.Level, plan.Required, plan.Tests, plan.Alone, named, row.required, row.named)
			}
			if !slices.Equal(plan.Vet, row.vet) {
				t.Errorf("vet = %q; want %q", plan.Vet, row.vet)
			}
			for _, step := range plan.Named {
				if !strings.HasPrefix(step.Why, "added or edited, each run 3 times: ") {
					t.Errorf("named step %q says %q; want it to say each test runs 3 times", step.What, step.Why)
				}
			}
			if got := deferred(plan.Left); !slices.Equal(got, row.left) {
				t.Errorf("left = %q; want %q", got, row.left)
			}
		})
	}
}

package gatetest

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestFastPlanRunsRequiredGuardsWithoutRepeatingWholePackageTests(t *testing.T) {
	for _, test := range []struct {
		level      Level
		isSlow     bool
		wantGuards int
	}{
		{Fast, true, 1}, {Fast, false, 0}, {Affected, true, 0}, {Full, true, 0},
	} {
		// Arrange
		found := branch("a/a.go")
		slow := "[]"
		if test.isSlow {
			slow = `["a"]`
		}
		found.policy = `{"version":1,"slow_packages":` + slow + `,"guards":[{"package":"a","tests":["TestRequiredGuard"],"why":"required whole-tree contract"}]}`
		found.hasPolicy = true

		// Act
		plan := build(found, test.level)

		// Assert
		if len(plan.Guards) != test.wantGuards {
			t.Fatalf("level=%s slow=%t guards=%+v", test.level, test.isSlow, plan.Guards)
		}
		if len(plan.Guards) > 0 && !slices.Contains(plan.Guards[0].Command, "^(TestRequiredGuard)$") {
			t.Fatalf("guard runs a whole slow package: %q", plan.Guards[0].Command)
		}
	}
}

func TestPlansNameAnOffPlatformGuardAsDeferred(t *testing.T) {
	// Arrange
	targetPlatform := "windows"
	if runtime.GOOS == "windows" {
		targetPlatform = "linux"
	}
	found := branch("a/a.go")
	found.hasPolicy = true
	found.policy = `{"version":1,"guards":[{"package":"c","tests":["TestPlatformGuard"],"goos":"` + targetPlatform + `","why":"platform contract"}]}`

	// Act
	plan := build(found, Fast)
	pick := push(found, nil)

	// Assert
	for _, deferred := range [][]Deferred{plan.Left, pick.Left} {
		if !slices.ContainsFunc(deferred, func(left Deferred) bool {
			return strings.Contains(left.Why, "requires "+targetPlatform+"; this run is "+runtime.GOOS)
		}) {
			t.Fatalf("guard was not named as deferred: %+v", deferred)
		}
	}
	if len(plan.Guards) != 0 || slices.ContainsFunc(pick.Steps, func(step Step) bool { return slices.Contains(step.Command, "^(TestPlatformGuard)$") }) {
		t.Fatal("plan claims to execute an off-platform guard")
	}
}

// branch is what git and go say about a branch that changed the given files
// in a module with a leaf package a, a package b that imports it and a
// package c nothing imports.
func branch(changed ...string) findings {
	return findings{
		base:     "1111111111111111111111111111111111111111",
		commit:   "2222222222222222222222222222222222222222",
		root:     root,
		module:   "example.com/repo",
		changed:  changed,
		packages: []Package{pkg("a"), pkg("b", "example.com/repo/a"), pkg("c")},
	}
}

// With no level asked for, the plan runs the level the change requires; a
// level asked for runs instead, and the plan still says what is required.
func TestBuildRunsTheLevelTheChangeRequiresUnlessAnotherIsAskedFor(t *testing.T) {
	for name, test := range map[string]struct {
		asked Level
		level Level
		tests []string
	}{
		"nothing asked for": {"", Affected, []string{"example.com/repo/a", "example.com/repo/b"}},
		"fast":              {Fast, Fast, []string{"example.com/repo/a"}},
		"full":              {Full, Full, []string{"./..."}},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			plan := build(branch("a/a.go"), test.asked)

			// Assert
			if plan.Level != test.level || plan.Required != Affected || !slices.Equal(plan.Tests, test.tests) {
				t.Errorf("build = level %s, required %s, tests %q; want %s, affected, %q", plan.Level, plan.Required, plan.Tests, test.level, test.tests)
			}
		})
	}
}

// A changed module file reaches every package, so the change requires the
// full level, and the fast level asked for anyway vets everything, tests
// nothing and still says that full is required.
func TestBuildRequiresFullWhenAModuleFileChanged(t *testing.T) {
	// Act
	required := build(branch("go.sum"), "")
	fast := build(branch("go.sum"), Fast)

	// Assert
	everything := []string{"./..."}
	if required.Level != Full || required.Required != Full || required.Why != "go.mod or go.sum changed" || !slices.Equal(required.Tests, everything) {
		t.Errorf("build = level %s, required %s (%s), tests %q; want full for both, because go.mod or go.sum changed, testing ./...", required.Level, required.Required, required.Why, required.Tests)
	}
	wantLeft := []string{"tests of every package (go.mod or go.sum changed)"}
	if fast.Level != Fast || fast.Required != Full || len(fast.Tests) != 0 || !slices.Equal(fast.Vet, everything) || !slices.Equal(deferred(fast.Left), wantLeft) {
		t.Errorf("build at fast = level %s, required %s, vet %q, tests %q, left %q; want fast, full, ./... vetted, no tests, %q", fast.Level, fast.Required, fast.Vet, fast.Tests, deferred(fast.Left), wantLeft)
	}
}

// A policy the build cannot be sure it understands widens the run to every
// package and says why, rather than planning by a policy half read.
func TestBuildRequiresFullWhenThePolicyCannotBeRead(t *testing.T) {
	for name, policy := range map[string]string{
		"a later version": `{"version": 99, "slow_packages": ["a"]}`,
		"not JSON":        `slow_packages: [a]`,
		"an empty file":   ``,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			found := branch("a/a.go")
			found.policy, found.hasPolicy = policy, true

			// Act
			plan := build(found, "")

			// Assert
			if plan.Level != Full || plan.Required != Full || !strings.HasPrefix(plan.Why, "config/verify.json ") || !slices.Equal(plan.Tests, []string{"./..."}) {
				t.Errorf("build = level %s, required %s (%s), tests %q; want full for both, the reason naming config/verify.json, testing ./...", plan.Level, plan.Required, plan.Why, plan.Tests)
			}
			if want := "built-in defaults, as config/verify.json at 11111111 cannot be read"; plan.Policy != want {
				t.Errorf("plan.Policy = %q; want %q", plan.Policy, want)
			}
		})
	}
}

// A changed file a classifying policy does not account for makes the change
// require the full level, and the plan names the file: unknown means broader,
// never narrower.
func TestBuildRequiresFullWhenAChangedFileIsUnknownToThePolicy(t *testing.T) {
	for name, test := range map[string]struct {
		changed []string
		why     string
		unknown []string
	}{
		"one file": {
			changed: []string{"a/a.go", "tools/sign.ps1", "README.md"},
			why:     "tools/sign.ps1 is in no package and not listed as outside the Go checks",
			unknown: []string{"tools/sign.ps1"},
		},
		"several files": {
			changed: []string{"tools/sign.ps1", "tools/pack.ps1", "Makefile"},
			why:     "Makefile and 2 more files are in no package and not listed as outside the Go checks",
			unknown: []string{"Makefile", "tools/pack.ps1", "tools/sign.ps1"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			found := branch(test.changed...)
			found.policy, found.hasPolicy = `{"version": 1, "contracts": [], "outside": [{"paths": ["README.md"], "why": "documentation no Go check reads"}]}`, true

			// Act
			plan := build(found, "")

			// Assert
			if plan.Level != Full || plan.Required != Full || plan.Why != test.why || !slices.Equal(plan.Tests, []string{"./..."}) || !slices.Equal(plan.Unknown, test.unknown) {
				t.Errorf("build = level %s, required %s (%s), tests %q, unknown %q;\nwant full for both because %s, testing ./..., unknown %q", plan.Level, plan.Required, plan.Why, plan.Tests, plan.Unknown, test.why, test.unknown)
			}
		})
	}
}

// Under a classifying policy the plan selects the packages a contract names,
// tests them at the fast level too unless they are slow, as it does a changed
// package, and carries what is outside the Go checks with why. With nothing
// unknown the change requires the affected level.
func TestBuildSelectsByContractAndCarriesWhatIsOutside(t *testing.T) {
	// Arrange
	found := branch("install.ps1", "pack.ps1", "README.md")
	found.policy, found.hasPolicy = `{"version": 1, "slow_packages": ["b"], "contracts": [{"paths": ["install.ps1"], "packages": ["c"], "why": "its tests run the script"}, {"paths": ["pack.ps1"], "packages": ["b"], "why": "its tests run the packer"}], "outside": [{"paths": ["README.md"], "why": "documentation no Go check reads"}]}`, true

	// Act
	required := build(found, "")
	fast := build(found, Fast)

	// Assert
	both := []string{"example.com/repo/b", "example.com/repo/c"}
	if required.Level != Affected || required.Required != Affected || !slices.Equal(required.Tests, both) || len(required.Unknown) != 0 {
		t.Errorf("build = level %s, required %s, tests %q, unknown %q; want affected for both, testing %q, nothing unknown", required.Level, required.Required, required.Tests, required.Unknown, both)
	}
	if len(required.Outside) != 1 || required.Outside[0].String() != "README.md (documentation no Go check reads)" {
		t.Errorf("build outside = %v; want README.md with the policy's reason", required.Outside)
	}
	wantLeft := []string{"tests of example.com/repo/b (a slow package)"}
	if want := []string{"example.com/repo/c"}; !slices.Equal(fast.Tests, want) || !slices.Equal(fast.Vet, both) || !slices.Equal(deferred(fast.Left), wantLeft) {
		t.Errorf("build at fast = vet %q, tests %q, left %q; want %q vetted, %q tested, %q left", fast.Vet, fast.Tests, deferred(fast.Left), both, want, wantLeft)
	}
}

// A slow package is listed by its directory from the repository root, the
// root package as a dot.
func TestBuildFindsASlowPackageByItsDirectoryFromTheRoot(t *testing.T) {
	// Arrange
	found := branch("home.go", "cmd/goblins/main.go", "internal/tickets/read.go")
	found.packages = []Package{{ImportPath: "example.com/repo", Dir: root}, pkg("cmd/goblins"), pkg("internal/tickets")}
	found.policy, found.hasPolicy = `{"version": 1, "slow_packages": [".", "cmd/goblins"]}`, true

	// Act
	plan := build(found, Fast)

	// Assert
	wantLeft := []string{"tests of example.com/repo (a slow package)", "tests of example.com/repo/cmd/goblins (a slow package)"}
	if want := []string{"example.com/repo/internal/tickets"}; !slices.Equal(plan.Tests, want) || !slices.Equal(deferred(plan.Left), wantLeft) {
		t.Errorf("build at fast = tests %q, left %q; want %q and %q", plan.Tests, deferred(plan.Left), want, wantLeft)
	}
	if want := "config/verify.json version 1 at 11111111"; plan.Policy != want {
		t.Errorf("plan.Policy = %q; want %q", plan.Policy, want)
	}
}

func TestBuildLevelsKeepTheTransitiveClosure(t *testing.T) {
	all := []string{"example.com/repo/a", "example.com/repo/b", "example.com/repo/c"}
	for _, test := range []struct {
		name  string
		level Level
		vet   []string
		tests []string
		left  []string
	}{
		{
			name:  "fast",
			level: Fast,
			vet:   all,
			tests: []string{"example.com/repo/a"},
			left: []string{
				"tests of example.com/repo/b (imports example.com/repo/a)",
				"tests of example.com/repo/c (imports example.com/repo/b)",
			},
		},
		{name: "affected", level: Affected, vet: all, tests: all},
		{name: "full", level: Full, vet: []string{"./..."}, tests: []string{"./..."}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			found := branch("a/a.go")
			found.packages = []Package{pkg("a"), pkg("b", "example.com/repo/a"), pkg("c", "example.com/repo/b")}
			found.policy, found.hasPolicy = `{"version": 1, "slow_packages": ["b"]}`, true

			// Act
			plan := build(found, test.level)

			// Assert
			wantChoices := []Choice{
				{ImportPath: "example.com/repo/a"},
				{ImportPath: "example.com/repo/b", Imports: "example.com/repo/a"},
				{ImportPath: "example.com/repo/c", Imports: "example.com/repo/b"},
			}
			if plan.Level != test.level || plan.Required != Affected || !slices.Equal(plan.Choices, wantChoices) ||
				!slices.Equal(plan.Vet, test.vet) || !slices.Equal(plan.Tests, test.tests) || !slices.Equal(deferred(plan.Left), test.left) {
				t.Errorf("build = level %s, required %s, choices %v, vet %q, tests %q, left %q; want %s, affected, %v, %q, %q, %q",
					plan.Level, plan.Required, plan.Choices, plan.Vet, plan.Tests, deferred(plan.Left), test.level, wantChoices, test.vet, test.tests, test.left)
			}
		})
	}
}

// The packages the policy runs alone leave the plan's tests for a run of
// their own, at the level that tests them and at the full one, where ./...
// becomes every other package by name so none is tested twice.
func TestBuildRunsThePolicysAlonePackagesApart(t *testing.T) {
	for _, test := range []struct {
		name   string
		policy string
		level  Level
		tests  []string
		alone  []string
	}{
		{name: "affected", policy: `{"version": 1, "alone_packages": ["b"]}`, level: Affected, tests: []string{"example.com/repo/a", "example.com/repo/c"}, alone: []string{"example.com/repo/b"}},
		{name: "full", policy: `{"version": 1, "alone_packages": ["b"]}`, level: Full, tests: []string{"example.com/repo/a", "example.com/repo/c"}, alone: []string{"example.com/repo/b"}},
		{name: "a policy with no alone packages", policy: `{"version": 1}`, level: Full, tests: []string{"./..."}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			found := branch("a/a.go")
			found.packages = []Package{pkg("a"), pkg("b", "example.com/repo/a"), pkg("c", "example.com/repo/b")}
			found.policy, found.hasPolicy = test.policy, true

			// Act
			plan := build(found, test.level)

			// Assert
			if !slices.Equal(plan.Tests, test.tests) || !slices.Equal(plan.Alone, test.alone) {
				t.Errorf("build = tests %q, alone %q; want %q and %q", plan.Tests, plan.Alone, test.tests, test.alone)
			}
		})
	}
}

// A changed Go file still in the checkout whose folder holds no package go
// list reported is tested by no package, so the change requires the full
// level and the plan names the file, whatever contract names it and under the
// built-in defaults too: on 2026-11-17 a gate's Test step passed such a change
// in 2 seconds with nothing tested (#2644). One the policy lists as outside,
// as a package that builds only on another platform, is outside.
func TestBuildRequiresFullForAChangedGoFileInNoListedPackage(t *testing.T) {
	changed := []string{"cmd/goblins/gate_task.go", "cmd/goblins/gate_task_test.go"}
	for name, test := range map[string]struct {
		policy  string
		level   Level
		unknown []string
		outside []string
	}{
		"under a contract that names every Go file": {
			policy:  `{"version": 1, "contracts": [{"paths": ["**/*.go"], "packages": ["c"], "why": "the guard scans every Go file"}]}`,
			level:   Full,
			unknown: changed,
		},
		"under the built-in defaults": {
			level:   Full,
			unknown: changed,
		},
		"listed as outside": {
			policy:  `{"version": 1, "outside": [{"paths": ["cmd/goblins/**"], "why": "it builds only on Linux"}]}`,
			level:   Affected,
			outside: []string{"cmd/goblins/gate_task.go, cmd/goblins/gate_task_test.go (it builds only on Linux)"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange: go list reported c alone, not the folder of the change.
			found := branch(changed...)
			found.root = t.TempDir()
			found.packages = []Package{{ImportPath: "example.com/repo/c", Dir: filepath.Join(found.root, "c")}}
			for _, file := range changed {
				write(t, filepath.Join(found.root, filepath.FromSlash(file)), "package goblins\n")
			}
			found.policy, found.hasPolicy = test.policy, test.policy != ""

			// Act
			plan := build(found, "")

			// Assert
			var outside []string
			for _, set := range plan.Outside {
				outside = append(outside, set.String())
			}
			if plan.Level != test.level || !slices.Equal(plan.Unknown, test.unknown) || !slices.Equal(outside, test.outside) {
				t.Fatalf("build = level %s (%s), unknown %q, outside %q; want level %s, unknown %q, outside %q", plan.Level, plan.Why, plan.Unknown, outside, test.level, test.unknown, test.outside)
			}
			if test.level == Full && (!slices.Equal(plan.Tests, []string{"./..."}) || !strings.HasPrefix(plan.Why, "cmd/goblins/gate_task.go and 1 more files are in no package")) {
				t.Errorf("build = tests %q because %q; want ./... because the plan names cmd/goblins/gate_task.go", plan.Tests, plan.Why)
			}
		})
	}
}

// A changed Go file under a listed package's testdata is in a folder go list
// does not report, and its package owns it, so under the built-in defaults
// the change tests that package at the affected level and names no file as
// in no package.
func TestBuildTestsThePackageOwningAChangedGoFileUnderItsTestdata(t *testing.T) {
	// Arrange
	found := branch("c/testdata/fixture.go")
	found.root = t.TempDir()
	found.packages = []Package{{ImportPath: "example.com/repo/c", Dir: filepath.Join(found.root, "c")}}
	write(t, filepath.Join(found.root, "c", "testdata", "fixture.go"), "package fixture\n")

	// Act
	plan := build(found, "")

	// Assert
	if plan.Level != Affected || len(plan.Unknown) != 0 || !slices.Equal(plan.Tests, []string{"example.com/repo/c"}) {
		t.Errorf("build = level %s (%s), unknown %q, tests %q; want affected, nothing unknown and example.com/repo/c tested", plan.Level, plan.Why, plan.Unknown, plan.Tests)
	}
}

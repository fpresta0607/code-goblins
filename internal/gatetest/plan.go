package gatetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// Plan is what the step runs for the branch checked out in a directory.
type Plan struct {
	// Root is the repository's top directory and Base where the branch left
	// the default branch.
	Root string
	Base string
	// Commit is the commit checked out, and Uncommitted how many files
	// differ from it, modified or untracked.
	Commit      string
	Uncommitted int
	// Module is the module's path and Toolchain the Go that builds it.
	Module    string
	Toolchain string
	// Policy says which policy the plan follows and where it was read.
	Policy string
	// Level is the level the plan runs, Required the level the change
	// requires before it merges, and Why the reason it requires that one.
	Level    Level
	Required Level
	Why      string
	// Changed are the files that differ from Base, as slash paths from Root,
	// and Choices the packages the change reaches, with why.
	Changed []string
	Choices []Choice
	// Everything says a module file changed, which reaches every package.
	Everything bool
	// Outside are the changed files the policy puts outside the Go checks, by
	// its reason, and Unknown the changed files it does not account for,
	// which make the change require the full level. Both are empty under a
	// policy that classifies nothing.
	Outside []Set
	Unknown []string
	// Vet and Tests are the packages Level vets and tests, as import paths
	// or ./... for every package, and Left is each test or vet run Level
	// leaves to a broader level, to CI or to another platform, with why.
	Vet, Tests []string
	Left       []Deferred
	// Alone are the packages Level tests that the policy runs after Tests,
	// in a turn of their own and one at a time, as import paths.
	Alone  []string
	Guards []Step
	// Named adds failed tests outside the repair's affected packages.
	Named    []Step
	Failures []FailedTest
}

// listFields are the fields of a package the plan reads. Asking go list for
// these alone spares it loading every package's dependencies, which took it
// 10 to 65 seconds for this repository on a loaded machine.
const listFields = "ImportPath,Dir,Imports,TestImports,XTestImports,EmbedPatterns,TestEmbedPatterns,XTestEmbedPatterns"

// StepTestArgs start the go tests goblins gate test runs of a plan's Tests and
// Guards. The step has no run limit of its own, so go test's ends a test
// that hangs.
var StepTestArgs = []string{"go", "test", "-json", "-count=1", "-p", "2", "-timeout", "45m"}

// Read works out the plan for the branch checked out in dir: the files that
// differ from where it left the default branch (origin/HEAD, else
// origin/main), committed, uncommitted or untracked, with a rename counted at
// both its paths, and the packages go list reports for the module, each with
// the embed patterns of its code, its tests and its external tests, so a
// deleted embedded file still names its package, and the module path go list
// -m reports, so a deleted package's importers are found by its import path.
// The root and every package directory are spelled with long names, as git
// and go list can spell one directory differently. The plan runs asked, or
// the level the change requires when asked is empty, as build decides it.
func Read(ctx context.Context, runner execx.Runner, dir string, asked Level) (Plan, error) {
	base, err := mergeBase(ctx, runner, dir)
	if err != nil {
		return Plan{}, err
	}
	return ReadSince(ctx, runner, dir, base, asked)
}

// ReadSince is Read for a checkout that knows its base: the plan for what
// differs between the commit base names and the commit checked out. A CI run
// of a pull request checks out the merge of the pull request into its base
// with no branch of the remote beside it, so its base is that merge's first
// parent, HEAD^1, and the plan is for exactly what merging it would change.
func ReadSince(ctx context.Context, runner execx.Runner, dir, base string, asked Level) (Plan, error) {
	commit, err := output(ctx, runner, dir, "git", "rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		return Plan{}, err
	}
	found, err := gather(ctx, runner, dir, strings.TrimSpace(commit))
	if err != nil {
		return Plan{}, err
	}
	if asked == Changed {
		if found.edited, err = editedTests(ctx, runner, found); err != nil {
			return Plan{}, err
		}
	}
	return build(found, asked), nil
}

// findings are what git and go say about the branch checked out in a
// directory.
type findings struct {
	// base is where the branch left the default branch, commit the commit
	// checked out and root the repository's top directory.
	base, commit, root string
	// changed are the files that differ from base, committed or not, and
	// uncommitted how many differ from commit.
	changed     []string
	uncommitted int
	packages    []Package
	module      string
	toolchain   string
	// policy is the policy file as base has it, when hasPolicy.
	policy    string
	hasPolicy bool
	// edited are the tests the change added or edited, by the import path of
	// their package, read only for the changed level (editedTests).
	edited map[string][]string
}

// Changes are the files the branch checked out in a directory changed, as a
// plan finds them, without the packages it lists: what a reader needs that
// asks only which files a change touches, for a few git reads.
type Changes struct {
	// Root is the repository's top directory and Commit the commit checked
	// out.
	Root, Commit string
	// Changed are the files that differ from where the branch left the
	// default branch, as slash paths from Root, and Uncommitted how many
	// differ from Commit.
	Changed     []string
	Uncommitted int
}

// ReadChanges finds the changed files Read plans from, from the same base,
// with git alone. A cold go list ./... on a loaded machine outran the plan's
// limit for a reader that needed only these (#2198).
func ReadChanges(ctx context.Context, runner execx.Runner, dir string) (Changes, error) {
	base, err := mergeBase(ctx, runner, dir)
	if err != nil {
		return Changes{}, err
	}
	return changesSince(ctx, runner, dir, base)
}

func changesSince(ctx context.Context, runner execx.Runner, dir, base string) (Changes, error) {
	// The top directory is reached from dir, as go list reaches the folders
	// of the packages, through any link on the way, so the two compare: the
	// top directory git names has every link resolved, and macOS's temporary
	// folder, /var, is a link to /private/var. The way up can hold spaces and
	// is empty at the top, so it is read as a line of its own.
	where, err := output(ctx, runner, dir, "git", "rev-parse", "--show-cdup", "HEAD")
	if err != nil {
		return Changes{}, err
	}
	up, commit, _ := strings.Cut(where, "\n")
	diff, err := output(ctx, runner, dir, "git", "diff", "--name-only", "-z", "--no-renames", base)
	if err != nil {
		return Changes{}, err
	}
	uncommitted, err := output(ctx, runner, dir, "git", "diff", "--name-only", "-z", "--no-renames", "HEAD")
	if err != nil {
		return Changes{}, err
	}
	untracked, err := output(ctx, runner, dir, "git", "ls-files", "--others", "--exclude-standard", "--full-name", "-z")
	if err != nil {
		return Changes{}, err
	}
	return Changes{
		Root:        fsx.LongPath(filepath.Join(dir, filepath.FromSlash(up))),
		Commit:      strings.TrimSpace(commit),
		Changed:     slashed(names(diff + "\x00" + untracked)),
		Uncommitted: len(names(uncommitted + "\x00" + untracked)),
	}, nil
}

func gather(ctx context.Context, runner execx.Runner, dir, base string) (findings, error) {
	changes, err := changesSince(ctx, runner, dir, base)
	if err != nil {
		return findings{}, err
	}
	listed, err := output(ctx, runner, dir, "go", "list", "-e", "-json="+listFields, "./...")
	if err != nil {
		return findings{}, err
	}
	packages, err := decodePackages(strings.NewReader(listed))
	if err != nil {
		return findings{}, err
	}
	module, err := output(ctx, runner, dir, "go", "list", "-m", "-f", "{{.Path}}")
	if err != nil {
		return findings{}, err
	}
	toolchain, err := output(ctx, runner, dir, "go", "env", "GOVERSION", "GOOS", "GOARCH")
	if err != nil {
		return findings{}, err
	}
	policy, hasPolicy, err := policyAt(ctx, runner, dir, base)
	if err != nil {
		return findings{}, err
	}
	found := findings{
		base:        base,
		commit:      changes.Commit,
		root:        changes.Root,
		changed:     changes.Changed,
		uncommitted: changes.Uncommitted,
		packages:    packages,
		module:      strings.TrimSpace(module),
		policy:      policy,
		hasPolicy:   hasPolicy,
	}
	if version := strings.Fields(toolchain); len(version) == 3 {
		found.toolchain = version[0] + " " + version[1] + "/" + version[2]
	}
	return found, nil
}

// build makes the plan from what was found. The change requires the affected
// level, or the full one when a module file changed, the policy cannot be
// read, or a changed file is one the policy does not account for: what the
// build cannot be sure of widens the run. The plan runs asked, or the required
// level when asked is empty. The policy is the default branch's, as the commit
// at base has it, so a branch cannot loosen the policy it is planned by.
func build(found findings, asked Level) Plan {
	plan := Plan{
		Root:        found.root,
		Base:        found.base,
		Changed:     slashed(found.changed),
		Commit:      found.commit,
		Uncommitted: found.uncommitted,
		Module:      found.module,
		Toolchain:   found.toolchain,
		Required:    Affected,
		Why:         "the default for a change",
	}
	policy, says, err := policyOf(found)
	plan.Policy = says
	slow := pathsIn(found.root, found.packages, policy.SlowPackages)
	if err != nil {
		plan.Required, plan.Why = Full, strings.TrimPrefix(err.Error(), "gatetest: ")
	}
	reach := Classify(found.root, found.module, found.changed, found.packages, policy)
	plan.Choices, plan.Everything, plan.Outside, plan.Unknown = reach.Choices, reach.Everything, reach.Outside, reach.Unknown
	if len(plan.Unknown) > 0 {
		subject := plan.Unknown[0] + " is"
		if len(plan.Unknown) > 1 {
			subject = fmt.Sprintf("%s and %d more files are", plan.Unknown[0], len(plan.Unknown)-1)
		}
		plan.Required, plan.Why = Full, subject+" in no package and not listed as outside the Go checks"
	}
	if plan.Everything {
		plan.Required, plan.Why = Full, "go.mod or go.sum changed"
	}
	plan.Level = asked
	if asked == "" {
		plan.Level = plan.Required
	}
	alone := pathsIn(found.root, found.packages, policy.AlonePackages)
	if plan.Level == Changed {
		plan.Vet, plan.Named, plan.Left = changedScope(plan.Required, plan.Why, plan.Choices, plan.Everything, found.edited, alone)
	} else {
		plan.Vet, plan.Tests, plan.Left = scope(plan.Level, plan.Choices, plan.Everything, slow)
	}
	plan.Tests, plan.Alone = apart(plan.Tests, found.packages, alone)
	for _, guard := range policy.Guards {
		if guard.GOOS != "" && guard.GOOS != runtime.GOOS {
			plan.Left = append(plan.Left, Deferred{Check: "guard tests of " + named(guard.Package), Why: "requires " + guard.GOOS + "; this run is " + runtime.GOOS})
			continue
		}
		guardPaths := pathsIn(found.root, found.packages, []string{guard.Package})
		for importPath := range guardPaths {
			if slices.Contains(plan.Tests, "./...") || slices.Contains(plan.Tests, importPath) || slices.Contains(plan.Alone, importPath) {
				continue
			}
			command := append(slices.Clone(StepTestArgs), importPath)
			if len(guard.Tests) > 0 {
				tests := make([]string, len(guard.Tests))
				for index, test := range guard.Tests {
					tests[index] = regexp.QuoteMeta(test)
				}
				command = append(slices.Clone(StepTestArgs), "-run", "^("+strings.Join(tests, "|")+")$", importPath)
			}
			plan.Guards = append(plan.Guards, Step{What: "guard tests of " + named(guard.Package), Why: guard.Why, Detail: guard.Tests, Command: command})
		}
	}
	return plan
}

// policyOf reads the policy as the commit at base has it, and says which
// policy that is. A base with no policy has the built-in defaults, and so
// has one whose policy cannot be read, with the error saying why.
func policyOf(found findings) (policy Policy, says string, err error) {
	if !found.hasPolicy {
		return Policy{}, fmt.Sprintf("built-in defaults, as %.8s has no %s", found.base, PolicyPath), nil
	}
	policy, err = ParsePolicy([]byte(found.policy))
	if err != nil {
		return Policy{}, fmt.Sprintf("built-in defaults, as %s at %.8s cannot be read", PolicyPath, found.base), err
	}
	return policy, fmt.Sprintf("%s version %d at %.8s", PolicyPath, policy.Version, found.base), nil
}

// slashed are files as slash paths.
func slashed(files []string) []string {
	paths := make([]string, len(files))
	for index, file := range files {
		paths[index] = filepath.ToSlash(file)
	}
	return paths
}

// names splits git's NUL-separated file names.
func names(list string) []string {
	var files []string
	for _, file := range strings.Split(list, "\x00") {
		if file != "" {
			files = append(files, file)
		}
	}
	return files
}

// policyAt reads the policy file as the commit at base has it, and reports
// whether that commit has one.
func policyAt(ctx context.Context, runner execx.Runner, dir, base string) (text string, found bool, err error) {
	return fileAt(ctx, runner, dir, base, PolicyPath)
}

// fileAt reads file, a slash path from the repository's root, as the commit
// at base has it, and reports whether that commit has one.
func fileAt(ctx context.Context, runner execx.Runner, dir, base, file string) (text string, found bool, err error) {
	listed, err := output(ctx, runner, dir, "git", "ls-tree", "--full-tree", "--name-only", base, "--", file)
	if err != nil || strings.TrimSpace(listed) == "" {
		return "", false, err
	}
	text, err = output(ctx, runner, dir, "git", "show", base+":"+file)
	return text, err == nil, err
}

// pathsIn are the import paths of the packages whose directory, from root,
// dirs lists, as the policy lists its slow and its alone packages.
func pathsIn(root string, packages []Package, dirs []string) map[string]bool {
	holder := root + string(filepath.Separator)
	paths := map[string]bool{}
	for _, p := range packages {
		dir, err := filepath.Rel(root, p.Dir)
		if err != nil {
			continue
		}
		dir = filepath.ToSlash(dir)
		if slices.ContainsFunc(dirs, func(listed string) bool { return fsx.EqualPath(holder+listed, holder+dir) }) {
			paths[p.ImportPath] = true
		}
	}
	return paths
}

// apart takes the alone packages out of tests, ./... standing for every
// package, and returns the others and those, each sorted.
func apart(tests []string, packages []Package, alone map[string]bool) (others, own []string) {
	if len(alone) == 0 || len(tests) == 0 {
		return tests, nil
	}
	if slices.Equal(tests, []string{"./..."}) {
		tests = nil
		for _, p := range packages {
			tests = append(tests, p.ImportPath)
		}
	}
	for _, test := range tests {
		if alone[test] {
			own = append(own, test)
		} else {
			others = append(others, test)
		}
	}
	slices.Sort(others)
	slices.Sort(own)
	return others, own
}

// mergeBase finds where the branch left the default branch.
func mergeBase(ctx context.Context, runner execx.Runner, dir string) (string, error) {
	for _, ref := range []string{"origin/HEAD", "origin/main"} {
		if base, err := output(ctx, runner, dir, "git", "merge-base", "HEAD", ref); err == nil {
			return strings.TrimSpace(base), nil
		}
	}
	return "", errors.New("gatetest: no merge base with origin/HEAD or origin/main, so what the branch changed is unknown")
}

// decodePackages reads the stream of objects go list -json writes.
func decodePackages(r io.Reader) ([]Package, error) {
	var packages []Package
	decoder := json.NewDecoder(r)
	for {
		var listed struct {
			ImportPath                         string
			Dir                                string
			Imports, TestImports, XTestImports []string
			EmbedPatterns, TestEmbedPatterns   []string
			XTestEmbedPatterns                 []string
		}
		if err := decoder.Decode(&listed); errors.Is(err, io.EOF) {
			return packages, nil
		} else if err != nil {
			return nil, fmt.Errorf("gatetest: read go list: %w", err)
		}
		testImports := append(listed.TestImports, listed.XTestImports...)
		embedPatterns := append(append(listed.EmbedPatterns, listed.TestEmbedPatterns...), listed.XTestEmbedPatterns...)
		packages = append(packages, Package{ImportPath: listed.ImportPath, Dir: fsx.LongPath(listed.Dir), Imports: listed.Imports, TestImports: testImports, EmbedPatterns: embedPatterns})
	}
}

// output runs one command in dir and returns its standard output, or an
// error carrying what it wrote to standard error.
func output(ctx context.Context, runner execx.Runner, dir, name string, args ...string) (string, error) {
	result, err := runner.Run(ctx, execx.Request{Dir: dir, Name: name, Args: args})
	if err != nil {
		return "", fmt.Errorf("gatetest: %s %s: %w", name, strings.Join(args, " "), err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("gatetest: %s %s exited %d: %s", name, strings.Join(args, " "), result.ExitCode, bytes.TrimSpace(result.Stderr))
	}
	return string(result.Stdout), nil
}

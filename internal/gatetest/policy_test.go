package gatetest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	gobuild "go/build"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// A policy names the slow packages, and a field a later build added is
// ignored, so the build a gate has installed keeps reading a policy that a
// newer one extended.
func TestParsePolicyReadsTheSlowPackagesAndIgnoresALaterBuildsField(t *testing.T) {
	// Act
	policy, err := ParsePolicy([]byte(`{"version": 1, "slow_packages": [".", "cmd/goblins"], "budgets": {"cmd/goblins": "30m"}}`))

	// Assert
	if err != nil || policy.Version != 1 || !slices.Equal(policy.SlowPackages, []string{".", "cmd/goblins"}) {
		t.Errorf("ParsePolicy = %+v, %v; want version 1 with . and cmd/goblins slow", policy, err)
	}
}

// A policy can say which packages' tests read a file the import graph cannot
// see, and which files no Go check reads, each with why. A policy that says
// neither, as every policy did before it could, classifies nothing.
func TestParsePolicyReadsContractsAndWhatIsOutsideTheGoChecks(t *testing.T) {
	// Act
	policy, err := ParsePolicy([]byte(`{"version": 1, "contracts": [{"paths": ["install.ps1", "install.cmd"], "packages": ["internal/installscript"], "why": "the install tests run these scripts"}], "outside": [{"paths": ["docs/**"], "why": "documentation no Go check reads"}]}`))
	bare, bareErr := ParsePolicy([]byte(`{"version": 1, "slow_packages": ["cmd/goblins"]}`))
	empty, emptyErr := ParsePolicy([]byte(`{"version": 1, "contracts": [], "outside": []}`))

	// Assert
	if err != nil || bareErr != nil || emptyErr != nil {
		t.Fatalf("ParsePolicy errors: %v, %v, %v; want none", err, bareErr, emptyErr)
	}
	wantContract := Contract{Paths: []string{"install.ps1", "install.cmd"}, Packages: []string{"internal/installscript"}, Why: "the install tests run these scripts"}
	if len(policy.Contracts) != 1 || !slices.Equal(policy.Contracts[0].Paths, wantContract.Paths) || !slices.Equal(policy.Contracts[0].Packages, wantContract.Packages) || policy.Contracts[0].Why != wantContract.Why {
		t.Errorf("contracts = %+v; want %+v", policy.Contracts, wantContract)
	}
	if len(policy.Outside) != 1 || !slices.Equal(policy.Outside[0].Paths, []string{"docs/**"}) || policy.Outside[0].Why != "documentation no Go check reads" {
		t.Errorf("outside = %+v; want docs/** as documentation no Go check reads", policy.Outside)
	}
	if !policy.Classifies() || bare.Classifies() || !empty.Classifies() {
		t.Errorf("Classifies = %v for a policy with contracts, %v for one without the fields, %v for one with them empty; want true, false, true", policy.Classifies(), bare.Classifies(), empty.Classifies())
	}
}

// A policy this build cannot be sure it understands is refused, so the caller
// widens the run rather than applying half of it.
func TestParsePolicyRefusesWhatItCannotBeSureItUnderstands(t *testing.T) {
	for name, text := range map[string]string{
		"not JSON":            `version: 1`,
		"no version":          `{"slow_packages": ["cmd/goblins"]}`,
		"a later version":     `{"version": 2, "slow_packages": ["cmd/goblins"]}`,
		"a mistyped field":    `{"version": 1, "slow_packages": "cmd/goblins"}`,
		"more than one value": `{"version": 1} {"version": 1}`,
	} {
		t.Run(name, func(t *testing.T) {
			if policy, err := ParsePolicy([]byte(text)); err == nil {
				t.Errorf("ParsePolicy(%s) = %+v with no error", text, policy)
			}
		})
	}
}

// A contract that names every Go file makes every Go change reach its
// packages, so each holds only files Windows, Linux and macOS build alike,
// and none asks runtime.GOOS which system it runs on: a package one system
// builds otherwise would start that system's job for every Go change in a
// pull request's own run.
func TestEveryPackageThatReadsEveryGoFileBuildsAlikeOnEverySystem(t *testing.T) {
	// Arrange
	root := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		t.Fatal(err)
	}
	policy, err := ParsePolicy(data)
	if err != nil {
		t.Fatal(err)
	}
	var systems []gobuild.Context
	for _, system := range []struct {
		name, arch string
		isCgo      bool
	}{{"windows", "amd64", false}, {"linux", "amd64", false}, {"darwin", "arm64", true}} {
		context := gobuild.Default
		context.GOOS, context.GOARCH, context.CgoEnabled = system.name, system.arch, system.isCgo
		systems = append(systems, context)
	}
	var packages []string
	for _, contract := range policy.Contracts {
		if slices.Contains(contract.Paths, "**/*.go") {
			packages = append(packages, contract.Packages...)
		}
	}
	if len(packages) == 0 {
		t.Fatalf("%s has no contract naming every Go file, so this test reads nothing", PolicyPath)
	}

	for _, dir := range packages {
		// Act
		folder := filepath.Join(root, filepath.FromSlash(dir))
		files, err := filepath.Glob(filepath.Join(folder, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s names %s for every Go file, which holds no Go file: %v", PolicyPath, dir, err)
		}
		for _, file := range files {
			name := filepath.Base(file)
			var built []bool
			for _, context := range systems {
				isBuilt, err := context.MatchFile(folder, name)
				if err != nil {
					t.Fatal(err)
				}
				built = append(built, isBuilt)
			}
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}

			// Assert
			if slices.Contains(built, !built[0]) {
				t.Errorf("%s/%s is built on Windows, Linux and macOS as %v, and %s, which reads every Go file, must build alike on each", dir, name, built, dir)
			}
			if bytes.Contains(source, []byte("runtime.GOOS")) {
				t.Errorf("%s/%s asks runtime.GOOS, and %s, which reads every Go file, must test alike on each system", dir, name, dir)
			}
		}
	}
}

// The repository's own policy holds only fields this build reads and names
// only packages that exist, so a mistyped field or a package that moved fails
// here and not as a slow package quietly tested at the fast level.
func TestTheRepositoryPolicyNamesOnlyFieldsAndPackagesThatExist(t *testing.T) {
	// Arrange
	root := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		t.Fatal(err)
	}

	// Act
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var strict Policy
	strictErr := decoder.Decode(&strict)
	policy, err := ParsePolicy(data)

	// Assert
	if strictErr != nil || err != nil {
		t.Fatalf("%s: strict read %v, ParsePolicy %v", PolicyPath, strictErr, err)
	}
	if len(policy.SlowPackages) == 0 {
		t.Fatalf("%s names no slow package; the fast level would run every changed package's tests", PolicyPath)
	}
	isPackage := func(dir, as string) {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(dir), "*.go"))
		if err != nil || len(found) == 0 {
			t.Errorf("%s lists %q %s, and that directory holds no Go file", PolicyPath, dir, as)
		}
		if strings.Contains(dir, `\`) || strings.HasPrefix(dir, "./") || strings.HasSuffix(dir, "/") {
			t.Errorf("%s lists %q %s; a package is its directory from the repository root with forward slashes, such as cmd/goblins, or . for the root", PolicyPath, dir, as)
		}
	}
	for _, dir := range policy.SlowPackages {
		isPackage(dir, "as a slow package")
	}
	for _, dir := range policy.AlonePackages {
		isPackage(dir, "as a package tested alone")
	}

	// A pattern that names no file this repository tracks is a contract or a
	// rule that has stopped meaning anything, and it says so here, not by
	// quietly selecting nothing.
	tracked := trackedFiles(t, root)
	namesAFile := func(pattern, in string) {
		t.Helper()
		for _, segment := range strings.Split(pattern, "/") {
			if _, err := path.Match(segment, ""); err != nil || segment == "" {
				t.Errorf("%s has the pattern %q %s, which is not a path pattern", PolicyPath, pattern, in)
				return
			}
		}
		if !slices.ContainsFunc(tracked, func(file string) bool { return matches(pattern, file, fsx.FoldsCase(root)) }) {
			t.Errorf("%s has the pattern %q %s, and it names no file this repository tracks", PolicyPath, pattern, in)
		}
	}
	if !policy.Classifies() {
		t.Fatalf("%s names no contract and nothing outside the Go checks, so a file no package owns selects nothing and nothing is ever unknown", PolicyPath)
	}
	for _, contract := range policy.Contracts {
		if contract.Why == "" || len(contract.Paths) == 0 || len(contract.Packages) == 0 {
			t.Errorf("%s has the contract %+v; a contract names its files, its packages and why", PolicyPath, contract)
		}
		for _, dir := range contract.Packages {
			isPackage(dir, "in the contract \""+contract.Why+"\"")
		}
		for _, pattern := range contract.Paths {
			namesAFile(pattern, "in the contract \""+contract.Why+"\"")
		}
	}
	for _, rule := range policy.Outside {
		if rule.Why == "" || len(rule.Paths) == 0 {
			t.Errorf("%s has the rule %+v; what is outside the Go checks names its files and why", PolicyPath, rule)
		}
		for _, pattern := range rule.Paths {
			namesAFile(pattern, "outside the Go checks (\""+rule.Why+"\")")
		}
	}

	// A guard that names a test no longer there runs nothing and passes, so
	// each named test is one its package declares today.
	if len(policy.Guards) == 0 {
		t.Fatalf("%s names no guard, so a push runs none of the tests that read the whole tree", PolicyPath)
	}
	for _, guard := range policy.Guards {
		if guard.Why == "" || guard.Package == "" {
			t.Errorf("%s has the guard %+v; a guard names its package and why", PolicyPath, guard)
		}
		isPackage(guard.Package, "as a guard")
		declared := map[string]bool{}
		sources, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(guard.Package), "*_test.go"))
		for _, source := range sources {
			text, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			for _, match := range testFunc.FindAllSubmatch(text, -1) {
				declared[string(match[1])] = true
			}
		}
		for _, test := range guard.Tests {
			if !declared[test] {
				t.Errorf("%s names the guard test %s of %s, and no test file of that package declares it", PolicyPath, test, guard.Package)
			}
		}
	}
}

// A policy names the tests that read the whole tree, each with its package
// and why, and a guard with no test named means every test of its package.
func TestParsePolicyReadsTheGuards(t *testing.T) {
	// Act
	policy, err := ParsePolicy([]byte(`{"version": 1, "guards": [{"package": ".", "why": "its tests read every link"}, {"package": "cmd/goblins", "tests": ["TestEveryCommand"], "why": "it reads every command"}]}`))

	// Assert
	if err != nil || len(policy.Guards) != 2 {
		t.Fatalf("ParsePolicy = %+v, %v; want two guards", policy, err)
	}
	if root, named := policy.Guards[0], policy.Guards[1]; root.Package != "." || len(root.Tests) != 0 || root.Why != "its tests read every link" || named.Package != "cmd/goblins" || !slices.Equal(named.Tests, []string{"TestEveryCommand"}) || named.Why != "it reads every command" {
		t.Errorf("guards = %+v; want the root package whole and cmd/goblins's TestEveryCommand, each with why", policy.Guards)
	}
}

// Every file this repository tracks is a package's own, under a contract or
// listed as outside the Go checks. So no change to a file that exists today
// is unknown, which would send its run to the full level, and the change that
// adds a new kind of file says in the policy what it reaches.
func TestTheRepositoryPolicyAccountsForEveryTrackedFile(t *testing.T) {
	// Arrange
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	root = fsx.LongPath(root)
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		t.Fatal(err)
	}
	policy, err := ParsePolicy(data)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	listed, err := output(ctx, windowsGraph{}, root, "go", "list", "-e", "-json="+listFields, "./...")
	if err != nil {
		t.Fatal(err)
	}
	packages, err := decodePackages(strings.NewReader(listed))
	if err != nil {
		t.Fatal(err)
	}
	module, err := output(ctx, execx.OSRunner{}, root, "go", "list", "-m", "-f", "{{.Path}}")
	if err != nil {
		t.Fatal(err)
	}
	tracked := slices.DeleteFunc(trackedFiles(t, root), func(file string) bool { return file == "go.mod" || file == "go.sum" })

	// Act
	reach := Classify(root, strings.TrimSpace(module), tracked, packages, policy)

	// Assert
	if !policy.Classifies() || len(tracked) < 100 || len(packages) < 10 {
		t.Fatalf("the check read a policy that classifies: %v, %d tracked files and %d packages; it proves nothing unless the policy classifies and the repository was read", policy.Classifies(), len(tracked), len(packages))
	}
	if reach.Everything || len(reach.Unknown) != 0 {
		t.Errorf("%s accounts for all but %d of the %d files this repository tracks, and a change to one of these would require the full level: %q. Name each in that file: under contracts, with the packages whose tests read it, or under outside, with why no Go check reads it", PolicyPath, len(reach.Unknown), len(tracked), reach.Unknown)
	}
}

// A change to a file a package's tests read selects that package, so a file
// a test reads is never put outside the Go checks, where a change to it alone
// would test nothing and a break in it would pass. A test names the file as a
// path from its package's directory, as "README.md" in the root package or
// filepath.Join("..", "..", "README.md") in cmd/goblins.
func TestTheRepositoryPolicySelectsEveryPackageWhoseTestsReadAChangedFile(t *testing.T) {
	// Arrange
	repo, err := readRepository()
	if err != nil {
		t.Fatal(err)
	}
	policy, err := ParsePolicy([]byte(repo.policy))
	if err != nil {
		t.Fatal(err)
	}

	// Act
	reads, err := testReads(repo.root, repo.tracked)
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	if len(reads) < 50 {
		t.Fatalf("the check found %d files the repository's tests read; it proves nothing unless it sees the tests' reads", len(reads))
	}
	importPaths := make(map[string]string, len(repo.packages))
	for _, p := range repo.packages {
		if dir, err := filepath.Rel(repo.root, p.Dir); err == nil {
			importPaths[filepath.ToSlash(dir)] = p.ImportPath
		}
	}
	for _, file := range slices.Sorted(maps.Keys(reads)) {
		reach := Classify(repo.root, repo.module, []string{file}, repo.packages, policy)
		if reach.Everything {
			continue
		}
		for _, reader := range reads[file] {
			if !slices.ContainsFunc(reach.Choices, func(choice Choice) bool { return choice.ImportPath == importPaths[reader.dir] }) {
				t.Errorf("%s reads %s, and %s does not select %s when it changes; name it under contracts with that package", reader.at, file, PolicyPath, reader.dir)
			}
		}
	}
}

// The scan finds a file a test names from its package's directory, alone or
// joined from literal parts, and not a name that only matches a tracked file
// from somewhere else, as a fixture written under a temporary directory does.
func TestTestReadsFindsTheFilesATestNamesFromItsPackage(t *testing.T) {
	// Arrange
	root := t.TempDir()
	for name, text := range map[string]string{
		"README.md":                   "# Repo\n",
		"docs/guide.md":               "a guide\n",
		"root_test.go":                "package root\n\nvar guides = []string{\"README.md\", `docs\\guide.md`}\n",
		"cmd/tool/readme_test.go":     "package main\n\nimport \"path/filepath\"\n\nvar readme = filepath.Join(\"..\", \"..\", \"README.md\")\n",
		"cmd/tool/fixture_test.go":    "package main\n\nimport \"path/filepath\"\n\nfunc fixture(dir string) string { return filepath.Join(dir, \"README.md\") }\n\nvar name = \"README.md\"\n",
		"cmd/tool/testdata/x_test.go": "package x\n\nvar readme = \"../../../README.md\"\n",
	} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tracked := []string{"README.md", "docs/guide.md", "root_test.go", "cmd/tool/readme_test.go", "cmd/tool/fixture_test.go", "cmd/tool/testdata/x_test.go"}

	// Act
	reads, err := testReads(root, tracked)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	readers := map[string][]string{}
	for file, found := range reads {
		for _, reader := range found {
			readers[file] = append(readers[file], reader.dir)
		}
		slices.Sort(readers[file])
	}
	want := map[string][]string{"README.md": {".", "cmd/tool"}, "docs/guide.md": {"."}}
	if !maps.EqualFunc(readers, want, slices.Equal) {
		t.Errorf("testReads found %v; want README.md read from the root and cmd/tool, and docs/guide.md from the root", readers)
	}
}

// testRead is a test that names a tracked file: the directory of its package,
// from the repository root, and where in the test.
type testRead struct {
	dir string
	at  string
}

// testReads finds the tracked files the tracked tests under root name, by
// file: each string literal, and each filepath.Join or path.Join of literals
// alone, taken as a path from the test's directory. A test under a testdata
// directory is a fixture, not a test.
func testReads(root string, tracked []string) (map[string][]testRead, error) {
	byName := make(map[string]string, len(tracked))
	for _, file := range tracked {
		byName[strings.ToLower(file)] = file
	}
	reads := map[string][]testRead{}
	for _, source := range tracked {
		dir := path.Dir(source)
		if !strings.HasSuffix(source, "_test.go") || slices.Contains(strings.Split(dir, "/"), "testdata") {
			continue
		}
		files := token.NewFileSet()
		parsed, err := parser.ParseFile(files, filepath.Join(root, filepath.FromSlash(source)), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		name := func(at token.Pos, parts ...string) {
			resolved := path.Join(append([]string{dir}, parts...)...)
			file, found := byName[strings.ToLower(resolved)]
			if !found || file == source || seen[file] {
				return
			}
			seen[file] = true
			position := files.Position(at)
			reads[file] = append(reads[file], testRead{dir: dir, at: fmt.Sprintf("%s:%d", source, position.Line)})
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BasicLit:
				if text, isText := literalText(node); isText {
					name(node.Pos(), text)
				}
			case *ast.CallExpr:
				selector, isSelector := node.Fun.(*ast.SelectorExpr)
				if !isSelector || selector.Sel.Name != "Join" {
					return true
				}
				if pkg, isIdent := selector.X.(*ast.Ident); !isIdent || pkg.Name != "filepath" && pkg.Name != "path" {
					return true
				}
				var parts []string
				for _, arg := range node.Args {
					literal, isLiteral := arg.(*ast.BasicLit)
					text, isText := literalText(literal)
					if !isLiteral || !isText {
						return true
					}
					parts = append(parts, text)
				}
				name(node.Pos(), parts...)
			}
			return true
		})
	}
	return reads, nil
}

// literalText is the text of a string literal, with backslashes as slashes,
// as a Windows path names its folders.
func literalText(literal *ast.BasicLit) (string, bool) {
	if literal == nil || literal.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(literal.Value)
	if err != nil || text == "" {
		return "", false
	}
	return strings.ReplaceAll(text, `\`, "/"), true
}

// trackedFiles lists the files the repository at root tracks, as slash paths
// from it.
func trackedFiles(t *testing.T, root string) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

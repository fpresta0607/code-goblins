// Package gatetest chooses what a no-mistakes gate's local test step runs in
// this repository: the Go packages a branch changed, the packages that import
// them directly or transitively, and the packages the repository's policy
// names for a changed file their tests read. CI still runs every package;
// this bounds the local step so that it fits the gate on a loaded machine.
// From the same reach it picks what a goblin runs before it pushes (Push):
// the checks CI would fail the change on, as far as this machine carries them.
package gatetest

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// Package is what go list reports about one package. Imports holds the
// packages its code imports, TestImports those its tests import, and
// EmbedPatterns the //go:embed patterns its code and tests use, relative to
// Dir.
type Package struct {
	ImportPath    string
	Dir           string
	Imports       []string
	TestImports   []string
	EmbedPatterns []string
}

// Choice is one package the step tests and why. Imports names the selected
// package it imports directly, the first step on a shortest path to a changed
// one. Reads names a changed file its tests read under a contract of the
// policy, More how many further such files changed, and Why the contract's
// reason. All are empty when the package changed itself.
type Choice struct {
	ImportPath string
	Imports    string
	Reads      string
	More       int
	Why        string
}

// Reason says why the package is tested: it changed, it imports a changed
// package, or its tests read a changed file, given with the contract's
// reason.
func (c Choice) Reason() string {
	switch {
	case c.Imports != "":
		return "imports " + c.Imports
	case c.Reads != "":
		return c.Why + ": " + andMore([]string{c.Reads}, c.More)
	}
	return "changed"
}

func (c Choice) String() string {
	return c.ImportPath + " (" + c.Reason() + ")"
}

// andMore names the files, and counts those left out.
func andMore(files []string, more int) string {
	named := strings.Join(files, ", ")
	if more == 0 {
		return named
	}
	return fmt.Sprintf("%s and %d more", named, more)
}

// buildInputs are the extensions of the files go builds a package from.
var buildInputs = []string{".go", ".s", ".c", ".h", ".syso"}

// Select returns the packages a change to files, given relative to root, the
// directory of module, asks to test: every package that owns a changed file,
// then every package whose code imports one whose code may have changed,
// directly or transitively, and every package whose tests import one of
// those. A change to a package's _test.go files alone alters no other
// package's build, so it reaches no importer, and neither does a package only
// its tests reach. A package owns a build input directly in its directory (.go, .s, .c,
// .h or .syso), a file under its testdata directory, and a file one of its
// embed patterns covers, present or deleted. A file no package owns this way,
// such as README.md or a doc nothing embeds, chooses nothing. A changed build
// input that is gone from a directory with no package names a deleted or
// moved package, the module path joined with that directory: it is not
// tested, but every package that still imports it directly or transitively
// is. One still in the checkout there chooses nothing. Reasons name the first
// immediate import on a shortest path, with changed seeds before deleted seeds
// and subsequent frontiers sorted. The changed packages come first, each group
// in import-path order. everything reports that go.mod or go.sum
// changed, which can change what every package builds against, so no package
// list bounds it.
func Select(root, module string, files []string, packages []Package) (choices []Choice, everything bool) {
	owned := ownership(root, module, files, packages)
	if owned.everything {
		return nil, true
	}
	return owned.choices(packages, nil), false
}

// Reach is what a change reaches under a policy that classifies files: the
// packages to test, each with why, the changed files the policy puts outside
// the Go checks, by its reason, and the changed files nothing accounts for.
type Reach struct {
	Choices    []Choice
	Everything bool
	Outside    []Set
	Unknown    []string
}

// Set is the changed files one rule of the policy puts outside the Go checks.
type Set struct {
	Why   string
	Files []string
}

func (s Set) String() string {
	if len(s.Files) <= 2 {
		return andMore(s.Files, 0) + " (" + s.Why + ")"
	}
	return andMore(s.Files[:2], len(s.Files)-2) + " (" + s.Why + ")"
}

// Classify returns what a change to files reaches under policy. A file a
// package owns, as Select judges it, is that package's whatever the policy
// says of its folder. A file one of the policy's contracts names also selects
// the contract's packages, each listed with the contract's reason and the
// file, unless the package changed itself; a contract selects its packages
// alone, not their importers. Of the remaining files, one the policy lists as
// outside the Go checks is reported under that rule's reason, and one nothing
// accounts for is unknown. A build input still in the checkout in a directory
// with no listed package is among the remaining files whatever contract names
// it, since no package's tests run it: a listing that misses its package
// never reads as a change with nothing to test (#2644). A policy that
// classifies nothing leaves the selection as Select makes it, with nothing
// outside, and only such build inputs unknown.
func Classify(root, module string, files []string, packages []Package, policy Policy) Reach {
	owned := ownership(root, module, files, packages)
	if owned.everything {
		return Reach{Everything: true}
	}
	if !policy.Classifies() {
		reach := Reach{Choices: owned.choices(packages, nil)}
		for _, name := range files {
			if owned.unlisted[name] && !owned.files[name] {
				reach.Unknown = append(reach.Unknown, filepath.ToSlash(name))
			}
		}
		slices.Sort(reach.Unknown)
		return reach
	}
	holder := root + string(filepath.Separator)
	byDir := make(map[string]string, len(packages))
	for _, p := range packages {
		if dir, err := filepath.Rel(root, p.Dir); err == nil {
			byDir[fsx.PathKey(holder+filepath.ToSlash(dir))] = p.ImportPath
		}
	}
	isFolded := fsx.FoldsCase(root)
	var reach Reach
	read := map[string]*Choice{}
	outside := make([]Set, len(policy.Outside))
	for _, name := range files {
		file := filepath.ToSlash(name)
		contracted := false
		for _, contract := range policy.Contracts {
			if !slices.ContainsFunc(contract.Paths, func(pattern string) bool { return matches(pattern, file, isFolded) }) {
				continue
			}
			contracted = true
			for _, dir := range contract.Packages {
				importPath, found := byDir[fsx.PathKey(holder+dir)]
				if !found {
					continue
				}
				if choice := read[importPath]; choice != nil {
					choice.More++
				} else {
					read[importPath] = &Choice{ImportPath: importPath, Reads: file, Why: contract.Why}
				}
			}
		}
		if owned.files[name] || contracted && !owned.unlisted[name] {
			continue
		}
		rule := slices.IndexFunc(policy.Outside, func(rule Outside) bool {
			return slices.ContainsFunc(rule.Paths, func(pattern string) bool { return matches(pattern, file, isFolded) })
		})
		if rule < 0 {
			reach.Unknown = append(reach.Unknown, file)
			continue
		}
		outside[rule].Why = policy.Outside[rule].Why
		outside[rule].Files = append(outside[rule].Files, file)
	}
	for _, set := range outside {
		if len(set.Files) > 0 {
			reach.Outside = append(reach.Outside, set)
		}
	}
	slices.Sort(reach.Unknown)
	var readers []Choice
	for _, choice := range read {
		readers = append(readers, *choice)
	}
	reach.Choices = owned.choices(packages, readers)
	return reach
}

// owned is what the module's packages make of a change.
type owned struct {
	// changed are the packages that own a changed file and gone the packages
	// a changed build input names that are no longer there, by import path.
	changed, gone map[string]bool
	// built are the changed packages that own a changed file other than a
	// _test.go file, so their code may have changed: an embedded file or one
	// under testdata counts, since an embed pattern of their code may cover it.
	built map[string]bool
	// files are the changed files a package owns or a gone package owned.
	files map[string]bool
	// unlisted are the changed build inputs still in the checkout in a
	// directory with no listed package, which no package's tests run.
	unlisted map[string]bool
	// everything says go.mod or go.sum changed.
	everything bool
}

func ownership(root, module string, files []string, packages []Package) owned {
	isFolded := fsx.FoldsCase(root)
	dirs := make(map[string]bool, len(packages))
	for _, p := range packages {
		dirs[caseKey(filepath.ToSlash(filepath.Clean(p.Dir)), isFolded)] = true
	}
	found := owned{changed: map[string]bool{}, gone: map[string]bool{}, built: map[string]bool{}, files: map[string]bool{}, unlisted: map[string]bool{}}
	for _, name := range files {
		file := caseKey(filepath.ToSlash(name), isFolded)
		if file == "go.mod" || file == "go.sum" {
			return owned{everything: true}
		}
		full := caseKey(filepath.ToSlash(filepath.Join(root, file)), isFolded)
		if slices.Contains(buildInputs, path.Ext(file)) && !dirs[path.Dir(full)] {
			if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
				found.unlisted[name] = true
			} else {
				found.gone[path.Join(module, path.Dir(filepath.ToSlash(name)))] = true
				found.files[name] = true
			}
		}
		for _, p := range packages {
			if rel, inside := strings.CutPrefix(full, caseKey(filepath.ToSlash(filepath.Clean(p.Dir)), isFolded)+"/"); inside && owns(rel, p.EmbedPatterns, isFolded) {
				found.changed[p.ImportPath] = true
				if !strings.HasSuffix(rel, "_test.go") {
					found.built[p.ImportPath] = true
				}
				found.files[name] = true
			}
		}
	}
	return found
}

// choices lists the packages to test: those that changed, then readers, the
// packages a contract selects, then the packages whose code imports a built
// or a gone one directly or transitively, and those whose tests import one of
// these, each group in import-path order and each package once, under the
// first of those reasons that holds for it. A reader is not a starting point,
// since its code did not change, but one the walk reaches through its code's
// imports still leads on to its own importers. A package reached through its
// tests' imports leads nowhere, since its own build did not change.
func (o owned) choices(packages []Package, readers []Choice) []Choice {
	var choices []Choice
	changedPaths := make([]string, 0, len(o.changed))
	for path := range o.changed {
		changedPaths = append(changedPaths, path)
	}
	slices.Sort(changedPaths)
	for _, path := range changedPaths {
		choices = append(choices, Choice{ImportPath: path})
	}
	slices.SortFunc(readers, func(a, b Choice) int { return strings.Compare(a.ImportPath, b.ImportPath) })
	listed := map[string]bool{}
	for _, reader := range readers {
		if !o.changed[reader.ImportPath] {
			choices = append(choices, reader)
			listed[reader.ImportPath] = true
		}
	}
	gonePaths := make([]string, 0, len(o.gone))
	for path := range o.gone {
		gonePaths = append(gonePaths, path)
	}
	slices.Sort(gonePaths)
	selected := map[string]bool{}
	for _, importPath := range append(slices.Clip(changedPaths), gonePaths...) {
		selected[importPath] = true
	}
	// The walk starts at the built and the gone packages, whose build the
	// change may alter, and altered marks each package it has reached
	// through its code, whose build the change may alter in turn.
	var imported []string
	for _, importPath := range changedPaths {
		if o.built[importPath] {
			imported = append(imported, importPath)
		}
	}
	imported = append(imported, gonePaths...)
	altered := map[string]bool{}
	for _, importPath := range imported {
		altered[importPath] = true
	}

	reverseImports, reverseTestImports := map[string][]string{}, map[string][]string{}
	for _, p := range packages {
		for _, importedPath := range p.Imports {
			reverseImports[importedPath] = append(reverseImports[importedPath], p.ImportPath)
		}
		for _, importedPath := range p.TestImports {
			reverseTestImports[importedPath] = append(reverseTestImports[importedPath], p.ImportPath)
		}
	}
	var importers []Choice
	choose := func(importPath, importedPath string) {
		if selected[importPath] {
			return
		}
		selected[importPath] = true
		if !listed[importPath] {
			importers = append(importers, Choice{ImportPath: importPath, Imports: importedPath})
		}
	}
	for len(imported) > 0 {
		var next []string
		for _, importedPath := range imported {
			for _, importPath := range reverseImports[importedPath] {
				choose(importPath, importedPath)
				if !altered[importPath] {
					altered[importPath] = true
					next = append(next, importPath)
				}
			}
			for _, importPath := range reverseTestImports[importedPath] {
				choose(importPath, importedPath)
			}
		}
		slices.Sort(next)
		imported = next
	}
	slices.SortFunc(importers, func(a, b Choice) int { return strings.Compare(a.ImportPath, b.ImportPath) })
	return append(choices, importers...)
}

// owns reports whether a package owns the file at rel, a slash path relative
// to the package's directory, lower-case when isFolded, given the package's
// embed patterns, which match it as matches matches.
func owns(rel string, embedPatterns []string, isFolded bool) bool {
	if !strings.Contains(rel, "/") && slices.Contains(buildInputs, path.Ext(rel)) || strings.HasPrefix(rel, "testdata/") {
		return true
	}
	for _, pattern := range embedPatterns {
		pattern = caseKey(strings.TrimPrefix(pattern, "all:"), isFolded)
		for name := rel; name != "."; name = path.Dir(name) {
			if matched, _ := path.Match(pattern, name); matched {
				return true
			}
		}
	}
	return false
}

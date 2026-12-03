package gatetest

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// boardDir is the folder of the board, the repository's frontend, from its
// root. CI checks it in a job of its own.
const boardDir = "frontend"

var (
	// opensFixture matches a fixture page a browser spec opens, by its name.
	opensFixture = regexp.MustCompile(`fixtures/([\w-]+)\.html`)
	// importsFile matches a file a spec imports, by its path from the spec.
	importsFile = regexp.MustCompile(`from "(\.\.?/[\w./-]+)"`)
)

// boardChecks are the board's checks a change picks, and what of the board
// it leaves to CI: nothing of either unless a file under the board changed.
// A change picks the type check, the lint and the unit tests, which are
// quick, and the browser specs that cover it, in this order: a spec that
// changed, a spec that opens a fixture page that changed, a spec that
// imports a changed file, and a spec that shares a word of its name with a
// changed source, as run-terminal.spec.ts does with RunCard.tsx. Most specs
// open the whole board, so what a spec imports does not say what it covers,
// and its name is what it has. The other specs are left to CI, whose merge
// train runs them all in five jobs at once where this machine has one
// browser and 4 GB to give them. A board that is not installed runs nothing:
// npm can exit 0 where it found no program to run.
func boardChecks(root string, changed []string) (steps []Step, left []Deferred) {
	if len(boardFiles(changed)) == 0 {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(root, boardDir, "node_modules")); err != nil {
		return nil, []Deferred{{
			Check: "the board's type check, lint, unit tests and browser specs",
			Why:   boardDir + "/node_modules is missing here, so run npm ci in " + boardDir + " and this again to check the board before you push",
		}}
	}
	why := "a file under " + boardDir + " changed"
	steps = []Step{
		{What: "the board's type check", Why: why, Dir: boardDir, Command: []string{"npm", "run", "typecheck"}},
		{What: "the board's lint", Why: why, Dir: boardDir, Command: []string{"npm", "run", "lint"}},
		{What: "the board's unit tests", Why: why, Dir: boardDir, Command: []string{"npm", "test"}},
	}

	specs, others, _, err := BrowserSpecs(root, changed)
	if err != nil {
		left = append(left, Deferred{Check: "the board's browser specs", Why: "they could not be read: " + err.Error()})
	}
	if len(specs) > 0 {
		step := Step{
			What:    fmt.Sprintf("%d browser %s", len(specs), plural(len(specs), "spec", "specs")),
			Why:     "the change touched or names them",
			Detail:  specs,
			Dir:     boardDir,
			Command: []string{"npx", "playwright", "test", "--reporter=list,./tests/gate-cases.ts"},
			Browser: true,
		}
		for _, spec := range specs {
			file, _, _ := strings.Cut(spec, " ")
			step.Command = append(step.Command, file)
		}
		steps = append(steps, step)
	}
	if others > 0 {
		left = append(left, Deferred{
			Check: fmt.Sprintf("the %d other browser %s", others, plural(others, "spec", "specs")),
			Why:   "the change touched no file of theirs and names none of them",
		})
	}
	return steps, append(left, Deferred{
		Check: "the board's build, the test that goblins embeds it and the licence check",
		Why:   "CI's frontend job runs them",
	})
}

// boardFiles are the files of changed under the board, as paths from the
// board's folder.
func boardFiles(changed []string) []string {
	var files []string
	for _, file := range changed {
		if rest, under := strings.CutPrefix(filepath.ToSlash(file), boardDir+"/"); under {
			files = append(files, rest)
		}
	}
	return files
}

// BrowserSpecs are the board's browser specs under root that cover a change
// to changed, paths from root, by the rules boardChecks names, how many specs
// cover none of it, and the changed files of the board no spec covers, other
// than its unit tests, which no browser spec runs. Each spec is its path from
// the board's folder, such as tests/afk.spec.ts, then why in brackets, and
// each rule's specs come before the next rule's, so the specs surest to
// cover the change come first.
func BrowserSpecs(root string, changed []string) (specs []string, others int, uncovered []string, err error) {
	files := boardFiles(changed)
	if len(files) == 0 {
		return nil, 0, nil, nil
	}
	folder := filepath.Join(root, boardDir, "tests")
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, 0, nil, err
	}
	picked := make([][]string, 4)
	isCovered := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".spec.ts") {
			continue
		}
		source, err := fsx.ReadFile(filepath.Join(folder, name))
		if err != nil {
			return nil, 0, nil, err
		}
		spec := readSpec(name, string(source))
		rule, why := -1, ""
		for _, file := range files {
			fileRule, fileWhy := spec.covers(file)
			if fileRule < 0 {
				continue
			}
			isCovered[file] = true
			if rule < 0 || fileRule < rule {
				rule, why = fileRule, fileWhy
			}
		}
		if rule < 0 {
			others++
			continue
		}
		picked[rule] = append(picked[rule], "tests/"+name+" ("+why+")")
	}
	for _, file := range files {
		if !isCovered[file] && !(strings.HasPrefix(file, "src/") && strings.HasSuffix(file, ".test.ts")) {
			uncovered = append(uncovered, file)
		}
	}
	return slices.Concat(picked...), others, uncovered, nil
}

// browserSpec is what a browser spec says about the changes it covers: its
// file's name, the fixture pages it opens, by name, and the files it imports,
// as paths from the board's folder, without .ts where it imports them so.
type browserSpec struct {
	name    string
	opens   []string
	imports []string
}

// readSpec reads the browser spec name, whose text is source.
func readSpec(name, source string) browserSpec {
	spec := browserSpec{name: name}
	for _, match := range opensFixture.FindAllStringSubmatch(source, -1) {
		spec.opens = append(spec.opens, match[1])
	}
	for _, match := range importsFile.FindAllStringSubmatch(source, -1) {
		spec.imports = append(spec.imports, path.Join("tests", match[1]))
	}
	return spec
}

// covers says which rule has the spec cover a change to file, a path from
// the board's folder, and why in the pick's words: 0 when file is the spec, 1
// when it is a fixture page the spec opens, or a file of that page's name, 2
// when the spec imports it, 3 when it is a source beside the board's entry
// that shares a word of its name with the spec, and -1 when none holds.
func (spec browserSpec) covers(file string) (rule int, why string) {
	page := strings.TrimSuffix(path.Base(file), path.Ext(file))
	switch {
	case file == "tests/"+spec.name:
		return 0, "changed"
	case path.Dir(file) == "tests/fixtures" && slices.Contains(spec.opens, page):
		return 1, "opens the changed fixture " + page
	case slices.ContainsFunc(spec.imports, func(imported string) bool {
		return file == imported || path.Ext(imported) == "" && (file == imported+".ts" || file == imported+".tsx")
	}):
		return 2, "imports the changed " + file
	case path.Dir(file) == "src" && !strings.HasSuffix(file, ".test.ts") &&
		slices.ContainsFunc(words(path.Base(file)), func(word string) bool { return slices.Contains(words(spec.name), word) }):
		return 3, "named like the changed " + file
	}
	return -1, ""
}

// words are the words of a file's name, in lower case, without what kind of
// file it is: RunCard.tsx is run and card, and run-terminal.spec.ts is run
// and terminal. A word under three letters is left out: it is a letter of an
// abbreviation written in capitals, which names nothing by itself.
func words(name string) []string {
	name, _, _ = strings.Cut(name, ".")
	var found []string
	start := 0
	end := func(index int) {
		if index-start >= 3 {
			found = append(found, strings.ToLower(name[start:index]))
		}
	}
	for index, letter := range name {
		switch {
		case !unicode.IsLetter(letter) && !unicode.IsDigit(letter):
			end(index)
			start = index + 1
		case unicode.IsUpper(letter):
			end(index)
			start = index
		}
	}
	end(len(name))
	return found
}

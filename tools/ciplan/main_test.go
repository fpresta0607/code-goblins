package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/gatetest"
)

const table = `{"frontend":{"paths":["frontend/**"],"packages":["./internal/boardweb"]},"browser":{"paths":["frontend/**"]},"go":[{"shard":"conpty","packages":"./internal/conpty"},{"shard":"rest","except":"./internal/conpty"}]}`

// The workflow starts the go jobs unless the plan's go output is the empty
// list, written exactly [], the frontend and browser jobs when theirs is
// exactly true, and the Linux and macOS jobs unless theirs is exactly false:
// a plan that left the go jobs out and wrote null, or wrote nothing, would
// start them or fail the run. The Linux and macOS jobs test every package
// when the plan names none of theirs, and none when it names the empty list.
func TestThePlanWritesTheOutputsTheWorkflowReads(t *testing.T) {
	jobTable, err := parseTable(table)
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		jobs  gatetest.Jobs
		specs []string
		why   string
		want  string
	}{
		"every job":                             {gatetest.Jobs{Everything: true, Why: "a workflow changed", Frontend: true, Browser: true, Go: jobTable.Go, Linux: true, MacOS: true}, nil, "", `go=[{"shard":"conpty","packages":"./internal/conpty"},{"shard":"rest","except":"./internal/conpty"}]` + "\nfrontend=true\nbrowser=true\neverything=true\nbrowser_specs=\nlinux=true\nlinux_packages=\nmacos=true\nmacos_packages=\n"},
		"the board alone":                       {gatetest.Jobs{Why: "the change reaches 0 of the module's packages", Frontend: true, Browser: true, LinuxPackages: []string{}, MacOSPackages: []string{}}, nil, "no spec covers frontend/package.json", "go=[]\nfrontend=true\nbrowser=true\neverything=false\nbrowser_specs=\nlinux=false\nlinux_packages=[]\nmacos=false\nmacos_packages=[]\n"},
		"the board alone, with its specs named": {gatetest.Jobs{Why: "the change reaches 0 of the module's packages", Browser: true, LinuxPackages: []string{}, MacOSPackages: []string{}}, []string{"tests/afk.spec.ts (changed)", "tests/home.spec.ts (the critical path)"}, "", "go=[]\nfrontend=false\nbrowser=true\neverything=false\nbrowser_specs=tests/afk.spec.ts tests/home.spec.ts\nlinux=false\nlinux_packages=[]\nmacos=false\nmacos_packages=[]\n"},
		"one go job on Windows and Linux":       {gatetest.Jobs{Why: "the change reaches 2 of the module's packages", Go: []gatetest.Shard{{Shard: "rest", Packages: "./internal/fsx"}}, Linux: true, LinuxPackages: []string{"./internal/train"}, MacOSPackages: []string{}}, nil, "", `go=[{"shard":"rest","packages":"./internal/fsx"}]` + "\nfrontend=false\nbrowser=false\neverything=false\nbrowser_specs=\nlinux=true\nlinux_packages=[\"./internal/train\"]\nmacos=false\nmacos_packages=[]\n"},
		"Linux alone":                           {gatetest.Jobs{Why: "the change reaches 1 of the module's packages", Linux: true, LinuxPackages: []string{"./internal/train"}, MacOSPackages: []string{}}, nil, "", "go=[]\nfrontend=false\nbrowser=false\neverything=false\nbrowser_specs=\nlinux=true\nlinux_packages=[\"./internal/train\"]\nmacos=false\nmacos_packages=[]\n"},
		"every system, macOS testing none":      {gatetest.Jobs{Why: "the change reaches 1 of the module's packages", Go: jobTable.Go[:1], Linux: true, LinuxPackages: []string{"./internal/conpty"}, MacOS: true, MacOSPackages: []string{}}, nil, "", `go=[{"shard":"conpty","packages":"./internal/conpty"}]` + "\nfrontend=false\nbrowser=false\neverything=false\nbrowser_specs=\nlinux=true\nlinux_packages=[\"./internal/conpty\"]\nmacos=true\nmacos_packages=[]\n"},
		"nothing, as for a document":            {gatetest.Jobs{Why: "the change reaches 0 of the module's packages", LinuxPackages: []string{}, MacOSPackages: []string{}}, nil, "", "go=[]\nfrontend=false\nbrowser=false\neverything=false\nbrowser_specs=\nlinux=false\nlinux_packages=[]\nmacos=false\nmacos_packages=[]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			var outputs, reasons bytes.Buffer

			// Act
			err := write(test.jobs, test.specs, test.why, gatetest.Plan{Base: "1111111111111111"}, jobTable, &outputs, &reasons)

			// Assert
			if err != nil || outputs.String() != test.want {
				t.Errorf("the plan wrote %q (%v), want %q", outputs.String(), err, test.want)
			}
			for _, job := range []string{"go (conpty)", "go (rest)", "frontend", "browser", "linux", "macos"} {
				if !strings.Contains(reasons.String(), "ci plan: "+job+": ") {
					t.Errorf("the plan does not say whether %s runs:\n%s", job, &reasons)
				}
			}
			if !strings.Contains(reasons.String(), test.jobs.Why) || !strings.Contains(reasons.String(), test.why) {
				t.Errorf("the plan does not say why (%s, %s):\n%s", test.jobs.Why, test.why, &reasons)
			}
		})
	}
}

// A pull request's own run names the browser specs that cover its change,
// then the critical path, each once. It names none, so every spec runs, when
// the rules that pick the specs cannot answer for the change: the browser
// jobs read a file it changed outside the board, no spec covers a file it
// changed in the board, or more specs cover it than one browser job's share.
func TestThePlanNamesTheSpecsThatCoverTheChangeAndTheCriticalPath(t *testing.T) {
	critical := []string{"tests/home.spec.ts", "tests/first-paint.spec.ts"}
	var oneShare []string
	for index := range maxNamedSpecs - len(critical) {
		oneShare = append(oneShare, fmt.Sprintf("tests/shared-%d.spec.ts", index))
	}
	slices.Sort(oneShare)
	for name, test := range map[string]struct {
		specs   int
		changed []string
		want    []string
	}{
		"a changed spec":                             {changed: []string{"frontend/tests/afk.spec.ts"}, want: append([]string{"tests/afk.spec.ts"}, critical...)},
		"a changed critical spec":                    {changed: []string{"frontend/tests/home.spec.ts"}, want: critical},
		"a fixture a spec imports from its folder":   {changed: []string{"frontend/tests/fixtures/tree.ts"}, want: append([]string{"tests/afk.spec.ts"}, critical...)},
		"a source a spec imports":                    {changed: []string{"frontend/src/types.ts"}, want: append([]string{"tests/afk.spec.ts"}, critical...)},
		"a unit test, which no browser spec runs":    {changed: []string{"frontend/src/feedback.test.ts"}, want: critical},
		"a file of the board no spec covers":         {changed: []string{"frontend/tests/afk.spec.ts", "frontend/package.json"}},
		"a source in a folder no rule reads":         {changed: []string{"frontend/src/logos/github.svg"}},
		"a file outside the board the browser reads": {changed: []string{"frontend/tests/afk.spec.ts", "cmd/goblins-window/links.go"}},
		"more than one job's share":                  {specs: maxNamedSpecs, changed: []string{"frontend/tests/shared.ts"}},
		"exactly one job's share":                    {specs: maxNamedSpecs - len(critical), changed: []string{"frontend/tests/shared.ts"}, want: append(oneShare, critical...)},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			jobTable, err := parseTable(table)
			if err != nil {
				t.Fatal(err)
			}
			jobTable.Browser.Paths = append(jobTable.Browser.Paths, "cmd/goblins-window/links.go")
			dir := t.TempDir()
			tests := filepath.Join(dir, "frontend", "tests")
			if err := os.MkdirAll(tests, 0o755); err != nil {
				t.Fatal(err)
			}
			sources := map[string]string{
				"afk.spec.ts":         "import { tree } from \"./fixtures/tree\";\nimport type { Run } from \"../src/types\";\n",
				"home.spec.ts":        "test()\n",
				"first-paint.spec.ts": "test()\n",
			}
			for index := range test.specs {
				sources[fmt.Sprintf("shared-%d.spec.ts", index)] = `import { open } from "./shared";` + "\n"
			}
			for spec, source := range sources {
				if err := os.WriteFile(filepath.Join(tests, spec), []byte(source), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			specs, why, err := browserSpecs(dir, gatetest.Plan{Root: dir, Changed: test.changed}, jobTable)

			// Assert
			var files []string
			for _, spec := range specs {
				file, _, _ := strings.Cut(spec, " ")
				files = append(files, file)
			}
			if err != nil || !slices.Equal(files, test.want) {
				t.Errorf("the plan names %q (%v), want %q", files, err, test.want)
			}
			if (specs == nil) != (why != "") {
				t.Errorf("the plan names %q and says %q, want a reason exactly when it names none", files, why)
			}
		})
	}
}

// A plan that cannot read the browser specs fails, so the run stops on it,
// and does not name the critical path alone as if no spec covered the change.
func TestThePlanFailsWhereItCannotReadTheBrowserSpecs(t *testing.T) {
	// Arrange
	jobTable, err := parseTable(table)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()

	// Act
	specs, _, err := browserSpecs(dir, gatetest.Plan{Root: dir, Changed: []string{"frontend/src/RunCard.tsx"}}, jobTable)

	// Assert
	if err == nil {
		t.Errorf("the plan names %q without a folder of specs, want an error", specs)
	}
}

// A table the plan cannot read in full is refused: a rule read wrong would
// leave jobs out.
func TestThePlanRefusesATableItCannotReadInFull(t *testing.T) {
	for name, source := range map[string]string{
		"no table":                         ``,
		"not JSON":                         `jobs`,
		"a field this build does not know": strings.Replace(table, `"browser":`, `"lint":{"paths":["**"]},"browser":`, 1),
		"no go job":                        strings.Replace(table, `"go":[{"shard":"conpty","packages":"./internal/conpty"},{"shard":"rest","except":"./internal/conpty"}]`, `"go":[]`, 1),
		"no path for the browser jobs":     strings.Replace(table, `"browser":{"paths":["frontend/**"]}`, `"browser":{"paths":[]}`, 1),
		"no path for the frontend job":     strings.Replace(table, `"frontend":{"paths":["frontend/**"],`, `"frontend":{"paths":[],`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := parseTable(source)

			// Assert
			if err == nil {
				t.Errorf("the plan read %q as a table of jobs, want it refused", source)
			}
		})
	}
}

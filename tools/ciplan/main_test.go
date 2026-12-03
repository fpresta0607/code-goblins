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
// list, written exactly [], and the frontend and browser jobs when theirs is
// exactly true: a plan that left the go jobs out and wrote null, or wrote
// nothing, would start them or fail the run.
func TestThePlanWritesTheOutputsTheWorkflowReads(t *testing.T) {
	jobTable, err := parseTable(table)
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		jobs  gatetest.Jobs
		specs []string
		want  string
	}{
		"every job":                             {gatetest.Jobs{Everything: true, Why: "a workflow changed", Frontend: true, Browser: true, Go: jobTable.Go}, nil, `go=[{"shard":"conpty","packages":"./internal/conpty"},{"shard":"rest","except":"./internal/conpty"}]` + "\nfrontend=true\nbrowser=true\neverything=true\nbrowser_specs=\n"},
		"the board alone":                       {gatetest.Jobs{Why: "the change reaches 0 of the module's packages", Frontend: true, Browser: true}, nil, "go=[]\nfrontend=true\nbrowser=true\neverything=false\nbrowser_specs=\n"},
		"the board alone, with its specs named": {gatetest.Jobs{Why: "the change reaches 0 of the module's packages", Browser: true}, []string{"tests/afk.spec.ts (changed)", "tests/home.spec.ts (the critical path)"}, "go=[]\nfrontend=false\nbrowser=true\neverything=false\nbrowser_specs=tests/afk.spec.ts tests/home.spec.ts\n"},
		"one go job":                            {gatetest.Jobs{Why: "the change reaches 1 of the module's packages", Go: jobTable.Go[1:]}, nil, `go=[{"shard":"rest","except":"./internal/conpty"}]` + "\nfrontend=false\nbrowser=false\neverything=false\nbrowser_specs=\n"},
		"nothing, as for a document":            {gatetest.Jobs{Why: "the change reaches 0 of the module's packages"}, nil, "go=[]\nfrontend=false\nbrowser=false\neverything=false\nbrowser_specs=\n"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			var outputs, reasons bytes.Buffer

			// Act
			err := write(test.jobs, test.specs, gatetest.Plan{Base: "1111111111111111"}, jobTable, &outputs, &reasons)

			// Assert
			if err != nil || outputs.String() != test.want {
				t.Errorf("the plan wrote %q (%v), want %q", outputs.String(), err, test.want)
			}
			for _, job := range []string{"go (conpty)", "go (rest)", "frontend", "browser"} {
				if !strings.Contains(reasons.String(), "ci plan: "+job+": ") {
					t.Errorf("the plan does not say whether %s runs:\n%s", job, &reasons)
				}
			}
			if !strings.Contains(reasons.String(), test.jobs.Why) {
				t.Errorf("the plan does not say why (%s):\n%s", test.jobs.Why, &reasons)
			}
		})
	}
}

// A pull request's own run names the browser specs that cover its change and
// the critical path, each once, and names none, so every spec runs, when more
// specs cover the change than one browser job's share.
func TestThePlanNamesTheSpecsThatCoverTheChangeAndTheCriticalPath(t *testing.T) {
	for name, test := range map[string]struct {
		specs   int
		changed []string
		want    []string
	}{
		"a changed spec":            {changed: []string{"frontend/tests/afk.spec.ts"}, want: []string{"tests/afk.spec.ts", "tests/home.spec.ts", "tests/first-paint.spec.ts"}},
		"a changed critical spec":   {changed: []string{"frontend/tests/home.spec.ts"}, want: []string{"tests/home.spec.ts", "tests/first-paint.spec.ts"}},
		"a change no spec covers":   {changed: []string{"internal/boardweb/serve.go"}, want: []string{"tests/home.spec.ts", "tests/first-paint.spec.ts"}},
		"more than one job's share": {specs: maxNamedSpecs, changed: []string{"frontend/tests/shared.ts"}},
		"exactly one job's share":   {specs: maxNamedSpecs - 2, changed: []string{"frontend/tests/shared.ts"}, want: []string{"tests/home.spec.ts", "tests/first-paint.spec.ts"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			tests := filepath.Join(dir, "frontend", "tests")
			if err := os.MkdirAll(tests, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, spec := range []string{"afk.spec.ts", "home.spec.ts", "first-paint.spec.ts"} {
				if err := os.WriteFile(filepath.Join(tests, spec), []byte("test()\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for index := range test.specs {
				if err := os.WriteFile(filepath.Join(tests, fmt.Sprintf("shared-%d.spec.ts", index)), []byte(`import { open } from "./shared";`+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			specs := browserSpecs(dir, test.changed)

			// Assert
			var files []string
			for _, spec := range specs {
				file, _, _ := strings.Cut(spec, " ")
				files = append(files, file)
			}
			for _, want := range test.want {
				if !slices.Contains(files, want) {
					t.Errorf("the plan names %q, want %s among them", files, want)
				}
			}
			if test.want == nil && specs != nil {
				t.Errorf("the plan names %q, want none so every spec runs", files)
			}
			if len(slices.Compact(slices.Sorted(slices.Values(files)))) != len(files) {
				t.Errorf("the plan names a spec twice: %q", files)
			}
		})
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

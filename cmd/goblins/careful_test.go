package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/openrouter"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/state"
)

const carefulTestTable = `{"lanes": {"build": {"harness": "claude", "model": "opus"}, "review": {"harness": "pi", "model": "openrouter/some/model", "effort": "high"}}, "default_lane": "build"%s}`

// goblins careful spends nothing unless the work is careful, the routing
// table names its lane and the OpenRouter cap lets that lane spend: it
// refuses each of the rest before it reads the branch or starts Pi (#3269).
func TestCarefulRefusesBeforeAnythingSpends(t *testing.T) {
	month := 6.0
	for _, test := range []struct {
		name, careful, carefulLane string
		cap                        *fleetconfig.OpenRouterCap
		want                       string
	}{
		{name: "work that is not careful", careful: "no", carefulLane: "review", cap: &fleetconfig.OpenRouterCap{MonthlyUSD: 20, TaskUSD: 2}, want: "task-7 is not careful work"},
		{name: "a table with no careful lane", careful: "yes", cap: &fleetconfig.OpenRouterCap{MonthlyUSD: 20, TaskUSD: 2}, want: "off: name a Pi lane as careful_lane"},
		{name: "no OpenRouter cap", careful: "yes", carefulLane: "review", want: "the OpenRouter lane is off until goblins openrouter-cap sets its monthly cap"},
		{name: "a month past its cap", careful: "yes", carefulLane: "review", cap: &fleetconfig.OpenRouterCap{MonthlyUSD: 5, TaskUSD: 1}, want: "OpenRouter spent $6.00 this month, at its $5.00 monthly cap"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			brief := filepath.Join(h.Root, "brief.md")
			writeTestFile(t, brief, "## Task\nFix the report.\n## Delivery\nmode: direct-PR\ncareful: "+test.careful+"\n")
			meta := state.TaskMeta{ID: "task-7", Project: "northwind", Brief: brief, Worktree: t.TempDir(), TaskTmp: t.TempDir()}
			if err := os.MkdirAll(h.State, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := state.WriteTaskMeta(h.State, meta); err != nil {
				t.Fatal(err)
			}
			carefulLane := ""
			if test.carefulLane != "" {
				carefulLane = `, "careful_lane": "` + test.carefulLane + `"`
			}
			writeTestFile(t, filepath.Join(h.Data, routing.FileName), strings.Replace(carefulTestTable, "%s", carefulLane, 1))
			if test.cap != nil {
				if err := fleetconfig.SetOpenRouterCap(h.Root, test.cap); err != nil {
					t.Fatal(err)
				}
			}
			runtime := testCommandRuntimeForHome(h)
			runtime.keySpend = func(context.Context, openrouter.Source) openrouter.Reading {
				return openrouter.Reading{Status: openrouter.StatusAvailable, MonthUSD: &month}
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"careful", "task-7"}, &stdout, &stderr, runtime)

			// Assert
			if exit != 1 || !strings.Contains(stderr.String(), test.want) {
				t.Fatalf("exit = %d, stderr = %q; want 1 and %q", exit, stderr.String(), test.want)
			}
			if entries, err := os.ReadDir(meta.TaskTmp); err != nil || len(entries) != 0 {
				t.Errorf("task folder holds %v, %v; want nothing written", entries, err)
			}
		})
	}
}

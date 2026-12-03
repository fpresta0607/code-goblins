package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/openrouter"
	"github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/state"
)

const carefulTestTable = `{"lanes": {"build": {"harness": "claude", "model": "opus"}, "review": {"harness": "pi", "model": "openrouter/some/model", "effort": "high"}}, "default_lane": "build"%s}`

// goblins careful spends nothing unless the task's frozen delivery gives it
// the review, the routing table names its lane, that lane's model is made by
// another maker than the goblin's, and the OpenRouter cap lets the lane
// spend: it refuses each of the rest before it reads the branch or starts
// Pi (#3269).
func TestCarefulRefusesBeforeAnythingSpends(t *testing.T) {
	month := 6.0
	room := &fleetconfig.OpenRouterCap{MonthlyUSD: 20, TaskUSD: 2}
	for _, test := range []struct {
		name, careful, carefulLane, harness, model string
		cap                                        *fleetconfig.OpenRouterCap
		want                                       string
	}{
		{name: "work that is not careful", careful: "no", carefulLane: "review", harness: "claude", cap: room, want: "task-7 is not careful work delivered direct-PR"},
		{name: "a table with no careful lane", careful: "yes", harness: "claude", cap: room, want: "off: name a Pi lane as careful_lane"},
		{name: "a goblin whose model the lane's maker makes", careful: "yes", carefulLane: "review", harness: "pi", model: "openrouter/some/other-model", cap: room, want: "runs a model some makes, as task-7's own is"},
		{name: "no OpenRouter cap", careful: "yes", carefulLane: "review", harness: "claude", want: "the OpenRouter lane is off until goblins openrouter-cap sets its monthly cap"},
		{name: "a month past its cap", careful: "yes", carefulLane: "review", harness: "codex", cap: &fleetconfig.OpenRouterCap{MonthlyUSD: 5, TaskUSD: 1}, want: "OpenRouter spent $6.00 this month, at its $5.00 monthly cap"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			if err := os.MkdirAll(h.State, 0o755); err != nil {
				t.Fatal(err)
			}
			manifest := project.Manifest{Delivery: project.DeliveryPolicy{Posture: "direct-PR"}, Verification: project.Verification{Fast: []project.Command{{"go", "test", "./..."}}}}
			selection := project.SelectDelivery(manifest, "## Delivery\nsurface: internal\nrisk: low\nreason: changes how a key is read\ncareful: "+test.careful+"\n", "", "")
			receipt, hash, err := selection.Encode()
			if err != nil {
				t.Fatal(err)
			}
			meta := state.TaskMeta{ID: "task-7", Project: "northwind", Harness: test.harness, Model: test.model, Mode: selection.Mode, DeliveryHash: hash, Worktree: t.TempDir(), TaskTmp: t.TempDir()}
			writeTestFile(t, filepath.Join(meta.TaskTmp, "delivery.json"), receipt)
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
			if _, err := os.Stat(filepath.Join(meta.TaskTmp, "careful.json")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("careful record stat error = %v, want no pass recorded", err)
			}
		})
	}
}

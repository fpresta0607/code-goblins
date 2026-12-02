package main

import (
	"bytes"
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// sizedRoutes is a routing table whose Claude tiers are Opus, then Sonnet,
// then Haiku.
const sizedRoutes = `{"default_lane":"opus-build","lanes":{
	"opus-build":{"harness":"claude","model":"claude-opus-5-5","effort":"high"},
	"light-claude":{"harness":"claude","model":"claude-sonnet-5-5","effort":"high"},
	"small-claude":{"harness":"claude","model":"claude-haiku-5-5","effort":"medium"}},
	"tiers":{"claude":["opus-build","light-claude","small-claude"]}}`

// A gate run's start sizes its checks by what its branch changes. A light
// change's gate roles move down to the second tier of their harness, a change
// to a risky path's move up to its top tier however small it is, and any
// other keeps its task's lanes, as does a light change once an earlier run of
// its branch found an error-severity problem in review. Each start records
// its size and the rule that chose it.
func TestPipelineRunSizesItsGateByWhatItsBranchChanges(t *testing.T) {
	sonnetGoblin := pipeline.Reviewer{Harness: "claude", Model: "claude-sonnet-5-5", Effort: "high"}
	sonnet := map[string]string{"harness": "claude", "model": "claude-sonnet-5-5", "effort": "high"}
	opus := map[string]string{"harness": "claude", "model": "claude-opus-5-5", "effort": "high"}
	own := map[string]string{"harness": "claude", "model": claudeGoblin.Model, "effort": claudeGoblin.Effort}
	docs := map[string]int{"docs/guide.md": 30}
	errorFound := `[{"run_id":"01EARLIER","review_findings":"{\"findings\":[{\"id\":\"a\",\"severity\":\"warning\"},{\"id\":\"b\",\"severity\":\"error\"}]}"}]`
	warningsAlone := `[{"run_id":"01EARLIER","review_findings":"{\"findings\":[{\"id\":\"a\",\"severity\":\"warning\",\"description\":\"says error in words\"}]}"}]`
	for _, test := range []struct {
		name       string
		goblin     pipeline.Reviewer
		files      map[string]int
		riskPaths  string
		earlier    string
		want       map[string]string
		wantStatus string
		wantOutput string
		wantReads  int
	}{
		{"documentation alone", claudeGoblin, docs, "", "", sonnet, "size=light rule=docs", "pipeline gate agent: claude claude-sonnet-5-5 high, the task's own harness, on light-claude for light checks, with no fallback named", 1},
		{"a small change of code with its tests", claudeGoblin, map[string]int{"internal/spawn/spawn.go": 20, "internal/spawn/spawn_test.go": 300}, "", "", sonnet, "size=light rule=small", "checks are light, by rule small: it changes 20 lines of code", 1},
		{"a larger change of code", claudeGoblin, map[string]int{"internal/spawn/spawn.go": 80}, "", "", own, "size=full rule=larger", "pipeline gate agent: claude claude-opus-5-5 xhigh, the task's own harness, with no fallback named", 0},
		{"documentation with a larger change of code takes the larger size", claudeGoblin, map[string]int{"docs/guide.md": 30, "internal/spawn/spawn.go": 80}, "", "", own, "size=full rule=larger", "checks are full, by rule larger", 0},
		{"one line of credentials on a lighter task", sonnetGoblin, map[string]int{"internal/auth/vault.go": 1}, "", "", opus, "size=strongest rule=credentials", "pipeline gate agent: claude claude-opus-5-5 high, the task's own harness, on opus-build for strongest checks", 0},
		{"documentation with production takes the larger size", sonnetGoblin, map[string]int{"docs/guide.md": 30, "scripts/deploy.ps1": 1}, "", "", opus, "size=strongest rule=production", "it changes scripts/deploy.ps1, which *deploy* matches", 0},
		{"a project's own production path", sonnetGoblin, map[string]int{"services/api.go": 2}, `{"production":["services/"]}`, "", opus, "size=strongest rule=production", "it changes services/api.go, which services/ matches", 0},
		{"a light change after a review found an error", claudeGoblin, docs, "", errorFound, own, "size=full rule=moved-up", "its run 01EARLIER found an error-severity problem in review, so a change sized light by rule docs is checked in full", 1},
		{"a light change after a review found only warnings", claudeGoblin, docs, "", warningsAlone, sonnet, "size=light rule=docs", "checks are light, by rule docs", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			policy := versionSixPolicy(t, pipeline.Reviewer{})
			h, nm := gateHome(t, policy, operatorMachineConfig)
			h.Data = filepath.Join(h.Root, "data")
			writeTestFile(t, filepath.Join(h.Data, "routing.json"), sizedRoutes)
			if test.riskPaths != "" {
				writeTestFile(t, filepath.Join(h.Data, "projects", "project", "project.json"), `{"project":"project","risk_paths":`+test.riskPaths+`}`)
			}
			wt, _ := gatedTask(t, h, "task", policy, test.goblin)
			runner := &gateStartRunner{pipelineStartRunner: pipelineStartRunner{worktree: wt, numstat: numstatOf(test.files), reviewFindings: []byte(test.earlier)}}
			var out bytes.Buffer

			// Act
			err := pipelineCommand(context.Background(), h, nm, runner, []string{"run", "task", "--intent", "ship safely"}, &out)

			// Assert
			if err != nil {
				t.Fatalf("pipelineCommand: %v", err)
			}
			selection, raw, _, _ := launchedSelection(t, runner.native)
			for _, role := range []string{"primary", "reviewer", "fixer"} {
				if chain := selection.Profiles[role]; !reflect.DeepEqual(chain, []map[string]string{test.want}) {
					t.Errorf("%s runs %v, want %v: %s", role, chain, test.want, raw)
				}
			}
			if !strings.Contains(out.String(), test.wantOutput) {
				t.Errorf("output %q does not say %q", out.String(), test.wantOutput)
			}
			lines, err := state.TailStatus(h.State, "task", 10)
			if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "pipeline-check-size: branch=feat/policy "+test.wantStatus+" why=") {
				t.Errorf("status log %q (%v), want the start's size recorded as %s", lines, err, test.wantStatus)
			}
			if runner.reviewFindingsReads != test.wantReads {
				t.Errorf("earlier review findings read %d times, want %d: only a light change asks", runner.reviewFindingsReads, test.wantReads)
			}
		})
	}
}

// A routing table a gate start cannot read starts no run, rather than one
// checked at a size nobody chose.
func TestPipelineRunWithAnUnreadableRoutingTableStartsNoGate(t *testing.T) {
	// Arrange
	policy := versionSixPolicy(t, pipeline.Reviewer{})
	h, nm := gateHome(t, policy, operatorMachineConfig)
	h.Data = filepath.Join(h.Root, "data")
	writeTestFile(t, filepath.Join(h.Data, "routing.json"), `{"lanes":`)
	wt, _ := gatedTask(t, h, "task", policy, claudeGoblin)
	runner := &gateStartRunner{pipelineStartRunner: pipelineStartRunner{worktree: wt, numstat: numstatOf(map[string]int{"docs/guide.md": 3})}}

	// Act
	err := pipelineCommand(context.Background(), h, nm, runner, []string{"run", "task", "--intent", "ship safely"}, &bytes.Buffer{})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "routing.json") || len(runner.native) != 0 {
		t.Fatalf("error = %v, native = %+v; want the table named and no gate started", err, runner.native)
	}
}

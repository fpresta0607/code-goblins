package main

import (
	"bytes"
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// sizedRoutes is a routing table whose Claude tiers are Opus, then Sonnet,
// then Haiku, and whose Codex tiers are Sol, then Luna, a lane that names no
// effort.
const sizedRoutes = `{"default_lane":"opus-build","lanes":{
	"opus-build":{"harness":"claude","model":"claude-opus-5-5","effort":"high"},
	"light-claude":{"harness":"claude","model":"claude-sonnet-5-5","effort":"high"},
	"small-claude":{"harness":"claude","model":"claude-haiku-5-5","effort":"medium"},
	"light-codex":{"harness":"codex","model":"gpt-6.1-sol","effort":"high"},
	"mechanical":{"harness":"codex","model":"gpt-6-luna"}},
	"tiers":{"claude":["opus-build","light-claude","small-claude"],"codex":["light-codex","mechanical"]}}`

// A gate run's start sizes its checks by what its branch changes. A light
// change's gate roles move down to the second tier of their harness, taking
// the machine config's effort for a tier that names none, a change to a risky
// path's, or any change of a high-risk task's, move up to its top tier however
// small it is, and any other keeps its task's lanes, as does a light change
// once an earlier run of its branch found an error-severity problem in
// review. Each start records its run's size and the rule that chose it.
func TestPipelineRunSizesItsGateByWhatItsBranchChanges(t *testing.T) {
	sonnetGoblin := pipeline.Reviewer{Harness: "claude", Model: "claude-sonnet-5-5", Effort: "high"}
	sonnet := map[string]string{"harness": "claude", "model": "claude-sonnet-5-5", "effort": "high"}
	opus := map[string]string{"harness": "claude", "model": "claude-opus-5-5", "effort": "high"}
	own := map[string]string{"harness": "claude", "model": claudeGoblin.Model, "effort": claudeGoblin.Effort}
	luna := map[string]string{"harness": "codex", "model": "gpt-6-luna", "effort": "xhigh", "service_tier": "default"}
	docs := map[string]int{"docs/guide.md": 30}
	errorFound := `[{"run_id":"01EARLIER","review_findings":"{\"findings\":[{\"id\":\"a\",\"severity\":\"warning\"},{\"id\":\"b\",\"severity\":\"error\"}]}"}]`
	warningsAlone := `[{"run_id":"01EARLIER","review_findings":"{\"findings\":[{\"id\":\"a\",\"severity\":\"warning\",\"description\":\"says error in words\"}]}"}]`
	for _, test := range []struct {
		name       string
		class      string
		goblin     pipeline.Reviewer
		files      map[string]int
		riskPaths  string
		earlier    string
		want       map[string]string
		wantStatus string
		wantOutput string
		wantReads  int
	}{
		{"documentation alone", "ordinary", claudeGoblin, docs, "", "", sonnet, "size=light rule=docs", "pipeline gate agent: claude claude-sonnet-5-5 high, the task's own harness, on light-claude for light checks, with no fallback named", 1},
		{"a tier that names no effort takes the machine config's", "ordinary", codexGoblin, docs, "", "", luna, "size=light rule=docs", "pipeline gate agent: codex gpt-6-luna xhigh, the task's own harness, on mechanical for light checks", 1},
		{"a small change of code with its tests", "ordinary", claudeGoblin, map[string]int{"internal/spawn/spawn.go": 20, "internal/spawn/spawn_test.go": 300}, "", "", sonnet, "size=light rule=small", "checks are light, by rule small: it changes 20 lines of code", 1},
		{"a larger change of code", "ordinary", claudeGoblin, map[string]int{"internal/spawn/spawn.go": 80}, "", "", own, "size=full rule=larger", "pipeline gate agent: claude claude-opus-5-5 xhigh, the task's own harness, with no fallback named", 0},
		{"documentation with a larger change of code takes the larger size", "ordinary", claudeGoblin, map[string]int{"docs/guide.md": 30, "internal/spawn/spawn.go": 80}, "", "", own, "size=full rule=larger", "checks are full, by rule larger", 0},
		{"one line of credentials on a lighter task", "ordinary", sonnetGoblin, map[string]int{"internal/auth/vault.go": 1}, "", "", opus, "size=strongest rule=credentials", "pipeline gate agent: claude claude-opus-5-5 high, the task's own harness, on opus-build for strongest checks", 0},
		{"documentation with production takes the larger size", "ordinary", sonnetGoblin, map[string]int{"docs/guide.md": 30, "scripts/deploy.ps1": 1}, "", "", opus, "size=strongest rule=production", "it changes scripts/deploy.ps1, which *deploy* matches", 0},
		{"a project's own production path", "ordinary", sonnetGoblin, map[string]int{"services/api.go": 2}, `{"production":["services/"]}`, "", opus, "size=strongest rule=production", "it changes services/api.go, which services/ matches", 0},
		{"documentation alone on a high-risk task", "high-risk", sonnetGoblin, docs, "", "", opus, "size=strongest rule=high-risk", "checks are strongest, by rule high-risk: its task's class is high-risk", 0},
		{"a light change after a review found an error", "ordinary", claudeGoblin, docs, "", errorFound, own, "size=full rule=moved-up", "its run 01EARLIER found an error-severity problem in review, so a change sized light by rule docs is checked in full", 1},
		{"a light change after a review found only warnings", "ordinary", claudeGoblin, docs, "", warningsAlone, sonnet, "size=light rule=docs", "checks are light, by rule docs", 1},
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
			freezeClass(t, h, "task", policy, test.class)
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
			if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "pipeline-check-size: branch=feat/policy run="+startedRun+" "+test.wantStatus+" why=") {
				t.Errorf("status log %q (%v), want the started run's size recorded as %s", lines, err, test.wantStatus)
			}
			if runner.reviewFindingsReads != test.wantReads {
				t.Errorf("earlier review findings read %d times, want %d: only a light change asks", runner.reviewFindingsReads, test.wantReads)
			}
		})
	}
}

// freezeClass freezes task id's policy at class, as its spawn does.
func freezeClass(t *testing.T, h home.Home, id string, policy pipeline.Policy, class string) {
	t.Helper()
	meta, err := state.ReadTaskMeta(h.State, id)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := policy.Select(class)
	if err != nil {
		t.Fatal(err)
	}
	if err := selection.Save(filepath.Join(meta.TaskTmp, "pipeline.json")); err != nil {
		t.Fatal(err)
	}
	meta.PipelineClass, meta.PipelineHash = selection.Class, selection.Hash
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
}

// A light change moves a task's own review and fix lanes one tier lighter as
// it moves its primary, and the start names the tier on each one's line.
func TestPipelineRunNamesTheTierALightChangeMovesAReviewAndFixLaneTo(t *testing.T) {
	// Arrange
	policy := versionSixPolicy(t, pipeline.Reviewer{})
	h, nm := gateHome(t, policy, operatorMachineConfig)
	h.Data = filepath.Join(h.Root, "data")
	writeTestFile(t, filepath.Join(h.Data, "routing.json"), sizedRoutes)
	wt, _ := gatedTask(t, h, "task", policy, claudeGoblin)
	meta, err := state.ReadTaskMeta(h.State, "task")
	if err != nil {
		t.Fatal(err)
	}
	meta.ReviewLane, meta.ReviewModel, meta.ReviewEffort = "light-claude", "claude-sonnet-5-5", "high"
	meta.FixLane, meta.FixModel, meta.FixEffort = "light-claude", "claude-sonnet-5-5", "high"
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	runner := &gateStartRunner{pipelineStartRunner: pipelineStartRunner{worktree: wt, numstat: numstatOf(map[string]int{"docs/guide.md": 30})}}
	var out bytes.Buffer

	// Act
	err = pipelineCommand(context.Background(), h, nm, runner, []string{"run", "task", "--intent", "ship safely"}, &out)

	// Assert
	if err != nil {
		t.Fatalf("pipelineCommand: %v", err)
	}
	selection, raw, _, _ := launchedSelection(t, runner.native)
	sonnet := map[string]string{"harness": "claude", "model": "claude-sonnet-5-5", "effort": "high"}
	haiku := map[string]string{"harness": "claude", "model": "claude-haiku-5-5", "effort": "medium"}
	for role, want := range map[string]map[string]string{"primary": sonnet, "reviewer": haiku, "fixer": haiku} {
		if chain := selection.Profiles[role]; !reflect.DeepEqual(chain, []map[string]string{want}) {
			t.Errorf("%s runs %v, want %v: %s", role, chain, want, raw)
		}
	}
	for _, want := range []string{
		"pipeline gate reviewer: claude claude-haiku-5-5 medium, on small-claude for light checks\n",
		"pipeline gate fixer: claude claude-haiku-5-5 medium, on small-claude for light checks\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q does not say %q", out.String(), want)
		}
	}
}

// A start's size is recorded only for a run native accepted. A start native
// refuses checks no run and records none, though it said the size it would
// have started at. One whose bounded hold elapsed while its new run works
// records that run's size once, since the reattach that follows starts
// nothing and records none.
func TestPipelineRunRecordsItsCheckSizeOnlyForARunNativeAccepted(t *testing.T) {
	for _, test := range []struct {
		name       string
		native     execx.Result
		wantErr    string
		wantRecord string
	}{
		{"refused", execx.Result{ExitCode: 1, Stdout: []byte("error: protected-path refusal requires an explicit response\n")}, "native command exited 1", ""},
		{"its bounded hold elapsed", execx.Result{ExitCode: 1, Stdout: []byte("error: wait of 8m0s elapsed while driving the run\nhelp: Re-run `no-mistakes axi run` to reattach for another 8m0s\n")}, "Repeat this command to reattach", "pipeline-check-size: branch=feat/policy run=" + startedRun + " size=light rule=docs why="},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			policy := versionSixPolicy(t, pipeline.Reviewer{})
			h, nm := gateHome(t, policy, operatorMachineConfig)
			h.Data = filepath.Join(h.Root, "data")
			writeTestFile(t, filepath.Join(h.Data, "routing.json"), sizedRoutes)
			wt, _ := gatedTask(t, h, "task", policy, claudeGoblin)
			runner := &gateStartRunner{pipelineStartRunner: pipelineStartRunner{worktree: wt, numstat: numstatOf(map[string]int{"docs/guide.md": 30})}, nativeResult: test.native}
			var out bytes.Buffer

			// Act
			err := pipelineCommand(context.Background(), h, nm, runner, []string{"run", "task", "--intent", "ship safely"}, &out)

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.wantErr) || len(runner.native) != 1 {
				t.Fatalf("error = %v, native = %+v; want the one start to say %q", err, runner.native, test.wantErr)
			}
			if !strings.Contains(out.String(), "checks are light, by rule docs") {
				t.Errorf("output %q does not say the start's size", out.String())
			}
			lines, err := state.TailStatus(h.State, "task", 10)
			if err != nil {
				t.Fatal(err)
			}
			records := slices.DeleteFunc(lines, func(line string) bool { return !strings.Contains(line, "pipeline-check-size") })
			if test.wantRecord == "" && len(records) != 0 || test.wantRecord != "" && (len(records) != 1 || !strings.Contains(records[0], test.wantRecord)) {
				t.Fatalf("size records %q, want %q alone, or none when it is empty", records, test.wantRecord)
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

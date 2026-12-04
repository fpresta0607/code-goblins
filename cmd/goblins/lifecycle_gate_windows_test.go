package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/pipeline/pipelinetest"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/state"
)

type absentResumeGate struct {
	queryError error
}

func (runner absentResumeGate) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	switch request.Name {
	case "git":
		return execx.Result{Stdout: []byte("refactor/current-task\n")}, nil
	case "sqlite3":
		return execx.Result{Stdout: []byte("[]")}, runner.queryError
	default:
		return execx.Result{}, errors.New("unexpected command: " + request.Name)
	}
}

func TestResumeDoesNotInventAGateForADirectPRBranch(t *testing.T) {
	for _, test := range []struct {
		name       string
		mode       string
		queryError error
		want       string
	}{
		{name: "direct PR with a saved gate from earlier work", mode: "direct-PR"},
		{name: "managed validation still needs its evidence", mode: "no-mistakes", want: "no gate evidence"},
		{name: "unreadable validation is not absent", mode: "direct-PR", queryError: errors.New("database locked"), want: "state query failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h, root := gateHome(t, versionSixPolicy(t, pipeline.Reviewer{}), operatorMachineConfig)
			t.Setenv("GOBLINS_HOME", h.Root)
			t.Setenv("GOBLINS_STATE_OVERRIDE", h.State)
			t.Setenv("GOBLINS_PROJECTS_ROOT", t.TempDir())
			meta := state.TaskMeta{ID: "task", Backend: "native", Mode: test.mode, SpawnGen: "generation-1", Project: h.Root, Worktree: h.Root}
			prior := state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, Phase: "paused", Started: time.Now().Add(-time.Hour), GateRun: "old-run", GateIntent: "validate earlier branch", GateHead: strings.Repeat("a", 40)}
			commands := absentResumeGate{queryError: test.queryError}
			isSwitched := false
			runtime := commandRuntime{switchTask: func(_ context.Context, _ home.Home, request spawn.SwitchRequest) (spawn.SwitchResult, error) {
				isSwitched = true
				if request.ID != meta.ID || request.Generation != meta.SpawnGen || !request.IsResume || !request.ForceDirty {
					t.Errorf("resume lost its task or retained work: %+v", request)
				}
				return spawn.SwitchResult{}, nil
			}}

			// Act
			err := resumeTask(t.Context(), h, runtime, commands, pipeline.Reader{Root: root, Commands: commands}, meta, &prior, nil)

			// Assert
			if test.want == "" {
				if err != nil || !isSwitched {
					t.Fatalf("direct-PR resume = %v, switched = %v; no run owns its current branch", err, isSwitched)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) || isSwitched {
				t.Fatalf("resume = %v, switched = %v, want refusal %q", err, isSwitched, test.want)
			}
		})
	}
}

func TestDirectPRResumePreservesAGateThatOwnsItsBranch(t *testing.T) {
	retained := &resumedGateRunner{}
	for _, test := range []struct {
		name     string
		commands execx.Runner
		want     string
	}{
		{name: "retain its saved gate", commands: retained},
		{name: "refuse another run", commands: refusingGateRunner{run: "other-run", intent: "other work"}, want: "another validation run owns the branch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h, root := gateHome(t, versionSixPolicy(t, pipeline.Reviewer{}), operatorMachineConfig)
			meta := state.TaskMeta{ID: "task", Backend: "native", Mode: "direct-PR", SpawnGen: "generation-1", Project: h.Root, Worktree: h.Root}
			prior := state.Lifecycle{ID: meta.ID, Phase: "paused", Started: time.Now().Add(-time.Hour), GateRun: "run-1", GateIntent: "ship safely"}
			isSwitched := false
			runtime := commandRuntime{switchTask: func(context.Context, home.Home, spawn.SwitchRequest) (spawn.SwitchResult, error) {
				isSwitched = true
				return spawn.SwitchResult{}, nil
			}}

			// Act
			err := resumeTask(t.Context(), h, runtime, test.commands, pipeline.Reader{Root: root, Commands: test.commands}, meta, &prior, nil)

			// Assert
			if test.want != "" {
				if err == nil || !strings.Contains(err.Error(), test.want) || isSwitched {
					t.Fatalf("resume = %v, switched = %v", err, isSwitched)
				}
			} else {
				if err != nil || !isSwitched || len(retained.native) != 0 {
					t.Fatalf("resume = %v, switched = %v, native calls = %d", err, isSwitched, len(retained.native))
				}
			}
		})
	}
}

// A pause leaves its gate run running, so a run the gate ends while its goblin
// is paused, as a daemon or PC restart does, passes through no abort and no
// recovery that pins what its fixer had not yet committed. The resume, the
// first read of the ended run, pins it under the run's recovery ref and names
// the commit, so it outlives the run's worktree (#2264).
func TestResumePinsTheFixersEditsOfARunTheGateEndedWhileItsGoblinWasPaused(t *testing.T) {
	for _, tool := range []string{"git", "sqlite3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " CLI not available")
		}
	}
	// Arrange
	git := func(dir string, args ...string) string {
		t.Helper()
		output, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %s: %v", strings.Join(args, " "), output, err)
		}
		return strings.TrimSpace(string(output))
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, seed := t.TempDir(), t.TempDir()
	bare := filepath.Join(root, "repos", "repo-1.git")
	gateWorktree := filepath.Join(root, "worktrees", "repo-1", "run-1")
	git(root, "init", "--quiet", "--bare", bare)
	git(seed, "init", "--quiet", "-b", "ceo/task")
	write(filepath.Join(seed, "app.go"), "package app\n")
	write(filepath.Join(seed, "page.tsx"), "export const page = 1;\n")
	git(seed, "add", "--all")
	git(seed, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "submitted work")
	head := git(seed, "rev-parse", "HEAD")
	git(seed, "push", "--quiet", bare, "ceo/task")
	git(root, "--git-dir="+bare, "worktree", "add", "--quiet", "--detach", gateWorktree, head)
	taskWorktree := t.TempDir()
	git(taskWorktree, "init", "--quiet", "-b", "ceo/task")
	database := filepath.Join(root, "state.sqlite")
	sqlite := func(sql string) {
		t.Helper()
		if output, err := exec.Command("sqlite3", database, sql).CombinedOutput(); err != nil {
			t.Fatalf("sqlite3: %s: %v", output, err)
		}
	}
	sqlite(`CREATE TABLE repos(id TEXT,working_path TEXT);
CREATE TABLE runs(id TEXT,repo_id TEXT,branch TEXT,status TEXT,head_sha TEXT,last_pushed_sha TEXT,intent TEXT,worktree_dir TEXT,created_at INTEGER);
INSERT INTO repos VALUES('repo-1','C:/project');
INSERT INTO runs VALUES('run-1','repo-1','ceo/task','running','` + head + `','','ship it','` + filepath.ToSlash(gateWorktree) + `',1);`)
	// The paused goblin's fixer, mid-repair: an edit, a deletion and an
	// untracked test, none of them committed.
	write(filepath.Join(gateWorktree, "page.tsx"), "export const page = 2; // repaired\n")
	if err := os.Remove(filepath.Join(gateWorktree, "app.go")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(gateWorktree, "repair_test.go"), "package app // repair test\n")
	// The gate's daemon restarts and ends the run failed, its head kept.
	sqlite(`UPDATE runs SET status='failed' WHERE id='run-1';`)
	h := primaryHomeFixture(t)
	var received spawn.SwitchRequest
	runtime := commandRuntime{switchTask: func(_ context.Context, _ home.Home, request spawn.SwitchRequest) (spawn.SwitchResult, error) {
		received = request
		return spawn.SwitchResult{}, nil
	}}
	meta := state.TaskMeta{ID: "task", SpawnGen: "generation-1", Backend: "native", Project: "C:/project", Worktree: taskWorktree}
	prior := state.Lifecycle{ID: meta.ID, Phase: "paused", Started: time.Now().Add(-time.Hour), GateRun: "run-1", GateIntent: "ship it"}
	commands := pipelinetest.FixtureCommands{Runner: execx.OSRunner{}}

	// Act
	err := resumeTask(t.Context(), h, runtime, commands, pipeline.Reader{Root: root, Commands: commands}, meta, &prior, nil)
	first := received
	// The gate removes the ended run's worktree with force, and the goblin is
	// resumed again, as after a relaunch that failed.
	git(root, "--git-dir="+bare, "worktree", "remove", "--force", gateWorktree)
	againErr := resumeTask(t.Context(), h, runtime, commands, pipeline.Reader{Root: root, Commands: commands}, meta, &prior, nil)

	// Assert
	if err != nil || againErr != nil {
		t.Fatalf("resumes = %v, %v, want the goblin relaunched both times", err, againErr)
	}
	pinned, probeErr := exec.Command("git", "--git-dir="+bare, "rev-parse", "--verify", "--quiet", pipeline.WorktreeRef("run-1")).Output()
	if probeErr != nil {
		t.Fatalf("%s was not pinned: %v", pipeline.WorktreeRef("run-1"), probeErr)
	}
	commit := strings.TrimSpace(string(pinned))
	for i, note := range []string{first.ResumeNote, received.ResumeNote} {
		if want := "restore them with git cherry-pick -n " + commit; !strings.Contains(note, commit+" under "+pipeline.WorktreeRef("run-1")) || !strings.Contains(note, want) {
			t.Errorf("resume %d note = %q, want it to name the pinned commit %s and %q", i+1, note, commit, want)
		}
		if strings.ContainsAny(note, "\r\n") {
			t.Errorf("resume %d note = %q, want the run and its edits named on one line", i+1, note)
		}
	}
	if parent := git(root, "--git-dir="+bare, "rev-parse", commit+"^"); parent != head {
		t.Errorf("pinned commit's parent = %s, want the run head %s", parent, head)
	}
	if changes := git(root, "--git-dir="+bare, "show", "--name-status", "--format=", commit); changes != "D\tapp.go\nM\tpage.tsx\nA\trepair_test.go" {
		t.Errorf("pinned changes:\n%s\nwant the fixer's edit, deletion and untracked test", changes)
	}
	for file, want := range map[string]string{"page.tsx": "export const page = 2; // repaired", "repair_test.go": "package app // repair test"} {
		if got := git(root, "--git-dir="+bare, "cat-file", "-p", commit+":"+file); got != want {
			t.Errorf("pinned %s = %q, want %q", file, got, want)
		}
	}
}

func TestResumeRestoresContributorWithoutSelectingValidationAgents(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*testing.T, *state.TaskMeta, home.Home)
	}{
		{"changed frozen record", func(_ *testing.T, meta *state.TaskMeta, _ home.Home) { meta.PipelineHash = strings.Repeat("0", 64) }},
		{"older gate policy", func(t *testing.T, meta *state.TaskMeta, _ home.Home) {
			older := legacyPipelineSelection(t, "ordinary")
			if err := older.Save(filepath.Join(meta.TaskTmp, "pipeline.json")); err != nil {
				t.Fatal(err)
			}
			meta.PipelineHash, meta.PipelineClass = older.Hash, older.Class
		}},
		{"returning harness differs from validation", func(t *testing.T, meta *state.TaskMeta, h home.Home) {
			choice := state.EngineChoice{ID: meta.ID, Generation: meta.SpawnGen, Harness: "codex", Model: "selected-model", Effort: "high", When: "resume"}
			if err := state.WriteEngineChoice(h.State, choice); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			policy := versionSixPolicy(t, pipeline.Reviewer{})
			h, root := gateHome(t, policy, operatorMachineConfig)
			gatedTask(t, h, "task", policy, claudeGoblin)
			meta, err := state.ReadTaskMeta(h.State, "task")
			if err != nil {
				t.Fatal(err)
			}
			meta.Backend, meta.SpawnGen = "native", "generation-1"
			test.change(t, &meta, h)
			commands := &resumedGateRunner{}
			isSwitched := false
			runtime := commandRuntime{switchTask: func(context.Context, home.Home, spawn.SwitchRequest) (spawn.SwitchResult, error) {
				isSwitched = true
				return spawn.SwitchResult{}, nil
			}}
			prior := state.Lifecycle{ID: meta.ID, Phase: "paused", Started: time.Now().Add(-time.Hour), GateRun: "run-1", GateIntent: "ship safely"}
			// Act
			err = resumeTask(t.Context(), h, runtime, commands, pipeline.Reader{Root: root, Commands: commands}, meta, &prior, nil)
			// Assert
			if err != nil || !isSwitched || len(commands.native) != 0 {
				t.Fatalf("resume = %v, switched = %v, native calls = %d", err, isSwitched, len(commands.native))
			}
			frozen, err := pipeline.LoadSelection(filepath.Join(meta.TaskTmp, "pipeline.json"))
			if err != nil || frozen.Class != meta.PipelineClass {
				t.Fatalf("retained policy = %+v, %v", frozen, err)
			}
		})
	}
}

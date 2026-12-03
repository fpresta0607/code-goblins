package spawn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// ciRecord is the record of a project whose CI runs every test.
const ciRecord = `{"project": "primary", "verification": {"ci_runs_every_test": true}}`

// namedTestsSentence is what a goblin kept to the named tests of its change
// is told.
const namedTestsSentence = "This project's CI runs every test, its browser suite too, on each pull request. Run the named tests of your change, which need no turn, and never goblins gate test"

// writeProjectRecord writes record as the project record of the checkout
// project in dataDir.
func writeProjectRecord(t *testing.T, dataDir, checkout, record string) {
	t.Helper()
	path := project.Path(dataDir, filepath.Base(checkout))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A no-mistakes goblin of a project whose record says its CI runs every test
// is told to run the named tests of its change and to leave goblins gate
// test, whole package trees and the browser suite to CI, which runs them on
// each pull request, and so is a helper of one, whose work reaches CI on its
// parent's pull request. A direct-PR worker runs the tests its change touches
// before each push, and a local-only one, or the helper of a direct-PR goblin,
// has no CI of its own, so none of them is told (#3066).
func TestSpawnTellsAGoblinOfAProjectWhoseCIRunsEveryTestToRunNamedTests(t *testing.T) {
	for _, test := range []struct {
		name       string
		mode       string
		parentMode string
		isTold     bool
	}{
		{name: "a no-mistakes goblin", mode: "no-mistakes", isTold: true},
		{name: "a direct-PR goblin", mode: "direct-PR"},
		{name: "a local-only goblin", mode: "local-only"},
		{name: "a helper of a no-mistakes goblin", mode: "local-only", parentMode: "no-mistakes", isTold: true},
		{name: "a helper of a direct-PR goblin", mode: "local-only", parentMode: "direct-PR"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newQuickFixture(t)
			f.request.Mode = test.mode
			if test.parentMode != "" {
				project, parentWorktree := parentRepository(t)
				writeParent(t, f.stateDir, state.TaskMeta{ID: "task", Project: project, Worktree: parentWorktree, Mode: test.parentMode})
				f.service.Worktrees.Git = nil
				f.service.Worktrees.Commands = execx.OSRunner{}
				f.service.Commands = execx.OSRunner{}
				f.request.Project, f.request.Parent = project, "task"
				writeFile(t, f.brief, helperOfferBrief)
			}
			writeProjectRecord(t, f.dataDir, f.request.Project, ciRecord)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()

			// Act
			_, err := f.service.Spawn(ctx, f.request)

			// Assert
			if err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			if _, written := typedBrief(t, f.fixture, "task-7"); strings.Contains(written, namedTestsSentence) != test.isTold {
				t.Errorf("instruction = %q, keeps the goblin to the named tests of its change = %t, want %t", written, !test.isTold, test.isTold)
			}
		})
	}
}

// A project record spawn cannot read refuses the start and names the record,
// as routing does, rather than start a goblin on what it does not say.
func TestSpawnRefusesAProjectWhoseRecordCannotBeRead(t *testing.T) {
	// Arrange
	f := newQuickFixture(t)
	writeProjectRecord(t, f.dataDir, f.project, `{"project": "primary", "verification": {"ci_runs_every_test": "yes"}}`)

	// Act
	_, err := f.service.Spawn(context.Background(), f.request)

	// Assert
	if err == nil || !strings.Contains(err.Error(), filepath.Join("projects", "primary", "project.json")) {
		t.Fatalf("Spawn = %v, want a refusal that names the project record", err)
	}
	if hasTerminal(f.stateDir, "task-7") {
		t.Error("the refused start launched a terminal")
	}
}

// A goblin that takes a task over in a new conversation, as a switch to
// another model, harness or account starts one, is told what a goblin
// spawned on the task is: a no-mistakes goblin and a helper of one to run
// the named tests of its change, and a direct-PR goblin nothing (#3066).
func TestSwitchTellsAGoblinOfAProjectWhoseCIRunsEveryTestToRunNamedTests(t *testing.T) {
	for _, test := range []struct {
		name       string
		mode       string
		parentMode string
		isTold     bool
	}{
		{name: "a no-mistakes goblin", mode: "no-mistakes", isTold: true},
		{name: "a direct-PR goblin", mode: "direct-PR"},
		{name: "a helper of a no-mistakes goblin", mode: "local-only", parentMode: "no-mistakes", isTold: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
			writeProjectRecord(t, f.dataDir, f.project, ciRecord)
			f.meta.Mode = test.mode
			if test.parentMode != "" {
				writeParent(t, f.stateDir, state.TaskMeta{ID: "task", Project: f.project, Worktree: t.TempDir(), Mode: test.parentMode})
				f.meta.Parent = "task"
			}
			if err := state.WriteTaskMeta(f.stateDir, f.meta); err != nil {
				t.Fatal(err)
			}

			// Act
			result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

			// Assert
			if err != nil {
				t.Fatalf("Switch: %v", err)
			}
			_, written := typedBrief(t, f.fixture, f.meta.ID)
			if result.Handoff == "" || !strings.Contains(written, "Read the handoff at "+result.Handoff) || strings.Contains(written, namedTestsSentence) != test.isTold {
				t.Errorf("instruction = %q with handoff %q; want the handoff named, and the goblin kept to the named tests of its change = %t", written, result.Handoff, test.isTold)
			}
		})
	}
}

// A project record a switch cannot read refuses the switch before the
// goblin's harness is stopped, as a spawn is refused, and names the record.
func TestSwitchRefusesAProjectWhoseRecordCannotBeRead(t *testing.T) {
	// Arrange
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	writeProjectRecord(t, f.dataDir, f.project, `{"project": "primary", "verification": {"ci_runs_every_test": "yes"}}`)

	// Act
	_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), filepath.Join("projects", "primary", "project.json")) || !strings.Contains(err.Error(), "was left running as it was") {
		t.Fatalf("Switch = %v, want a refusal that names the project record and leaves the goblin as it was", err)
	}
	if meta, err := state.ReadTaskMeta(f.stateDir, f.meta.ID); err != nil || meta.SpawnGen != f.meta.SpawnGen || meta.Model != f.meta.Model {
		t.Errorf("record = %+v, %v; want generation %q and model %q kept", meta, err, f.meta.SpawnGen, f.meta.Model)
	}
	if hasTerminal(f.stateDir, f.meta.ID) {
		t.Error("the refused switch launched a terminal")
	}
}

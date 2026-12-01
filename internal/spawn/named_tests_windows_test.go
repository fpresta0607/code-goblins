package spawn

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/project"
)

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
// each pull request (#3066).
func TestSpawnTellsAGoblinOfAProjectWhoseCIRunsEveryTestToRunNamedTests(t *testing.T) {
	// Arrange
	f := newQuickFixture(t)
	writeProjectRecord(t, f.dataDir, f.project, `{"project": "primary", "verification": {"ci_runs_every_test": true}}`)

	// Act
	_, err := f.service.Spawn(context.Background(), f.request)

	// Assert
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, written := typedBrief(t, f.fixture, "task-7"); !strings.Contains(written, "This project's CI runs every test, its browser suite too, on each pull request. Run the named tests of your change, which need no turn, and never goblins gate test") {
		t.Errorf("instruction = %q, want it to keep the goblin to the named tests of its change", written)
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

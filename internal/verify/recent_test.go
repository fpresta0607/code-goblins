package verify

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// RecentRuns gives the newest records of a command in a folder, newest first
// and no more than it was asked for, and leaves out another folder's, another
// command's, one whose command never started, refused or still pending in
// line or admitted, a log and a record that cannot be parsed, but keeps one
// pending that started its command.
func TestRecentRunsGivesTheNewestRecordsOfTheCommandInItsFolder(t *testing.T) {
	// Arrange
	store := t.TempDir()
	t.Setenv("GOBLINS_VERIFY_DIR", store)
	executions := filepath.Join(store, "executions")
	if err := os.MkdirAll(executions, 0o755); err != nil {
		t.Fatal(err)
	}
	folder, other := filepath.Join(store, "project"), filepath.Join(store, "other")
	command := []string{"cargo", "fmt", "--check"}
	now := time.Now().UTC()
	keep := func(id, root string, command []string, created time.Time, status string, state ExecutionState) {
		data, err := json.Marshal(ExecutionRecord{Version: 1, ID: id, Root: root, Command: command, Created: created, Status: status, Measurement: Measurement{State: state}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(executions, id+".json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	keep("AAAAAAAAAAAAAAAAAAAAAAAAAA", folder, command, now.Add(-3*time.Hour), "passed", Completed)
	keep("BBBBBBBBBBBBBBBBBBBBBBBBBB", folder, command, now.Add(-time.Hour), "passed", Completed)
	keep("CCCCCCCCCCCCCCCCCCCCCCCCCC", folder+string(filepath.Separator), command, now.Add(-2*time.Hour), "pending", Running)
	keep("DDDDDDDDDDDDDDDDDDDDDDDDDD", other, command, now, "passed", Completed)
	keep("EEEEEEEEEEEEEEEEEEEEEEEEEE", folder, []string{"cargo", "fmt"}, now, "passed", Completed)
	keep("GGGGGGGGGGGGGGGGGGGGGGGGGG", folder, command, now, "not_started", Interrupted)
	keep("HHHHHHHHHHHHHHHHHHHHHHHHHH", folder, command, now, "pending", Queued)
	keep("JJJJJJJJJJJJJJJJJJJJJJJJJJ", folder, command, now, "pending", Admitted)
	for name, content := range map[string]string{"FFFFFFFFFFFFFFFFFFFFFFFFFF.json": "{", "BBBBBBBBBBBBBBBBBBBBBBBBBB.json.stdout.log": "{}"} {
		if err := os.WriteFile(filepath.Join(executions, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	runs, err := RecentRuns(folder, command, 2)

	// Assert
	var ids []string
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	if want := []string{"BBBBBBBBBBBBBBBBBBBBBBBBBB", "CCCCCCCCCCCCCCCCCCCCCCCCCC"}; err != nil || !slices.Equal(ids, want) {
		t.Fatalf("RecentRuns = %v, %v; want %v", ids, err, want)
	}
}

// A store no run has kept a record in yet has no recent runs.
func TestRecentRunsOfAStoreWithNoExecutionsIsNone(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())

	// Act
	runs, err := RecentRuns(t.TempDir(), []string{"cargo", "fmt"}, 3)

	// Assert
	if err != nil || len(runs) != 0 {
		t.Fatalf("RecentRuns = %v, %v; want none", runs, err)
	}
}

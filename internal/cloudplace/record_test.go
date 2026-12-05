package cloudplace

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// recordOf is a valid record of task, which a test then spoils one field of.
func recordOf(task string) Record {
	started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	return Record{
		Task:         task,
		Place:        fleetlink.GitHubRunner,
		Run:          "12345",
		Link:         "https://github.com/owner/demo/actions/runs/12345",
		Repository:   "owner/demo",
		Branch:       "goblins/" + task,
		Issue:        "owner/demo#7",
		Started:      started,
		LimitMinutes: 180,
		Moved:        started,
		Digest:       "abc123",
		State:        StateStarting,
	}
}

// Records read back what Save wrote, whatever order they were saved in, sorted
// by task.
func TestSavedRecordsAreReadBackSortedByTask(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	later, earlier := recordOf("task-b"), recordOf("task-a")
	earlier.Place = fleetlink.ClaudeCloud
	earlier.Account = "work"
	earlier.PullRequest = "https://github.com/owner/demo/pull/9"
	earlier.Head = "deadbeef"
	earlier.Stalled = "queued"
	earlier.State = StatePullRequest

	// Act
	errLater := Save(stateDir, later)
	errEarlier := Save(stateDir, earlier)
	records, err := Records(stateDir)

	// Assert
	if errLater != nil || errEarlier != nil || err != nil {
		t.Fatalf("Save, Save, Records = %v, %v, %v", errLater, errEarlier, err)
	}
	if want := []Record{earlier, later}; !reflect.DeepEqual(records, want) {
		t.Errorf("Records = %+v, want %+v", records, want)
	}
}

// Saving a record again replaces the one it holds for the task.
func TestSavingARecordAgainReplacesIt(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	record := recordOf("task-a")
	if err := Save(stateDir, record); err != nil {
		t.Fatal(err)
	}
	record.State = StateWorking

	// Act
	err := Save(stateDir, record)
	records, readErr := Records(stateDir)

	// Assert
	if err != nil || readErr != nil || len(records) != 1 || records[0].State != StateWorking {
		t.Errorf("Records = %+v, %v after Save = %v; want the one working record", records, readErr, err)
	}
}

// A home that has never started a cloud task has no directory of records,
// which is no records and no error.
func TestNoRecordsDirectoryIsNoRecords(t *testing.T) {
	// Act
	records, err := Records(filepath.Join(t.TempDir(), "missing"))

	// Assert
	if err != nil || len(records) != 0 {
		t.Errorf("Records = %+v, %v; want none", records, err)
	}
}

// A corrupt record is named in the error, and every record that can be read
// still comes back, so one bad file never leaves the other tasks unwatched.
func TestACorruptRecordIsNamedAndTheOthersAreStillRead(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	if err := Save(stateDir, recordOf("task-a")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(stateDir), "task-b.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	records, err := Records(stateDir)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "task-b.json") {
		t.Errorf("Records error = %v, want one naming task-b.json", err)
	}
	if len(records) != 1 || records[0].Task != "task-a" {
		t.Errorf("Records = %+v, want task-a still read", records)
	}
}

// Save refuses a record that no place could have made, and writes nothing.
func TestSaveRefusesAnInvalidRecordAndWritesNothing(t *testing.T) {
	for name, spoil := range map[string]func(*Record){
		"a task that is not a task id": func(r *Record) { r.Task = "../escape" },
		"an empty task":                func(r *Record) { r.Task = "" },
		"a place that is only cloud":   func(r *Record) { r.Place = fleetlink.Cloud },
		"an unknown place":             func(r *Record) { r.Place = "elsewhere" },
		"an unknown state":             func(r *Record) { r.State = "dancing" },
		"a limit of zero minutes":      func(r *Record) { r.LimitMinutes = 0 },
		"no start time":                func(r *Record) { r.Started = time.Time{} },
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			stateDir := t.TempDir()
			record := recordOf("task-a")
			spoil(&record)

			// Act
			err := Save(stateDir, record)

			// Assert
			if err == nil {
				t.Error("Save = nil, want a refusal")
			}
			if _, statErr := os.Stat(Dir(stateDir)); !os.IsNotExist(statErr) {
				t.Errorf("Save left %s behind: %v", Dir(stateDir), statErr)
			}
		})
	}
}

// Dir is the cloud-places folder of the state directory.
func TestRecordsLiveInTheCloudPlacesFolder(t *testing.T) {
	// Act
	dir := Dir(filepath.Join("state"))

	// Assert
	if want := filepath.Join("state", "cloud-places"); dir != want {
		t.Errorf("Dir = %q, want %q", dir, want)
	}
}

// Only a task that has not ended is watched, and only one still working
// counts against its place's budget: once its pull request is open its place
// has room again.
func TestARecordIsWatchedAndCountedByItsState(t *testing.T) {
	for state, c := range map[string]struct{ isWatched, isCounting bool }{
		StateStarting:    {true, true},
		StateWorking:     {true, true},
		StatePullRequest: {true, false},
		StateFailed:      {false, false},
		StateStopped:     {false, false},
		StateFinished:    {false, false},
	} {
		t.Run(state, func(t *testing.T) {
			// Arrange
			record := recordOf("task-a")
			record.State = state

			// Act
			isWatched, isCounting := record.IsWatched(), record.IsCounting()

			// Assert
			if isWatched != c.isWatched || isCounting != c.isCounting {
				t.Errorf("IsWatched, IsCounting = %v, %v; want %v, %v", isWatched, isCounting, c.isWatched, c.isCounting)
			}
		})
	}
}

// A place is named for the board and the status line the way the Overlord
// reads it, and anything else is its own word.
func TestPlaceNameSpeaksEachPlaceInWords(t *testing.T) {
	for place, want := range map[string]string{
		fleetlink.ClaudeCloud:  "Claude cloud",
		fleetlink.CodexCloud:   "Codex cloud",
		fleetlink.GitHubRunner: "GitHub runner",
		"desk":                 "desk",
		"":                     "",
	} {
		t.Run(place, func(t *testing.T) {
			// Act
			name := PlaceName(place)

			// Assert
			if name != want {
				t.Errorf("PlaceName(%q) = %q, want %q", place, name, want)
			}
		})
	}
}

// The title and project a start fills in are kept in the record's file, and
// a record that has neither writes neither.
func TestARecordKeepsItsTitleAndProject(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	record := recordOf("task-a")
	record.Title, record.Project = "Fix the total", "demo"
	bare := recordOf("task-b")

	// Act
	errTitled, errBare := Save(stateDir, record), Save(stateDir, bare)
	records, err := Records(stateDir)
	data, readErr := os.ReadFile(filepath.Join(Dir(stateDir), "task-b.json"))

	// Assert
	if errTitled != nil || errBare != nil || err != nil || readErr != nil {
		t.Fatalf("Save, Save, Records, ReadFile = %v, %v, %v, %v", errTitled, errBare, err, readErr)
	}
	if len(records) != 2 || records[0].Title != "Fix the total" || records[0].Project != "demo" {
		t.Errorf("Records = %+v, want task-a with its title and project", records)
	}
	if strings.Contains(string(data), "title") || strings.Contains(string(data), "project") {
		t.Errorf("a record with neither title nor project wrote %s", data)
	}
}

// A task is shown until a day after it ended: one still watched always, a
// failed or stopped one for a day after its end, a finished one never.
func TestARecordIsShownUntilADayAfterItEnded(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ended := func(state string, ago time.Duration) Record {
		record := recordOf("task-a")
		record.State, record.Ended = state, now.Add(-ago)
		return record
	}
	working := recordOf("task-a")
	noEnd := recordOf("task-a")
	noEnd.State = StateFailed
	for name, c := range map[string]struct {
		record  Record
		isShown bool
	}{
		"working":                  {working, true},
		"failed an hour ago":       {ended(StateFailed, time.Hour), true},
		"stopped a day ago":        {ended(StateStopped, 24*time.Hour), false},
		"failed two days ago":      {ended(StateFailed, 48*time.Hour), false},
		"finished a minute ago":    {ended(StateFinished, time.Minute), false},
		"failed with no end noted": {noEnd, false},
	} {
		t.Run(name, func(t *testing.T) {
			if isShown := c.record.IsShown(now); isShown != c.isShown {
				t.Errorf("IsShown = %v, want %v", isShown, c.isShown)
			}
		})
	}
}

// A record a place could not have made, such as one edited by hand, is named
// as unreadable and never shown half-read, while the others are still read.
func TestRecordsNamesARecordNoPlaceCouldHaveMade(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	if err := Save(stateDir, recordOf("task-a")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(stateDir), "task-b.json"), []byte(`{"task":"task-b","place":"cloud","state":"working","limit_minutes":180,"started":"2026-12-04T12:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	records, err := Records(stateDir)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "task-b.json") {
		t.Errorf("Records error = %v, want one naming task-b.json", err)
	}
	if len(records) != 1 || records[0].Task != "task-a" {
		t.Errorf("Records = %+v, want task-a alone", records)
	}
}

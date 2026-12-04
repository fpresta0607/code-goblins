package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// statusCloudRecord is a valid record of a task at a cloud place.
func statusCloudRecord(task, place, state string) cloudplace.Record {
	started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	return cloudplace.Record{Task: task, Place: place, Run: "1", Repository: "owner/demo", Started: started, Moved: started, LimitMinutes: 180, State: state}
}

const statusBoardLines = "  status  CEO supervising · 2 goblins working · 3 waiting on you\n  pid     4242\n"

// goblins status counts the tasks at cloud places the supervisor still
// watches by place, in the order claude-cloud, codex-cloud, github-runner,
// and names each with its state and the pull request it opened. A task that
// finished is not named.
func TestGoblinsStatusNamesTheTasksAtCloudPlaces(t *testing.T) {
	// Arrange
	f, _ := newCommandFixture(t)
	board := fakeBoard(t, busySnapshot)
	f.record(board)
	pulled := statusCloudRecord("task-d", fleetlink.GitHubRunner, cloudplace.StatePullRequest)
	pulled.PullRequest = "https://github.com/owner/demo/pull/9"
	for _, record := range []cloudplace.Record{
		statusCloudRecord("task-a", fleetlink.GitHubRunner, cloudplace.StateWorking),
		statusCloudRecord("task-b", fleetlink.CodexCloud, cloudplace.StateStarting),
		statusCloudRecord("task-c", fleetlink.ClaudeCloud, cloudplace.StateWorking),
		pulled,
		statusCloudRecord("task-e", fleetlink.ClaudeCloud, cloudplace.StateFinished),
	} {
		if err := cloudplace.Save(f.home.State, record); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	exit, stdout, stderr := f.command("status")

	// Assert
	want := "  board   " + board + "\n" + statusBoardLines +
		"  cloud   4 tasks: Claude cloud 1, Codex cloud 1, GitHub runner 2\n" +
		"          task-a in GitHub runner, working\n" +
		"          task-b in Codex cloud, starting\n" +
		"          task-c in Claude cloud, working\n" +
		"          task-d in GitHub runner, pull-request, https://github.com/owner/demo/pull/9\n"
	if exit != 0 || stdout != want {
		t.Errorf("exit=%d stdout=%q stderr=%q, want %q", exit, stdout, stderr, want)
	}
}

// goblins status says nothing of cloud places when no task is at one, or
// every one finished.
func TestGoblinsStatusSaysNothingOfCloudPlacesWithNoTasksAtOne(t *testing.T) {
	// Arrange
	f, _ := newCommandFixture(t)
	board := fakeBoard(t, busySnapshot)
	f.record(board)
	if err := cloudplace.Save(f.home.State, statusCloudRecord("task-a", fleetlink.ClaudeCloud, cloudplace.StateFinished)); err != nil {
		t.Fatal(err)
	}

	// Act
	exit, stdout, stderr := f.command("status")

	// Assert
	if want := "  board   " + board + "\n" + statusBoardLines; exit != 0 || stdout != want {
		t.Errorf("exit=%d stdout=%q stderr=%q, want %q", exit, stdout, stderr, want)
	}
}

// A task that failed or was stopped is still named, with its state, for a
// day after it ended, and one task reads as one; after that day it is gone.
func TestGoblinsStatusNamesAFailedOrStoppedCloudTaskForADay(t *testing.T) {
	for _, c := range []struct {
		state   string
		ago     time.Duration
		isNamed bool
	}{
		{cloudplace.StateFailed, time.Hour, true},
		{cloudplace.StateStopped, time.Hour, true},
		{cloudplace.StateFailed, 48 * time.Hour, false},
	} {
		t.Run(fmt.Sprintf("%s %s ago", c.state, c.ago), func(t *testing.T) {
			// Arrange
			f, _ := newCommandFixture(t)
			now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
			f.runtime.now = func() time.Time { return now }
			board := fakeBoard(t, busySnapshot)
			f.record(board)
			record := statusCloudRecord("task-a", fleetlink.CodexCloud, c.state)
			record.Ended = now.Add(-c.ago)
			if err := cloudplace.Save(f.home.State, record); err != nil {
				t.Fatal(err)
			}

			// Act
			exit, stdout, stderr := f.command("status")

			// Assert
			want := "  board   " + board + "\n" + statusBoardLines
			if c.isNamed {
				want += "  cloud   1 task: Codex cloud 1\n" + "          task-a in Codex cloud, " + c.state + "\n"
			}
			if exit != 0 || stdout != want {
				t.Errorf("exit=%d stdout=%q stderr=%q, want %q", exit, stdout, stderr, want)
			}
		})
	}
}

// A record that cannot be read is named on the cloud line, and the exit code
// stays what the supervisor's own state makes it.
func TestGoblinsStatusNamesAnUnreadableCloudRecordWithoutChangingTheExit(t *testing.T) {
	// Arrange
	f, _ := newCommandFixture(t)
	f.record(fakeBoard(t, busySnapshot))
	bad := filepath.Join(cloudplace.Dir(f.home.State), "bad.json")
	if err := os.MkdirAll(filepath.Dir(bad), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	exit, stdout, stderr := f.command("status")

	// Assert
	if exit != 0 || !strings.Contains(stdout, "  cloud   unreadable: cloudplace: ") || !strings.Contains(stdout, "bad.json") {
		t.Errorf("exit=%d stdout=%q stderr=%q, want the unreadable file named and exit 0", exit, stdout, stderr)
	}
}

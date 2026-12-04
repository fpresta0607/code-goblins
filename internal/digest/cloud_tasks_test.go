package digest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/home"
)

// cloudDigestRecord is a valid record of a task at a cloud place.
func cloudDigestRecord(task, place, state string) cloudplace.Record {
	started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	return cloudplace.Record{Task: task, Place: place, Run: "1", Repository: "owner/demo", Started: started, Moved: started, LimitMinutes: 180, State: state}
}

// fleetStateOf is the FLEET STATE section of the long digest of h.
func fleetStateOf(t *testing.T, h home.Home) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out := buf.String()
	return out[strings.Index(out, "== FLEET STATE =="):strings.Index(out, "== ORPHANS ==")]
}

// The long digest counts the tasks the supervisor still watches at cloud
// places, by place in the order claude-cloud, codex-cloud, github-runner, on
// the line after the queue it counts, and leaves out a task that ended.
func TestComposeCountsTheTasksAtCloudPlaces(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte("## Queued\n- [ ] q1 - A queued row\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, record := range []cloudplace.Record{
		cloudDigestRecord("task-a", fleetlink.GitHubRunner, cloudplace.StateWorking),
		cloudDigestRecord("task-b", fleetlink.ClaudeCloud, cloudplace.StateStarting),
		cloudDigestRecord("task-c", fleetlink.GitHubRunner, cloudplace.StatePullRequest),
		cloudDigestRecord("task-d", fleetlink.CodexCloud, cloudplace.StateFinished),
		cloudDigestRecord("task-e", fleetlink.ClaudeCloud, cloudplace.StateFailed),
	} {
		if err := cloudplace.Save(h.State, record); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	fleet := fleetStateOf(t, h)

	// Assert
	if !strings.Contains(fleet, "Cloud tasks: 3 (claude-cloud 1, github-runner 2)\n") {
		t.Errorf("FLEET STATE does not count the tasks at cloud places:\n%s", fleet)
	}
	if strings.Index(fleet, "Cloud tasks:") < strings.Index(fleet, "- [ ] q1 - A queued row") {
		t.Errorf("FLEET STATE puts the cloud line before the queue it follows:\n%s", fleet)
	}
}

// With no task at a cloud place the digest says nothing of them.
func TestComposeSaysNothingOfCloudTasksWhenNoneIsWatched(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	if err := cloudplace.Save(h.State, cloudDigestRecord("task-a", fleetlink.CodexCloud, cloudplace.StateFinished)); err != nil {
		t.Fatal(err)
	}

	// Act
	fleet := fleetStateOf(t, h)

	// Assert
	if strings.Contains(fleet, "Cloud tasks:") {
		t.Errorf("FLEET STATE speaks of cloud tasks when none is watched:\n%s", fleet)
	}
}

// A record that cannot be read is named, cut as the backlog's error is, so
// the CEO does not take an unwatched task for none.
func TestComposeNamesAnUnreadableCloudRecord(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	bad := filepath.Join(cloudplace.Dir(h.State), strings.Repeat("x", 100)+".json")
	if err := os.MkdirAll(filepath.Dir(bad), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	fleet := fleetStateOf(t, h)

	// Assert
	line := ""
	for _, candidate := range strings.Split(fleet, "\n") {
		if strings.HasPrefix(candidate, "Cloud tasks: ") {
			line = candidate
		}
	}
	if !strings.HasPrefix(line, "Cloud tasks: UNREADABLE (cloudplace: ") || !strings.HasSuffix(line, "...)") || len(line) > len("Cloud tasks: UNREADABLE ()")+briefErrorWidth+len("...") {
		t.Errorf("the cloud line is %q, want UNREADABLE with the error cut to %d bytes", line, briefErrorWidth)
	}
}

// Several unreadable records still make one line, so the fleet state keeps
// one fact to a line and nothing spills onto a line of its own.
func TestComposeNamesSeveralUnreadableCloudRecordsOnOneLine(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	if err := os.MkdirAll(cloudplace.Dir(h.State), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(cloudplace.Dir(h.State), name), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	fleet := fleetStateOf(t, h)

	// Assert
	cloudLines := 0
	for _, line := range strings.Split(fleet, "\n") {
		if strings.HasPrefix(line, "cloudplace: ") {
			t.Errorf("an unreadable record spills onto a line of its own: %q", line)
		}
		if strings.HasPrefix(line, "Cloud tasks: UNREADABLE (cloudplace: ") {
			cloudLines++
		}
	}
	if cloudLines != 1 {
		t.Errorf("the fleet state %q has %d cloud lines, want one", fleet, cloudLines)
	}
}

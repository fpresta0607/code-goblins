package janitor

import (
	"context"
	"os"
	"strings"
	"testing"
)

// When a folder the fleet's working folders are in cannot be listed, nothing
// says which of them are still there, so no conversation goes, and the sweep
// says why: a finished task's old conversation, which would go, stays.
func TestSweepRemovesNoConversationWhenAWorkingFoldersRootCannotBeListed(t *testing.T) {
	// Arrange
	f := newConversationFixture(t)
	place := f.conversation(t, "claude", f.worktree("done-task"), "0b7a1c2d-0000-4000-8000-000000000010", true)
	if err := os.MkdirAll(f.gateWorktrees, 0o755); err != nil {
		t.Fatal(err)
	}
	denyListing(t, f.gateWorktrees)

	// Act
	record := Sweep(context.Background(), f.config(t))

	// Assert
	if !exists(place) {
		t.Errorf("a conversation was removed while a working folders' root could not be listed; removed %+v", record.Removed)
	}
	if notes := strings.Join(record.Notes, "\n"); !strings.Contains(notes, "no harness conversation was removed") {
		t.Errorf("notes = %q, want why none was removed", notes)
	}
}

// A harness holding a conversation of the fleet's the sweep could not read is
// flagged as holding at least what could be counted, while one read whole is
// not flagged.
func TestSweepFlagsAHarnessWhoseConversationsCouldNotAllBeRead(t *testing.T) {
	// Arrange
	f := newConversationFixture(t)
	denyListing(t, f.conversation(t, "claude", f.worktree("held-task"), "0b7a1c2d-0000-4000-8000-000000000011", false))
	f.conversation(t, "pi", f.worktree("held-task"), "0b7a1c2d-0000-4000-8000-000000000012", false)

	// Act
	record := Sweep(context.Background(), f.config(t, f.task("held-task")))

	// Assert
	if claude := record.Buckets.Harnesses["claude"]; !claude.IsIncomplete {
		t.Errorf("claude = %+v, want it flagged as not all read", claude)
	}
	if pi := record.Buckets.Harnesses["pi"]; pi.IsIncomplete || pi.Conversations == 0 {
		t.Errorf("pi = %+v, want its conversation measured whole", pi)
	}
}

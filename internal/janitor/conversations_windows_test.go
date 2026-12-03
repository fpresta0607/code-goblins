package janitor

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// When a folder the fleet's working folders are in cannot be listed, nothing
// says which of them are still there, so no conversation goes, and the sweep
// says why: a finished task's old conversation, which would go, stays.
func TestSweepRemovesNoConversationWhenAWorkingFoldersRootCannotBeListed(t *testing.T) {
	for _, harness := range []string{"claude", "pi", "codex", "codex archived"} {
		t.Run(harness, func(t *testing.T) {
			// Arrange
			f := newConversationFixture(t)
			place := f.conversation(t, harness, f.worktree("done-task"), "0b7a1c2d-0000-4000-8000-000000000010", true)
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
		})
	}
}

// A harness holding a conversation of the fleet's the sweep could not read is
// flagged as holding at least what could be counted, while one read whole is
// not flagged. A conversation folder holding a link stops the conversations'
// count though the harness's size walk, which skips links, reads it whole.
func TestSweepFlagsAHarnessReadInPart(t *testing.T) {
	cases := map[string]func(t *testing.T, conversation string){
		"unlisted": func(t *testing.T, conversation string) {
			denyListing(t, conversation)
		},
		// mklink cannot reach past 260 characters, which the conversation's
		// folder, named for a working folder under a second temporary folder,
		// passes under a long temporary root, so the junction is made at a
		// short path and moved in.
		"linked": func(t *testing.T, conversation string) {
			short := filepath.Join(t.TempDir(), "l")
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", short, t.TempDir()).CombinedOutput(); err != nil {
				t.Fatalf("mklink /J: %v: %s", err, out)
			}
			if err := os.Rename(short, filepath.Join(conversation, "linked")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, unreadable := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newConversationFixture(t)
			unreadable(t, f.conversation(t, "claude", f.worktree("held-task"), "0b7a1c2d-0000-4000-8000-000000000011", false))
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
		})
	}
}

// A conversation that would go but that a process holds open stays, and the
// sweep records it as kept with why, never as removed.
func TestSweepKeepsAConversationItCannotRemove(t *testing.T) {
	for _, harness := range []string{"claude", "pi", "codex", "codex archived"} {
		t.Run(harness, func(t *testing.T) {
			// Arrange
			f := newConversationFixture(t)
			place := f.conversation(t, harness, f.worktree("done-task"), "0b7a1c2d-0000-4000-8000-000000000013", true)
			var session string
			if err := filepath.WalkDir(place, func(path string, entry fs.DirEntry, err error) error {
				if err == nil && entry.Type().IsRegular() {
					session = path
				}
				return err
			}); err != nil || session == "" {
				t.Fatalf("no session file in %s: %v", place, err)
			}
			held, err := os.Open(session)
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()

			// Act
			record := Sweep(context.Background(), f.config(t))

			// Assert
			if !exists(place) {
				t.Fatalf("%s went while a process held it open", place)
			}
			if slices.ContainsFunc(record.Removed, func(item Item) bool { return item.Path == place }) {
				t.Errorf("removed %+v, want %s not recorded as removed", record.Removed, place)
			}
			if !slices.ContainsFunc(record.Kept, func(item Item) bool {
				return item.Kind == "conversation" && item.Path == place && item.Bytes > 0 && item.Detail != ""
			}) {
				t.Errorf("kept %+v, want %s recorded as kept with its size and why", record.Kept, place)
			}
		})
	}
}

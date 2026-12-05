package supervisor

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// TestATurnNoHookEndedIsNoLongerActiveInTheSnapshot is a turn Claude Code
// ended without running a hook: a usage limit's reply or a failed request's,
// which it writes itself in the model's place, or the Overlord's interrupt.
// The session's last report still says the turn runs, so the supervisor reads
// the end from the session's conversation and the snapshot says the turn
// ended, for a goblin and for the CEO alike, while a report of work that went
// on after the end still says it runs (#2298).
func TestATurnNoHookEndedIsNoLongerActiveInTheSnapshot(t *testing.T) {
	ownReply := func(stamp, text string) string {
		return `{"type":"assistant","uuid":"s1","timestamp":"` + stamp + `","isApiErrorMessage":true,"message":{"id":"notice_1","model":"<synthetic>","role":"assistant","stop_reason":"stop_sequence","content":[{"type":"text","text":"` + text + `"}],"usage":{"input_tokens":0,"output_tokens":0}}}`
	}
	usageLimit := func(stamp string) string {
		return ownReply(stamp, "You've hit your weekly limit · resets 9am (America/Chicago)")
	}
	failedRequest := func(stamp string) string { return ownReply(stamp, "API Error: 529 Overloaded") }
	interrupt := func(stamp string) string {
		return `{"type":"user","uuid":"i1","timestamp":"` + stamp + `","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`
	}
	for name, tc := range map[string]struct {
		role     string
		ending   func(stamp string) string
		reported time.Duration
		want     string
	}{
		"a goblin's usage-limit reply":               {"goblin", usageLimit, -30 * time.Second, "settled"},
		"a goblin's failed request's reply":          {"goblin", failedRequest, -30 * time.Second, "settled"},
		"a goblin's interrupt":                       {"goblin", interrupt, -30 * time.Second, "interrupted"},
		"the CEO's usage-limit reply":                {"ceo", usageLimit, -30 * time.Second, "settled"},
		"a report of work that went on after it":     {"goblin", usageLimit, -5 * time.Second, "active"},
		"a CEO report of work that went on after it": {"ceo", interrupt, -5 * time.Second, "active"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange: the turn's prompt a minute ago, its end ten seconds ago,
			// and the session's own last report that the turn runs.
			store, h := testStore(t)
			userHome := t.TempDir()
			now := time.Now().UTC()
			session := "limited-conversation"
			folder := h.Root
			node := Session{ID: "claude/" + session, NativeID: session, Harness: "claude", Role: tc.role, Phase: "active", UpdatedAt: now.Add(tc.reported)}
			if tc.role == "goblin" {
				folder = t.TempDir()
				meta := state.TaskMeta{ID: "limited", Project: folder, Worktree: folder, Harness: "claude", Mode: "direct-PR", Kind: "ship", Backend: "native", SpawnGen: "g1"}
				if err := state.WriteTaskMeta(h.State, meta); err != nil {
					t.Fatal(err)
				}
				node.TaskID, node.Generation = meta.ID, meta.SpawnGen
				store.db.TaskSessions[meta.ID] = node.ID
			}
			writeFile(t, filepath.Join(userHome, ".claude", "projects", fleettree.ClaudeProjectFolder(folder), session+".jsonl"), strings.Join([]string{
				`{"type":"user","uuid":"u1","timestamp":"` + now.Add(-time.Minute).Format(time.RFC3339Nano) + `","message":{"role":"user","content":"Fix the card"}}`,
				tc.ending(now.Add(-10 * time.Second).Format(time.RFC3339Nano)),
			}, "\n")+"\n")
			store.db.Sessions[node.ID] = node
			if err := store.save(); err != nil {
				t.Fatal(err)
			}
			service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}

			// Act
			service.cycle(t.Context(), true)

			// Assert
			snapshot, err := service.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			at := slices.IndexFunc(snapshot.Sessions, func(each Session) bool { return each.ID == node.ID })
			if at < 0 {
				t.Fatalf("the snapshot holds no session %s", node.ID)
			}
			if got := snapshot.Sessions[at].Phase; got != tc.want {
				t.Fatalf("the snapshot says the session is %q; want %q", got, tc.want)
			}
		})
	}
}

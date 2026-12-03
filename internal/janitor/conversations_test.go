package janitor

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/reap"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// conversationFixture is a sweep fixture with a data folder for each harness
// and a gate home whose worktrees hold its runs' checkouts.
type conversationFixture struct {
	*sweepFixture
	claude, codex, pi, gateWorktrees string
}

func newConversationFixture(t *testing.T) conversationFixture {
	t.Helper()
	profile := t.TempDir()
	return conversationFixture{
		sweepFixture:  newSweepFixture(t),
		claude:        filepath.Join(profile, ".claude"),
		codex:         filepath.Join(profile, ".codex"),
		pi:            filepath.Join(profile, ".pi", "agent"),
		gateWorktrees: filepath.Join(profile, ".no-mistakes", "worktrees"),
	}
}

func (f conversationFixture) config(t *testing.T, tasks ...reap.Task) Config {
	t.Helper()
	cfg := f.sweepFixture.config(reap.Inventory{Tasks: tasks, Processes: []reap.Process{selfProcess(t)}})
	cfg.GateWorktrees = []string{f.gateWorktrees}
	cfg.Harnesses = []HarnessHome{{Harness: "claude", Path: f.claude}, {Harness: "codex", Path: f.codex}, {Harness: "pi", Path: f.pi}}
	return cfg
}

// worktree is a task's worktree under the home's worktrees folder.
func (f conversationFixture) worktree(id string) string {
	return filepath.Join(f.home.Worktrees(), "app", id)
}

// extra is a task's extra worktree, in another project than its worktree, so
// no name its worktree gives covers it.
func (f conversationFixture) extra(id string) string {
	return filepath.Join(f.home.Worktrees(), "web", id)
}

// task is a task the home records, live or paused alike: its record is what
// keeps its conversation, whether or not its worktree is still there.
func (f conversationFixture) task(id string) reap.Task {
	return reap.Task{ID: id, Meta: state.TaskMeta{ID: id, Worktree: f.worktree(id), Extras: []string{f.extra(id)}, Scratch: filepath.Join(f.home.Scratch(), id)}}
}

// conversation writes a conversation held in cwd for session, in the harness's
// own layout, and ages it when old, returning the place the sweep removes.
// "codex archived" is a rollout Codex moved to its archived_sessions.
func (f conversationFixture) conversation(t *testing.T, harness, cwd, session string, old bool) string {
	t.Helper()
	var path, place string
	content := `{"type":"user"}` + "\n"
	rollout := "rollout-2026-11-20T10-00-00-" + session + ".jsonl"
	switch harness {
	case "claude":
		place = filepath.Join(f.claude, "projects", fleettree.ClaudeProjectFolder(cwd))
		path = filepath.Join(place, session+".jsonl")
	case "pi":
		place = filepath.Join(f.pi, "sessions", fleettree.PiSessionFolder(cwd))
		path = filepath.Join(place, "2026-11-20T10-00-00-000Z_"+session+".jsonl")
	case "codex", "codex archived":
		path = filepath.Join(f.codex, "sessions", "2026", "11", "20", rollout)
		if harness == "codex archived" {
			path = filepath.Join(f.codex, "archived_sessions", rollout)
		}
		place = path
		content = `{"type":"session_meta","payload":{"id":"` + session + `","cwd":"` + strings.ReplaceAll(cwd, `\`, `\\`) + `"}}` + "\n"
	default:
		t.Fatalf("no harness %s", harness)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if old {
		ago := time.Now().Add(-8 * 24 * time.Hour)
		if err := os.Chtimes(path, ago, ago); err != nil {
			t.Fatal(err)
		}
		if place != path {
			if err := os.Chtimes(place, ago, ago); err != nil {
				t.Fatal(err)
			}
		}
	}
	return place
}

// A finished task's conversation goes once nothing in it was written for
// conversation_days, in every harness, while a live or paused task's, a
// recent one, one whose working folder is still there, and one held outside
// the fleet's folders, as the Overlord's own, stay however old (#3025).
func TestSweepKeepsHarnessConversationsToTheFleetsRetention(t *testing.T) {
	cases := []struct {
		name         string
		cwd          func(f conversationFixture) string
		isOld        bool
		isLiveTask   bool
		isFolderMade bool
		shouldGo     bool
	}{
		{name: "a finished task's, old", cwd: func(f conversationFixture) string { return f.worktree("done-task") }, isOld: true, shouldGo: true},
		{name: "a finished task's, in a folder inside its worktree", cwd: func(f conversationFixture) string { return filepath.Join(f.worktree("done-task"), "frontend") }, isOld: true, shouldGo: true},
		{name: "a finished task's scratch, old", cwd: func(f conversationFixture) string { return filepath.Join(f.home.Scratch(), "done-task") }, isOld: true, shouldGo: true},
		{name: "a finished gate run's, old", cwd: func(f conversationFixture) string { return filepath.Join(f.gateWorktrees, "a1", "run-1") }, isOld: true, shouldGo: true},
		{name: "a finished task's, recent", cwd: func(f conversationFixture) string { return f.worktree("done-task") }, shouldGo: false},
		{name: "a live or paused task's, old", cwd: func(f conversationFixture) string { return f.worktree("held-task") }, isOld: true, isLiveTask: true, shouldGo: false},
		{name: "a live or paused task's, in a folder inside its worktree", cwd: func(f conversationFixture) string { return filepath.Join(f.worktree("held-task"), "frontend") }, isOld: true, isLiveTask: true, shouldGo: false},
		{name: "a live or paused task's scratch, old", cwd: func(f conversationFixture) string { return filepath.Join(f.home.Scratch(), "held-task") }, isOld: true, isLiveTask: true, shouldGo: false},
		{name: "a live or paused task's extra worktree, old", cwd: func(f conversationFixture) string { return f.extra("held-task") }, isOld: true, isLiveTask: true, shouldGo: false},
		{name: "a gate run's whose checkout is still there", cwd: func(f conversationFixture) string { return filepath.Join(f.gateWorktrees, "a1", "run-2") }, isOld: true, isFolderMade: true, shouldGo: false},
		{name: "a worktree no task records that is still there", cwd: func(f conversationFixture) string { return f.worktree("stray") }, isOld: true, isFolderMade: true, shouldGo: false},
		{name: "the Overlord's own checkout", cwd: func(f conversationFixture) string { return f.project }, isOld: true, shouldGo: false},
	}
	for _, harness := range []string{"claude", "pi", "codex", "codex archived"} {
		for _, tc := range cases {
			t.Run(harness+"/"+tc.name, func(t *testing.T) {
				// Arrange
				f := newConversationFixture(t)
				cwd := tc.cwd(f)
				if tc.isFolderMade {
					folder(t, cwd, false)
				}
				var tasks []reap.Task
				if tc.isLiveTask {
					tasks = append(tasks, f.task("held-task"))
				}
				place := f.conversation(t, harness, cwd, "0b7a1c2d-0000-4000-8000-000000000001", tc.isOld)

				// Act
				record := Sweep(context.Background(), f.config(t, tasks...))

				// Assert
				if isGone := !exists(place); isGone != tc.shouldGo {
					t.Fatalf("removed = %v, want %v; removed %+v, notes %v", isGone, tc.shouldGo, record.Removed, record.Notes)
				}
				isReported := slices.ContainsFunc(record.Removed, func(item Item) bool {
					return item.Kind == "conversation" && item.Path == place && item.Bytes > 0
				})
				if isReported != tc.shouldGo {
					t.Errorf("removed = %+v, want %s reported with its size: %v", record.Removed, place, tc.shouldGo)
				}
			})
		}
	}
}

// A task the home records resumes the conversation its record names, which
// stays wherever it was held: a goblin can be relaunched in a folder that is
// not the one it began in.
func TestSweepKeepsTheConversationATaskRecordResumes(t *testing.T) {
	for _, harness := range []string{"claude", "pi", "codex", "codex archived"} {
		t.Run(harness, func(t *testing.T) {
			// Arrange
			f := newConversationFixture(t)
			const session = "0b7a1c2d-0000-4000-8000-000000000002"
			place := f.conversation(t, harness, f.worktree("the-task-before-a-move"), session, true)
			if err := state.WriteConversation(f.home.State, state.Conversation{ID: "held-task", Harness: harness, Session: session}); err != nil {
				t.Fatal(err)
			}

			// Act
			record := Sweep(context.Background(), f.config(t, f.task("held-task")))

			// Assert
			if !exists(place) {
				t.Errorf("the conversation a task resumes was removed; removed %+v", record.Removed)
			}
		})
	}
}

// When a task record, or a folder that decides whose a conversation is,
// cannot be read, nothing says whose it is, so none goes, and the sweep says
// why: a finished task's old conversation, which would go, stays.
func TestSweepRemovesNoConversationWhenWhatKeepsOneCannotBeRead(t *testing.T) {
	cases := map[string]func(t *testing.T, f conversationFixture, cfg *Config){
		"a task record": func(t *testing.T, f conversationFixture, cfg *Config) {
			cfg.Inventory.UnreadableTasks = []string{"torn-task"}
		},
		"the conversation record of a task, which may name the session it resumes": func(t *testing.T, f conversationFixture, cfg *Config) {
			cfg.Inventory.Tasks = append(cfg.Inventory.Tasks, f.task("held-task"))
			path := state.ConversationPath(f.home.State, "held-task")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{torn"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"the scratch folder of a task an older build spawned, which no valid id names": func(t *testing.T, f conversationFixture, cfg *Config) {
			cfg.Inventory.Tasks = append(cfg.Inventory.Tasks, reap.Task{ID: "../held-task", Meta: state.TaskMeta{ID: "../held-task", Worktree: f.worktree("held-task")}})
		},
	}
	for _, harness := range []string{"claude", "pi", "codex", "codex archived"} {
		for name, unreadable := range cases {
			t.Run(harness+"/"+name, func(t *testing.T) {
				// Arrange
				f := newConversationFixture(t)
				place := f.conversation(t, harness, f.worktree("done-task"), "0b7a1c2d-0000-4000-8000-000000000003", true)
				cfg := f.config(t)
				unreadable(t, f, &cfg)

				// Act
				record := Sweep(context.Background(), cfg)

				// Assert
				if !exists(place) {
					t.Errorf("a conversation was removed while what keeps one could not all be read; removed %+v", record.Removed)
				}
				if notes := strings.Join(record.Notes, "\n"); !strings.Contains(notes, "no harness conversation was removed") {
					t.Errorf("notes = %q, want why none was removed", notes)
				}
			})
		}
	}
}

// The retention is the fleet's setting, conversation_days.
func TestSweepKeepsConversationsYoungerThanTheRetentionSet(t *testing.T) {
	// Arrange
	f := newConversationFixture(t)
	place := f.conversation(t, "claude", f.worktree("done-task"), "0b7a1c2d-0000-4000-8000-000000000004", true)
	cfg := f.config(t)
	cfg.Settings.ConversationDays = 30

	// Act
	Sweep(context.Background(), cfg)

	// Assert
	if !exists(place) {
		t.Errorf("an 8-day-old conversation was removed under a 30-day retention")
	}
}

// The janitor's record names each harness's data folder with its size, and the
// fleet's conversations it holds, so its growth shows before a cleanup is due.
func TestSweepMeasuresEachHarnessesDataAndTheFleetsConversations(t *testing.T) {
	// Arrange
	f := newConversationFixture(t)
	f.conversation(t, "claude", f.worktree("held-task"), "0b7a1c2d-0000-4000-8000-000000000005", false)
	f.conversation(t, "claude", f.project, "0b7a1c2d-0000-4000-8000-000000000006", false)
	f.conversation(t, "pi", f.worktree("held-task"), "0b7a1c2d-0000-4000-8000-000000000007", false)

	// Act
	record := Sweep(context.Background(), f.config(t, f.task("held-task")))

	// Assert
	claude := record.Buckets.Harnesses["claude"]
	if claude.Folder != f.claude || claude.Bytes <= claude.Conversations || claude.Conversations == 0 {
		t.Errorf("claude = %+v, want its folder, all it holds, and the fleet's conversations as less than all", claude)
	}
	if pi := record.Buckets.Harnesses["pi"]; pi.Conversations == 0 || pi.Bytes != pi.Conversations {
		t.Errorf("pi = %+v, want the fleet's conversation as all it holds", pi)
	}
	if codex, isMeasured := record.Buckets.Harnesses["codex"]; !isMeasured || codex.Bytes != 0 {
		t.Errorf("codex = %+v (%v), want a folder not made measured as holding nothing", codex, isMeasured)
	}
}

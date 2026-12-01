package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const (
	repeatingGoblin  = "cg-repeats"
	repeatingSession = "5b0c7e4e-2f1a-4c55-9d7e-3a1f00c0ffee"
	respawnedSession = "6c1d8f5f-3a2b-4d66-8e8f-4b2a11d0beef"
)

// failedCall is a Bash call and its result, failed or not, or no result yet
// while it runs.
type failedCall struct {
	command   string
	result    string
	isFailed  bool
	isRunning bool
}

// callTranscript is a stand-in Claude Code conversation in which the goblin
// made calls, one reply each, after one prompt.
func callTranscript(t *testing.T, worktree, session string, calls []failedCall) []byte {
	t.Helper()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var lines []string
	add := func(entry map[string]any) {
		at = at.Add(time.Second)
		entry["timestamp"] = at.Format(time.RFC3339Nano)
		entry["cwd"] = worktree
		entry["sessionId"] = session
		line, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(line))
	}
	add(map[string]any{"type": "user", "uuid": "prompt", "message": map[string]any{"role": "user", "content": "Make the tests pass"}})
	for index, call := range calls {
		id := fmt.Sprintf("toolu_%02d", index)
		add(map[string]any{"type": "assistant", "uuid": fmt.Sprintf("reply-%02d", index), "message": map[string]any{
			"id": fmt.Sprintf("msg_%02d", index), "model": "claude-opus-5-5", "role": "assistant",
			"content": []any{map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": call.command}}},
		}})
		if call.isRunning {
			continue
		}
		add(map[string]any{"type": "user", "uuid": fmt.Sprintf("result-%02d", index), "toolUseResult": call.result, "message": map[string]any{
			"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": call.result, "is_error": call.isFailed}},
		}})
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// appendCalls appends to the transcript at path what the goblin wrote after
// before, as Claude Code appends to its conversation.
func appendCalls(t *testing.T, path string, before, after []byte) {
	t.Helper()
	added, isAppended := bytes.CutPrefix(after, before)
	if !isAppended {
		t.Fatal("the later transcript does not begin with the earlier one")
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.Write(added); err != nil {
		t.Fatal(err)
	}
}

// conversationPath is where Claude Code keeps the session of the goblin
// working in worktree, under the stand-in user folder of s's reader.
func conversationPath(s *Service, worktree, session string) string {
	return filepath.Join(s.Options.Tree.Home, ".claude", "projects", claudeFolder(worktree), session+".jsonl")
}

// claudeFolder is the folder Claude Code keeps the conversations held in dir
// in: its path with every character that is not a letter or digit a dash.
func claudeFolder(dir string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, dir)
}

// repeatingFleet is a fleet whose one live goblin's conversation is the
// stand-in transcript of calls, read through a conversation reader of its
// own over a stand-in user folder, as the board reads one.
func repeatingFleet(t *testing.T, calls []failedCall) (*Service, home.Home, func(*Service)) {
	t.Helper()
	s, h := fleetService(t)
	userHome := t.TempDir()
	worktree := filepath.Join(t.TempDir(), "gb-"+repeatingGoblin)
	meta := state.TaskMeta{ID: repeatingGoblin, GoblinName: "Rerun", Project: filepath.Dir(worktree), Worktree: worktree, Harness: "claude", SpawnGen: "s1"}
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(userHome, ".claude", "projects", claudeFolder(worktree), repeatingSession+".jsonl")
	writeFile(t, transcript, string(callTranscript(t, worktree, repeatingSession, calls)))
	readThrough := func(s *Service) {
		s.Options.Tree = &fleettree.Reader{Home: userHome, Recorded: func(state.TaskMeta) string { return repeatingSession }}
	}
	readThrough(s)
	return s, h, readThrough
}

// repeatedCallWakes are the queued wakes that say a goblin repeated a call.
func repeatedCallWakes(t *testing.T, h home.Home) []wake.Record {
	t.Helper()
	var repeated []wake.Record
	for _, record := range fleetWakeRecords(t, h, "check") {
		if strings.HasPrefix(record.Detail, "repeated_call: ") {
			repeated = append(repeated, record)
		}
	}
	return repeated
}

func TestRepeatedCallsWakeTheCEOOnceAtTheThirdIdenticalFailure(t *testing.T) {
	// Arrange
	failing := failedCall{command: "go test ./internal/x", result: "--- FAIL: TestX (0.41s)\nFAIL\texit status 1", isFailed: true}
	s, h, _ := repeatingFleet(t, []failedCall{failing, failing, failing, failing})

	// Act
	for range 2 {
		if err := s.checkFleet(context.Background(), time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}

	// Assert
	wakes := repeatedCallWakes(t, h)
	if len(wakes) != 1 {
		t.Fatalf("repeated call wakes = %d, want exactly 1: %+v", len(wakes), wakes)
	}
	for _, words := range []string{"Rerun (" + repeatingGoblin + ")", "3 times", "Bash", "go test ./internal/x", "exit status 1"} {
		if !strings.Contains(wakes[0].Detail, words) {
			t.Errorf("wake %q does not name %q", wakes[0].Detail, words)
		}
	}
	if wakes[0].Key != repeatingGoblin {
		t.Errorf("wake key = %q, want the goblin's task", wakes[0].Key)
	}
}

func TestRepeatedCallsStreakInsideTheNewestPageIsNotWokenTwiceAcrossARestart(t *testing.T) {
	// Arrange
	failing := failedCall{command: "npm run build", result: "error TS2322: Type 'string' is not assignable", isFailed: true}
	s, h, readThrough := repeatingFleet(t, []failedCall{failing, failing, failing})
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	first := repeatedCallWakes(t, h)
	if len(first) != 1 {
		t.Fatalf("repeated call wakes before the restart = %d, want 1", len(first))
	}

	// Act: the CEO reads the wake, and a new supervisor counts the
	// conversation anew from its newest page.
	if err := wake.AckThrough(h.State, first[0].Seq); err != nil {
		t.Fatal(err)
	}
	restarted, _ := fleetService(t)
	restarted.Store.Home = h
	readThrough(restarted)
	for range 2 {
		now = now.Add(time.Minute)
		if err := restarted.checkFleet(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}

	// Assert
	pending, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range pending {
		if strings.HasPrefix(record.Detail, "repeated_call: ") {
			t.Fatalf("the restarted supervisor delivered the repeated call again: %+v", record)
		}
	}
}

func TestRepeatedCallsCountOnlyIdenticalFailures(t *testing.T) {
	failing := failedCall{command: "go test ./...", result: "FAIL\tgithub.com/o/r/x\t1.20s", isFailed: true}
	cases := []struct {
		name  string
		calls []failedCall
		want  int
	}{
		{"three identical failures", []failedCall{failing, failing, failing}, 1},
		{"a changed result resets the count", []failedCall{failing, failing, {command: failing.command, result: "FAIL\tgithub.com/o/r/y\t1.20s", isFailed: true}, failing}, 0},
		{"a success resets the count", []failedCall{failing, failing, {command: failing.command, result: "ok", isFailed: false}, failing, failing}, 0},
		{"only the time a run took changed", []failedCall{failing, {command: failing.command, result: "FAIL\tgithub.com/o/r/x\t3.75s", isFailed: true}, failing}, 1},
		{"another call between them keeps the count", []failedCall{failing, {command: "git diff", result: "", isFailed: false}, failing, failing}, 1},
		{"another command is another call", []failedCall{failing, failing, {command: "go test ./x", result: failing.result, isFailed: true}}, 0},
		{"six identical failures wake once", []failedCall{failing, failing, failing, failing, failing, failing}, 1},
		{"no calls", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, h, _ := repeatingFleet(t, tc.calls)

			// Act
			if err := s.checkFleet(context.Background(), time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)); err != nil {
				t.Fatal(err)
			}

			// Assert
			if got := len(repeatedCallWakes(t, h)); got != tc.want {
				t.Fatalf("repeated call wakes = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRepeatedCallsCountCallsAddedSinceTheLastReading(t *testing.T) {
	// Arrange
	failing := failedCall{command: "go build ./cmd/goblins", result: "undefined: x", isFailed: true}
	s, h, _ := repeatingFleet(t, []failedCall{failing, failing})
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if got := len(repeatedCallWakes(t, h)); got != 0 {
		t.Fatalf("repeated call wakes after two failures = %d, want 0", got)
	}
	meta, err := state.ReadTaskMeta(h.State, repeatingGoblin)
	if err != nil {
		t.Fatal(err)
	}

	// Act: the goblin fails the same way once more.
	appendCalls(t, conversationPath(s, meta.Worktree, repeatingSession),
		callTranscript(t, meta.Worktree, repeatingSession, []failedCall{failing, failing}),
		callTranscript(t, meta.Worktree, repeatingSession, []failedCall{failing, failing, failing}))
	now = now.Add(time.Minute)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}

	// Assert
	if got := len(repeatedCallWakes(t, h)); got != 1 {
		t.Fatalf("repeated call wakes after the third failure = %d, want 1", got)
	}
}

func TestRepeatedCallsCountACallReadWhileRunningOnceItFails(t *testing.T) {
	// Arrange: the third run of the failing test still runs at the first
	// reading.
	failing := failedCall{command: "go test ./internal/x", result: "--- FAIL: TestX (2.10s)", isFailed: true}
	running := failing
	running.isRunning = true
	s, h, _ := repeatingFleet(t, []failedCall{failing, failing, running})
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if got := len(repeatedCallWakes(t, h)); got != 0 {
		t.Fatalf("repeated call wakes while the third call runs = %d, want 0", got)
	}
	meta, err := state.ReadTaskMeta(h.State, repeatingGoblin)
	if err != nil {
		t.Fatal(err)
	}

	// Act: the third run fails the same way.
	appendCalls(t, conversationPath(s, meta.Worktree, repeatingSession),
		callTranscript(t, meta.Worktree, repeatingSession, []failedCall{failing, failing, running}),
		callTranscript(t, meta.Worktree, repeatingSession, []failedCall{failing, failing, failing}))
	now = now.Add(time.Minute)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}

	// Assert
	if got := len(repeatedCallWakes(t, h)); got != 1 {
		t.Fatalf("repeated call wakes after the third call failed = %d, want 1", got)
	}
}

func TestRepeatedCallsReadANewGenerationsConversation(t *testing.T) {
	// Arrange: generation s1 failed twice, and its goblin is spawned again
	// as s2 in a new conversation that fails three times.
	failing := failedCall{command: "go vet ./...", result: "vet: x.go:3:1: unreachable code", isFailed: true}
	s, h, _ := repeatingFleet(t, []failedCall{failing, failing})
	sessions := map[string]string{"s1": repeatingSession, "s2": respawnedSession}
	s.Options.Tree.Recorded = func(meta state.TaskMeta) string { return sessions[meta.SpawnGen] }
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	meta, err := state.ReadTaskMeta(h.State, repeatingGoblin)
	if err != nil {
		t.Fatal(err)
	}
	meta.SpawnGen = "s2"
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	writeFile(t, conversationPath(s, meta.Worktree, respawnedSession), string(callTranscript(t, meta.Worktree, respawnedSession, []failedCall{failing, failing, failing})))

	// Act
	now = now.Add(time.Minute)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}

	// Assert
	if got := len(repeatedCallWakes(t, h)); got != 1 {
		t.Fatalf("repeated call wakes after the new generation's third failure = %d, want 1", got)
	}
}

func TestRepeatedCallsAConversationUnreadForThreeReadingsIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a folder opens and reads as an empty file on Windows")
	}
	// Arrange: the goblin's conversation is a folder, which no reading reads.
	failing := failedCall{command: "make", result: "make: *** [all] Error 2", isFailed: true}
	s, h, _ := repeatingFleet(t, []failedCall{failing, failing, failing})
	meta, err := state.ReadTaskMeta(h.State, repeatingGoblin)
	if err != nil {
		t.Fatal(err)
	}
	transcript := conversationPath(s, meta.Worktree, repeatingSession)
	if err := os.Remove(transcript); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(transcript, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// Act
	var errs []error
	for range failingPasses {
		errs = append(errs, s.checkFleet(context.Background(), now))
		now = now.Add(time.Minute)
	}

	// Assert
	for reading, err := range errs[:failingPasses-1] {
		if err != nil {
			t.Fatalf("reading %d failed before %d unread readings: %v", reading+1, failingPasses, err)
		}
	}
	if last := errs[failingPasses-1]; last == nil || !strings.Contains(last.Error(), "read the calls of "+repeatingGoblin) {
		t.Fatalf("reading %d = %v, want the unread conversation of %s", failingPasses, last, repeatingGoblin)
	}

	// Act: the conversation reads again.
	if err := os.Remove(transcript); err != nil {
		t.Fatal(err)
	}
	writeFile(t, transcript, string(callTranscript(t, meta.Worktree, repeatingSession, []failedCall{failing, failing, failing})))
	err = s.checkFleet(context.Background(), now)

	// Assert
	if err != nil {
		t.Fatalf("reading the conversation again = %v, want no error", err)
	}
	if got := len(repeatedCallWakes(t, h)); got != 1 {
		t.Fatalf("repeated call wakes once the conversation reads = %d, want 1", got)
	}
}

func TestRepeatedCallsSkipAGoblinWithNoConversation(t *testing.T) {
	// Arrange
	s, h, _ := repeatingFleet(t, nil)
	s.Options.Tree = &fleettree.Reader{Home: t.TempDir(), Recorded: func(state.TaskMeta) string { return "" }}

	// Act
	err := s.checkFleet(context.Background(), time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if got := len(repeatedCallWakes(t, h)); got != 0 {
		t.Fatalf("repeated call wakes = %d, want 0", got)
	}
	if _, err := os.Stat(filepath.Join(h.State, "fleet-wakes.json")); err != nil {
		t.Fatalf("the reading kept nothing: %v", err)
	}
}

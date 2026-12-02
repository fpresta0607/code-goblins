package crewstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/state"
)

type fakeEndpoint struct {
	exists     bool
	busy       herdr.BusyState
	readErr    error
	structural bool
	structErr  error
}

func (f fakeEndpoint) Read(context.Context, state.TaskMeta) (bool, herdr.BusyState, error) {
	return f.exists, f.busy, f.readErr
}

func (f fakeEndpoint) Validate(context.Context, state.TaskMeta) (bool, error) {
	return f.structural, f.structErr
}

func writeMeta(t *testing.T, dir, id string, worktree string) {
	t.Helper()
	if err := state.WriteTaskMeta(dir, state.TaskMeta{
		ID:               id,
		Worktree:         worktree,
		Backend:          "herdr",
		HerdrSession:     "fleet",
		HerdrWorkspaceID: "ws",
		HerdrTabID:       "tab",
		HerdrPaneID:      "pane",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestResolveStatePrecedenceAndStructuralIdleGate(t *testing.T) {
	ctx := context.Background()
	t.Run("missing metadata", func(t *testing.T) {
		got, err := Resolve(ctx, t.TempDir(), "g1", fakeEndpoint{})
		if err != nil || got.State != Unknown || got.Source != SourceMetadata {
			t.Fatalf("Resolve = %+v, %v; want missing metadata unknown", got, err)
		}
	})
	t.Run("missing worktree", func(t *testing.T) {
		dir := t.TempDir()
		writeMeta(t, dir, "g1", filepath.Join(dir, "missing"))
		got, err := Resolve(ctx, dir, "g1", fakeEndpoint{})
		if err != nil || got.State != Unknown || got.Source != SourceMetadata {
			t.Fatalf("Resolve = %+v, %v; want missing worktree unknown", got, err)
		}
	})
	t.Run("unreadable endpoint never trusts status", func(t *testing.T) {
		dir := t.TempDir()
		worktree := filepath.Join(dir, "worktree")
		if err := os.Mkdir(worktree, 0o755); err != nil {
			t.Fatal(err)
		}
		writeMeta(t, dir, "g1", worktree)
		if err := state.AppendStatus(dir, "g1", "done: old success"); err != nil {
			t.Fatal(err)
		}
		got, err := Resolve(ctx, dir, "g1", fakeEndpoint{exists: true, busy: herdr.BusyUnknown, structural: true})
		if err != nil || got.State != Unknown || got.Source != SourceNone {
			t.Fatalf("Resolve = %+v, %v; want unknown without status fallback", got, err)
		}
	})
	t.Run("exact busy wins over status", func(t *testing.T) {
		dir := t.TempDir()
		worktree := filepath.Join(dir, "worktree")
		if err := os.Mkdir(worktree, 0o755); err != nil {
			t.Fatal(err)
		}
		writeMeta(t, dir, "g1", worktree)
		if err := state.AppendStatus(dir, "g1", "failed: old failure"); err != nil {
			t.Fatal(err)
		}
		got, err := Resolve(ctx, dir, "g1", fakeEndpoint{exists: true, busy: herdr.BusyWorking, structural: true})
		if err != nil || got.State != Working || got.Source != SourceEndpoint {
			t.Fatalf("Resolve = %+v, %v; want live working endpoint", got, err)
		}
	})
	t.Run("idle without structural match never trusts status", func(t *testing.T) {
		dir := t.TempDir()
		worktree := filepath.Join(dir, "worktree")
		if err := os.Mkdir(worktree, 0o755); err != nil {
			t.Fatal(err)
		}
		writeMeta(t, dir, "g1", worktree)
		if err := state.AppendStatus(dir, "g1", "done: old success"); err != nil {
			t.Fatal(err)
		}
		got, err := Resolve(ctx, dir, "g1", fakeEndpoint{exists: true, busy: herdr.BusyIdle})
		if err != nil || got.State != Unknown || got.Source != SourceNone {
			t.Fatalf("Resolve = %+v, %v; want structural mismatch unknown", got, err)
		}
	})
}

func TestResolveMapsStatusOnlyAfterExactStructuralIdle(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		line string
		want State
	}{
		{line: "working: active", want: Working},
		{line: "needs-decision: choose", want: Parked},
		{line: "blocked: missing input", want: Blocked},
		{line: "paused: vendor wait", want: Paused},
		{line: "done: shipped", want: Done},
		{line: "failed: test failure", want: Failed},
		// On 2026-10-13 fleet-view read Murray and Bernie as unknown while
		// the board showed what they waited on: goblins notify --waiting-on
		// writes waiting on <what>, which no state took.
		{line: "waiting on memory: scoped checks queued in the gate turn", want: Waiting},
		{line: "waiting on 01M4TK6QXR7F31S7EY3SFGKWF6: respond queued", want: Waiting},
		{line: "waiting on overlord: his sign-in", want: Waiting},
		{line: "resolved: stale decision", want: Unknown},
		{line: "unrecognized", want: Unknown},
	}
	for _, test := range tests {
		t.Run(test.line, func(t *testing.T) {
			dir := t.TempDir()
			worktree := filepath.Join(dir, "worktree")
			if err := os.Mkdir(worktree, 0o755); err != nil {
				t.Fatal(err)
			}
			writeMeta(t, dir, "g1", worktree)
			if err := state.AppendStatus(dir, "g1", test.line); err != nil {
				t.Fatal(err)
			}
			got, err := Resolve(ctx, dir, "g1", fakeEndpoint{exists: true, busy: herdr.BusyIdle, structural: true})
			if err != nil {
				t.Fatal(err)
			}
			if got.State != test.want || got.Source != SourceStatus {
				t.Errorf("Resolve = %+v, want state %q from status", got, test.want)
			}
		})
	}
}

func TestParseStatusLineAndFoldOpenDecisionsUseKeyedForms(t *testing.T) {
	verb, detail, ok := ParseStatusLine("needs-decision [key=api.shape]: choose API")
	if !ok || verb != "needs-decision" || detail != "choose API" {
		t.Fatalf("ParseStatusLine = %q, %q, %t", verb, detail, ok)
	}
	if _, _, ok := ParseStatusLine("not a status event"); ok {
		t.Error("ParseStatusLine accepted an invalid status line")
	}

	events := []string{
		"needs-decision [key=api.shape]: choose API",
		"blocked: [key=db] migration is blocked",
		"done: unrelated terminal event",
		"resolved: [key=api.shape] captain chose v2",
		"needs-decision: [key=bad/key] invalid key is inert",
		"captain-held [key=db]: durable captain record",
		"needs-decision: [key=still-open] select region",
	}
	stamped := make([]string, len(events))
	for i, event := range events {
		stamped[i] = time.Date(2026, 9, 8, 19, 26, 15+i, 0, time.UTC).Format(time.RFC3339) + " " + event
	}
	want := []Decision{{Key: "still-open", Verb: "needs-decision", Detail: "select region"}}
	for _, c := range []struct {
		name  string
		lines []string
	}{
		{"legacy unstamped lines", events},
		{"stamped as AppendStatus writes them", stamped},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := FoldOpenDecisions(c.lines); !reflect.DeepEqual(got, want) {
				t.Errorf("FoldOpenDecisions = %#v, want %#v", got, want)
			}
		})
	}

	if _, err := Resolve(context.Background(), t.TempDir(), "g1", fakeEndpoint{readErr: errors.New("unreadable")}); err != nil {
		t.Errorf("Resolve must classify unavailable metadata without surfacing endpoint fake error: %v", err)
	}
}

// A stamp carries colons of its own, so a parser that cuts on the first colon
// reads the hour as the verb and every reader of the status log - the watcher,
// the monitor, the reaper - stops seeing decisions.
func TestParseStatusLineReadsStampedAndUnstampedEvents(t *testing.T) {
	for _, c := range []struct{ name, line, verb, detail string }{
		{"stamped", "2026-09-08T19:26:15Z blocked: which option", "blocked", "which option"},
		{"unstamped legacy line", "blocked: which option", "blocked", "which option"},
		{"stamped done", "2026-09-08T19:26:15Z done: PR https://example.test/pull/4", "done", "PR https://example.test/pull/4"},
	} {
		t.Run(c.name, func(t *testing.T) {
			verb, detail, ok := ParseStatusLine(c.line)
			if !ok {
				t.Fatalf("ParseStatusLine(%q) did not parse", c.line)
			}
			if verb != c.verb || detail != c.detail {
				t.Errorf("ParseStatusLine(%q) = (%q, %q), want (%q, %q)", c.line, verb, detail, c.verb, c.detail)
			}
		})
	}
}

// A CEO audit record is the CEO's word, never the goblin's, so the goblin's
// own latest report still decides its state after one.
func TestLatestReportSkipsCEOAuditLines(t *testing.T) {
	ctx := context.Background()
	for _, audit := range []string{
		"pipeline-findings-accepted: step=review run=r1 round=2 findings=ask,bug by=ceo",
		`pipeline-approval-reason: step=test run=r1 round=1 reason="only the sandbox's compiler is missing" by=ceo`,
		"pipeline-policy-migrated: class=ordinary review_cycles=3 old=aaa new=bbb",
		"overlap-accepted: it only adds a log line (PR #412 by ana-teammate changes tasks/billing_sync.py)",
		`notify-handled: {"seq":7,"kind":"notify","key":"g1","detail":"failed: Which fix?"}`,
		`pipeline-check-size: branch=feat/x run=01ABC size=light rule=docs why="it changes documentation alone"`,
	} {
		t.Run(audit, func(t *testing.T) {
			dir := t.TempDir()
			worktree := filepath.Join(dir, "worktree")
			if err := os.Mkdir(worktree, 0o755); err != nil {
				t.Fatal(err)
			}
			writeMeta(t, dir, "g1", worktree)
			for _, line := range []string{"needs-decision: pick a name", audit} {
				if err := state.AppendStatus(dir, "g1", line); err != nil {
					t.Fatal(err)
				}
			}
			lines, err := state.TailStatus(dir, "g1", 200)
			if err != nil {
				t.Fatal(err)
			}

			verb, ok := LatestVerb(lines)
			got, err := Resolve(ctx, dir, "g1", fakeEndpoint{exists: true, busy: herdr.BusyIdle, structural: true})

			if !ok || verb != "needs-decision" {
				t.Errorf("LatestVerb = %q, %v; want the goblin's needs-decision", verb, ok)
			}
			if err != nil || got.State != Parked || got.Detail != "pick a name" {
				t.Errorf("Resolve = %+v, %v; want parked on the goblin's decision", got, err)
			}
		})
	}
}

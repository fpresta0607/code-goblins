package fleet

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
)

func TestReadBacklogPreservesSectionsOrderAndUnstructuredRows(t *testing.T) {
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `# Backlog

## Queued
- [ ] q1 - Ship the view https://github.com/example/repo/pull/42 (repo: goblins, kind: ship, priority: high) blocked-by: prep - wait for API
- free-form queue note
- [ ] q2 - Scout result - data/q2/report.md (reported 2026-08-13)

## Done
- **d1** - Shipped https://github.com/example/repo/pull/7 (merged 2026-08-13)
- free-form done note
`
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatalf("ReadBacklog: %v", err)
	}
	if !backlog.Present || len(backlog.Queued) != 3 || len(backlog.Done) != 2 {
		t.Fatalf("backlog = %+v, want source-order queued and done rows", backlog)
	}

	queued := backlog.Queued[0]
	if !queued.Structured || queued.ID != "q1" || queued.Title != "Ship the view" || queued.Repo != "goblins" || queued.Kind != "ship" {
		t.Errorf("queued row = %+v, want cleaned structured metadata", queued)
	}
	if queued.BlockedBy != "prep" || queued.BlockedReason != "wait for API" || queued.Artifact != "https://github.com/example/repo/pull/42" {
		t.Errorf("queued blockers/artifact = %+v, want blocker formatting and PR preference", queued)
	}
	if backlog.Queued[1].Structured || backlog.Queued[1].Raw != "- free-form queue note" {
		t.Errorf("unstructured queued row = %+v, want non-table source record", backlog.Queued[1])
	}
	if backlog.Queued[2].Title != "Scout result" || backlog.Queued[2].Artifact != "data/q2/report.md" {
		t.Errorf("queued report row = %+v, want report title cleanup", backlog.Queued[2])
	}

	done := backlog.Done[0]
	if !done.Structured || done.ID != "d1" || done.Title != "Shipped" || done.Artifact != "https://github.com/example/repo/pull/7" {
		t.Errorf("done row = %+v, want bold record and URL cleanup", done)
	}
	if backlog.Done[1].Structured || backlog.Done[1].Raw != "- free-form done note" {
		t.Errorf("unstructured done row = %+v, want non-table source record", backlog.Done[1])
	}
}

func TestReadBacklogKeepsPriorityForScheduler(t *testing.T) {
	for _, test := range []struct {
		name, metadata, priority string
	}{
		{"ordinary", "", ""},
		{"production defect", " (priority: production-defect)", "production-defect"},
		{"combined metadata", " (repo: goblins, kind: ship, priority: high)", "high"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := snapshotHome(t)
			if err := os.MkdirAll(h.Data, 0o755); err != nil {
				t.Fatal(err)
			}
			content := "## Queued\n- [ ] next - Continue paused work" + test.metadata + "\n"
			if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}

			backlog, err := ReadBacklog(h)

			if err != nil {
				t.Fatal(err)
			}
			if len(backlog.Queued) != 1 || backlog.Queued[0].Priority != test.priority || backlog.Queued[0].Title != "Continue paused work" {
				t.Fatalf("queued=%+v, want one row with priority %q", backlog.Queued, test.priority)
			}
		})
	}
}

func TestReadBacklogMissingFileIsTypedEmpty(t *testing.T) {
	h := home.Home{Root: t.TempDir()}
	h.Data = filepath.Join(h.Root, "data")
	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatalf("ReadBacklog: %v", err)
	}
	if backlog.Present || backlog.Queued == nil || backlog.Done == nil {
		t.Errorf("backlog = %#v, want typed empty missing backlog", backlog)
	}
}

func TestReadCurrentBacklogReportsStateFailuresWithoutInventingAQueue(t *testing.T) {
	for _, scenario := range []string{"missing state", "unreadable state"} {
		t.Run(scenario, func(t *testing.T) {
			h := snapshotHome(t)
			if err := os.MkdirAll(h.Data, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte("## Queued\n- [ ] next - Next task\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(h.State); err != nil {
				t.Fatal(err)
			}
			if scenario == "unreadable state" {
				if err := os.WriteFile(h.State, []byte("not a directory"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			backlog, err := ReadCurrentBacklog(h)

			if scenario == "missing state" {
				if err != nil || len(backlog.Queued) != 1 || backlog.Queued[0].ID != "next" {
					t.Fatalf("undispatched work disappeared with absent state: %+v, %v", backlog, err)
				}
			} else if err == nil {
				t.Fatal("unreadable state was reported as a known queue")
			}
		})
	}
}

// Issue 2990: one queued row whose delivery evidence cannot be read blanked
// the whole backlog. The row stays and says why, the queued and parked rows
// that wait on it say the same, and the healthy row is untouched.
func TestReadCurrentBacklogKeepsEveryRowWhenOneDeliveryCannotBeRead(t *testing.T) {
	for _, record := range []struct {
		name string
		path func(h home.Home) string
	}{
		{"accepted delivery", func(h home.Home) string { return state.AcceptedDeliveryPath(h.State, "broken") }},
		{"outcome", func(h home.Home) string { return filepath.Join(h.State, "outcomes", "broken.json") }},
	} {
		t.Run(record.name, func(t *testing.T) {
			// Arrange
			h := snapshotHome(t)
			writeBacklog(t, h.Data, "## Queued\n- [ ] broken - Broken delivery\n- [ ] healthy - Healthy row\n- [ ] waiting - Waits on the broken one blocked-by: broken\n## Parked\n- [ ] parked-waiting - Parked behind the broken one blocked-by: broken\n")
			writeFileAt(t, record.path(h), "{")

			// Act
			backlog, err := ReadCurrentBacklog(h)

			// Assert
			if err != nil {
				t.Fatalf("one unreadable delivery failed the backlog: %v", err)
			}
			if len(backlog.Queued) != 3 {
				t.Fatalf("queued = %+v, want all three rows", backlog.Queued)
			}
			broken, healthy, waiting := backlog.Queued[0], backlog.Queued[1], backlog.Queued[2]
			if !strings.HasPrefix(broken.Problem, "The delivery of broken cannot be read: ") {
				t.Errorf("broken row problem = %q, want it to name the delivery of broken", broken.Problem)
			}
			if healthy.Problem != "" || len(healthy.Blockers) != 0 {
				t.Errorf("healthy row = %+v, want no problem", healthy)
			}
			if waiting.Problem != "" || len(waiting.Blockers) != 1 || waiting.Blockers[0].Kind != "task" || waiting.Blockers[0].Problem != broken.Problem {
				t.Errorf("waiting row = %+v, want its task blocker to carry %q", waiting, broken.Problem)
			}
			if len(backlog.Parked) != 1 || len(backlog.Parked[0].Blockers) != 1 || backlog.Parked[0].Blockers[0].Problem != broken.Problem {
				t.Errorf("parked = %+v, want its task blocker to carry %q", backlog.Parked, broken.Problem)
			}
		})
	}
}

func TestReadBacklogCleansWrappedURLsFromTitles(t *testing.T) {
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "## Queued\n- [ ] q1 - Wrapped link <https://github.com/example/repo/pull/42> (repo: goblins)\n"
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatalf("ReadBacklog: %v", err)
	}
	row := backlog.Queued[0]
	if row.Title != "Wrapped link" || row.Artifact != "https://github.com/example/repo/pull/42" {
		t.Errorf("wrapped URL row = %+v, want URL-free title and PR artifact", row)
	}
}

func TestReadBacklogRetainsCanonicalBlockersAndRawIndentation(t *testing.T) {
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "## Queued\r\n- [ ] q1 - Wait for prerequisite blocked-by: prep (repo: goblins)\r\n  - indented free-form queue note\r\n"
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatalf("ReadBacklog: %v", err)
	}
	canonical := backlog.Queued[0]
	if canonical.BlockedBy != "prep" || canonical.Title != "Wait for prerequisite" || canonical.Repo != "goblins" {
		t.Errorf("canonical blocker row = %+v, want blocker metadata outside the title", canonical)
	}
	if raw := backlog.Queued[1].Raw; raw != "  - indented free-form queue note" {
		t.Errorf("raw backlog row = %q, want its original normalized indentation", raw)
	}

	var markdown bytes.Buffer
	if err := RenderMarkdown(&markdown, Snapshot{Backlog: backlog, Secondmates: []SecondmateRow{}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(markdown.Bytes(), []byte("  - indented free-form queue note")) {
		t.Errorf("Markdown does not retain raw backlog indentation:\n%s", markdown.String())
	}
}

func TestReadBacklogKeepsNestedHeadingsInsideTheCurrentSection(t *testing.T) {
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "## Queued\n- [ ] q1 - First\n### Notes\n- [ ] q2 - Second\n"
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatalf("ReadBacklog: %v", err)
	}
	if len(backlog.Queued) != 3 || backlog.Queued[0].ID != "q1" || backlog.Queued[1].Structured || backlog.Queued[1].Raw != "### Notes" || backlog.Queued[2].ID != "q2" {
		t.Errorf("queued rows = %+v, want both records and the nested heading as raw content", backlog.Queued)
	}
}

func TestReadBacklogPreservesEveryCanonicalBlocker(t *testing.T) {
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "## Queued\n- [ ] q1 - Ship it blocked-by: worker blocked-by: review - needs final review (repo: goblins)\n"
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatalf("ReadBacklog: %v", err)
	}
	row := backlog.Queued[0]
	if row.Title != "Ship it" || row.BlockedBy != "worker" || !reflect.DeepEqual(row.BlockedByIDs, []string{"worker", "review"}) || row.BlockedReason != "needs final review" {
		t.Errorf("multiple blocker row = %+v, want all blocker IDs and a clean final reason", row)
	}

	var markdown bytes.Buffer
	if err := RenderMarkdown(&markdown, Snapshot{Backlog: backlog, Secondmates: []SecondmateRow{}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(markdown.Bytes(), []byte("| q1 | Ship it | goblins | - | worker, review - needs final review | - |")) {
		t.Errorf("Markdown does not show every blocker:\n%s", markdown.String())
	}
}

// Parked work is set aside, not queued: a row under ## Parked, and a row
// tasks-axi parked in place with hold-kind parked, is never read as queued,
// so nothing that lists the queue shows it as work waiting to start.
func TestReadBacklogKeepsParkedWorkOutOfTheQueue(t *testing.T) {
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `# Backlog

## Queued
- [ ] q1 - Ship the view (since 2026-09-26)
- [ ] q2 - Set aside in place (since 2026-09-20) (hold: stale brief) (hold-kind: parked)
- [ ] q3 - Waiting on the Overlord (since 2026-09-20) (hold: his call) (hold-kind: captain)

## Parked
- [ ] p1 - Parked by hand (hold-kind: parked)
- parked **p2** - The CEO's own parked form (repo: code-goblins)

## Done
- [x] d1 - Shipped https://github.com/o/r/pull/1 (merged 2026-09-26)
`
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatalf("ReadBacklog: %v", err)
	}

	var queued, parked []string
	for _, row := range backlog.Queued {
		queued = append(queued, row.Raw)
	}
	for _, row := range backlog.Parked {
		parked = append(parked, row.Raw)
	}
	wantQueued := []string{
		"- [ ] q1 - Ship the view (since 2026-09-26)",
		"- [ ] q3 - Waiting on the Overlord (since 2026-09-20) (hold: his call) (hold-kind: captain)",
	}
	wantParked := []string{
		"- [ ] q2 - Set aside in place (since 2026-09-20) (hold: stale brief) (hold-kind: parked)",
		"- [ ] p1 - Parked by hand (hold-kind: parked)",
		"- parked **p2** - The CEO's own parked form (repo: code-goblins)",
	}
	if !reflect.DeepEqual(queued, wantQueued) {
		t.Errorf("queued = %q, want %q", queued, wantQueued)
	}
	if !reflect.DeepEqual(parked, wantParked) {
		t.Errorf("parked = %q, want %q", parked, wantParked)
	}
	if row := backlog.Parked[0]; !row.Structured || row.ID != "q2" || row.Title != "Set aside in place" {
		t.Errorf("parked row = %+v, want q2 with its title cleaned", row)
	}
	if row := backlog.Parked[2]; !row.Structured || row.ID != "p2" || row.Title != "The CEO's own parked form" || row.Repo != "code-goblins" {
		t.Errorf("parked row = %+v, want p2 with its title cleaned", row)
	}
	if len(backlog.Done) != 1 || backlog.Done[0].ID != "d1" {
		t.Errorf("done = %+v, want d1 alone", backlog.Done)
	}
}

func TestReadBacklogReadsWhatARowNamesForItsSpawn(t *testing.T) {
	// Arrange
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "## Queued\n- **named** - Ship the board (repo: code-goblins, harness: codex, model: gpt-6-astra, effort: high, mode: direct-PR)\n- **alone** - Scout it (mode: local-only)\n"
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	backlog, err := ReadBacklog(h)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	named, alone := backlog.Queued[0], backlog.Queued[1]
	if named.Title != "Ship the board" || named.Harness != "codex" || named.Model != "gpt-6-astra" || named.Effort != "high" || named.Mode != "direct-PR" {
		t.Errorf("named row = %+v, want its title and spawn settings apart", named)
	}
	if alone.Title != "Scout it" || alone.Mode != "local-only" || alone.Harness != "" {
		t.Errorf("row naming only a mode = %+v", alone)
	}
}

// A row says what it waits for in words the scheduler reads: a time, free
// memory, a pull request merging or a task delivering. What it cannot read
// keeps the row waiting, with why in plain words, and a pull request it waits
// on is never taken for the row's own.
func TestReadBacklogReadsWhatARowWaitsFor(t *testing.T) {
	cases := []struct {
		name, blocker string
		want          Blocker
	}{
		{"a time", "until 2026-10-10T00:00Z", Blocker{Kind: "time", Target: "until 2026-10-10T00:00Z", Until: time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)}},
		{"a time with seconds and an offset", "until 2026-10-10T00:00:00-05:00", Blocker{Kind: "time", Target: "until 2026-10-10T00:00:00-05:00", Until: time.Date(2026, 10, 10, 5, 0, 0, 0, time.UTC)}},
		{"free memory", "memory 12 GB", Blocker{Kind: "memory", Target: "memory 12 GB", Bytes: 12 << 30}},
		{"free memory in tenths", "memory 1.5GB", Blocker{Kind: "memory", Target: "memory 1.5GB", Bytes: 3 << 29}},
		{"a pull request", "https://github.com/o/r/pull/7", Blocker{Kind: "pr", Target: "https://github.com/o/r/pull/7"}},
		{"a task", "other-task", Blocker{Kind: "task", Target: "other-task"}},
		{"a time it cannot read", "until tomorrow", Blocker{Kind: "time", Target: "until tomorrow", Problem: `Cannot read "until tomorrow" as a time`}},
		{"memory it cannot read", "memory lots", Blocker{Kind: "memory", Target: "memory lots", Problem: `Cannot read "memory lots" as memory`}},
		{"a link that is no pull request", "https://github.com/o/r/issues/7", Blocker{Kind: "pr", Target: "https://github.com/o/r/issues/7", Problem: `Cannot read "https://github.com/o/r/issues/7" as a pull request`}},
		{"a word that is no task", "Quiet_Night!", Blocker{Kind: "task", Target: "Quiet_Night!", Problem: `Cannot read "Quiet_Night!" as a task`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			h := snapshotHome(t)
			if err := os.MkdirAll(h.Data, 0o755); err != nil {
				t.Fatal(err)
			}
			content := "## Queued\n- **waiting** - Ship it https://github.com/o/r/pull/42 blocked-by: " + c.blocker + " - the reason (repo: goblins)\n"
			if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}

			// Act
			backlog, err := ReadBacklog(h)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			row := backlog.Queued[0]
			if !reflect.DeepEqual(row.Blockers, []Blocker{c.want}) {
				t.Errorf("blockers = %+v, want %+v", row.Blockers, []Blocker{c.want})
			}
			if row.Title != "Ship it" || row.BlockedReason != "the reason" || !reflect.DeepEqual(row.BlockedByIDs, []string{c.blocker}) || row.Repo != "goblins" {
				t.Errorf("row = %+v, want its title, reason and repo apart from what it waits for", row)
			}
			if row.Artifact != "https://github.com/o/r/pull/42" {
				t.Errorf("artifact = %q, want the row's own pull request, never the one it waits on", row.Artifact)
			}
		})
	}
}

// A pull request a row only waits on is not the row's own.
func TestReadBacklogNeverTakesAPullRequestARowWaitsOnForItsOwn(t *testing.T) {
	// Arrange
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "## Queued\n- **waiting** - Ship it blocked-by: https://github.com/o/r/pull/7 - after it merges (repo: goblins)\n"
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	backlog, err := ReadBacklog(h)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if row := backlog.Queued[0]; row.Artifact != "" {
		t.Errorf("artifact = %q, want none: the row only waits on that pull request", row.Artifact)
	}
}

// A row tasks-axi hold put on hold waits for that hold, as tasks-axi show
// reads it: until tasks-axi unhold clears it, or until its hold-until date
// begins. A hold date it cannot read never clears and says why.
func TestReadBacklogReadsATasksAxiHold(t *testing.T) {
	cases := []struct {
		name, tags string
		want       Blocker
	}{
		{"a hold", "(hold: Wait for the current board task to land) (hold-kind: external)", Blocker{Kind: "hold", Target: "Wait for the current board task to land"}},
		{"a hold with a date", "(hold: after the freeze, then ship) (hold-kind: future) (hold-until: 2026-11-02)", Blocker{Kind: "hold", Target: "after the freeze, then ship", Until: time.Date(2026, 11, 2, 0, 0, 0, 0, time.Local).UTC()}},
		{"a hold date it cannot read", "(hold: after the freeze) (hold-until: next week)", Blocker{Kind: "hold", Target: "after the freeze", Problem: `Cannot read "next week" as a hold date`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			h := snapshotHome(t)
			if err := os.MkdirAll(h.Data, 0o755); err != nil {
				t.Fatal(err)
			}
			content := "## Queued\n- [ ] held - Ship it (repo: goblins) (since 2026-10-26) " + c.tags + "\n"
			if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}

			// Act
			backlog, err := ReadBacklog(h)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			row := backlog.Queued[0]
			if !reflect.DeepEqual(row.Blockers, []Blocker{c.want}) {
				t.Errorf("blockers = %+v, want %+v", row.Blockers, []Blocker{c.want})
			}
			if row.Title != "Ship it" || row.Repo != "goblins" || len(row.BlockedByIDs) != 0 {
				t.Errorf("row = %+v, want its title and repo apart from its hold, and no blocked-by", row)
			}
		})
	}
}

// A blocked-by in a hold's reason is the hold's words, as tasks-axi reads it,
// never a wait of the row's own nor the end of its title (#1600). The first
// three rows have the shape of live rows of a private project, its words
// replaced: two queued rows the board audit pictured on 2026-10-27, whose
// panels ended "(repo: ...) (priority: ops-root) (hold:" and "(repo: ...)
// (kind: scout) (hold:" and whose cards said "Starts Wed" and "Starts Nov 14"
// for a hold that never ends by itself, and a step of the Overlord's held on
// 2026-11-03 whose reason names him. The last row is the backlog's own as it
// stood on 2026-11-03.
func TestReadBacklogReadsATitleAndItsWaitsApartFromEveryAnnotation(t *testing.T) {
	cases := []struct {
		name, line, title, kind, priority string
		blockers                          []Blocker
	}{
		{
			name:     "a root issue held with a time in its reason",
			line:     "- [ ] root-northwind-cover-map - Report cover map no longer fits on the cover page (repo: northwind) (priority: ops-root) (hold: waits for the cover page rework to land blocked-by: until 2026-10-28T14:00Z) (hold-kind: future)",
			title:    "Report cover map no longer fits on the cover page",
			priority: "ops-root",
			blockers: []Blocker{{Kind: "hold", Target: "waits for the cover page rework to land blocked-by: until 2026-10-28T14:00Z"}},
		},
		{
			name:     "a scout held with a time in its reason",
			line:     "- [ ] scout-northwind-archive - Ask the Overlord whether to delete the old database archive, after its month of keeping (repo: northwind) (kind: scout) (hold: the archive is kept a month blocked-by: until 2026-11-14T15:00Z) (hold-kind: future)",
			title:    "Ask the Overlord whether to delete the old database archive, after its month of keeping",
			kind:     "scout",
			blockers: []Blocker{{Kind: "hold", Target: "the archive is kept a month blocked-by: until 2026-11-14T15:00Z"}},
		},
		{
			name:     "a step of the Overlord's held with a person in its reason",
			line:     "- [ ] his-northwind-sign-ins - Overlord: when you are back, the fleet pauses so you sign the harnesses out and back in; the old helper is retired (10-22 11:54Z), so this and the rest of his own steps are on his checklist page, saved at data/northwind-steps/checklist.html (repo: northwind) (kind: his) (hold: blocked-by: overlord - needs his own sign-ins, AFK since 2026-10-21 23:27Z)",
			title:    "Overlord: when you are back, the fleet pauses so you sign the harnesses out and back in; the old helper is retired (10-22 11:54Z), so this and the rest of his own steps are on his checklist page, saved at data/northwind-steps/checklist.html",
			kind:     "his",
			blockers: []Blocker{{Kind: "hold", Target: "blocked-by: overlord - needs his own sign-ins, AFK since 2026-10-21 23:27Z"}},
		},
		{
			name:     "a row that waits on two tasks before its annotations and is held after them",
			line:     "- [ ] cg-human-triggered-menus - Show selection menus only for human-triggered actions blocked-by: ceo-human-menu-ownership-20261030 blocked-by: cg-goblin-chat-parity (repo: code-goblins) (kind: ship) (priority: 0) (since 2026-10-30) (hold: Consolidated acceptance scope under existing cg-goblin-chat-parity owner. Preserve full brief and findings; no separate goblin or validation run. Close only after verified delivered coverage.) (hold-kind: parked)",
			title:    "Show selection menus only for human-triggered actions",
			kind:     "ship",
			priority: "0",
			blockers: []Blocker{
				{Kind: "task", Target: "ceo-human-menu-ownership-20261030"},
				{Kind: "task", Target: "cg-goblin-chat-parity"},
				{Kind: "hold", Target: "Consolidated acceptance scope under existing cg-goblin-chat-parity owner. Preserve full brief and findings; no separate goblin or validation run. Close only after verified delivered coverage."},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Act
			row := parseBacklogRow(c.line)

			// Assert
			if row.Title != c.title {
				t.Errorf("title = %q, want %q", row.Title, c.title)
			}
			if !reflect.DeepEqual(row.Blockers, c.blockers) {
				t.Errorf("blockers = %+v, want %+v", row.Blockers, c.blockers)
			}
			if row.BlockedReason != "" {
				t.Errorf("blocked reason = %q, want none: no wait of the row's own has a reason", row.BlockedReason)
			}
			if row.Kind != c.kind || row.Priority != c.priority {
				t.Errorf("kind, priority = %q, %q, want %q, %q", row.Kind, row.Priority, c.kind, c.priority)
			}
		})
	}
}

func TestReadBacklogListsTheSectionsThatHoldNoOpenRowAsItsHistory(t *testing.T) {
	// Arrange
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "# Backlog\n\n" +
		"## Queued\n- [ ] q1 - Open work\n\n" +
		"## Notes\nA note.\nMore.\n\n" +
		"## Fleet defects\n- [ ] fd1 - Fix it\n\n" +
		"## Closed\n- [x] c1 - Was done\n\n" +
		"## In flight\nprose about work under way\n\n" +
		"## Parked\nwhy these wait\n\n" +
		"## Done\n- [x] d1 - Done\nmore about it\n"
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	backlog, err := ReadBacklog(h)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := []BacklogSection{
		{Heading: "Notes", Line: 6, Lines: 3, Bytes: len("## Notes\nA note.\nMore.")},
		{Heading: "Closed", Line: 13, Lines: 2, Bytes: len("## Closed\n- [x] c1 - Was done")},
	}
	if got := backlog.History(); !reflect.DeepEqual(got, want) {
		t.Errorf("history = %+v, want %+v", got, want)
	}
}

// The notes under a queued or parked row travel with the row, so a review of
// held work reads why it waits; a done row carries none.
func TestReadBacklogKeepsTheNoteLinesOfQueuedAndParkedRows(t *testing.T) {
	h := snapshotHome(t)
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `# Backlog

## Queued
- [ ] q1 - Ship the view (since 2026-09-26)
  First note.

    Second note, indented.
- [ ] q2 - Set aside in place (hold-kind: parked)
  Parked in place because the brief is stale.
- [ ] q3 - Nothing to add

## Parked
- [ ] p1 - Parked by hand
  Waiting for the Overlord's call.
- [ ] p2 - Parked with no note

## Done
- [x] d1 - Shipped (merged 2026-09-26)
  A note under a done row.
`
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatalf("ReadBacklog: %v", err)
	}

	details := map[string]string{}
	for _, rows := range [][]BacklogRow{backlog.Queued, backlog.Parked, backlog.Done} {
		for _, row := range rows {
			if row.Structured {
				details[row.ID] = row.Detail
			}
		}
	}
	want := map[string]string{
		"q1": "First note.\n\nSecond note, indented.",
		"q2": "Parked in place because the brief is stale.",
		"q3": "",
		"p1": "Waiting for the Overlord's call.",
		"p2": "",
		"d1": "",
	}
	if !reflect.DeepEqual(details, want) {
		t.Errorf("details = %q, want %q", details, want)
	}
	task, err := ReadQueuedTask(h, "q1")
	if err != nil || task.Detail != want["q1"] {
		t.Errorf("queued task q1 detail = %q, %v, want %q", task.Detail, err, want["q1"])
	}
}

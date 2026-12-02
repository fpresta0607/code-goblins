package fleet

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
)

func TestQueuedTasksReuseOneParsedBacklogWithoutReadingTheFileAgain(t *testing.T) {
	// Arrange
	h := home.Home{Data: t.TempDir(), State: t.TempDir()}
	path := filepath.Join(h.Data, "backlog.md")
	text := "## Queued\r\n- **first** - First task (repo: project)\r\n  My detail.\r\n\r\n- **second** - Second task\r\n## Done\r\n- **finished** - Already delivered\r\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	backlog, err := ReadBacklog(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	opened := fsx.Opens()

	// Act
	first, firstErr := backlog.ReadQueuedTask(h, "first")
	second, secondErr := backlog.ReadQueuedTask(h, "second")
	_, finishedErr := backlog.ReadQueuedTask(h, "finished")

	// Assert
	if firstErr != nil || secondErr != nil || finishedErr != ErrNotQueued {
		t.Fatalf("cached queue reading failed: %v, %v, %v", firstErr, secondErr, finishedErr)
	}
	if first.Detail != "My detail." || first.Row.Repo != "project" || second.Row.Title != "Second task" || first.Revision == "" {
		t.Fatalf("cached tasks lost their contents: %+v %+v", first, second)
	}
	if fsx.Opens() != opened {
		t.Error("a queued task reopened the backlog")
	}
}

func TestQueuedTaskIncludesOnlyItsOwnDetailsAndRevision(t *testing.T) {
	data := t.TempDir()
	h := home.Home{Data: data}
	text := "## Queued\n- **first** - Fix search (repo: code-goblins)\n  Search by name.\n  Keep the current styling.\n- **second** - Another task\n  Not this detail.\n## Parked\n- **parked** - Later\n"
	if err := os.WriteFile(filepath.Join(data, "backlog.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	task, err := ReadQueuedTask(h, "first")
	if err != nil || task.Row.Title != "Fix search" || task.Row.Repo != "code-goblins" || task.Detail != "Search by name.\nKeep the current styling." || task.Revision == "" {
		t.Fatalf("queued task = %+v %v", task, err)
	}
	if _, err := ReadQueuedTask(h, "parked"); err == nil {
		t.Fatal("parked task read as queued")
	}
	if err := os.WriteFile(filepath.Join(data, "backlog.md"), []byte(text+"\n## Queued\n- **first** - duplicate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadQueuedTask(h, "first"); err == nil {
		t.Fatal("ambiguous task was accepted")
	}
}

func TestSaveQueuedTaskChangesItsTextAndBriefButPreservesSettings(t *testing.T) {
	h := home.Home{Data: t.TempDir(), State: t.TempDir()}
	original := "## Queued\n- **first** - Old title (repo: project, mode: direct-PR, priority: high) blocked-by: dependency\n  Old detail.\n- **second** - Keep me\n## Parked\n"
	path := filepath.Join(h.Data, "backlog.md")
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(h.Data, "first"), 0o700); err != nil {
		t.Fatal(err)
	}
	brief := filepath.Join(h.Data, "first", "brief.md")
	if err := os.WriteFile(brief, []byte("# Brief first\n\n## Project\n\nproject\n\n## Task\n\nOld title\n\n## Constraints\n\nKeep this rule.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := ReadQueuedTask(h, "first")
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveQueuedTask(h, "first", before.Revision, "New title\nNew detail."); err != nil {
		t.Fatal(err)
	}
	after, err := ReadQueuedTask(h, "first")
	if err != nil || after.Row.Title != "New title" || after.Detail != "New detail." || after.Row.Mode != "direct-PR" || after.Row.BlockedBy != "dependency" || before.Revision == after.Revision {
		t.Fatalf("saved=%+v %v", after, err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "- [ ] first - New title") {
		t.Errorf("saved queue row is not canonical: %s", data)
	}
	if !strings.Contains(string(data), "priority: high") || !strings.Contains(string(data), "- **second** - Keep me") {
		t.Fatalf("unrelated data changed: %s", data)
	}
	data, _ = os.ReadFile(brief)
	for _, want := range []string{"New title", "New detail.", "Keep this rule.", "Adjusted from the board"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("brief missing %q: %s", want, data)
		}
	}
	if err := SaveQueuedTask(h, "first", before.Revision, "Stale edit"); err == nil {
		t.Fatal("stale edit accepted")
	}
	if err := SaveQueuedTask(h, "first", after.Revision, "\n\t"); err == nil {
		t.Fatal("empty edit accepted")
	}
}

func TestStopQueuedTaskKeepsItsBriefAndUnrelatedBacklog(t *testing.T) {
	h := home.Home{Data: t.TempDir(), State: t.TempDir()}
	path := filepath.Join(h.Data, "backlog.md")
	if err := os.WriteFile(path, []byte("## Queued\n- **first** - Stop me (repo: project)\n  My detail.\n- **second** - Keep me\n## Done\n- **older** - Delivered\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := ReadQueuedTask(h, "first")
	if err := RemoveQueuedTask(h, "first", before.Revision); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "Stop me") || strings.Contains(string(data), "My detail.") || !strings.Contains(string(data), "Keep me") || !strings.Contains(string(data), "Delivered") {
		t.Fatalf("backlog=%s", data)
	}
}

func TestAdjustUndispatchedBriefAddsItsTaskWithoutLosingSettings(t *testing.T) {
	h := home.Home{Data: t.TempDir(), State: t.TempDir()}
	if err := os.Mkdir(filepath.Join(h.Data, "task"), 0o700); err != nil {
		t.Fatal(err)
	}
	brief := "## Project\n\nproject\n\n## Task\n\nOriginal title\n\nOriginal detail.\n\n## Delivery\n\nmode: local-only\nharness: codex\n"
	path := filepath.Join(h.Data, "task", "brief.md")
	if err := os.WriteFile(path, []byte(brief), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := ReadQueuedTask(h, "task")
	if err != nil || !before.IsBriefOnly || before.Row.Title != "Original title" || before.Row.Mode != "local-only" {
		t.Fatalf("queued brief=%+v %v", before, err)
	}
	if err := SaveQueuedTask(h, "task", before.Revision, "Revised title\nRevised detail."); err != nil {
		t.Fatal(err)
	}
	after, err := ReadQueuedTask(h, "task")
	if err != nil || after.IsBriefOnly || after.Row.Title != "Revised title" || after.Detail != "Revised detail." || after.Row.Repo != "project" || after.Row.Harness != "codex" || after.Row.Mode != "local-only" {
		t.Fatalf("saved brief=%+v %v", after, err)
	}
	for _, detail := range []string{"New title\n## Done", "New title\n- **injected** - New task", "New title\nnull\x00detail"} {
		if err := SaveQueuedTask(h, "task", after.Revision, detail); err == nil {
			t.Fatalf("accepted backlog syntax as detail: %q", detail)
		}
	}
	unchanged, err := ReadQueuedTask(h, "task")
	if err != nil || unchanged.Revision != after.Revision {
		t.Fatalf("invalid detail changed the task: %+v %v", unchanged, err)
	}
}

func TestAnArchivedBriefIsNotAnUndispatchedTask(t *testing.T) {
	h := home.Home{Data: t.TempDir(), State: t.TempDir()}
	if err := os.Mkdir(filepath.Join(h.Data, "task"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.Data, "task", "brief.md"), []byte("## Project\nproject\n## Task\nAlready ended\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h.State, "archive", "task.20260928T000000Z"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadQueuedTask(h, "task"); err != ErrNotQueued {
		t.Fatalf("archived brief became queued: %v", err)
	}
}

// A task this board placed on another machine is that machine's to start,
// whether a backlog row or a brief alone queued it, and so is one this home
// took from the board it works for: neither is queued here, so neither the
// scheduler nor the board's Start starts it on this PC.
func TestATaskPlacedOnAnotherMachineIsNotQueuedHere(t *testing.T) {
	for name, c := range map[string]struct {
		backlog    string
		isTaken    bool
		isFinished bool
	}{
		"a brief placed on another machine":       {},
		"a backlog row placed on another machine": {backlog: "## Queued\n- **task** - Runs elsewhere (repo: project)\n"},
		"a brief this home took from its board":   {isTaken: true},
		"a task that finished on another machine": {isFinished: true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := home.Home{Data: t.TempDir(), State: t.TempDir()}
			writeFileAt(t, filepath.Join(h.Data, "task", "brief.md"), "## Project\nproject\n## Task\nRuns elsewhere\n")
			if c.backlog != "" {
				writeFileAt(t, filepath.Join(h.Data, "backlog.md"), c.backlog)
			}
			if _, err := ReadQueuedTask(h, "task"); err != nil {
				t.Fatalf("before it is placed the task is not queued: %v", err)
			}
			link := fleetlink.Dir(h.State)
			switch {
			case c.isTaken:
				writeFileAt(t, filepath.Join(link, "took", "task.json"), `{"placed_at":"2026-12-01T18:00:00Z"}`)
			case c.isFinished:
				writeFileAt(t, filepath.Join(link, "finished", "task.json"), `{"id":"task","machine":"desk","state":"finished"}`)
			default:
				writeFileAt(t, filepath.Join(link, "machines", "desk.json"), `{"name":"desk","host":"desk.example.ts.net"}`)
				if err := (&fleetlink.Board{Dir: link}).Place(fleetlink.Placement{ID: "task", Machine: "desk", Project: "project"}); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			_, err := ReadQueuedTask(h, "task")

			// Assert
			if err != ErrNotQueued {
				t.Fatalf("the task reads as queued: %v", err)
			}
		})
	}
}

// tasks-axi moves the oldest Done rows out of the backlog into the done
// archive. A brief closed without a dispatch, as one folded into a group,
// has only that row to close it, so a row in the archive still does, and a
// brief the archive does not list, even by a note under another row, stays
// queued.
func TestADoneRowMovedToTheDoneArchiveStillClosesItsBrief(t *testing.T) {
	cases := []struct {
		name       string
		archive    string
		wantQueued bool
	}{
		{"a checkbox row", "## Archived 2026-11-12\n- [x] task - Folded into a group (repo: project) (done 2026-11-01)\n", false},
		{"a bold row", "## Archived 2026-11-12\n- **task** - Delivered by another task (repo: project)\n", false},
		{"another task's row naming it in a note", "## Archived 2026-11-12\n- [x] other - Other work (repo: project)\n  lesson: task is next\n", true},
		{"no archive", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			h := home.Home{Data: t.TempDir(), State: t.TempDir()}
			if err := os.Mkdir(filepath.Join(h.Data, "task"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.Data, "task", "brief.md"), []byte("## Project\nproject\n## Task\nClosed without a dispatch\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte("## Queued\n## Done\n- [x] recent - Recent work (repo: project)\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.archive != "" {
				if err := os.WriteFile(filepath.Join(h.Data, "done-archive.md"), []byte(c.archive), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			queued, err := ReadQueuedTask(h, "task")

			// Assert
			if c.wantQueued && (err != nil || !queued.IsBriefOnly) {
				t.Fatalf("queued = %+v, %v; want the brief queued", queued, err)
			}
			if !c.wantQueued && err != ErrNotQueued {
				t.Fatalf("queued = %+v, %v; want the archived row to close the brief", queued, err)
			}
		})
	}
}

func TestCompletedOutcomeRefusesAQueuedRow(t *testing.T) {
	for _, row := range []string{"- **delivered** - Delivered", "- [ ] delivered - Delivered"} {
		t.Run(row, func(t *testing.T) {
			// Arrange
			h := home.Home{Data: t.TempDir(), State: t.TempDir()}
			path := filepath.Join(h.Data, "backlog.md")
			text := "## Queued\n" + row + " (repo: project)\n  Preserved evidence.\n"
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			backlog, err := ReadBacklog(h)
			if err != nil {
				t.Fatal(err)
			}
			if err := state.WriteOutcome(h.State, state.Outcome{ID: "delivered", Generation: "old", Phase: "done", Evidence: "reported pull request"}); err != nil {
				t.Fatal(err)
			}

			// Act
			_, err = backlog.ReadQueuedTask(h, "delivered")

			// Assert
			if err != ErrNotQueued {
				t.Errorf("completed task is dispatchable: %v", err)
			}
			if got := readFile(t, path); got != text {
				t.Fatal("reading the task changed its source")
			}
		})
	}
}

func TestStoppedOutcomeAllowsExplicitlyRequeuedWork(t *testing.T) {
	// Arrange
	h := home.Home{Data: t.TempDir(), State: t.TempDir()}
	writeBacklog(t, h.Data, "## Queued\n- [ ] stopped - Try again (repo: project)\n")
	if err := state.WriteOutcome(h.State, state.Outcome{ID: "stopped", Phase: "stopped", Reason: "Earlier work cancelled"}); err != nil {
		t.Fatal(err)
	}

	// Act
	queued, err := ReadQueuedTask(h, "stopped")

	// Assert
	if err != nil || queued.Row.ID != "stopped" {
		t.Fatalf("explicit stopped-task requeue refused: %+v %v", queued, err)
	}
}

func TestUnreadableCompletionEvidenceRefusesQueuedDispatch(t *testing.T) {
	// Arrange
	h := home.Home{Data: t.TempDir(), State: t.TempDir()}
	writeBacklog(t, h.Data, "## Queued\n- [ ] delivered - Ship it (repo: project)\n")
	if err := os.MkdirAll(filepath.Join(h.State, "outcomes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.State, "outcomes", "delivered.json"), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := ReadQueuedTask(h, "delivered")

	// Assert
	if err == nil {
		t.Fatal("unreadable completion evidence allowed dispatch")
	}
}

// A brief written from a queued row, as the board's Start writes one, carries
// no change assessment, so its task starts strict whatever mode the row asks
// for, or with none: its Verification section gives the checks to the
// pipeline's Test step alone, run once, and starts no goblins verify beside it.
func TestAQueuedBriefGivesItsChecksToThePipelineWhateverModeItsRowAsks(t *testing.T) {
	for _, mode := range []string{"", "no-mistakes", "direct-PR", "local-only"} {
		t.Run("mode "+mode, func(t *testing.T) {
			// Arrange
			h := home.Home{State: t.TempDir(), Data: t.TempDir()}
			row := "- **nw-sync** - Say why a billing sync fails (repo: northwind)"
			if mode != "" {
				row += " (mode: " + mode + ")"
			}
			if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte("## Queued\n"+row+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			queued, err := ReadQueuedTask(h, "nw-sync")
			if err != nil {
				t.Fatal(err)
			}

			// Act
			if err := WriteQueuedBrief(h, queued); err != nil {
				t.Fatal(err)
			}

			// Assert
			body, err := os.ReadFile(filepath.Join(h.Data, "nw-sync", "brief.md"))
			if err != nil {
				t.Fatal(err)
			}
			_, verification, _ := strings.Cut(string(body), "## Verification\n\n")
			verification, _, _ = strings.Cut(verification, "\n\n## Authentication")
			if !strings.Contains(verification, "Drive `goblins pipeline run nw-sync --intent-file <file>`") || !strings.Contains(verification, "pipeline Test step") || !strings.Contains(verification, "once") || !strings.Contains(verification, "Do not start a separate goblins verify") || strings.Contains(verification, "Before each push run") {
				t.Errorf("the queued brief's Verification section = %q, want the pipeline as its one check owner", verification)
			}
		})
	}
}

// The Overlord on 2026-10-11 asked that what goblins start to run or check
// tests finishes and is cleaned up, and that nothing is forgotten or runs in
// loops. A brief written from a queued row says so in its Constraints, as a
// brief goblins brief writes does.
func TestAQueuedBriefSaysWhatItsGoblinStartsIsItsOwnToEnd(t *testing.T) {
	// Arrange
	h := home.Home{State: t.TempDir(), Data: t.TempDir()}
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte("## Queued\n- **nw-sync** - Say why a billing sync fails (repo: northwind)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	queued, err := ReadQueuedTask(h, "nw-sync")
	if err != nil {
		t.Fatal(err)
	}

	// Act
	if err := WriteQueuedBrief(h, queued); err != nil {
		t.Fatal(err)
	}

	// Assert
	body, err := os.ReadFile(filepath.Join(h.Data, "nw-sync", "brief.md"))
	if err != nil {
		t.Fatal(err)
	}
	brief := strings.Join(strings.Fields(string(body)), " ")
	constraints, verification := strings.Index(brief, "## Constraints"), strings.Index(brief, "## Verification")
	if at := strings.Index(brief, BriefProcesses()); at < constraints || at > verification {
		t.Errorf("the queued brief's Constraints do not say %q:\n%s", BriefProcesses(), brief)
	}
	if at := strings.Index(brief, BriefRootIssues()); at < constraints || at > verification {
		t.Errorf("the queued brief's Constraints do not say %q:\n%s", BriefRootIssues(), brief)
	}
	authentication, commits := strings.Index(brief, "## Authentication"), strings.Index(brief, "## Commits")
	if at := strings.Index(brief, BriefStepCards()); at < authentication || at > commits {
		t.Errorf("the queued brief's Authentication does not say %q:\n%s", BriefStepCards(), brief)
	}
	// A heavy run started by a process start of the goblin's own shows a
	// window on the Overlord's desktop: the brief names the one way to start
	// it hidden.
	if want := "A heavy run starts in the background as goblins gate turn --detach <log-file> -- <command>"; !strings.Contains(BriefProcesses(), want) {
		t.Errorf("BriefProcesses() = %q; want it to say %q", BriefProcesses(), want)
	}
}

func TestAppendQueuedTaskAddsItsRowAtTheBottomOfTheQueue(t *testing.T) {
	cases := []struct {
		name, before, want string
	}{
		{
			name:   "a queue with detail lines and other sections",
			before: "# Backlog\n\n## Queued\n\n- [ ] first - First\n  its detail\n- [ ] second - Second\n\n## Parked\n\n- [ ] parked - Parked\n\n## Done\n\n- [x] old - Old\n",
			want:   "# Backlog\n\n## Queued\n\n- [ ] first - First\n  its detail\n- [ ] second - Second\n- [ ] root-widgets-7 - Fix it (repo: widgets)\n\n## Parked\n\n- [ ] parked - Parked\n\n## Done\n\n- [x] old - Old\n",
		},
		{name: "no backlog yet", want: "## Queued\n- [ ] root-widgets-7 - Fix it (repo: widgets)\n"},
		{name: "a row of the same task already done", before: "## Queued\n\n## Done\n\n- [x] root-widgets-7 - Fixed\n", want: "## Queued\n\n## Done\n\n- [x] root-widgets-7 - Fixed\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			h := home.Home{Data: t.TempDir(), State: t.TempDir()}
			path := filepath.Join(h.Data, "backlog.md")
			if tc.before != "" {
				if err := os.WriteFile(path, []byte(tc.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			err := AppendQueuedTask(h, "root-widgets-7", "- [ ] root-widgets-7 - Fix it (repo: widgets)")

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("backlog =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func TestAppendQueuedTaskKeepsABodyWholeAcrossAnIndentedHeading(t *testing.T) {
	for _, test := range []struct {
		name, heading, indent, newline string
	}{
		{"body heading", "Background", "  ", "\n"},
		{"queued heading", "Queued", "  ", "\n"},
		{"parked heading", "Parked", "  ", "\n"},
		{"done heading", "Done", "  ", "\n"},
		{"tab indentation", "Background", "\t", "\n"},
		{"windows line endings", "Background", "  ", "\r\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := home.Home{Data: t.TempDir(), State: t.TempDir()}
			longRow := "- [ ] long-task - Long task (repo: widgets) (hold: budget review) (hold-kind: captain) blocked-by: prep - wait for API"
			detail := "Introduction text.\n\n## " + test.heading + "\nBody text after the heading.\nStill the same body."
			longBlock := longRow + "\n" + test.indent + strings.ReplaceAll(detail, "\n", "\n"+test.indent) + "\n"
			prefix := "# Backlog\n\n## Queued\n\n" + longBlock + "\n- [ ] second-task - Second task blocked-by: long-task\n  Second detail.\n"
			suffix := "\n## Parked\n\n- [ ] parked-task - Parked\n\n## Done\n- [x] old-task - Finished\n"
			before := strings.ReplaceAll(prefix+suffix, "\n", test.newline)
			path := filepath.Join(h.Data, "backlog.md")
			if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}

			// Act
			rootRow := "- [ ] root-widgets-7 - Fix it (repo: widgets) (priority: ops-root)"
			err := AppendQueuedTask(h, "root-widgets-7", rootRow)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.ReplaceAll(prefix+rootRow+"\n"+suffix, "\n", test.newline)
			if string(got) != want {
				t.Fatalf("backlog =\n%q\nwant\n%q", got, want)
			}
			backlog, err := ReadBacklog(h)
			if err != nil {
				t.Fatal(err)
			}
			var queuedIDs []string
			for _, row := range backlog.Queued {
				if row.Structured {
					queuedIDs = append(queuedIDs, row.ID)
				}
			}
			if strings.Join(queuedIDs, ",") != "long-task,second-task,root-widgets-7" {
				t.Fatalf("queued rows = %v, want the three tasks in file order", queuedIDs)
			}
			if len(backlog.Parked) != 1 || backlog.Parked[0].ID != "parked-task" {
				t.Fatalf("parked rows = %+v, want the parked task only", backlog.Parked)
			}
			if len(backlog.Done) != 1 || backlog.Done[0].ID != "old-task" {
				t.Fatalf("done rows = %+v, want the finished task only", backlog.Done)
			}
			long, err := backlog.ReadQueuedTask(h, "long-task")
			if err != nil {
				t.Fatal(err)
			}
			if long.Detail != detail || long.Row.Raw != longRow {
				t.Fatalf("long-task detail = %q, want its whole body", long.Detail)
			}
			if long.Row.BlockedBy != "prep" || long.Row.BlockedReason != "wait for API" {
				t.Fatalf("long-task blockers = %q %q, want them unchanged", long.Row.BlockedBy, long.Row.BlockedReason)
			}
			second, err := backlog.ReadQueuedTask(h, "second-task")
			if err != nil {
				t.Fatal(err)
			}
			if second.Detail != "Second detail." || second.Row.BlockedBy != "long-task" {
				t.Fatalf("second-task detail = %q, want its own body", second.Detail)
			}
			added, err := backlog.ReadQueuedTask(h, "root-widgets-7")
			if err != nil {
				t.Fatal(err)
			}
			if added.Detail != "" || added.Row.Priority != "ops-root" {
				t.Fatalf("root-widgets-7 = %+v, want its own bare row", added)
			}
		})
	}
}

func TestAppendQueuedTaskPreservesTasksAXIBodiesAndHolds(t *testing.T) {
	// Arrange
	if _, err := exec.LookPath("tasks-axi"); err != nil {
		t.Skip("tasks-axi is required for the CLI round-trip regression")
	}
	h := home.Home{Data: t.TempDir(), State: t.TempDir()}
	path := filepath.Join(h.Data, "backlog.md")
	runTasks := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		args = append(args, "--backend", "markdown", "--file", path)
		result, err := (execx.OSRunner{}).Run(ctx, execx.Request{Name: "tasks-axi", Args: args, Dir: h.Data, KillTree: true})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("tasks-axi %v: %v (exit %d)\n%s\n%s", args, err, result.ExitCode, result.Stdout, result.Stderr)
		}
		return string(result.Stdout)
	}
	bodyPath := filepath.Join(h.Data, "body.txt")
	body := "Introduction text.\n\n## Background\nKeep the spending limit.\n\n## Done\nThis is still the same task body."
	if err := os.WriteFile(bodyPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	runTasks("add", "prep", "Prepare API", "--body-file", bodyPath)
	runTasks("add", "long-task", "Long task", "--body-file", bodyPath, "--blocked-by", "prep")
	runTasks("hold", "long-task", "--reason", "budget review", "--kind", "captain", "--until", "2099-01-01")
	before := map[string]string{}
	for _, id := range []string{"prep", "long-task"} {
		before[id] = runTasks("show", id, "--full")
	}

	// Act
	err := AppendQueuedTask(h, "root-widgets-7", "- [ ] root-widgets-7 - Fix it (repo: widgets) (priority: ops-root)")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"prep", "long-task"} {
		if got := runTasks("show", id, "--full"); got != before[id] {
			t.Errorf("%s changed through tasks-axi:\n%s\nwant:\n%s", id, got, before[id])
		}
	}
	added := runTasks("show", "root-widgets-7", "--full")
	if !strings.Contains(added, "body: \"\"") || strings.Contains(added, "budget review") || strings.Contains(added, "Keep the spending limit.") {
		t.Fatalf("root task inherited another task's body or hold:\n%s", added)
	}
}

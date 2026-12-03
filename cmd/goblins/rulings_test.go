package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/memory"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const storeAsk = "Which store? options: Postgres | SQLite (Recommended)"

// rulingsHome is a home that keeps ruling, read as the CEO's terminal.
func rulingsHome(t *testing.T, ruling memory.Ruling) (home.Home, commandRuntime, string) {
	t.Helper()
	h := testHome(t)
	if err := os.MkdirAll(h.State, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBLINS_HOME", h.Root)
	t.Setenv("GOBLINS_STATE_OVERRIDE", "")
	t.Setenv(harness.RoleVariable, "")
	t.Setenv(gateAgentVariable, "")
	if err := memory.RecordRuling(h.State, ruling); err != nil {
		t.Fatal(err)
	}
	return h, testCommandRuntimeForHome(h), memory.RulingID(ruling.QuestionID)
}

func cacheRuling() memory.Ruling {
	return memory.Ruling{Kind: memory.RoutineKind, Question: "Which store for the cache?", Choice: "Postgres", Reason: "one store to run", By: "ceo", QuestionID: "notify-task-0-3", Task: "task-0", AnsweredAt: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)}
}

// A goblin's question that relies on a ruling names it on its status line
// and in its notify, after its first line and before its choices, which stay
// its own.
func TestABlockedQuestionWithARulingNamesItOnItsStatusLine(t *testing.T) {
	// Arrange
	h, runtime, id := rulingsHome(t, cacheRuling())
	var stdout, stderr bytes.Buffer

	// Act
	exit := runNotify([]string{"g1", "--blocked", "Which store?\n- the cache needs one\noptions: Postgres | SQLite (Recommended)", "--ruling", id}, &stdout, &stderr, runtime)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %s", exit, stderr.String())
	}
	lines, err := state.TailStatus(h.State, "g1", 1)
	if err != nil || len(lines) != 1 {
		t.Fatalf("status = %v, %v, want one line", lines, err)
	}
	_, event := state.SplitStatus(lines[0])
	if !strings.HasPrefix(event, "blocked: Which store? - By ruling "+id+": Postgres, as answered on ") || !strings.Contains(event, "- the cache needs one options: Postgres | SQLite (Recommended)") {
		t.Errorf("status line = %q, want the ruling named after the question's first line", event)
	}
	records, err := wake.Pending(h.State)
	if err != nil || len(records) != 1 {
		t.Fatalf("wake records = %+v, %v, want the question", records, err)
	}
	asked, options, ok := wake.Question(records[0])
	if !ok || memory.NamedRuling(asked) != id || strings.Join(options, " | ") != "Postgres | SQLite (Recommended)" {
		t.Errorf("question = %q, %v, %v, want it to name %s with its own choices", asked, options, ok, id)
	}
}

// A helper's question goes to its parent, which answers it, so it names no
// ruling.
func TestNotifyRefusesARulingOnAHelpersQuestion(t *testing.T) {
	// Arrange
	h, runtime, id := rulingsHome(t, cacheRuling())
	if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "g1", Parent: "p1"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runNotify([]string{"g1", "--blocked", storeAsk, "--ruling", id}, &stdout, &stderr, runtime)

	// Assert
	if exit != 2 || !strings.Contains(stderr.String(), "its parent p1") {
		t.Errorf("exit = %d, stderr = %q, want a helper's ruling refused", exit, stderr.String())
	}
}

// The line naming a ruling never counts against the card's limits on the
// goblin's own words: a question with all its detail lines still asks.
func TestARulingLineNeverCountsAgainstTheCard(t *testing.T) {
	// Arrange
	h, runtime, id := rulingsHome(t, cacheRuling())
	var stdout, stderr bytes.Buffer

	// Act
	exit := runNotify([]string{"g1", "--blocked", "Which store?\n- the cache needs one\n- both run here\n- either is quick to switch\noptions: Postgres | SQLite (Recommended)", "--ruling", id}, &stdout, &stderr, runtime)

	// Assert
	if exit != 0 {
		t.Fatalf("exit = %d, stderr = %s", exit, stderr.String())
	}
	if records, err := wake.Pending(h.State); err != nil || len(records) != 1 || !strings.Contains(records[0].Detail, "By ruling "+id) {
		t.Errorf("wake records = %+v, %v, want the question naming %s", records, err, id)
	}
}

// A ruling that does not fit the question is refused before anything is
// recorded, and so is one named on anything but a question.
func TestNotifyRefusesARulingThatDoesNotFitTheQuestion(t *testing.T) {
	cases := []struct {
		name   string
		ruling func(memory.Ruling) memory.Ruling
		args   func(id string) []string
		retire bool
		want   string
	}{
		{"no such ruling", func(r memory.Ruling) memory.Ruling { return r }, func(string) []string {
			return []string{"g1", "--blocked", storeAsk, "--ruling", memory.RulingID("notify-task-9-9")}
		}, false, "names no ruling kept"},
		{"a retired ruling", func(r memory.Ruling) memory.Ruling { return r }, func(id string) []string {
			return []string{"g1", "--blocked", storeAsk, "--ruling", id}
		}, true, "was retired"},
		{"its choice is none of the options", func(r memory.Ruling) memory.Ruling { r.Choice = "MySQL"; return r }, func(id string) []string {
			return []string{"g1", "--blocked", storeAsk, "--ruling", id}
		}, false, "none of your options"},
		{"a ruling about a defect", func(r memory.Ruling) memory.Ruling { r.Kind = "defect"; return r }, func(id string) []string {
			return []string{"g1", "--blocked", storeAsk, "--ruling", id}
		}, false, "always waits for the CEO"},
		{"a question about spending", func(r memory.Ruling) memory.Ruling { return r }, func(id string) []string {
			return []string{"g1", "--blocked", "Which store to buy credits for? options: Postgres | SQLite (Recommended)", "--ruling", id}
		}, false, "your question is about spending"},
		{"a ruling about another case", func(r memory.Ruling) memory.Ruling { return r }, func(id string) []string {
			return []string{"g1", "--blocked", "Rename the module? options: Postgres | SQLite (Recommended)", "--ruling", id}
		}, false, "about another case"},
		{"a report that is no question", func(r memory.Ruling) memory.Ruling { return r }, func(id string) []string {
			return []string{"g1", "--working", "picking a store", "--ruling", id}
		}, false, "goes with --blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			h, runtime, id := rulingsHome(t, tc.ruling(cacheRuling()))
			if tc.retire {
				if err := memory.RetireRuling(h.State, id, "the cache moved", time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runNotify(tc.args(id), &stdout, &stderr, runtime)

			// Assert
			if exit != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("exit = %d, stderr = %q, want 2 and %q", exit, stderr.String(), tc.want)
			}
			if records, err := wake.Pending(h.State); err != nil || len(records) != 0 {
				t.Errorf("wake records = %+v, %v, want nothing recorded", records, err)
			}
		})
	}
}

// A goblin looks its case up and sees the ruling with the question it
// answered and when, a question no ruling matches finds none, and a ruling
// the CEO retired no longer matches and lists as retired.
func TestRulingsLooksUpListsAndRetires(t *testing.T) {
	// Arrange
	h, _, id := rulingsHome(t, cacheRuling())
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		exit := runRulings(args, &stdout, &stderr)
		return exit, stdout.String(), stderr.String()
	}

	// Act
	found, matched, _ := run("Which store should the cache use?")
	missed, unmatched, _ := run("Which colour for the button?")
	t.Setenv(harness.RoleVariable, harness.RoleGoblin)
	goblinRetire, _, goblinRefusal := run("--retire", id, "--reason", "the cache moved")
	t.Setenv(harness.RoleVariable, "")
	retired, retiredOut, _ := run("--retire", id, "--reason", "the cache moved")
	_, afterRetire, _ := run("Which store should the cache use?")
	_, all, _ := run("--all")
	usage, _, _ := run()

	// Assert
	if found != 0 || !strings.Contains(matched, id) || !strings.Contains(matched, "question: Which store for the cache?") || !strings.Contains(matched, "answered 2026-11-30") || !strings.Contains(matched, "--ruling <ruling id>") {
		t.Errorf("lookup = %d, %q, want the ruling with its question and date", found, matched)
	}
	if missed != 0 || !strings.Contains(unmatched, "No ruling matches") {
		t.Errorf("lookup of another case = %d, %q, want none", missed, unmatched)
	}
	if goblinRetire != 2 || !strings.Contains(goblinRefusal, "the CEO's to retire") {
		t.Errorf("a goblin's retire = %d, %q, want it refused", goblinRetire, goblinRefusal)
	}
	if retired != 0 || !strings.Contains(retiredOut, "retired "+id) {
		t.Errorf("the CEO's retire = %d, %q, want it retired", retired, retiredOut)
	}
	if strings.Contains(afterRetire, id) {
		t.Errorf("lookup after retiring = %q, want the retired ruling gone", afterRetire)
	}
	if !strings.Contains(all, id) || !strings.Contains(all, "retired ") || !strings.Contains(all, "the cache moved") {
		t.Errorf("--all = %q, want the retired ruling with why", all)
	}
	if usage != 2 {
		t.Errorf("no arguments = %d, want 2", usage)
	}
	if ruling, err := memory.ReadRuling(h.State, id); err != nil || ruling.IsLive() {
		t.Errorf("ruling = %+v, %v, want it retired", ruling, err)
	}
}

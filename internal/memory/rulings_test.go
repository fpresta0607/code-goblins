package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var rulingTime = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// keepRulings records each ruling in a new state folder and returns it.
func keepRulings(t *testing.T, rulings ...Ruling) string {
	t.Helper()
	stateDir := t.TempDir()
	for _, ruling := range rulings {
		if err := RecordRuling(stateDir, ruling); err != nil {
			t.Fatal(err)
		}
	}
	return stateDir
}

func flakyRuling() Ruling {
	return Ruling{Kind: RoutineKind, Question: "Rerun the flaky checkout test that has an open issue?", Options: []string{"Rerun it", "Fix it first"}, Choice: "Rerun it", Reason: "the issue tracks it", By: "ceo", QuestionID: "notify-task-1-7", Task: "task-1", Project: "shop", AnsweredAt: rulingTime}
}

// One question keeps one ruling: a changed answer replaces its choice and
// reason, and a retired ruling stays retired.
func TestRecordRulingKeepsOneRulingPerQuestion(t *testing.T) {
	// Arrange
	stateDir := keepRulings(t, flakyRuling())
	id := RulingID("notify-task-1-7")
	if err := RetireRuling(stateDir, id, "the test is fixed", rulingTime.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	changed := flakyRuling()
	changed.Choice, changed.Reason, changed.By, changed.AnsweredAt = "Fix it first", "", "overlord", rulingTime.Add(2*time.Hour)

	// Act
	err := RecordRuling(stateDir, changed)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	rulings, err := Rulings(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rulings) != 1 {
		t.Fatalf("rulings = %+v, want one", rulings)
	}
	got := rulings[0]
	if got.ID != id || got.Choice != "Fix it first" || got.By != "overlord" || got.Reason != "" || got.RetiredReason != "the test is fixed" || got.IsLive() {
		t.Errorf("ruling = %+v, want the overlord's changed choice, still retired", got)
	}
}

// A lookup shows the live rulings that share words with the question, the
// closest first, and none for a question no ruling matches; a retired
// ruling and one kept from a question that always waits for the CEO never
// match.
func TestMatchRulingsFindsTheSameCaseFirst(t *testing.T) {
	docs := Ruling{Kind: RoutineKind, Question: "Does a docs-only change need a live run?", Choice: "No live run", By: "ceo", QuestionID: "notify-task-2-3", Task: "task-2", AnsweredAt: rulingTime.Add(time.Hour)}
	retired := Ruling{Kind: RoutineKind, Question: "Rerun the flaky login test?", Choice: "Rerun it", By: "ceo", QuestionID: "notify-task-3-4", Task: "task-3", AnsweredAt: rulingTime}
	defect := Ruling{Kind: "defect", Question: "Accept the flaky test finding?", Choice: "Accept it", By: "ceo", QuestionID: "notify-task-4-5", Task: "task-4", AnsweredAt: rulingTime}
	stateDir := keepRulings(t, flakyRuling(), docs, retired, defect)
	if err := RetireRuling(stateDir, RulingID(retired.QuestionID), "it no longer holds", rulingTime); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		question string
		want     []string
	}{
		{"the same case", "Should I rerun the flaky checkout test? It has an open issue.", []string{"notify-task-1-7"}},
		{"another case", "Does this docs-only change need a live run?", []string{"notify-task-2-3"}},
		{"no ruling matches", "Which colour for the button?", nil},
		{"an empty question", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			found, err := MatchRulings(stateDir, tc.question)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, ruling := range found {
				got = append(got, ruling.QuestionID)
			}
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if len(got) == 0 || got[0] != tc.want[0] || strings.Contains(strings.Join(got, " "), retired.QuestionID) || strings.Contains(strings.Join(got, " "), defect.QuestionID) {
				t.Errorf("matches = %v, want %v first and no retired or defect ruling", got, tc.want)
			}
		})
	}
}

// Of rulings that match equally, the newest answer comes first, and a copy
// of a ruling's file left in the folder is no ruling.
func TestMatchRulingsPutsTheNewestOfEqualMatchesFirst(t *testing.T) {
	// Arrange
	older := flakyRuling()
	newer := flakyRuling()
	newer.QuestionID, newer.AnsweredAt = "notify-task-5-1", rulingTime.Add(time.Hour)
	stateDir := keepRulings(t, older, newer)
	copied, err := os.ReadFile(filepath.Join(stateDir, "rulings", RulingID(older.QuestionID)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "rulings", RulingID(older.QuestionID)+" - Copy.json"), copied, 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	found, err := MatchRulings(stateDir, older.Question)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].QuestionID != newer.QuestionID {
		t.Errorf("matches = %+v, want the newer of the two equal rulings first and no copy", found)
	}
}

// Retiring a ruling says why, and names a ruling that is kept and still
// live.
func TestRetireRulingRefusesWhatItCannotRetire(t *testing.T) {
	stateDir := keepRulings(t, flakyRuling())
	id := RulingID("notify-task-1-7")
	if err := RetireRuling(stateDir, id, "it no longer holds", rulingTime); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, id, reason, want string
	}{
		{"no reason", RulingID("notify-task-9-9"), " ", "says why"},
		{"no such ruling", RulingID("notify-task-9-9"), "gone", "no ruling"},
		{"not a ruling id", "lesson-0123456789ab", "gone", "no ruling id"},
		{"already retired", id, "again", "already retired"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			err := RetireRuling(stateDir, tc.id, tc.reason, rulingTime)

			// Assert
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("RetireRuling = %v, want it refused with %q", err, tc.want)
			}
		})
	}
}

// The line a goblin's question names its ruling with is read back from the
// question, on its own line or joined into one status line.
func TestNamedRulingReadsTheLineRulingLineWrites(t *testing.T) {
	ruling := flakyRuling()
	ruling.ID = RulingID(ruling.QuestionID)
	line := RulingLine(ruling)
	cases := []struct {
		name, question, want string
	}{
		{"on its own line", "Rerun the flaky test?\n" + line + "\n- it fails one run in ten", ruling.ID},
		{"joined into a status line", "Rerun the flaky test? " + line + " - it fails one run in ten", ruling.ID},
		{"named only in passing", "Rerun it as By ruling " + ruling.ID + ": said?", ""},
		{"no ruling", "Rerun the flaky test?", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := NamedRuling(tc.question)

			// Assert
			if got != tc.want {
				t.Errorf("NamedRuling = %q, want %q", got, tc.want)
			}
		})
	}
}

// A goblin's own words are its question without the line naming its ruling,
// whether its detail lines stand on lines of their own or follow " - " as
// the wake queue keeps them.
func TestOwnWordsDropsOnlyTheRulingsLine(t *testing.T) {
	line := "- By ruling ruling-0123456789ab: Vitest, as answered on 30 Nov 2026 to: Which test runner?"
	cases := []struct {
		name     string
		question string
		want     string
	}{
		{"detail on lines of its own", "Which one?\n" + line + "\n- the vitest config", "Which one?\n- the vitest config"},
		{"detail as the wake queue keeps it", "Which one? " + line + " - the vitest config", "Which one? - the vitest config"},
		{"no detail after it", "Which one? " + line, "Which one?"},
		{"no ruling named", "Which one?", "Which one?"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := OwnWords(tc.question)

			// Assert
			if got != tc.want {
				t.Errorf("OwnWords = %q, want %q", got, tc.want)
			}
		})
	}
}

// Only a ruling's question tells its case: every ruling taken by default
// gives the same reason, so a question that shares words with a ruling's
// choice or reason alone does not fit it.
func TestRulingFitsOnlyAQuestionThatSharesWordsWithItsQuestion(t *testing.T) {
	// Arrange
	lint := Ruling{Kind: RoutineKind, Question: "Which lint preset?", Choice: "Strict", Reason: "Taken by default: the goblin's own recommendation, once the CEO left it unanswered.", By: "default", QuestionID: "notify-task-6-2", Task: "task-6", AnsweredAt: rulingTime}
	stateDir := keepRulings(t, lint)
	cases := []struct {
		name     string
		question string
		want     bool
	}{
		{"the same case", "Which lint preset for the docs?", true},
		{"only its reason's words", "Keep the default port the CEO left?", false},
		{"only its choice's words", "Strict mode for the parser?", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got, err := RulingFits(stateDir, RulingID(lint.QuestionID), tc.question)

			// Assert
			if err != nil || got != tc.want {
				t.Errorf("RulingFits = %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

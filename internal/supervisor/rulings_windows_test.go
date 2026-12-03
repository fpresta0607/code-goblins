package supervisor

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/memory"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// storeRuling is the CEO's earlier answer to another goblin's question about
// the same case, kept as a ruling.
func storeRuling() memory.Ruling {
	return memory.Ruling{Kind: memory.RoutineKind, Question: "Which store for the cache?", Options: []string{"Postgres", "SQLite"}, Choice: "Postgres", Reason: "one store to run", By: wake.AnsweredByCEO, QuestionID: "notify-task-0-3", Task: "task-0", Project: "shop", AnsweredAt: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)}
}

// keepRuling records ruling in h's state.
func keepRuling(t *testing.T, h home.Home, ruling memory.Ruling) {
	t.Helper()
	if err := memory.RecordRuling(h.State, ruling); err != nil {
		t.Fatal(err)
	}
}

// namingQuestion is a goblin's question that names ruling, as goblins notify
// --ruling records it.
func namingQuestion(question string, ruling memory.Ruling) string {
	return "blocked: " + question + " " + memory.RulingLine(ruling) + " options: Postgres | SQLite (Recommended)"
}

// rulingWakes is every queued wake that tells the CEO of a ruling applied.
func rulingWakes(t *testing.T, h home.Home) []wake.Record {
	t.Helper()
	var told []wake.Record
	for _, record := range fleetWakeRecords(t, h, "check") {
		if strings.HasPrefix(record.Detail, "ruling_applied: ") {
			told = append(told, record)
		}
	}
	return told
}

// rulingOf is the ruling kept for the board question of record.
func rulingOf(t *testing.T, h home.Home, record wake.Record) (memory.Ruling, error) {
	t.Helper()
	return memory.ReadRuling(h.State, memory.RulingID(fmt.Sprintf("notify-task-1-%d", record.Seq)))
}

// A goblin's question that names a live ruling whose choice is one of its
// options is answered with that choice at the next minute's check, without
// waiting for the CEO: the goblin hears the ruling, the queue and the board
// record it, the CEO is told once with the commands that overrule it and
// retire the ruling, and no second ruling is kept for it (#3173).
func TestAQuestionNamingALiveRulingTakesItsChoiceAtOnce(t *testing.T) {
	// Arrange
	ruling := storeRuling()
	ruling.ID = memory.RulingID(ruling.QuestionID)
	s, h, record, goblin, _ := askingGoblin(t, namingQuestion("Which store?", ruling), noRun)
	keepRuling(t, h, ruling)

	// Act
	readUntilTaken(t, s, record, 1)

	// Assert
	typed := goblin.waitForLines(t, 1)
	if len(typed) != 1 || !strings.Contains(typed[0], fmt.Sprintf("decision %d: Postgres", record.Seq)) || !strings.Contains(typed[0], "By ruling "+ruling.ID) {
		t.Fatalf("the goblin was typed %q, want Postgres once, by ruling %s", typed, ruling.ID)
	}
	if got := questionRecord(t, h, record); got.Answered != "Postgres" || got.AnsweredBy != wake.AnsweredByRuling {
		t.Errorf("notify = %+v, want Postgres taken by ruling", got)
	}
	q := s.Store.Snapshot().Questions[0]
	if q.AnsweredOption != "Postgres" || q.AnsweredRuling != ruling.ID || q.AnsweredByDefault {
		t.Errorf("board question = %+v, want Postgres by ruling %s", q, ruling.ID)
	}
	told := rulingWakes(t, h)
	if len(told) != 1 || !strings.Contains(told[0].Detail, "goblins rulings --retire "+ruling.ID) || !strings.Contains(told[0].Detail, fmt.Sprintf("goblins answer notify-task-1-%d --option", record.Seq)) {
		t.Errorf("the CEO was told %+v, want one wake with the commands that overrule it and retire %s", told, ruling.ID)
	}
	if _, err := rulingOf(t, h, record); err == nil {
		t.Error("an answer taken by ruling was kept as a second ruling")
	}
}

// A ruling settles no question it does not fit: one retired, one whose
// choice is none of the question's options, one kept from a question that
// always waits for the CEO, one that is not kept, and any ruling named by a
// question that always waits for the CEO itself. Each such question waits
// for the CEO as any other does.
func TestARulingThatDoesNotFitTheQuestionIsNeverApplied(t *testing.T) {
	cases := []struct {
		name     string
		question string
		ruling   func(memory.Ruling) memory.Ruling
		isKept   bool
		isRetire bool
	}{
		{"it is retired", "Which store?", func(r memory.Ruling) memory.Ruling { return r }, true, true},
		{"its choice is none of the options", "Which store?", func(r memory.Ruling) memory.Ruling { r.Choice = "MySQL"; return r }, true, false},
		{"it was about a defect", "Which store?", func(r memory.Ruling) memory.Ruling { r.Kind = "defect"; return r }, true, false},
		{"it is not kept", "Which store?", func(r memory.Ruling) memory.Ruling { return r }, false, false},
		{"the question touches production", "Which store for the production database?", func(r memory.Ruling) memory.Ruling { return r }, true, false},
		{"the question widens the change", "Which store, beyond the brief?", func(r memory.Ruling) memory.Ruling { return r }, true, false},
		{"it is about another case", "Rename the module?", func(r memory.Ruling) memory.Ruling { return r }, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ruling := tc.ruling(storeRuling())
			ruling.ID = memory.RulingID(ruling.QuestionID)
			s, h, record, goblin, _ := askingGoblin(t, namingQuestion(tc.question, ruling), noRun)
			if tc.isKept {
				keepRuling(t, h, ruling)
			}
			if tc.isRetire {
				if err := memory.RetireRuling(h.State, ruling.ID, "the cache moved", time.Now()); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			readAfter(t, s, record, 1, 9)

			// Assert
			assertUntouched(t, s, h, record, goblin)
			if told := rulingWakes(t, h); len(told) != 0 {
				t.Errorf("the CEO was told %+v, want nothing", told)
			}
		})
	}
}

// The CEO overrules an answer taken by ruling like any answer: the goblin
// hears that the CEO's own answer replaces the ruling's, the board shows the
// CEO's, and the CEO's answer is kept as the ruling of this question.
func TestTheCEOOverrulesAnAnswerTakenByRuling(t *testing.T) {
	// Arrange
	ruling := storeRuling()
	ruling.ID = memory.RulingID(ruling.QuestionID)
	s, h, record, goblin, connection := askingGoblin(t, namingQuestion("Which store?", ruling), noRun)
	keepRuling(t, h, ruling)
	readUntilTaken(t, s, record, 1)
	goblin.waitForLines(t, 1)

	// Act
	chosen, _, err := connection.AnswerGoblin(t.Context(), fmt.Sprintf("notify-task-1-%d", record.Seq), "sqlite", "the cache is local")

	// Assert
	if err != nil || chosen != "SQLite" {
		t.Fatalf("AnswerGoblin = %q, %v, want SQLite", chosen, err)
	}
	typed := goblin.waitForLines(t, 2)
	if !strings.Contains(typed[1], "replaces the one taken by ruling "+ruling.ID) {
		t.Errorf("the goblin was typed %q, want the CEO's SQLite replacing the ruling's", typed)
	}
	if q := s.Store.Snapshot().Questions[0]; q.AnsweredOption != "SQLite" || q.AnsweredRuling != "" {
		t.Errorf("board question = %+v, want the CEO's own SQLite", q)
	}
	kept, err := rulingOf(t, h, record)
	if err != nil || kept.Choice != "SQLite" || kept.Reason != "the cache is local" || kept.By != wake.AnsweredByCEO {
		t.Errorf("ruling = %+v, %v, want the CEO's SQLite with its reason", kept, err)
	}
	if earlier, err := memory.ReadRuling(h.State, ruling.ID); err != nil || earlier.Choice != "Postgres" || !earlier.IsLive() {
		t.Errorf("the ruling it overruled = %+v, %v, want it as it was", earlier, err)
	}
}

// Every answer a goblin's question gets is kept as a ruling, with the
// question's first sentence, its kind, the choice, the reason, who gave it,
// its project and when: the CEO's own answer, one taken by default, and the
// CEO's answer to a question no ruling may settle, kept as that kind.
func TestEveryAnswerToAGoblinIsKeptAsARuling(t *testing.T) {
	cases := []struct {
		name       string
		detail     string
		answer     func(t *testing.T, s *Service, connection *CEOConnection, record wake.Record)
		wantChoice string
		wantReason string
		wantBy     string
		wantKind   string
	}{
		{"the CEO's answer", "blocked: Which store?\n- both work options: Postgres | SQLite (Recommended)", func(t *testing.T, _ *Service, connection *CEOConnection, record wake.Record) {
			if _, _, err := connection.AnswerGoblin(t.Context(), fmt.Sprint(record.Seq), "postgres", "one store to run"); err != nil {
				t.Fatal(err)
			}
		}, "Postgres", "one store to run", wake.AnsweredByCEO, memory.RoutineKind},
		{"an answer taken by default", storeQuestion, func(t *testing.T, s *Service, _ *CEOConnection, record wake.Record) {
			readUntilTaken(t, s, record, 10)
		}, "SQLite", "Taken by default: the goblin's own recommendation, once the CEO left it unanswered.", wake.AnsweredByDefault, memory.RoutineKind},
		{"a question whose first line holds a dash", "blocked: Which store - one or two?\n- both work options: Postgres | SQLite (Recommended)", func(t *testing.T, _ *Service, connection *CEOConnection, record wake.Record) {
			if _, _, err := connection.AnswerGoblin(t.Context(), fmt.Sprint(record.Seq), "postgres", ""); err != nil {
				t.Fatal(err)
			}
		}, "Postgres", "", wake.AnsweredByCEO, memory.RoutineKind},
		{"a question no ruling settles", "blocked: Which store for the production database? options: Postgres | SQLite (Recommended)", func(t *testing.T, _ *Service, connection *CEOConnection, record wake.Record) {
			if _, _, err := connection.AnswerGoblin(t.Context(), fmt.Sprint(record.Seq), "postgres", ""); err != nil {
				t.Fatal(err)
			}
		}, "Postgres", "", wake.AnsweredByCEO, "production"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, h, record, _, connection := askingGoblin(t, tc.detail, noRun)
			meta, err := state.ReadTaskMeta(h.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}

			// Act
			tc.answer(t, s, connection, record)

			// Assert
			kept, err := rulingOf(t, h, record)
			if err != nil {
				t.Fatal(err)
			}
			if kept.Question != strings.TrimPrefix(strings.SplitN(strings.SplitN(tc.detail, "\n", 2)[0], " options:", 2)[0], "blocked: ") || kept.Choice != tc.wantChoice || kept.Reason != tc.wantReason || kept.By != tc.wantBy || kept.Kind != tc.wantKind || kept.Project != filepath.Base(meta.Project) || kept.Task != "task-1" || kept.AnsweredAt.IsZero() {
				t.Errorf("ruling = %+v, want %s by %s, reason %q, kind %s", kept, tc.wantChoice, tc.wantBy, tc.wantReason, tc.wantKind)
			}
			found, err := memory.MatchRulings(h.State, "Which store should I use?")
			if err != nil {
				t.Fatal(err)
			}
			if isFound := len(found) == 1; isFound != (tc.wantKind == memory.RoutineKind) {
				t.Errorf("a lookup found %+v, want the ruling only when a ruling may settle its kind", found)
			}
		})
	}
}

// A ruling kept from an answer taken by default is the goblin's own
// recommendation, so it settles nothing while default answers are off.
func TestARulingTakenByDefaultSettlesNothingWhileDefaultsAreOff(t *testing.T) {
	// Arrange
	ruling := storeRuling()
	ruling.By = wake.AnsweredByDefault
	ruling.ID = memory.RulingID(ruling.QuestionID)
	s, h, record, goblin, _ := askingGoblin(t, namingQuestion("Which store?", ruling), noRun)
	keepRuling(t, h, ruling)
	writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"default_answer_minutes": 0}`)

	// Act
	readAfter(t, s, record, 1, 60)

	// Assert
	assertUntouched(t, s, h, record, goblin)
	if told := rulingWakes(t, h); len(told) != 0 {
		t.Errorf("the CEO was told %+v, want nothing", told)
	}
}

// A question that names a ruling is answered by it once it is on the board:
// a minute's check that comes before it waits for it without an error, as
// the CEO's answer does, and never gives the question up.
func TestARulingNamedBeforeItsQuestionReachesTheBoardWaitsForIt(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	primaryFixture(t, store)
	meta := makeNative(t, h.State, "task-1")
	meta.Harness = "claude"
	// A live goblin's generation names when it started, which is how the
	// supervisor finds who asked a question the board does not hold yet.
	meta.SpawnGen = fmt.Sprintf("s%d", time.Now().Add(-time.Hour).UnixNano())
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	repository := exec.Command("git", "init", "-q", "-b", "feat/store")
	repository.Dir = meta.Worktree
	if out, err := repository.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	ruling := storeRuling()
	ruling.ID = memory.RulingID(ruling.QuestionID)
	keepRuling(t, h, ruling)
	record, err := wake.Append(h.State, "notify", meta.ID, namingQuestion("Which store?", ruling))
	if err != nil {
		t.Fatal(err)
	}
	goblin := goblinTerminal(t, h.State, meta.ID)
	connection := &CEOConnection{State: h.State}
	servePipe(t, store, connection)
	s := &Service{Store: store, Options: Options{CEO: connection, Gate: noRun}}

	// Act
	readAfter(t, s, record, 1)
	early := goblin.lines(t)
	surfaced(t, store, meta, record, connection)
	readUntilTaken(t, s, record, 2)

	// Assert
	if len(early) != 0 {
		t.Errorf("before the board had it the goblin was typed %q, want nothing", early)
	}
	if typed := goblin.waitForLines(t, 1); len(typed) != 1 || !strings.Contains(typed[0], "By ruling "+ruling.ID) {
		t.Errorf("the goblin was typed %q, want the ruling's answer once", typed)
	}
}

// An answer by ruling whose delivery fails is never tried again: the CEO is
// told once, in the ruling's words, and the question waits for the CEO.
func TestAnAnswerByRulingThatFailsIsNeverTriedAgain(t *testing.T) {
	// Arrange
	ruling := storeRuling()
	ruling.ID = memory.RulingID(ruling.QuestionID)
	s, h, record, goblin, _ := askingGoblin(t, namingQuestion("Which store?", ruling), noRun)
	keepRuling(t, h, ruling)
	goblin.drawsDraft(t, "claude", "half a thought")
	failedWakes := func() []wake.Record {
		var told []wake.Record
		for _, queued := range fleetWakeRecords(t, h, "check") {
			if strings.HasPrefix(queued.Detail, "ruling_failed: ") {
				told = append(told, queued)
			}
		}
		return told
	}

	// Act
	minute := 1
	for deadline := time.Now().Add(3 * time.Minute); len(failedWakes()) == 0; minute++ {
		if time.Now().After(deadline) {
			t.Fatalf("no failed ruling was told by minute %d", minute)
		}
		_ = s.checkFleet(t.Context(), record.Time.Add(time.Duration(minute)*time.Minute))
	}
	readAfter(t, s, record, minute, minute+1)

	// Assert
	if told := failedWakes(); len(told) != 1 || !strings.Contains(told[0].Detail, "named ruling "+ruling.ID) {
		t.Errorf("the CEO was told %+v, want one wake naming ruling %s", told, ruling.ID)
	}
	if typed := goblin.lines(t); len(typed) != 0 {
		t.Errorf("the goblin was typed %q, want nothing", typed)
	}
	if got := questionRecord(t, h, record); got.Answered != "" {
		t.Errorf("notify = %+v, want it left to the CEO", got)
	}
}

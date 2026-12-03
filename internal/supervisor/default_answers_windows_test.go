package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// storeQuestion is a goblin's low-stakes question that names its
// recommendation.
const storeQuestion = "blocked: Which store? options: Postgres | SQLite (Recommended)"

// parkedGate is a gate whose run on the goblin's branch reads as the test
// sets it.
type parkedGate struct {
	progress pipeline.Progress
	err      error
}

func (g parkedGate) Progress(context.Context, string, string) (pipeline.Progress, error) {
	return g.progress, g.err
}

func (parkedGate) CanSteer(context.Context, string, string, string) error { return nil }

func (parkedGate) CanTypeFreshDetached(context.Context, string) error { return errNotProvedFresh }

// noRun is a gate with no run on the goblin's branch.
var noRun = parkedGate{err: pipeline.ErrNoProgress}

// parkedOn is a gate whose run on the goblin's branch is parked at review in
// status with findings.
func parkedOn(status, findings string) parkedGate {
	return parkedGate{progress: pipeline.Progress{Status: "running", Steps: []pipeline.ProgressStep{{Name: "review", Status: status, Findings: findings}}}}
}

// askingGoblin is a live native goblin, task-1, gated by no-mistakes on its
// branch feat/store, that asked the CEO detail as a notify now on the board.
// The supervisor's minute check runs with gate as its gate reader.
func askingGoblin(t *testing.T, detail string, gate ProgressReader) (*Service, home.Home, wake.Record, hostedTerminal, *CEOConnection) {
	t.Helper()
	store, h := testStore(t)
	primaryFixture(t, store)
	meta := makeNative(t, h.State, "task-1")
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	repository := exec.Command("git", "init", "-q", "-b", "feat/store")
	repository.Dir = meta.Worktree
	if out, err := repository.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	record, err := wake.Append(h.State, "notify", meta.ID, detail)
	if err != nil {
		t.Fatal(err)
	}
	goblin := goblinTerminal(t, h.State, meta.ID)
	connection := &CEOConnection{State: h.State}
	servePipe(t, store, connection)
	surfaced(t, store, meta, record, connection)
	return &Service{Store: store, Options: Options{CEO: connection, Gate: gate}}, h, record, goblin, connection
}

// readAfter takes the supervisor's minute reading at each of minutes after
// record was raised.
func readAfter(t *testing.T, s *Service, record wake.Record, minutes ...int) {
	t.Helper()
	for _, minute := range minutes {
		if err := s.checkFleet(t.Context(), record.Time.Add(time.Duration(minute)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
}

// readUntilTaken takes the supervisor's minute reading from minute on, a
// minute later each time, until the notify of record is answered in the
// CEO's place, and returns the minute that answered it. The supervisor does
// the same every minute: a reading whose gate check outlasts the 10-second
// deadline of its git read, as on a disk that stalls, leaves the question
// for the next one, so no test counts on one reading.
func readUntilTaken(t *testing.T, s *Service, record wake.Record, minute int) int {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Minute); ; minute++ {
		readAfter(t, s, record, minute)
		if questionRecord(t, s.Store.Home, record).Answered != "" {
			return minute
		}
		if time.Now().After(deadline) {
			t.Fatalf("notify %d was still unanswered at minute %d", record.Seq, minute)
		}
	}
}

// defaultAnswerWakes is every queued wake that tells the CEO of a default
// answer.
func defaultAnswerWakes(t *testing.T, h home.Home) []wake.Record {
	t.Helper()
	var told []wake.Record
	for _, record := range fleetWakeRecords(t, h, "check") {
		if strings.HasPrefix(record.Detail, "default_answer: ") {
			told = append(told, record)
		}
	}
	return told
}

// questionRecord is record as the wake queue now holds it.
func questionRecord(t *testing.T, h home.Home, record wake.Record) wake.Record {
	t.Helper()
	pending, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	for _, queued := range pending {
		if queued.Seq == record.Seq {
			return queued
		}
	}
	t.Fatalf("notify %d left the queue", record.Seq)
	return wake.Record{}
}

// assertUntouched fails unless the goblin's question still waits for the CEO:
// nothing typed to the goblin, the notify unanswered, the board question
// open and the CEO told nothing.
func assertUntouched(t *testing.T, s *Service, h home.Home, record wake.Record, goblin hostedTerminal) {
	t.Helper()
	if typed := goblin.lines(t); len(typed) != 0 {
		t.Errorf("the goblin was typed %q, want nothing", typed)
	}
	if got := questionRecord(t, h, record); got.Answered != "" {
		t.Errorf("notify = %+v, want it unanswered", got)
	}
	if q := s.Store.Snapshot().Questions[0]; q.Status != "pending" || q.AnsweredBy != "" {
		t.Errorf("board question = %+v, want it still open", q)
	}
	if told := defaultAnswerWakes(t, h); len(told) != 0 {
		t.Errorf("the CEO was told %+v, want nothing", told)
	}
}

// A goblin's low-stakes question the CEO leaves unanswered for ten minutes is
// answered with the goblin's own recommendation: the goblin hears it as taken
// by default, the queue and the board record it so, and the CEO is told once,
// with the command that changes it (#3172).
func TestAQuestionUnansweredForTenMinutesTakesTheGoblinsOwnRecommendation(t *testing.T) {
	// Arrange
	s, h, record, goblin, _ := askingGoblin(t, storeQuestion, noRun)
	readAfter(t, s, record, 1, 9)
	if typed := goblin.lines(t); len(typed) != 0 {
		t.Fatalf("at nine minutes the goblin was typed %q, want nothing yet", typed)
	}

	// Act
	taken := readUntilTaken(t, s, record, 10)
	readAfter(t, s, record, taken+1, taken+20)

	// Assert
	typed := goblin.waitForLines(t, 1)
	if len(typed) != 1 || !strings.Contains(typed[0], fmt.Sprintf("decision %d: SQLite", record.Seq)) || !strings.Contains(typed[0], "Taken by default") {
		t.Fatalf("the goblin was typed %q, want SQLite once, taken by default", typed)
	}
	if got := questionRecord(t, h, record); got.Answered != "SQLite" || got.AnsweredBy != wake.AnsweredByDefault {
		t.Errorf("notify = %+v, want SQLite taken by default", got)
	}
	q := s.Store.Snapshot().Questions[0]
	if q.Status != "succeeded" || q.AnsweredOption != "SQLite" || q.AnsweredBy != "ceo" || !q.AnsweredByDefault || q.AnsweredAt == nil || !q.AnsweredAt.Equal(record.Time.Add(time.Duration(taken)*time.Minute)) {
		t.Errorf("board question = %+v, want SQLite taken by default at minute %d", q, taken)
	}
	told := defaultAnswerWakes(t, h)
	want := fmt.Sprintf("goblins answer notify-task-1-%d --option", record.Seq)
	if len(told) != 1 || !strings.Contains(told[0].Detail, "Which store?") || !strings.Contains(told[0].Detail, "SQLite") || !strings.Contains(told[0].Detail, want) {
		t.Errorf("the CEO was told %+v, want one wake naming the question, SQLite and %q", told, want)
	}
}

// A question the CEO answers itself at nine minutes is never answered again
// by default.
func TestAQuestionTheCEOAnswersAtNineMinutesIsNotTakenByDefault(t *testing.T) {
	// Arrange
	s, h, record, goblin, connection := askingGoblin(t, storeQuestion, noRun)
	readAfter(t, s, record, 9)
	if _, _, err := connection.AnswerGoblin(t.Context(), fmt.Sprint(record.Seq), "postgres", ""); err != nil {
		t.Fatal(err)
	}

	// Act
	readAfter(t, s, record, 10, 30)

	// Assert
	if typed := goblin.lines(t); len(typed) != 1 || !strings.Contains(typed[0], "Postgres") {
		t.Errorf("the goblin was typed %q, want only the CEO's Postgres", typed)
	}
	if got := questionRecord(t, h, record); got.AnsweredBy != wake.AnsweredByCEO || got.Answered != "Postgres" {
		t.Errorf("notify = %+v, want the CEO's answer", got)
	}
	if told := defaultAnswerWakes(t, h); len(told) != 0 {
		t.Errorf("the CEO was told %+v of a default answer, want none", told)
	}
}

// A question that would accept a defect, widen the change beyond its brief,
// spend money or credits, or touch production waits for the CEO however long
// it takes, and so does one whose gate run is parked on a defect or cannot be
// read, or one with no recommendation to take. Its words and its run decide,
// not the goblin.
func TestAQuestionThatMustWaitForTheCEOIsNeverTakenByDefault(t *testing.T) {
	cases := []struct {
		name   string
		detail string
		gate   ProgressReader
	}{
		{"it accepts a defect", "blocked: Accept the flaky test and go on? options: Accept it (Recommended) | Fix it", noRun},
		{"it widens the change beyond the brief", "blocked: Tidy the settings page as well, outside the brief? options: Tidy it too (Recommended) | Leave it", noRun},
		{"it spends money", "blocked: Buy a bigger runner for the suite? options: Buy it (Recommended) | Keep the small one", noRun},
		{"it spends credits", "blocked: Use 40 more credits on a longer run? options: Run longer (Recommended) | Stop here", noRun},
		{"it deploys", "blocked: Ship the fix to the site? options: Deploy now (Recommended) | Wait for the CEO", noRun},
		{"it touches production data", "blocked: Clear the old rows? options: Clear them in the production database (Recommended) | Keep them", noRun},
		{"it touches a credential", "blocked: Which token should the import use? options: The new one (Recommended) | The old one", noRun},
		{"it merges", "blocked: Land the branch now? options: Merge it (Recommended) | Hold it", noRun},
		{"it names an SSH key", "blocked: Which SSH key should the import use? options: The new one (Recommended) | The old one", noRun},
		{"it names a signing key", "blocked: Use the existing signing key or generate a new one? options: Reuse the signing key (Recommended) | Generate one", noRun},
		{"it force-pushes", "blocked: Send the rebased branch up? options: Force-push it (Recommended) | Leave it", noRun},
		{"it deletes something", "blocked: Clear out the old fixtures folder? options: Delete it (Recommended) | Keep it", noRun},
		{"it rewrites history", "blocked: Start the branch over? options: Reset it to its first commit (Recommended) | Keep it", noRun},
		{"its gate run is parked on an error finding", storeQuestion, parkedOn("awaiting_approval", `{"findings":[{"id":"r1","severity":"error","category":"style","description":"x"}]}`)},
		{"its gate run is parked on a correctness finding", storeQuestion, parkedOn("fix_review", `{"findings":[{"id":"r1","severity":"warning","category":"correctness","description":"x"}]}`)},
		{"its gate run failed a step", storeQuestion, parkedOn("failed", "")},
		{"its gate run cannot be read", storeQuestion, parkedGate{err: errors.New("the gate's database is locked")}},
		{"its gate run ended failed", storeQuestion, parkedGate{progress: pipeline.Progress{Status: "failed"}}},
		{"its gate run's findings cannot be read", storeQuestion, parkedOn("awaiting_approval", "not json")},
		{"it names no recommendation", "blocked: Which store? options: Postgres | SQLite", noRun},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, h, record, goblin, _ := askingGoblin(t, tc.detail, tc.gate)

			// Act
			readAfter(t, s, record, 10, 60)

			// Assert
			assertUntouched(t, s, h, record, goblin)
		})
	}
}

// A question that can no longer be answered by default, because its goblin
// restarted or the Overlord's own answer is on its way, is passed over
// without an error: the minute check must not report an ordinary reason to
// leave a question to the CEO as a supervisor failure every minute.
func TestAQuestionThatCanNoLongerBeAnsweredIsPassedOverWithoutAnError(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T, s *Service, h home.Home)
	}{
		{"its goblin restarted", func(t *testing.T, _ *Service, h home.Home) {
			meta, err := state.ReadTaskMeta(h.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			meta.SpawnGen = "g2"
			if err := state.WriteTaskMeta(h.State, meta); err != nil {
				t.Fatal(err)
			}
		}},
		{"the Overlord's answer is on its way", func(t *testing.T, s *Service, _ home.Home) {
			q := s.Store.Snapshot().Questions[0]
			if _, err := s.Store.Queue(Action{ID: "his-answer", Kind: "goblin_answer", Generation: q.Identity, QuestionID: q.ID, Text: "Postgres", AnswerKind: "option"}); err != nil {
				t.Fatal(err)
			}
		}},
		// His choice stays his even when its delivery failed: the CEO, not
		// the supervisor, decides what replaces it.
		{"the Overlord's answer failed", func(t *testing.T, s *Service, _ home.Home) {
			q := s.Store.Snapshot().Questions[0]
			if _, err := s.Store.Queue(Action{ID: "his-answer", Kind: "goblin_answer", Generation: q.Identity, QuestionID: q.ID, Text: "Postgres", AnswerKind: "option"}); err != nil {
				t.Fatal(err)
			}
			if err := s.Store.ProcessOne(t.Context(), func(context.Context, Action) (Evaluation, error) {
				return Evaluation{}, fmt.Errorf("the goblin's terminal is gone: %w", ErrNotSent)
			}); err != nil {
				t.Fatal(err)
			}
			if q := s.Store.Snapshot().Questions[0]; q.Status != "failed" {
				t.Fatalf("board question = %+v, want his answer failed", q)
			}
		}},
		{"its goblin reported again since it asked", func(t *testing.T, _ *Service, h home.Home) {
			if _, err := wake.Append(h.State, "notify", "task-1", "working: settled on SQLite myself"); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, h, record, goblin, _ := askingGoblin(t, storeQuestion, noRun)
			tc.arrange(t, s, h)

			// Act
			readAfter(t, s, record, 10, 11)

			// Assert
			if typed := goblin.lines(t); len(typed) != 0 {
				t.Errorf("the goblin was typed %q, want nothing", typed)
			}
			if got := questionRecord(t, h, record); got.Answered != "" {
				t.Errorf("notify = %+v, want it unanswered", got)
			}
			if told := defaultAnswerWakes(t, h); len(told) != 0 {
				t.Errorf("the CEO was told %+v, want nothing", told)
			}
		})
	}
}

// A gate run parked on a defect on one of the task's extra worktrees holds
// its question for the CEO as one on its own worktree does.
func TestAQuestionWhoseExtraWorktreesRunIsParkedOnADefectWaitsForTheCEO(t *testing.T) {
	// Arrange
	s, h, record, goblin, _ := askingGoblin(t, storeQuestion, branchGate{runs: map[string]pipeline.Progress{"feat/extra": parkedOn("fix_review", `{"findings":[{"id":"r1","severity":"warning","category":"correctness","description":"x"}]}`).progress}})
	extra := t.TempDir()
	repository := exec.Command("git", "init", "-q", "-b", "feat/extra")
	repository.Dir = extra
	if out, err := repository.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	meta, err := state.ReadTaskMeta(h.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Extras = append(meta.Extras, extra)
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}

	// Act
	readAfter(t, s, record, 10, 60)

	// Assert
	assertUntouched(t, s, h, record, goblin)
}

// A default answer whose delivery fails is never tried again, since some of
// it may have been typed: the CEO is told once why, and the question waits
// for the CEO.
func TestADefaultAnswerThatFailsIsNeverTriedAgain(t *testing.T) {
	// Arrange
	s, h, record, goblin, _ := askingGoblin(t, storeQuestion, noRun)
	goblin.drawsDraft(t, "claude", "half a thought")
	failedWakes := func() []wake.Record {
		var told []wake.Record
		for _, queued := range fleetWakeRecords(t, h, "check") {
			if strings.HasPrefix(queued.Detail, "default_answer_failed: ") {
				told = append(told, queued)
			}
		}
		return told
	}

	// Act
	minute := 10
	for deadline := time.Now().Add(3 * time.Minute); len(failedWakes()) == 0; minute++ {
		if time.Now().After(deadline) {
			t.Fatalf("no failed default answer was told by minute %d", minute)
		}
		_ = s.checkFleet(t.Context(), record.Time.Add(time.Duration(minute)*time.Minute))
	}
	readAfter(t, s, record, minute, minute+1)

	// Assert
	want := fmt.Sprintf("goblins answer notify-task-1-%d --option", record.Seq)
	if told := failedWakes(); len(told) != 1 || !strings.Contains(told[0].Detail, want) {
		t.Errorf("the CEO was told %+v, want one wake saying it failed, with %q", told, want)
	}
	if typed := goblin.lines(t); len(typed) != 0 {
		t.Errorf("the goblin was typed %q, want nothing", typed)
	}
	if got := questionRecord(t, h, record); got.Answered != "" {
		t.Errorf("notify = %+v, want it left to the CEO", got)
	}
}

// The CEO's change of a default answer still on its way to a goblin in a turn
// is refused with nothing typed, so two deliveries never race for one
// question.
func TestTheCEOsChangeWaitsForTheDefaultAnswerToLand(t *testing.T) {
	// Arrange
	s, _, record, goblin, connection := askingGoblin(t, storeQuestion, noRun)
	goblin.startTurn(t)
	readUntilTaken(t, s, record, 10)
	goblin.waitForLines(t, 1)
	if q := s.Store.Snapshot().Questions[0]; q.Status != "running" {
		t.Fatalf("board question = %+v, want the default answer on its way", q)
	}

	// Act
	_, _, err := connection.AnswerGoblin(t.Context(), fmt.Sprintf("notify-task-1-%d", record.Seq), "postgres", "")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "still on its way") {
		t.Errorf("AnswerGoblin = %v, want the change refused until the default answer lands", err)
	}
	if typed := goblin.lines(t); len(typed) != 1 {
		t.Errorf("the goblin was typed %q, want only the default answer", typed)
	}
}

// An answer taken by default while the Overlord is away is the supervisor's,
// so the board never marks it as the CEO's answer given while he was away.
func TestADefaultAnswerWhileTheOverlordIsAwayIsNotMarkedAway(t *testing.T) {
	// Arrange
	s, h, record, _, _ := askingGoblin(t, storeQuestion, noRun)
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Act
	readUntilTaken(t, s, record, 10)

	// Assert
	if q := s.Store.Snapshot().Questions[0]; !q.AnsweredByDefault || q.AnsweredAway {
		t.Errorf("board question = %+v, want it taken by default and not marked away", q)
	}
}

// A default answer closes the page asks and the waits that follow its
// question as taken by default, not as answered by the CEO, who never
// answered it.
func TestADefaultAnswerClosesTheItemsBehindItAsTakenByDefault(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	asked := time.Now().UTC().Add(-time.Hour)
	q := Question{ID: "notify-task-1-7", Task: "task-1", Identity: "goblin", Text: "Which store?", Options: []string{"Postgres", "SQLite"}, Status: "pending", Seq: 7, AsksPage: "store.html", CreatedAt: asked}
	store.db.Questions = append(store.db.Questions, q)
	store.db.Reviews = append(store.db.Reviews,
		Review{ID: "page", Task: "task-1", Identity: "goblin", Lavish: "store.html", State: "open", CreatedAt: asked.Add(-time.Minute)},
		Review{ID: "wait", Task: "task-1", Identity: "goblin", Follows: q.ID, State: "open", CreatedAt: asked},
	)

	// Act
	err := store.recordCEOAnswer(ceoAnswer{QuestionID: q.ID, Option: "SQLite", Answer: "SQLite", At: asked.Add(10 * time.Minute), ByDefault: true})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range store.Snapshot().Reviews {
		if r.State != "answered" || !strings.Contains(strings.ToLower(r.Reason), "taken by default") || strings.Contains(r.Reason, "The CEO answered") {
			t.Errorf("%s = %+v, want it closed as taken by default", r.ID, r)
		}
	}
}

// A gate run parked only on findings that are no defect leaves the question
// low-stakes.
func TestAQuestionWhoseGateRunHoldsNoDefectIsTakenByDefault(t *testing.T) {
	// Arrange
	gate := parkedOn("awaiting_approval", `{"findings":[{"id":"r1","severity":"warning","category":"naming","description":"x"}]}`)
	s, h, record, goblin, _ := askingGoblin(t, storeQuestion, gate)

	// Act
	readUntilTaken(t, s, record, 10)

	// Assert
	if typed := goblin.waitForLines(t, 1); len(typed) != 1 {
		t.Errorf("the goblin was typed %q, want the default answer", typed)
	}
	if told := defaultAnswerWakes(t, h); len(told) != 1 {
		t.Errorf("the CEO was told %+v, want one default answer", told)
	}
}

// The Overlord's own questions, which the CEO raises with goblins question,
// are never answered by default however long they wait.
func TestTheOverlordsQuestionIsNeverTakenByDefault(t *testing.T) {
	// Arrange
	s, h, record, _, _ := askingGoblin(t, "blocked: Accept the flaky test? options: Accept it (Recommended) | Fix it", noRun)
	asked := Question{ID: "question-ceo", Identity: strings.Repeat("c", 64), Text: "Ship it?", Options: []string{"Yes", "No"}, Recommended: "Yes", CreatedAt: record.Time}
	if err := s.Store.acceptQuestion(asked); err != nil {
		t.Fatal(err)
	}

	// Act
	readAfter(t, s, record, 10, 120)

	// Assert
	for _, q := range s.Store.Snapshot().Questions {
		if q.ID == asked.ID && (q.Status != "pending" || q.AnsweredBy != "") {
			t.Errorf("his question = %+v, want it still his to answer", q)
		}
	}
	if told := defaultAnswerWakes(t, h); len(told) != 0 {
		t.Errorf("the CEO was told %+v, want nothing", told)
	}
}

// The CEO changes an answer taken by default with goblins answer, before or
// after its drain retired the notify, and the goblin hears it as a normal
// answer that replaces the default one. The CEO's own answer is final.
func TestTheCEOReversesAnAnswerTakenByDefault(t *testing.T) {
	cases := []struct {
		name      string
		isDrained bool
	}{
		{"before the drain", false},
		{"after the drain", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, h, record, goblin, connection := askingGoblin(t, storeQuestion, noRun)
			readUntilTaken(t, s, record, 10)
			goblin.waitForLines(t, 1)
			if tc.isDrained {
				if err := wake.AckThrough(h.State, defaultAnswerWakes(t, h)[0].Seq); err != nil {
					t.Fatal(err)
				}
			}
			id := fmt.Sprintf("notify-task-1-%d", record.Seq)

			// Act
			chosen, _, err := connection.AnswerGoblin(t.Context(), id, "postgres", "")
			_, _, againErr := connection.AnswerGoblin(t.Context(), id, "sqlite", "")

			// Assert
			if err != nil || chosen != "Postgres" {
				t.Fatalf("AnswerGoblin = %q, %v, want Postgres", chosen, err)
			}
			if againErr == nil {
				t.Error("a second change of the CEO's own answer was accepted")
			}
			typed := goblin.waitForLines(t, 2)
			if len(typed) != 2 || !strings.Contains(typed[1], fmt.Sprintf("decision %d: Postgres", record.Seq)) || !strings.Contains(typed[1], "replaces the one taken by default") {
				t.Fatalf("the goblin was typed %q, want the CEO's Postgres replacing the default", typed)
			}
			q := s.Store.Snapshot().Questions[0]
			// The goblin works on the default answer, so the change waits for
			// its next tool call as any answer to a goblin in a turn does.
			if q.AnsweredOption != "Postgres" || q.AnsweredBy != "ceo" || q.AnsweredByDefault || !slices.Contains([]string{"running", "succeeded"}, q.Status) {
				t.Errorf("board question = %+v, want the CEO's own Postgres on its way or delivered", q)
			}
		})
	}
}

// The Overlord's own change of an answer taken by default is his, so it reads
// as his and the CEO's goblins answer cannot replace it.
func TestTheOverlordsChangeOfADefaultAnswerIsNotTheCEOsToReplace(t *testing.T) {
	cases := []struct {
		name      string
		isDrained bool
	}{
		{"before the drain", false},
		{"after the drain", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, h, record, goblin, connection := askingGoblin(t, storeQuestion, noRun)
			readUntilTaken(t, s, record, 10)
			goblin.waitForLines(t, 1)
			if tc.isDrained {
				if err := wake.AckThrough(h.State, defaultAnswerWakes(t, h)[0].Seq); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := change(s.Store, "his-change", s.Store.Snapshot().Questions[0], "Postgres"); err != nil {
				t.Fatal(err)
			}

			// Act
			_, _, err := connection.AnswerGoblin(t.Context(), fmt.Sprintf("notify-task-1-%d", record.Seq), "sqlite", "")

			// Assert
			if err == nil {
				t.Error("the CEO's goblins answer replaced the Overlord's change")
			}
			if typed := goblin.lines(t); len(typed) != 1 {
				t.Errorf("the goblin was typed %q, want only the default answer", typed)
			}
			if q := s.Store.Snapshot().Questions[0]; q.AnsweredByDefault || q.AnsweredBy != "overlord" || q.AnsweredOption != "Postgres" {
				t.Errorf("board question = %+v, want his Postgres", q)
			}
		})
	}
}

// Only the supervisor takes an answer by default: an answer the CEO's pipe
// carries marked as one is the CEO's own, so it is final.
func TestAnAnswerOverTheCEOsPipeIsNeverTakenByDefault(t *testing.T) {
	// Arrange
	s, h, _, _, _ := askingGoblin(t, storeQuestion, noRun)
	q := s.Store.Snapshot().Questions[0]

	// Act
	err := sendPipeRequest(h.State, runPipeRequest{Kind: "answer", Answer: &ceoAnswer{QuestionID: q.ID, Option: "SQLite", Answer: "SQLite", ByDefault: true, At: time.Now().UTC()}})
	againErr := sendPipeRequest(h.State, runPipeRequest{Kind: "answer", Answer: &ceoAnswer{QuestionID: q.ID, Option: "Postgres", Answer: "Postgres", At: time.Now().UTC()}})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if againErr == nil {
		t.Error("a later CEO answer replaced the one the pipe carried")
	}
	if got := s.Store.Snapshot().Questions[0]; got.AnsweredByDefault || got.AnsweredBy != "ceo" || got.AnsweredOption != "SQLite" {
		t.Errorf("board question = %+v, want the CEO's own SQLite", got)
	}
}

// The wait runs from the notify's own time, so a supervisor that restarts
// during it answers on time, and one that restarts after answering, even
// having lost its record that it told the CEO, never answers or tells twice.
func TestADefaultAnswerSurvivesASupervisorRestart(t *testing.T) {
	// Arrange
	s, h, record, goblin, connection := askingGoblin(t, storeQuestion, noRun)
	readAfter(t, s, record, 5)

	// Act
	restarted := &Service{Store: s.Store, Options: Options{CEO: connection, Gate: noRun}}
	taken := readUntilTaken(t, restarted, record, 10)
	goblin.waitForLines(t, 1)
	if err := os.Remove(fleetWakesPath(h.State)); err != nil {
		t.Fatal(err)
	}
	again := &Service{Store: s.Store, Options: Options{CEO: connection, Gate: noRun}}
	readAfter(t, again, record, taken+1, taken+2)

	// Assert
	if typed := goblin.lines(t); len(typed) != 1 {
		t.Errorf("the goblin was typed %q, want one default answer", typed)
	}
	if told := defaultAnswerWakes(t, h); len(told) != 1 {
		t.Errorf("the CEO was told %+v, want one wake", told)
	}
}

// A wait of 0 minutes in config/fleet.json turns default answers off.
func TestADefaultAnswerWaitOfZeroNeverAnswers(t *testing.T) {
	// Arrange
	s, h, record, goblin, _ := askingGoblin(t, storeQuestion, noRun)
	writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"default_answer_minutes": 0}`)

	// Act
	readAfter(t, s, record, 10, 240)

	// Assert
	assertUntouched(t, s, h, record, goblin)
}

package supervisor

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/state"
)

func TestNativeResumeReceiptReadsOnlyTheSavedOldSession(t *testing.T) {
	// Arrange
	profile := useConversations(t)
	const session = "11111111-aaaa-4bbb-8ccc-000000000001"
	const other = "22222222-aaaa-4bbb-8ccc-000000000002"
	since := time.Now().UTC().Add(-time.Second)
	meta := state.TaskMeta{Harness: "codex", Worktree: t.TempDir(), SpawnGen: "s1792799400000000000"}
	text := "Read the current recovery instruction and resume now."
	takenInRecord(t, profile, "codex", session, meta.Worktree, text)
	takenInRecord(t, profile, "codex", other, meta.Worktree, "an unrelated prompt")

	// Act
	owned := NativeTook(t.Context(), meta, session, text, since)
	foreign := NativeTook(t.Context(), meta, other, text, since)
	oldPrompt := NativeTook(t.Context(), meta, session, text, time.Now().UTC().Add(time.Second))

	// Assert
	if !owned || foreign || oldPrompt {
		t.Fatalf("owned=%t foreign=%t before-submit=%t; want only the new prompt in the saved old session", owned, foreign, oldPrompt)
	}
}

// sentAnswer queues the Overlord's answer to a CEO question and delivers it
// as typed and submitted into the CEO's terminal at since, not yet taken.
func sentAnswer(t *testing.T, store *Store, since time.Time) Action {
	t.Helper()
	_, identity, _, _ := primaryFixture(t, store)
	q := Question{ID: "question-1", Identity: identity, Text: "Choose", Options: []string{"One", "Two"}, CreatedAt: since.Add(-time.Minute)}
	if err := store.acceptQuestion(q); err != nil {
		t.Fatal(err)
	}
	a := Action{ID: "answer-1", Kind: "ceo_answer", Generation: identity, QuestionID: q.ID, Text: "One"}
	if _, err := store.Queue(a); err != nil {
		t.Fatal(err)
	}
	deliver := func(context.Context, Action) (Evaluation, error) {
		return Evaluation{Reason: sentToCEO, Awaiting: &Awaiting{Host: "ceo-host", Since: since}}, nil
	}
	if err := store.ProcessOne(context.Background(), deliver); err != nil {
		t.Fatal(err)
	}
	return a
}

// outcome is what the board shows of the answer and its question.
func outcome(store *Store) (Action, Question) {
	snapshot := store.Snapshot()
	return snapshot.Actions[0], snapshot.Questions[0]
}

var (
	idle    = func(Awaiting) terminalLook { return terminalLook{} }
	working = func(Awaiting) terminalLook { return terminalLook{Working: true} }
	gone    = func(Awaiting) terminalLook { return terminalLook{Gone: true} }
	// took is a terminal whose harness's record of the conversation shows
	// the text taken.
	took = func(Awaiting) terminalLook { return terminalLook{Took: true} }
)

// The Overlord, 2026-10-01, on answers that had all arrived: "Delivery
// unconfirmed ... I get these command center blips and errors, fix". The CEO
// took each some seconds after the confirmation window. Such an answer reads
// sent, then delivered once the CEO's record shows it taken, and never warns.
func TestAnAnswerTheCEOTakesLateReadsSentThenDelivered(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	since := time.Now().UTC().Add(-time.Minute)
	sentAnswer(t, store, since)

	// Act
	sent, asked := outcome(store)
	waiting := store.settleDeliveries(since.Add(20*time.Second), idle)
	still, _ := outcome(store)
	settled := store.settleDeliveries(since.Add(26*time.Second), took)
	delivered, answered := outcome(store)

	// Assert
	if waiting != nil || settled != nil {
		t.Fatal(waiting, settled)
	}
	if sent.Status != "running" || sent.Awaiting == nil || sent.Message != sentToCEO || asked.Status != "running" {
		t.Errorf("after the send: action %s %q, question %s; want it sent and on its way", sent.Status, sent.Message, asked.Status)
	}
	if still.Status != "running" {
		t.Errorf("twenty seconds on with no report: action %s %q, want it still sent", still.Status, still.Message)
	}
	if delivered.Status != "succeeded" || delivered.Awaiting != nil || !strings.Contains(delivered.Message, "record of the conversation") {
		t.Errorf("once taken: action %s %q, want it delivered", delivered.Status, delivered.Message)
	}
	if answered.Status != "succeeded" || answered.AnsweredBy != "overlord" || answered.AnsweredOption != "One" {
		t.Errorf("question = %+v, want it answered by the Overlord with One", answered)
	}
}

// An answer whose terminal shows no turn for the quiet limit with the answer
// still not taken never arrived: only then does it warn, in words that say
// what to do, and a take that comes later still delivers it.
func TestAnAnswerThatNeverArrivesWarnsInPlainWordsAndALateTakeStillDeliversIt(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	since := time.Now().UTC().Add(-time.Hour)
	sentAnswer(t, store, since)

	// Act
	early := store.settleDeliveries(since.Add(deliveryQuiet-time.Second), idle)
	patient, _ := outcome(store)
	late := store.settleDeliveries(since.Add(deliveryQuiet+time.Second), idle)
	warned, question := outcome(store)
	after := store.settleDeliveries(since.Add(deliveryQuiet+2*time.Minute), took)
	delivered, answered := outcome(store)

	// Assert
	if early != nil || late != nil || after != nil {
		t.Fatal(early, late, after)
	}
	if patient.Status != "running" {
		t.Errorf("just inside the quiet limit: action %s, want it still sent", patient.Status)
	}
	if warned.Status != "uncertain" || question.Status != "uncertain" || !strings.Contains(warned.Advice, "press Enter") || strings.Contains(warned.Advice, "queue") {
		t.Errorf("past the quiet limit: action %s %q, question %s; want a warning that says what to do", warned.Status, warned.Message, question.Status)
	}
	if delivered.Status != "succeeded" || delivered.Advice != "" || answered.Status != "succeeded" {
		t.Errorf("after a late take: action %s advice %q, question %s; want both delivered and no advice left", delivered.Status, delivered.Advice, answered.Status)
	}
}

// An answer waits for as long as the terminal shows the turn, as a long tool
// call keeps it from being taken: the quiet limit counts only from the last
// look that showed it working.
func TestAnAnswerBehindALongTurnNeverWarnsWhileItsTerminalShowsTheTurn(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	since := time.Now().UTC().Add(-2 * time.Hour)
	sentAnswer(t, store, since)

	// Act
	for elapsed := time.Minute; elapsed <= time.Hour; elapsed += time.Minute {
		if err := store.settleDeliveries(since.Add(elapsed), working); err != nil {
			t.Fatal(err)
		}
	}
	behind, _ := outcome(store)
	quiet := store.settleDeliveries(since.Add(time.Hour+deliveryQuiet-time.Second), idle)
	ended, _ := outcome(store)

	// Assert
	if quiet != nil {
		t.Fatal(quiet)
	}
	if behind.Status != "running" || ended.Status != "running" {
		t.Errorf("behind an hour-long turn: action %s, then %s just after it; want it sent throughout", behind.Status, ended.Status)
	}
}

// An answer whose terminal closed before any report can no longer arrive, so
// it warns at once.
func TestAnAnswerWhoseTerminalClosedWarnsAtOnce(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	since := time.Now().UTC().Add(-time.Minute)
	sentAnswer(t, store, since)

	// Act
	err := store.settleDeliveries(since.Add(10*time.Second), gone)
	warned, _ := outcome(store)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if warned.Status != "uncertain" || !strings.Contains(warned.Advice, "closed") {
		t.Errorf("action %s %q, want a warning that the terminal closed", warned.Status, warned.Message)
	}
}

// A change of answer typed into a turn, which its harness held in its own
// queue, reached nobody once that terminal closed. It warns as an answer does
// and is watched no longer, since a change still watched reads as answered, so
// a question none of whose answers was seen taken never reads answered (#2541).
func TestAChangeOfAnswerHeldInATurnWhoseTerminalClosedWarnsAndAnswersNothing(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	since := time.Now().UTC().Add(-time.Minute)
	sentAnswer(t, store, since)
	if err := store.settleDeliveries(since.Add(10*time.Second), gone); err != nil {
		t.Fatal(err)
	}
	_, unconfirmed := outcome(store)
	if _, err := change(store, "change-1", unconfirmed, "Two"); err != nil {
		t.Fatal(err)
	}
	intoTurn := func(context.Context, Action) (Evaluation, error) {
		return Evaluation{Reason: heldByCEO, Awaiting: &Awaiting{Host: "ceo-host", Since: since.Add(20 * time.Second), IsHeld: true}}, nil
	}
	if err := store.ProcessOne(context.Background(), intoTurn); err != nil {
		t.Fatal(err)
	}

	// Act
	err := store.settleDeliveries(since.Add(30*time.Second), gone)
	changed := actionOf(store, "change-1")
	_, asked := outcome(store)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if changed.Status != "uncertain" || changed.Awaiting != nil || !strings.Contains(changed.Advice, "closed before it took your answer") {
		t.Errorf("the change = %+v; want it Not confirmed, saying its terminal closed before it took it, and watched no longer", changed)
	}
	if asked.Status == "succeeded" {
		t.Errorf("question = %+v; want it not answered, as no answer to it was seen taken", asked)
	}
}

// A supervisor restart interrupts nothing of an answer already typed and
// submitted: it stays sent and is settled as before.
func TestARestartKeepsASentAnswerSent(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	since := time.Now().UTC().Add(-time.Minute)
	sentAnswer(t, store, since)

	// Act
	reopened, err := Open(h)
	if err != nil {
		t.Fatal(err)
	}
	kept, question := outcome(reopened)
	settled := reopened.settleDeliveries(since.Add(31*time.Second), took)
	delivered, _ := outcome(reopened)

	// Assert
	if settled != nil {
		t.Fatal(settled)
	}
	if kept.Status != "running" || kept.Awaiting == nil || question.Status != "running" {
		t.Errorf("after the restart: action %s %q, question %s; want it still sent", kept.Status, kept.Message, question.Status)
	}
	if delivered.Status != "succeeded" {
		t.Errorf("once taken: action %s, want it delivered", delivered.Status)
	}
}

// He is never left wondering whether to send again: while an answer is sent,
// a second answer to the same question is refused, so nothing is typed twice.
func TestASecondAnswerIsRefusedWhileTheFirstIsSent(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	first := sentAnswer(t, store, time.Now().UTC())
	second := first
	second.ID, second.Text = "answer-2", "Two"

	// Act
	_, err := store.Queue(second)

	// Assert
	if err == nil {
		t.Fatal("a second answer was queued while the first was sent")
	}
	if actions := store.Snapshot().Actions; len(actions) != 1 {
		t.Errorf("actions = %d, want only the first answer", len(actions))
	}
}

// A goblin's harness takes what was typed during its turn at its next tool
// call, so its delivery waits in the goblin's own queue, awaiting the goblin's
// record of exactly the line typed; a task whose record is gone names nothing
// the board can wait on, so its delivery reads as it did.
func TestAGoblinsDeliveryInItsTurnAwaitsItsRecord(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	since := time.Now().UTC()
	meta := makeNative(t, h.State, "task-1")

	// Act
	sent := s.behindGoblinsTurn("task-1", since, "Use the grid.", "Submitted while it was working.")
	gone := s.behindGoblinsTurn("task-9", since, "Use the grid.", "Submitted while it was working.")

	// Assert
	if sent.Awaiting == nil || sent.Awaiting.Task != "task-1" || sent.Awaiting.Generation != meta.SpawnGen || sent.Awaiting.Digest != monitor.TextDigest("CEO: Use the grid.") || !sent.Awaiting.IsHeld || sent.Reason != heldByGoblin {
		t.Errorf("a goblin's delivery = %+v, want it queued in the goblin's session and awaiting the goblin's record of the line typed", sent)
	}
	if gone.Awaiting != nil || gone.Reason != "Submitted while it was working." {
		t.Errorf("the delivery of a task with no record = %+v, want it to read as it did", gone)
	}
}

// What was typed into a Claude Code goblin's turn is its harness's to take, so
// it offers no Send now of its own; a message that waits behind a held command
// has Send now, whose delivery presses the harness's send-now key itself.
func TestAGoblinsDeliveryInItsTurnOffersNoSendNow(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	meta := makeNative(t, h.State, "task-1")
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}

	// Act
	sent := s.behindGoblinsTurn("task-1", time.Now().UTC(), "Use the grid.", "Submitted while it was working.")

	// Assert
	if sent.Awaiting == nil || sent.CanSendNow {
		t.Errorf("a Claude Code goblin's delivery in its turn = %+v, want it awaiting the goblin's record with no Send now", sent)
	}
}

// An answer to a goblin's review item typed during the goblin's turn is
// sent, not delivered: the item reads delivered only once the goblin's record
// shows it taken.
func TestAReviewAnswerInAGoblinsTurnIsDeliveredOnlyOnceItsRecordShowsIt(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	since := time.Now().UTC().Add(-time.Minute)
	r := openReview("plan-task-1", "task-1")
	if err := store.acceptReview(r); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Queue(Action{ID: "answer-review-1", Kind: "review_answer", ReviewID: r.ID, Generation: r.Identity, Text: "Go with the grid"}); err != nil {
		t.Fatal(err)
	}
	deliver := func(context.Context, Action) (Evaluation, error) {
		return Evaluation{Reason: sentToGoblin, Awaiting: &Awaiting{Task: "task-1", Generation: "g1", Since: since}}, nil
	}
	if err := store.ProcessOne(context.Background(), deliver); err != nil {
		t.Fatal(err)
	}

	// Act
	sent := store.Snapshot().Reviews[0]
	settled := store.settleDeliveries(since.Add(41*time.Second), took)
	delivered := store.Snapshot().Reviews[0]

	// Assert
	if settled != nil {
		t.Fatal(settled)
	}
	if sent.State != "answered" || sent.Delivered {
		t.Errorf("behind the goblin's turn: review %s delivered=%t, want it answered and not yet delivered", sent.State, sent.Delivered)
	}
	if !delivered.Delivered || store.Snapshot().Actions[0].Status != "succeeded" {
		t.Errorf("once taken: delivered=%t action %s, want it delivered", delivered.Delivered, store.Snapshot().Actions[0].Status)
	}
}

// A goblin's prompt hook runs when its harness queues text typed during a
// turn, not when the goblin takes it: Claude Code 2.1.292 ran it ten seconds
// before taking a steer into its turn, live on 2026-10-06. So a hook report
// never marks an answer queued in a goblin's turn delivered.
func TestAHookReportDoesNotDeliverAnAnswerQueuedInAGoblinsTurn(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	since := time.Now().UTC().Add(-time.Minute)
	r := openReview("plan-task-1", "task-1")
	if err := store.acceptReview(r); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Queue(Action{ID: "answer-review-1", Kind: "review_answer", ReviewID: r.ID, Generation: r.Identity, Text: "Go with the grid"}); err != nil {
		t.Fatal(err)
	}
	deliver := func(context.Context, Action) (Evaluation, error) {
		return Evaluation{Reason: sentToGoblin, Awaiting: &Awaiting{Task: "task-1", Generation: "g1", Since: since}}, nil
	}
	if err := store.ProcessOne(context.Background(), deliver); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.db.Sessions["claude/worker-1"] = Session{ID: "claude/worker-1", NativeID: "worker-1", Harness: "claude", Role: "goblin", Phase: "active", TaskID: "task-1", Generation: "g1", PromptAt: since.Add(2 * time.Second)}
	store.mu.Unlock()

	// Act
	settled := store.settleDeliveries(since.Add(10*time.Second), working)
	snapshot := store.Snapshot()

	// Assert
	if settled != nil {
		t.Fatal(settled)
	}
	if snapshot.Reviews[0].Delivered || snapshot.Actions[0].Status != "running" {
		t.Errorf("after the goblin's hook reported the queued answer: delivered=%t action %s, want it still on its way", snapshot.Reviews[0].Delivered, snapshot.Actions[0].Status)
	}
}

// A CEO that clears or compacts its conversation moves to a new session,
// which it registers while primary.json keeps the first: an answer it takes
// there is delivered all the same, found in the session it holds now.
func TestAnAnswerTheCEOTakesInTheSessionItMovedToIsDelivered(t *testing.T) {
	// Arrange
	records := useConversations(t)
	store, h := testStore(t)
	primary := primaryRegistration{Host: "ceo", Agent: "claude", Process: thisProcess(t)}
	primary.Process.Session = "11111111-aaaa-4bbb-8ccc-000000000001"
	data, err := json.Marshal(primary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.State, "primary.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	moved := "22222222-aaaa-4bbb-8ccc-000000000002"
	if err := recordCEOConversation(h.State, primary, moved); err != nil {
		t.Fatal(err)
	}
	since := time.Now().UTC().Add(-time.Second)
	typed := "Overlord: Use the grid"
	takenInRecord(t, records, "claude", moved, "", typed)

	// Act
	look := (&Service{Store: store}).lookAtTerminal(Awaiting{Host: "ceo", Harness: "claude", Since: since, Digest: monitor.TextDigest(typed), Session: primary.Process.Session})

	// Assert
	if !look.Took {
		t.Errorf("look = %+v, want the answer found taken in the session the CEO moved to", look)
	}
}

// The Overlord, 2026-11-13: "img egettign latency delay and synch isseus in
// modern terminal" (#2541). Claude Code 2.1.323 takes the picture a message's
// path names into the text it hands its model: with a mark right after the
// path when it takes the message into a running turn, and with the mark in
// place of the path when the message starts a turn, as one held for a turn he
// stopped does. A message of his with a picture is found taken either way,
// and another message with the same picture is not his, nor is another
// picture sent alone his own picture sent alone.
func TestAMessageWithAPictureIsFoundTakenHoweverItsHarnessTookIt(t *testing.T) {
	words, path := "The list draws this row twice, see the picture", `C:\goblins\state\composer-files\pasted-4f2a91c7.png`
	typed := words + " " + path
	picture := map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": "iVBORw0KGgo="}}
	for _, tc := range []struct {
		name  string
		typed string
		entry func(at string) map[string]any
		want  bool
	}{
		{name: "into a running turn", typed: typed, entry: func(at string) map[string]any {
			return map[string]any{"type": "attachment", "timestamp": at, "attachment": map[string]any{"type": "queued_command", "prompt": []map[string]any{{"type": "text", "text": typed + "[Image #50]"}, picture}}}
		}, want: true},
		{name: "as the turn it started", typed: typed, entry: func(at string) map[string]any {
			return map[string]any{"type": "user", "timestamp": at, "message": map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": words + " [Image #3]"}, picture}}}
		}, want: true},
		{name: "another message with the picture", typed: typed, entry: func(at string) map[string]any {
			return map[string]any{"type": "user", "timestamp": at, "message": map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": "Another row [Image #3]"}, picture}}}
		}, want: false},
		{name: "another picture sent alone", typed: path, entry: func(at string) map[string]any {
			return map[string]any{"type": "user", "timestamp": at, "message": map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": "[Image #3]"}, picture}}}
		}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			records := useConversations(t)
			store, _ := testStore(t)
			since := time.Now().UTC().Add(-time.Second)
			session := "33333333-aaaa-4bbb-8ccc-000000000003"
			writeRecord(t, filepath.Join(records, ".claude", "projects", "C--ceo-home", session+".jsonl"), tc.entry(time.Now().UTC().Format(time.RFC3339Nano)))

			// Act
			look := (&Service{Store: store}).lookAtTerminal(Awaiting{Host: "ceo", Harness: "claude", Since: since, Digest: monitor.TextDigest(tc.typed), Typed: tc.typed, Session: session})

			// Assert
			if look.Took != tc.want {
				t.Errorf("look = %+v, want Took %t", look, tc.want)
			}
		})
	}
}

// A review answer awaited on the CEO's terminal delivers the item only when
// the CEO is its reporter: a goblin's item handed to the CEO because the
// goblin restarted or ended never reached the goblin, so it stays undelivered.
func TestAReviewAnswerAwaitedOnTheCEOIsDeliveredOnlyToItsOwnReporter(t *testing.T) {
	tests := []struct {
		name      string
		task      string
		delivered bool
	}{
		{"a goblin's item handed to the CEO", "task-1", false},
		{"the CEO's own item", "", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange: the CEO runs, since a delivery to a closed one waits.
			store, _ := testStore(t)
			writeRegistration(t, store.Home.State, thisProcess(t))
			since := time.Now().UTC().Add(-time.Minute)
			r := openReview("plan-review-1", test.task)
			if err := store.acceptReview(r); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Queue(Action{ID: "answer-review-1", Kind: "review_answer", ReviewID: r.ID, Generation: r.Identity, Text: "Go with the grid"}); err != nil {
				t.Fatal(err)
			}
			deliver := func(context.Context, Action) (Evaluation, error) {
				return Evaluation{Reason: sentToCEO, Awaiting: &Awaiting{Host: "ceo-host", Since: since}}, nil
			}
			if err := store.ProcessOne(context.Background(), deliver); err != nil {
				t.Fatal(err)
			}

			// Act
			settled := store.settleDeliveries(since.Add(41*time.Second), took)
			snapshot := store.Snapshot()

			// Assert
			if settled != nil {
				t.Fatal(settled)
			}
			if snapshot.Actions[0].Status != "succeeded" {
				t.Errorf("once the CEO took it: action %s, want it succeeded", snapshot.Actions[0].Status)
			}
			if snapshot.Reviews[0].Delivered != test.delivered {
				t.Errorf("once the CEO took it: delivered=%t, want %t", snapshot.Reviews[0].Delivered, test.delivered)
			}
		})
	}
}

// takenAtAToolCall is what Claude Code 2.1.335 records of text queued in a
// turn that hands it to its model at a tool call, sent now or not: the
// text queued, taken out of the queue as absorbed into the turn, and handed
// to the model as a queued_command attachment.
func takenAtAToolCall(text, at string) []map[string]any {
	return []map[string]any{
		{"type": "queue-operation", "operation": "enqueue", "timestamp": at, "content": text},
		{"type": "queue-operation", "operation": "remove", "timestamp": at, "content": text, "reason": "absorbed_mid_turn"},
		{"type": "attachment", "timestamp": at, "attachment": map[string]any{"type": "queued_command", "prompt": text, "commandMode": "prompt", "timestamp": at}},
	}
}

// takenAsTheNextTurn is what Claude Code 2.1.335 records of text queued
// while it summarized the conversation and ran its start hooks: a queued line
// with no text, taken out of the queue as the summary ends, then the text as
// the prompt of the next turn, from the queue.
func takenAsTheNextTurn(text, at string) []map[string]any {
	return []map[string]any{
		{"type": "queue-operation", "operation": "enqueue", "timestamp": at},
		{"type": "queue-operation", "operation": "dequeue", "timestamp": at},
		{"type": "system", "subtype": "compact_boundary", "content": "Conversation compacted", "timestamp": at},
		{"type": "user", "isCompactSummary": true, "isVisibleInTranscriptOnly": true, "timestamp": at, "message": map[string]any{"role": "user", "content": "This session is being continued from a previous conversation."}},
		{"type": "user", "promptSource": "queued", "timestamp": at, "message": map[string]any{"role": "user", "content": text}},
	}
}

// withCycleHeld starts the supervisor of h with its cycle held in its
// reconcile from its start, as a slow cycle holds it, until the test ends.
func withCycleHeld(t *testing.T, h home.Home) *Service {
	t.Helper()
	isCycleHeld := make(chan struct{})
	var once sync.Once
	supervisor, err := Start(context.Background(), h, Options{CEO: &CEOConnection{State: h.State}, Reconcile: func(ctx context.Context) error {
		once.Do(func() { close(isCycleHeld) })
		<-ctx.Done()
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(supervisor.Close)
	select {
	case <-isCycleHeld:
	case <-time.After(time.Minute):
		t.Fatal("the supervisor's cycle never reached its reconcile")
	}
	return supervisor
}

// The Overlord, 2 Dec 2026: "ceo is running hooks and my message in modern
// terminal is stuck as queued… even when I hit send dnow and terminal shows
// it as sent" (#3212). The CEO took each of his messages, in each of the
// three ways a Claude Code turn takes one, while the supervisor was slow, and
// the settle that reads the CEO's record waited on the supervisor's cycle.
// With that cycle held for the whole test, a taken message still reads as
// taken, and every board is told, since the settle looks every second on its
// own. The wait is bounded by a runner's stall, not by the settle's pace.
func TestAHeldMessageReadsTakenWhileTheSupervisorsCycleIsHeld(t *testing.T) {
	for _, test := range []struct {
		name      string
		isSentNow bool
		record    func(text, at string) []map[string]any
	}{
		{name: "handed to the CEO at its next tool call", record: takenAtAToolCall},
		{name: "sent now while the CEO runs tool calls", isSentNow: true, record: takenAtAToolCall},
		{name: "typed while the CEO's conversation was summarized and its start hook ran", record: takenAsTheNextTurn},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange: his message held in the CEO's turn, and a supervisor
			// whose cycle is held from its start.
			store, _, terminal, _, _ := heldQueue(t, false, "claude-busy", "stop and rebase")
			supervisor := withCycleHeld(t, store.Home)
			told, stopTelling := supervisor.subscribe()
			defer stopTelling()
			if test.isSentNow {
				press := httptest.NewRequest("POST", "http://board.local/api/actions", strings.NewReader(`{"id":"now-m1","kind":"message_now","task_id":"","generation":"","target":"m1"}`))
				press.Header.Set("Origin", "http://board.local")
				press.Header.Set("X-CEO-Token", supervisor.Instance)
				press.Header.Set("Content-Type", "application/json")
				pressed := httptest.NewRecorder()
				NewHTTP(supervisor, "board.local", nil).ServeHTTP(pressed, press)
				if pressed.Code != 202 {
					t.Fatalf("Send now = %d %s", pressed.Code, pressed.Body)
				}
				if lines := terminal.waitForLines(t, 3); len(lines) != 3 || lines[2] != "sent now" {
					t.Fatalf("terminal input = %q; want Claude Code's send-now key pressed once", lines)
				}
			}

			// Act
			writeRecord(t, filepath.Join(os.Getenv("USERPROFILE"), ".claude", "projects", "C--ceo-home", "session-1.jsonl"), test.record("stop and rebase", time.Now().UTC().Format(time.RFC3339Nano))...)
			var shown Action
			isShown, isTimedOut := false, false
			timeout := time.After(time.Minute)
			for !isShown && !isTimedOut {
				select {
				case <-told:
					snapshot, err := supervisor.SnapshotSince(supervisor.Revision())
					if err != nil {
						t.Fatal(err)
					}
					if at := slices.IndexFunc(snapshot.Actions, func(a Action) bool { return a.ID == "m1" }); at >= 0 {
						shown, isShown = snapshot.Actions[at], snapshot.Actions[at].Status == "succeeded"
					}
				case <-timeout:
					isTimedOut = true
				}
			}
			if !isShown {
				shown = actionOf(supervisor.Store, "m1")
			}

			// Assert
			if !isShown || shown.Awaiting != nil || shown.Message != "Taken by the CEO, as its own record of the conversation shows." {
				t.Errorf("shown on a board = %t, m1 = %s %q, awaiting = %t; want every board shown it taken by the CEO once its record shows that, with the supervisor's cycle held", isShown, shown.Status, shown.Message, shown.Awaiting != nil)
			}
		})
	}
}

// A turn he stops hands his message back to the CEO's prompt line, and the
// board submits it as the next prompt before it judges whether the message
// arrived, so with the supervisor's cycle held his words still go, rather
// than sitting unsent on an idle prompt line until they read Not confirmed
// (#3212).
func TestHisMessageInATurnHeStoppedGoesAsTheNextPromptWhileTheSupervisorsCycleIsHeld(t *testing.T) {
	// Arrange
	store, _, terminal, _, _ := heldQueue(t, false, "claude-busy", "stop and rebase")
	supervisor := withCycleHeld(t, store.Home)

	// Act: the board may submit the words before a look sees them on the
	// prompt line, so nothing is waited for on the screen.
	typeIntoCEO(t, store.Home.State, "\x1b", "")
	lines := terminal.waitForLines(t, 4)

	// Assert
	if !slices.Equal(lines[1:], []string{"queued stop and rebase", "interrupted", "accepted stop and rebase"}) {
		t.Errorf("terminal input = %q; want his message submitted once its turn was stopped, with the supervisor's cycle held", lines)
	}
	// The board marks what it submitted once the keys are sent.
	eventually(t, "his message's mark moving on from Queued", func() bool {
		return !strings.HasPrefix(actionOf(supervisor.Store, "m1").Message, "Queued in the CEO's session.")
	})
	if sent := actionOf(supervisor.Store, "m1"); sent.Status != "running" || sent.Awaiting == nil || sent.Message != "Its turn was stopped, so it was submitted as the next prompt." {
		t.Errorf("after the turn was stopped = %s %q, awaiting = %t; want it submitted again, awaiting the CEO", sent.Status, sent.Message, sent.Awaiting != nil)
	}
}

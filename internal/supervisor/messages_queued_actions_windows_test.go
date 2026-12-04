//go:build windows

package supervisor

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// queueMessageFor puts one queued message on the store, as a message that
// waits for its goblin does.
func queueMessageFor(t *testing.T, store *Store, id, task, text string, canSendNow bool, why string) {
	t.Helper()
	store.db.Actions = append(store.db.Actions, Action{ID: id, Kind: "message", TaskID: task, Generation: "g1", Text: text, Status: "queued", CreatedAt: time.Now().UTC(), CanSendNow: canSendNow, SendNowWhy: why})
}

func TestSendNowTakesAQueuedMessageThatCanBeTypedNow(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	queueMessageFor(t, store, "m1", "task-1", "take this", true, "")
	store.deferredUntil = map[string]time.Time{"m1": time.Now().Add(time.Minute)}

	// Act
	sent, err := store.SendQueuedMessageNow("m1", "task-1")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if sent.ID != "m1" || store.deferredUntil["m1"].After(time.Now()) {
		t.Fatalf("the message reads %+v and still waits until %v", sent, store.deferredUntil["m1"])
	}
}

func TestSendNowIsRefusedWithTheReasonItCannotBeTyped(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	queueMessageFor(t, store, "m1", "task-1", "take this", false, "Its gate holds the branch.")

	// Act
	_, err := store.SendQueuedMessageNow("m1", "task-1")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "Its gate holds the branch.") {
		t.Fatalf("a gated message came back as %v, want its own reason", err)
	}
	if _, err := store.SendQueuedMessageNow("m1", "another-task"); err == nil {
		t.Fatal("another task's message was sent")
	}
}

// The Overlord, 2026-10-28: "lack of indmepotent click on teh queue". A
// second Send now of a message he already sent now is the same ask, whether
// it still waits or has gone on its way since, and never an error.
func TestASecondSendNowOfAMessageAlreadySentNowIsNoError(t *testing.T) {
	for _, status := range []string{"queued", "running", "succeeded"} {
		t.Run(status, func(t *testing.T) {
			// Arrange
			store, _ := testStore(t)
			queueMessageFor(t, store, "m1", "task-1", "take this", true, "")
			if _, err := store.SendQueuedMessageNow("m1", "task-1"); err != nil {
				t.Fatal(err)
			}
			for at := range store.db.Actions {
				if store.db.Actions[at].ID == "m1" {
					store.db.Actions[at].Status = status
				}
			}

			// Act
			again, err := store.SendQueuedMessageNow("m1", "task-1")

			// Assert
			if err != nil || again.ID != "m1" || !again.IsSentNow {
				t.Errorf("the second Send now came back as %+v, %v; want the same message and no error", again, err)
			}
		})
	}
}

// messagesOf is what the store holds for task, each message as "id: text".
func messagesOf(store *Store, task string) []string {
	var held []string
	for _, a := range store.db.Actions {
		if a.Kind == "message" && a.TaskID == task {
			held = append(held, a.ID+": "+a.Text)
		}
	}
	return held
}

// The Overlord, 2026-12-03, of his messages queued to one goblin: "claud
// stacks them all together as one card... if you look with one send now all
// grouped" (#3339), and the CEO's AFK decision of that day: the stack's one
// Send now delivers every queued line as one message, in order, a blank line
// between lines, as Claude delivers its queued messages. The board's own
// messages join the first; a command, which its harness runs alone, and a
// message the board is trying or that is another goblin's, keep their own.
func TestSendNowOfAStackJoinsTheBoardsMessagesIntoTheFirstInTheirOrder(t *testing.T) {
	const all = "also check the iPad\n\nmerge main first\n\nthen rerun the phone tests"
	for _, testCase := range []struct {
		name     string
		queue    func(store *Store)
		with     []string
		wantText string
		wantHeld []string
	}{
		{name: "his three messages, named in any order", with: []string{"m3", "m2"}, wantText: all, wantHeld: []string{"m1: " + all}, queue: func(*Store) {}},
		{name: "a command among them", with: []string{"m2", "m3", "m4"}, wantText: all, wantHeld: []string{"m1: " + all, "m4: /compact"}, queue: func(store *Store) {
			queueMessageFor(t, store, "m4", "task-1", "/compact", true, "")
		}},
		{name: "another goblin's message", with: []string{"m2", "m3", "m5"}, wantText: all, wantHeld: []string{"m1: " + all, "m5: not this one"}, queue: func(store *Store) {
			queueMessageFor(t, store, "m5", "task-2", "not this one", true, "")
		}},
		{name: "one the board is trying", with: []string{"m2", "m3"}, wantText: "also check the iPad\n\nthen rerun the phone tests", wantHeld: []string{"m1: also check the iPad\n\nthen rerun the phone tests", "m2: merge main first\n"}, queue: func(store *Store) {
			store.db.Actions[1].Status = "running"
		}},
		{name: "a first he sent now that the board still holds", with: []string{"m2", "m3"}, wantText: all, wantHeld: []string{"m1: " + all}, queue: func(store *Store) {
			store.db.Actions[0].IsSentNow = true
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			store, _ := testStore(t)
			queueMessageFor(t, store, "m1", "task-1", "also check the iPad", true, "")
			queueMessageFor(t, store, "m2", "task-1", "merge main first\n", true, "")
			queueMessageFor(t, store, "m3", "task-1", "then rerun the phone tests", true, "")
			testCase.queue(store)

			// Act
			sent, err := store.SendQueuedMessageNow("m1", "task-1", testCase.with...)

			// Assert
			if err != nil || sent.ID != "m1" || !sent.IsSentNow || sent.Text != testCase.wantText {
				t.Fatalf("the stack's Send now came back as %+v, %v; want m1 sent now as %q", sent, err, testCase.wantText)
			}
			if held := append(messagesOf(store, "task-1"), messagesOf(store, "task-2")...); !slices.Equal(held, testCase.wantHeld) {
				t.Fatalf("the store holds %q, want %q", held, testCase.wantHeld)
			}
		})
	}
}

func TestSendNowOfAStackJoinsNothingWhenItCannotGoNowOrWouldBeTooLong(t *testing.T) {
	for _, testCase := range []struct {
		name, first, why string
		canSendNow       bool
		move             func(first *Action)
	}{
		{name: "the first cannot be typed now", first: "also check the iPad", canSendNow: false, why: "Its gate holds the branch."},
		{name: "together past what the board takes in one go", first: strings.Repeat("a", 15990), canSendNow: true, why: "16,000 bytes"},
		{name: "the first is a command", first: "/compact", canSendNow: true, why: "on its own"},
		{name: "the first reads Not sent since", first: "also check the iPad", canSendNow: true, why: "Not sent", move: func(first *Action) {
			first.Status, first.Message = "failed", "Not sent: its session ended."
		}},
		{name: "the first was typed into its turn since", first: "also check the iPad", canSendNow: true, why: "already typed", move: func(first *Action) {
			first.Status, first.Awaiting = "running", &Awaiting{Task: "task-1", Since: time.Now().UTC()}
		}},
		{name: "the first he sent now has gone since", first: "also check the iPad", canSendNow: true, why: "already took it", move: func(first *Action) {
			first.Status, first.IsSentNow = "succeeded", true
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			store, _ := testStore(t)
			queueMessageFor(t, store, "m1", "task-1", testCase.first, testCase.canSendNow, map[bool]string{false: testCase.why}[testCase.canSendNow])
			queueMessageFor(t, store, "m2", "task-1", "merge main first", true, "")
			if testCase.move != nil {
				testCase.move(&store.db.Actions[0])
			}
			moved := store.db.Actions[0]
			before := messagesOf(store, "task-1")

			// Act
			_, err := store.SendQueuedMessageNow("m1", "task-1", "m2")

			// Assert
			if err == nil || !strings.Contains(err.Error(), testCase.why) {
				t.Fatalf("the stack's Send now came back as %v, want a refusal that says %q", err, testCase.why)
			}
			if after, first := messagesOf(store, "task-1"), store.db.Actions[0]; !slices.Equal(after, before) || first.Status != moved.Status || first.IsSentNow != moved.IsSentNow {
				t.Fatalf("the store holds %q with the first %s, sent now %t, after a refusal; want %q untouched, the first %s, sent now %t", after, first.Status, first.IsSentNow, before, moved.Status, moved.IsSentNow)
			}
		})
	}
}

// Only a Send now names messages to go with it: any other action that names
// some is refused in plain words and changes nothing (#3339).
func TestOnlyASendNowNamesMessagesToSendWithIt(t *testing.T) {
	for _, testCase := range []struct{ name, body string }{
		{name: "a new message", body: `{"id":"with-1","kind":"message","task_id":"task-1","text":"one more","with":["m2"]}`},
		{name: "a take-back", body: `{"id":"with-2","kind":"message_withdraw","task_id":"task-1","text":"also check the iPad","target":"m1","with":["m2"]}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			store, _ := testStore(t)
			queueMessageFor(t, store, "m1", "task-1", "also check the iPad", true, "")
			queueMessageFor(t, store, "m2", "task-1", "merge main first", true, "")
			handler := NewHTTP(&Service{Store: store, Instance: "instance-1"}, "board.local", nil)
			before, actions := messagesOf(store, "task-1"), len(store.Snapshot().Actions)

			// Act
			response := boardRequest(handler, "POST", "/api/actions", testCase.body)

			// Assert
			var refusal struct{ Error string }
			if err := json.Unmarshal(response.Body.Bytes(), &refusal); err != nil || response.Code != 400 || refusal.Error != "Only a Send now names messages to send with it." {
				t.Fatalf("answered %d %s, want 400 that says only a Send now names messages to send with it", response.Code, response.Body)
			}
			if after := messagesOf(store, "task-1"); !slices.Equal(after, before) || len(store.Snapshot().Actions) != actions {
				t.Fatalf("the store holds %q in %d actions after the refusal, want %q in %d", after, len(store.Snapshot().Actions), before, actions)
			}
		})
	}
}

package supervisor

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// A message submitted into a turn under way waits in its harness's own queue
// until that turn takes it. The Overlord, 2026-11-10, of three such messages
// that read Sent for minutes: it "must read Queued, be editable and deletable,
// and Send now must interrupt and deliver it" (#2332). The board acts on that
// queue with the harness's own keys, and only after its screen shows the
// state each key needs.

// queueKeyWait bounds how long the board waits to see a harness's queue on
// its prompt line once the key that takes it back went.
var queueKeyWait = 5 * time.Second

// queueKeyPoll spaces the board's looks at the screen during that wait.
const queueKeyPoll = 50 * time.Millisecond

// isHarnessHeld says delivery a was submitted into a turn under way that has
// not been seen taking it, so its harness holds it in its own queue.
func isHarnessHeld(a Action) bool {
	return a.Status == "running" && a.Awaiting != nil && a.Awaiting.IsHeld
}

// isHeldWith says delivery a waits in the queue of the harness that typed, a
// delivery the board typed, went into.
func isHeldWith(a Action, typed Awaiting) bool {
	return isHarnessHeld(a) && a.Awaiting.Host == typed.Host && a.Awaiting.Task == typed.Task && a.Awaiting.Generation == typed.Generation
}

// whoHolds names the session message a waits in, within a sentence and at
// the start of one.
func whoHolds(task string) (string, string) {
	if task == "" {
		return "the CEO", "The CEO"
	}
	return task, task
}

// heldWith returns message id to task while its harness holds it in its
// queue, among every delivery the board typed into that queue, in the order
// they were typed; none when no harness holds that message.
func (s *Store) heldWith(id, task string) []Action {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.db.Actions, func(a Action) bool {
		return a.ID == id && a.TaskID == task && a.Kind == "message" && isHarnessHeld(a)
	})
	if at < 0 {
		return nil
	}
	return s.heldBeside(*s.db.Actions[at].Awaiting)
}

// heldBeside returns every delivery the board typed into the queue that holds
// typed, in the order they were typed. The caller holds s.mu.
func (s *Store) heldBeside(typed Awaiting) []Action {
	var held []Action
	for _, a := range s.db.Actions {
		if isHeldWith(a, typed) {
			held = append(held, a)
		}
	}
	slices.SortStableFunc(held, func(a, b Action) int { return a.Awaiting.Since.Compare(b.Awaiting.Since) })
	return held
}

// setAside marks each of held, deliveries their harness holds in its queue,
// as one the board is trying, awaited no longer, while the board takes that
// queue back onto its prompt line: nothing else then submits, takes back or
// settles them, and a later message to their session waits behind them. It
// reports false, and changes nothing, when one of them is held no longer,
// that queue holds another the board typed there since they were read, which
// would come back onto the prompt line with them, or the worker runs a
// delivery to their session now, which may be typing onto that prompt line or
// have typed a line it has yet to record.
func (s *Store) setAside(held []Action) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	places := make([]int, len(held))
	for i, each := range held {
		places[i] = slices.IndexFunc(s.db.Actions, func(a Action) bool { return a.ID == each.ID && a.TaskID == each.TaskID && isHarnessHeld(a) })
		if places[i] < 0 {
			return false
		}
	}
	if slices.ContainsFunc(s.db.Actions, func(a Action) bool {
		return isHeldWith(a, *held[0].Awaiting) && !slices.ContainsFunc(held, func(each Action) bool { return each.ID == a.ID })
	}) {
		return false
	}
	task := held[0].Awaiting.Task
	if slices.ContainsFunc(s.db.Actions, func(a Action) bool { return s.isDeliveryTo(a, task) && slices.Contains(s.trying, a.ID) }) {
		return false
	}
	now := time.Now().UTC()
	for _, at := range places {
		s.db.Actions[at].Awaiting, s.db.Actions[at].UpdatedAt = nil, now
	}
	return s.save() == nil
}

// isDeliveryTo says action a goes to task's session: one waitsForCEO names
// for the CEO's, and any of its task's but an evaluation for a goblin's. The
// caller holds s.mu.
func (s *Store) isDeliveryTo(a Action, task string) bool {
	if task == "" {
		return s.waitsForCEO(a)
	}
	return a.TaskID == task && a.Kind != "evaluate"
}

// settleSetAside ends what setAside began for each of held still set aside,
// as settle says of the delivery it is given as setAside found it.
func (s *Store) settleSetAside(held []Action, settle func(a *Action, was Action)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settleHeld(held, settle)
	s.updateQuestionOutcomes()
	return s.save()
}

// settleHeld is settleSetAside for a caller that holds s.mu and saves.
func (s *Store) settleHeld(held []Action, settle func(a *Action, was Action)) {
	now := time.Now().UTC()
	for _, each := range held {
		at := slices.IndexFunc(s.db.Actions, func(a Action) bool {
			return a.ID == each.ID && a.TaskID == each.TaskID && a.Status == "running" && a.Awaiting == nil
		})
		if at < 0 {
			continue
		}
		settle(&s.db.Actions[at], each)
		s.db.Actions[at].UpdatedAt = now
	}
}

// takenBackAgain is what a line taken back out of its session's queue with
// the message he took back says while it waits on the board to be typed there
// again.
const takenBackAgain = "Queued. It left its session's queue with the message he took back, and is typed there again."

// withdrawTakenBack records that the queue held waited in, typed being every
// line it held in its order, was taken back off its harness's prompt line
// unsubmitted: the message withdraw names is deleted, as one the board still
// held is, and every other of held waits on the board again, to be typed into
// its session in the order they were sent. So does each other line of typed,
// one goblins send typed there (takeBackSends), as a delivery the board types
// as it was, where it waited among them (#3337), in room that finished history
// makes under the bound of actions; with no room there, the CEO, who sent
// them, is told of them (tellLostSend). It is all recorded at once, so the
// worker never types the board's lines without those.
func (s *Store) withdrawTakenBack(withdraw Action, held []Action, typed []Awaiting) (Action, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settleHeld(held, func(a *Action, _ Action) {
		a.Status, a.CanSendNow, a.SendNowWhy, a.Message = "queued", true, "", takenBackAgain
	})
	heldAs := func(line Awaiting) int {
		return slices.IndexFunc(held, func(a Action) bool { return *a.Awaiting == line })
	}
	isHeld := func(a Action) bool {
		return slices.ContainsFunc(held, func(each Action) bool { return each.ID == a.ID })
	}
	sends := slices.DeleteFunc(slices.Clone(typed), func(line Awaiting) bool { return heldAs(line) >= 0 })
	for len(s.db.Actions)+len(sends) > maxActions {
		remove := slices.IndexFunc(s.db.Actions, isClosedHistory)
		if remove < 0 {
			break
		}
		delete(s.deferredUntil, s.db.Actions[remove].ID)
		s.db.Actions = slices.Delete(s.db.Actions, remove, remove+1)
	}
	var problems []error
	hasRoom := len(s.db.Actions)+len(sends) <= maxActions
	if !hasRoom {
		for _, line := range sends {
			problems = append(problems, tellLostSend(s.Home.State, "send-lost/"+rand.Text(), withdraw.TaskID, line.Typed, fmt.Sprintf("the board holds %d actions still under way, so it had no room to type it again", maxActions)))
		}
	}
	// A delete takes its message's place in the bound, so the room made holds,
	// and one refused leaves that message among the lines typed again.
	first := slices.IndexFunc(s.db.Actions, isHeld)
	withdrawn, err := s.queue(withdraw)
	if at := slices.IndexFunc(s.db.Actions, func(a Action) bool {
		return err == nil && a.ID == withdrawn.ID && a.Kind == "message_withdraw"
	}); at >= 0 {
		s.db.Actions[at].Message = "Taken back out of its session's queue unsent."
		withdrawn = s.db.Actions[at]
	}
	now := time.Now().UTC()
	var lines []Action
	for _, line := range typed {
		if k := heldAs(line); k >= 0 {
			if at := slices.IndexFunc(s.db.Actions, func(a Action) bool { return a.ID == held[k].ID }); at >= 0 {
				lines = append(lines, s.db.Actions[at])
			}
		} else if hasRoom {
			lines = append(lines, Action{ID: "send-" + rand.Text(), Kind: "send", TaskID: withdraw.TaskID, Text: line.Typed, Status: "queued", Message: takenBackAgain, CreatedAt: now, UpdatedAt: now})
		}
	}
	// The lines wait where the first of them did, ahead of any he sent after.
	s.db.Actions = slices.Insert(slices.DeleteFunc(s.db.Actions, isHeld), first, lines...)
	s.updateQuestionOutcomes()
	return withdrawn, errors.Join(append(problems, err, s.save())...)
}

// sentHeldNow records that the send-now key of the harness that holds
// message id to task went, as of now, so Send now may be asked of it again
// should its harness still hold it.
func (s *Store) sentHeldNow(id, task string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at := slices.IndexFunc(s.db.Actions, func(a Action) bool { return a.ID == id && a.TaskID == task && isHarnessHeld(a) }); at >= 0 {
		s.db.Actions[at].Message, s.db.Actions[at].UpdatedAt = sentNowInTurn, time.Now().UTC()
	}
	return s.save()
}

// sendHeldNow presses the send-now key of the harness that holds message id
// to task in its queue, which interrupts its turn and has it take what that
// queue holds at once. It reports false when no harness holds the message,
// which Send now then asks for where the board holds it. The key goes only
// to a turn under way over an empty prompt line that, where its harness says
// so, still offers its queue: a harness that is taking the message, or has,
// is left alone, since the key would then interrupt the turn that reads it.
// Nor does Claude Code's key go while a command that no board message typed
// waits ahead of the message, as queued reads that queue in its session's
// record (commandAhead, #2341): that key runs such a command alone, as a turn
// of its own, and leaves the lines behind it queued.
func (s *Service) sendHeldNow(id, task string, queued func(Awaiting) []fleettree.WaitingPrompt) (bool, error) {
	held := s.Store.heldWith(id, task)
	at := slices.IndexFunc(held, func(a Action) bool { return a.ID == id })
	if at < 0 {
		return false, nil
	}
	waiting := *held[at].Awaiting
	_, subject := whoHolds(task)
	record, screens, isLive := s.deliveryTerminal(waiting)
	switch {
	case !isLive:
		return true, errors.New(subject + "'s terminal it was typed into has ended or started again, so its send-now key was not pressed.")
	case record.Stream:
		return true, errors.New(subject + " runs on stream-json pipes, where Claude Code holds the message itself. It takes it at its next tool call, or as its turn ends.")
	case screens.SendNow == "":
		return true, errors.New(subject + "'s harness has no send-now key. It takes the message at its next tool call, or as its turn ends.")
	}
	if waiting.Host != "" && s.Options.CEO != nil {
		s.Options.CEO.typing.Lock()
		defer s.Options.CEO.typing.Unlock()
	}
	if s.lookAtTerminal(waiting).Took {
		return true, nil
	}
	rows, err := host.ReadScreen(record)
	switch {
	case err != nil:
		return true, errors.New(subject + "'s screen cannot be read, so its send-now key was not pressed.")
	case !screens.IsWorking(rows):
		// No turn is left to interrupt: its harness takes the message as
		// the next prompt, or handed it back for the board to submit.
		return true, nil
	case screens.IsOpen(rows) || !screens.ComposerEmpty(rows):
		return true, errors.New(subject + "'s prompt line is not empty and ready, so its send-now key was not pressed. Press again in a moment.")
	case screens.Queued != nil && !screens.OffersQueue(rows):
		return true, nil
	}
	if screens.SendNowRunsCommand {
		if err := commandAhead(id, task, queued(waiting)); err != nil {
			return true, err
		}
	}
	client, err := host.Dial(record)
	if err != nil {
		return true, errors.New(subject + "'s terminal does not answer, so its send-now key was not pressed.")
	}
	defer client.Close()
	if err := spawn.PressKeys(client.Input, screens.SendNow); err != nil {
		return true, errors.New(subject + "'s send-now key could not be pressed.")
	}
	return true, s.Store.sentHeldNow(id, task)
}

// lastingRefusal is a take-back refused for as long as its queue stays as it
// is: one no key gives back, one that also holds an answer the board typed or
// a line no board message typed that the board cannot type again
// (takeBackSends), and one taller than the editor it would come back into.
// The board's Up then passes that queue to bring back what he sent before,
// where it asks again after a refusal that passes, as of a prompt line that
// holds his draft (#2340).
type lastingRefusal struct{ error }

// takeBackHeld takes the message withdraw names back out of the queue of the
// harness that holds it, for Edit and Cancel, and reports false when no
// harness holds it, which the board then withdraws where it holds it. A
// harness gives its queue back only whole, so the board takes it all back
// (takeQueueBack), deletes the one he named and types the others again in
// the order he sent them. A message its turn already took is in no queue,
// and his press can land before the board's next look at its session's
// record, so the board looks first: that message then reads delivered on
// every board, the press says its session took it, and no key goes to a
// session for a queue it no longer holds (#1915). Nor does one go to a queue
// that also holds a line the board did not type and cannot type again, as
// queued reads it in its session's record, which its key would give back with
// the board's lines (#2341); a line goblins send typed there it takes back
// with them and types again where it waited (takeBackSends, #3337).
func (s *Service) takeBackHeld(withdraw Action, queued func(Awaiting) []fleettree.WaitingPrompt) (Action, bool, error) {
	if len(s.Store.heldWith(withdraw.Target, withdraw.TaskID)) > 0 {
		if err := s.Store.settleDeliveries(time.Now().UTC(), s.lookAtTerminal); err != nil {
			return Action{}, true, err
		}
		s.notify()
	}
	held := s.Store.heldWith(withdraw.Target, withdraw.TaskID)
	if len(held) == 0 {
		return Action{}, false, nil
	}
	first := *held[0].Awaiting
	who, subject := whoHolds(withdraw.TaskID)
	record, screens, isLive := s.deliveryTerminal(first)
	switch {
	case !isLive:
		return Action{}, true, errors.New(subject + "'s terminal does not answer, so its queue was left as it is.")
	case record.Stream:
		return Action{}, true, lastingRefusal{errors.New("It waits in " + who + "'s own queue on stream-json pipes, which Claude Code gives back to nothing. It takes it at its next tool call, or as its turn ends.")}
	case screens.EditQueue == "":
		return Action{}, true, lastingRefusal{errors.New("It waits in " + who + "'s own queue, which its harness gives back to no key. Send now has it taken at once.")}
	case slices.ContainsFunc(held, func(a Action) bool { return a.Kind != "message" && a.Kind != "send" }):
		return Action{}, true, lastingRefusal{errors.New(subject + "'s queue also holds an answer the board typed, so this message cannot be taken back alone. Send now has it taken at once.")}
	}
	if first.Host != "" && s.Options.CEO != nil {
		s.Options.CEO.typing.Lock()
		defer s.Options.CEO.typing.Unlock()
	}
	typed, line := s.takeBackSends(withdraw.TaskID, held, queued(first))
	if line != "" {
		return Action{}, true, lastingRefusal{errors.New(subject + "'s queue also holds " + line + ", so this message cannot be taken back alone. It takes it at its next tool call, or as its turn ends.")}
	}
	if err := s.takeQueueBack(held, typed, withdraw.TaskID, record, screens); err != nil {
		return Action{}, true, err
	}
	withdrawn, err := s.Store.withdrawTakenBack(withdraw, held, typed)
	return withdrawn, true, err
}

// takeBackSends returns every line in the queue of the harness of task's
// session, where held are the board's lines, in the order queued, that queue
// as its session's record shows it, holds them, so the board takes that queue
// back whole and types each again where it waited; a line of held the record
// does not show yet is the last typed. Among them is each line goblins send
// typed into a goblin's queue, which the board types again as it was (#3337),
// a delivery of those words: it knows one by its send's receipt, which names
// its words by their digest, reads the words in that record, and knows one it
// typed again so among held by those words, since no board message names it
// (namedWaiting). It names instead, as unrecordedLine does, a line there the
// board cannot type again: a notice told to the CEO, a line typed in the
// terminal, which no record holds, one goblins send typed over several lines,
// which the board would type as one, or one goblins send typed whose words
// that record does not show.
func (s *Service) takeBackSends(task string, held []Action, queued []fleettree.WaitingPrompt) ([]Awaiting, string) {
	typed := make([]Awaiting, 0, len(held))
	if task == "" {
		for _, a := range held {
			typed = append(typed, *a.Awaiting)
		}
		return typed, s.unrecordedLine(task, queued)
	}
	s.Store.mu.Lock()
	receipts := slices.DeleteFunc(slices.Clone(s.Store.db.QueuedSends), func(a BoardActivity) bool { return a.TaskID != task })
	s.Store.mu.Unlock()
	rest := slices.Clone(held)
	for _, prompt := range queued {
		words := fleet.Stamp(prompt.Text)
		digest := monitor.TextDigest(words)
		mine := slices.IndexFunc(rest, func(a Action) bool {
			return a.ID == prompt.Action || prompt.Action == "" && a.Kind == "send" && a.Awaiting.Digest == digest
		})
		receipt := slices.IndexFunc(receipts, func(a BoardActivity) bool { return prompt.Action == "" && a.Digest == digest })
		switch {
		case prompt.IsSending:
		case mine >= 0:
			typed = append(typed, *rest[mine].Awaiting)
			rest = slices.Delete(rest, mine, mine+1)
		case prompt.Action != "":
		case receipt < 0:
			return nil, quotedLine(prompt.Text) + ", which the board did not type"
		case strings.Contains(words, "\n"):
			return nil, quotedLine(prompt.Text) + ", which goblins send typed over several lines"
		default:
			typed = append(typed, Awaiting{Since: receipts[receipt].At, Digest: digest, Typed: words})
		}
		if receipt >= 0 {
			receipts = slices.Delete(receipts, receipt, receipt+1)
		}
	}
	if len(receipts) > 0 {
		return nil, "a message goblins send typed there"
	}
	for _, a := range rest {
		typed = append(typed, *a.Awaiting)
	}
	return typed, ""
}

// unrecordedLine names a line in the queue of the harness of task's session
// that no board message typed: a notice told to the CEO or a message goblins
// send typed into a goblin's turn, as what it is, whether or not that queue's
// record shows it yet (holdsUnrecorded), and otherwise, quoted, the first line
// in queued, that queue as its session's record shows it, that names no board
// message (namedWaiting), as one typed in its terminal. It is empty when the
// queue holds none.
func (s *Service) unrecordedLine(task string, queued []fleettree.WaitingPrompt) string {
	if s.Store.holdsUnrecorded(task) {
		if task == "" {
			return "a notice the supervisor told it"
		}
		return "a message goblins send typed there"
	}
	if at := slices.IndexFunc(queued, func(prompt fleettree.WaitingPrompt) bool { return !prompt.IsSending && prompt.Action == "" }); at >= 0 {
		return quotedLine(queued[at].Text) + ", which the board did not type"
	}
	return ""
}

// commandAhead refuses Send now on message id to task while a slash command
// that no board message typed waits ahead of it in queued, a harness's queue
// as its session's record shows it, and names that command: Claude Code's
// send-now key would run it alone, as a turn of its own, and leave the
// message queued (#2341). Every line of a queue whose record does not show
// the message, as one the board has yet to type there, is ahead of it. It is
// nil when no such command waits there.
func commandAhead(id, task string, queued []fleettree.WaitingPrompt) error {
	ahead := queued
	if at := slices.IndexFunc(queued, func(prompt fleettree.WaitingPrompt) bool { return prompt.Action == id }); at >= 0 {
		ahead = queued[:at]
	}
	for _, prompt := range ahead {
		if command, isCommand := fleettree.TypedCommand(prompt.Text); isCommand && !prompt.IsSending && prompt.Action == "" {
			who, _ := whoHolds(task)
			return errors.New(quotedLine(command) + ", a command the board did not type, waits ahead of this message in " + who + "'s queue, and its send-now key would run that command alone, so no key was pressed. It takes this message at its next tool call, or as its turn ends.")
		}
	}
	return nil
}

// sendQueuedNow asks for message id to task, which the board holds, to be
// typed into its session at once, its harness's send-now key pressed over it
// (SendQueuedMessageNow). Nothing is asked while a command that no board
// message typed waits in the queue of the session the board would type it
// into now, as queued reads that queue in its record, where Claude Code's key
// would run that command alone and leave the message queued: the press names
// that command, and the message waits on the board as it did (commandAhead,
// #2341). The mark an earlier Send now of it left (IsSentNow) is taken back
// then, so the worker's next try types it with no send-now key, its words and
// reason as they were. One that reads Not sent goes back in the queue then,
// not sent now, with Send now again, as sendCommandFirst puts back a command
// that reads Not sent: nothing else would type it, while the press says its
// session takes it. That queue is read only while the board holds the
// message, queued or reading Not sent, so a press on one the board let go
// says where it went, and a second Send now of one already sent now is the
// same ask again. with names the board's messages that go with it as one.
func (s *Service) sendQueuedNow(id, task string, with []string, queued func(Awaiting) []fleettree.WaitingPrompt) error {
	s.Store.mu.Lock()
	isBoardHeld := slices.ContainsFunc(s.Store.db.Actions, func(a Action) bool {
		return a.ID == id && a.TaskID == task && a.Kind == "message" && (a.Status == "queued" || isNotSent(a))
	})
	s.Store.mu.Unlock()
	if session, screens := s.sessionNow(task); isBoardHeld && screens.SendNowRunsCommand {
		if err := commandAhead(id, task, queued(session)); err != nil {
			var saveErr error
			s.Store.mu.Lock()
			if at := slices.IndexFunc(s.Store.db.Actions, func(a Action) bool {
				return a.ID == id && a.TaskID == task && (isNotSent(a) || (a.Kind == "message" && a.Status == "queued" && a.IsSentNow))
			}); at >= 0 {
				a := &s.Store.db.Actions[at]
				if isNotSent(*a) {
					a.Status, a.Message, a.CanSendNow, a.SendNowWhy, a.Awaiting, a.LeftTyped = "queued", "", true, "", nil, nil
				}
				a.IsSentNow, a.UpdatedAt = false, time.Now().UTC()
				saveErr = s.Store.save()
			}
			s.Store.mu.Unlock()
			s.notify()
			return errors.Join(err, saveErr)
		}
	}
	_, err := s.Store.SendQueuedMessageNow(id, task, with...)
	return err
}

// sessionNow is the session the board types a message to task into now, the
// CEO's native terminal or the goblin's current generation, named as a
// delivery into it names it, with the screens its harness draws; none, with no
// screens, while no such session can be named.
func (s *Service) sessionNow(task string) (Awaiting, harness.Screens) {
	kind, typed := "", Awaiting{}
	if task == "" {
		if ceo := readCEOState(s.Store.Home.State); ceo.terminal != "" {
			kind, typed = ceo.harness, Awaiting{Host: ceo.terminal}
		}
	} else if meta, err := state.ReadTaskMeta(s.Store.Home.State, task); err == nil {
		kind, typed = meta.Harness, Awaiting{Task: task, Generation: meta.SpawnGen}
	}
	screens, _ := harness.NativeScreens(harness.Kind(kind))
	return typed, screens
}

// quotedLine is a line of a queue as a press names it: in quotes, on one line,
// and cut short past 80 bytes.
func quotedLine(text string) string {
	return `"` + bounded(strings.Join(strings.Fields(text), " "), 80) + `"`
}

// queueRecord reads the queue of the harness of the session a delivery went
// into as the record the board reads that session's messages from shows it
// (messagesLocator): each line waiting there, named with the board message
// that typed it, if any (namedWaiting). Claude Code records its queue there
// and Codex and pi do not, so theirs reads empty, as does one whose record
// cannot be read or is not the conversation the session writes now: a press
// on a message in that queue then goes on as its screen allows.
func (h *HTTP) queueRecord(ctx context.Context) func(Awaiting) []fleettree.WaitingPrompt {
	return func(typed Awaiting) []fleettree.WaitingPrompt {
		if h.Service.Options.Tree == nil {
			return nil
		}
		query := url.Values{"ceo": {typed.Host}}
		if typed.Task != "" {
			query = url.Values{"task": {typed.Task}, "generation": {typed.Generation}}
		}
		locate, err := h.messagesLocator(ctx, query)
		if err != nil {
			return nil
		}
		session, err := locate()
		if err != nil || session.Path == "" || session.Stale != "" {
			return nil
		}
		page, _, err := h.messagePage(session.Path, -1, typed.Task)
		if err != nil {
			return nil
		}
		return page.Waiting
	}
}

// takeQueueBack takes typed, every line in the queue of the harness that runs
// in record and draws screens, in the order it holds them, back off its prompt
// line unsubmitted: held, every delivery the board typed there, which it
// leaves set aside for its caller to settle, and any line goblins send typed
// there that the board types again (takeBackSends). A harness gives its queue
// back only whole: Claude Code's Up puts every queued line on the prompt line,
// a row each, and pi's Alt+Q every one in its editor, an empty row between
// each two. So the board presses that key where the empty prompt line offers
// it and would show every row the key puts there, which pi's editor, showing
// only its last rows, may not, waits to read there exactly those lines, and
// takes them off. Nothing is cleared that the board cannot type again: a
// queue that also held a line typed in the terminal is left on the prompt line
// for him, with the board's lines watched there as lines left typed are, and
// the CEO told of a line goblins send typed there (tellLostSend). For a queue
// of the CEO's, its caller holds the CEO's typing lock.
func (s *Service) takeQueueBack(held []Action, typed []Awaiting, task string, record host.Record, screens harness.Screens) error {
	who, subject := whoHolds(task)
	read := func() ([]string, error) { return host.ReadScreen(record) }
	lines, words := make([]string, len(typed)), ""
	for i, line := range typed {
		lines[i] = line.Typed
		words += line.Typed
	}
	rows, err := read()
	switch {
	case err != nil || !screens.OffersQueue(rows):
		return errors.New(subject + "'s prompt line does not offer its queue now, so nothing was changed. Press again in a moment.")
	case !screens.QueueFits(rows, lines):
		return lastingRefusal{errors.New(subject + "'s editor is too short to show its queue whole, so it cannot be taken back. It takes it at its next tool call, or as its turn ends.")}
	}
	client, err := host.Dial(record)
	if err != nil {
		return errors.New(subject + "'s terminal does not answer, so its queue was left as it is.")
	}
	defer client.Close()
	if !s.Store.setAside(held) {
		return errors.New("The board is typing for " + who + " right now. Press again in a moment.")
	}
	restore := func(a *Action, was Action) { a.Awaiting = was.Awaiting }
	if err := client.Input([]byte(screens.EditQueue)); err != nil {
		return errors.Join(errors.New(subject+"'s terminal took no key, so its queue was left as it is."), s.Store.settleSetAside(held, restore))
	}
	isBack := false
	for deadline := time.Now().Add(queueKeyWait); !isBack && time.Now().Before(deadline); time.Sleep(queueKeyPoll) {
		if rows, err = read(); err == nil {
			at, count := promptLineHolds(screens, rows, typed)
			isBack = at == 0 && count == len(typed)
		}
	}
	// A prompt line that shows no words took nothing off the queue, which its
	// turn then has, or took meanwhile.
	if !isBack && (err != nil || !screens.ComposerHoldsText(rows)) {
		return errors.Join(errors.New(subject+"'s harness did not give its queue back, so nothing was changed."), s.Store.settleSetAside(held, restore))
	}
	if !isBack || !spawn.TakeBack(read, client.Input, screens, words) {
		why := "It left " + who + "'s queue for its prompt line, which holds words the board cannot take back alone, so it waits there unsent. Send or clear that line in its terminal."
		var lost []error
		for _, line := range typed {
			if !slices.ContainsFunc(held, func(a Action) bool { return *a.Awaiting == line }) {
				lost = append(lost, tellLostSend(s.Store.Home.State, "send-lost/"+rand.Text(), task, line.Typed, "it waits unsent on the goblin's prompt line, beside words the board could not take back alone, for the Overlord to send or clear"))
			}
		}
		return errors.Join(errors.New(why), errors.Join(lost...), s.Store.settleSetAside(held, func(a *Action, was Action) {
			a.Status, a.Awaiting, a.LeftTyped, a.Message = "uncertain", was.Awaiting, was.Awaiting, why
		}))
	}
	return nil
}

// heldIn returns every delivery the board typed into the queue of the
// harness of task's session that it still holds there, in the order they
// were typed; none when it holds none: an answer held there alone is in it
// as his words are (#2759).
func (s *Store) heldIn(task string) []Action {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.db.Actions, func(a Action) bool { return s.isDeliveryTo(a, task) && isHarnessHeld(a) })
	if at < 0 {
		return nil
	}
	return s.heldBeside(*s.db.Actions[at].Awaiting)
}

// holdsUnrecorded says the harness of task's session may hold in its queue a
// line typed there that no action records, which it would give back with the
// board's: a notice told to the CEO in a turn under way, or a message goblins
// send typed into a goblin's.
func (s *Store) holdsUnrecorded(task string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if task == "" {
		return len(s.db.HeldNotices) > 0
	}
	return slices.ContainsFunc(s.db.QueuedSends, func(a BoardActivity) bool { return a.TaskID == task })
}

// queueAhead returns what the harness of task's session holds in its queue
// of what the board typed there, the terminal it runs in and the screens it
// draws, and whether a command he sends now can go ahead of it: its send-now
// key takes that queue from the head, so a command behind his words there
// waits out the whole turn they start, as /login did on Claude Code 2.1.328,
// live on 2026-11-19 (#2759). It can only where that harness gives its queue
// back to a key and holds there only his messages, which then wait on the
// board behind the command, and no line that no action records, which that
// key would give back with them. Nor can it where the prompt line that offers
// that queue would not show every row the key puts there, as pi's editor
// shows only its last rows, since the board could not take them back off it
// (takeQueueBack). A queue in a terminal that has ended holds nothing.
func (s *Service) queueAhead(task string) ([]Action, host.Record, harness.Screens, bool) {
	if s.Store.holdsUnrecorded(task) {
		return nil, host.Record{}, harness.Screens{}, false
	}
	held := s.Store.heldIn(task)
	if len(held) == 0 {
		return nil, host.Record{}, harness.Screens{}, true
	}
	record, screens, isLive := s.deliveryTerminal(*held[0].Awaiting)
	if !isLive {
		return nil, host.Record{}, harness.Screens{}, true
	}
	canGoAhead := !record.Stream && screens.EditQueue != "" && !slices.ContainsFunc(held, func(a Action) bool { return a.Kind != "message" })
	if canGoAhead && screens.ComposerScrolls {
		lines := make([]string, len(held))
		for i, a := range held {
			lines[i] = a.Awaiting.Typed
		}
		if rows, err := host.ReadScreen(record); err == nil && screens.OffersQueue(rows) && !screens.QueueFits(rows, lines) {
			canGoAhead = false
		}
	}
	return held, record, screens, canGoAhead
}

// sendCommandFirst readies command id to task, which he sends now, to go
// ahead of what its session's harness holds in its queue of what the board
// typed there, and returns why it cannot where it cannot (queueAhead). It
// takes that queue back (takeQueueBack), sends the command now, and reports
// that it did, and his words wait on the board behind the command
// (waitsForCommandSentNow), to be typed into the turn again once it has gone.
// No key goes for a command that cannot go ahead of them. Nor can it go ahead
// of a line in that queue that no board message typed, as queued reads that
// queue in its session's record, the one the board's lines there went into
// or, with none, the one it would type the command into now (sessionNow), his
// words there or not: Up would give that line back with his words, and the
// send-now key would take it first, so the press names it (unrecordedLine,
// #2341). A delivery to that session the worker tries meanwhile can be typing
// into that queue a line the board records there only once its try ends, as
// his words to the CEO are, so the press reads the queue once no such try
// runs, waiting up to tryWait for one under way, and otherwise says to press
// again in a moment. As takeBackHeld does, the board then looks first, since
// the turn may have taken them, or a notice told to the CEO, since its last
// look.
func (s *Service) sendCommandFirst(ctx context.Context, id, task string, queued func(Awaiting) []fleettree.WaitingPrompt) (bool, error) {
	if !s.Store.isCommandToSendNow(id, task) {
		return false, nil
	}
	if !s.Store.awaitTries(ctx, func(a Action) bool { return s.Store.isDeliveryTo(a, task) }) {
		who, _ := whoHolds(task)
		return false, errors.New("The board is typing for " + who + " right now. Press again in a moment.")
	}
	if len(s.Store.heldIn(task)) > 0 || s.Store.holdsUnrecorded(task) {
		if err := s.Store.settleDeliveries(time.Now().UTC(), s.lookAtTerminal); err != nil {
			return false, err
		}
		s.notify()
	}
	held, record, screens, canGoAhead := s.queueAhead(task)
	why := commandWaits
	if canGoAhead {
		var session Awaiting
		if len(held) > 0 {
			session = *held[0].Awaiting
		} else {
			session, _ = s.sessionNow(task)
		}
		if line := s.unrecordedLine(task, queued(session)); line != "" {
			_, subject := whoHolds(task)
			canGoAhead, why = false, subject+"'s queue also holds "+line+", so this command cannot go ahead of it. "+commandWaits
		}
	}
	if !canGoAhead {
		// One that reads Not sent goes back in the queue, as Send now puts back
		// any message that reads Not sent, but to run there when the turn ends
		// and not sent now, since the harness's send-now key would end that
		// turn over the words ahead of it, as Codex's Escape hands them back
		// onto its prompt line.
		var saveErr error
		s.Store.mu.Lock()
		if at := slices.IndexFunc(s.Store.db.Actions, func(a Action) bool { return a.ID == id && a.TaskID == task && isNotSent(a) }); at >= 0 {
			a := &s.Store.db.Actions[at]
			a.Status, a.Message, a.IsSentNow, a.CanSendNow, a.SendNowWhy, a.Awaiting, a.LeftTyped, a.UpdatedAt = "queued", "Queued. "+commandWaits, false, false, commandWaits, nil, nil, time.Now().UTC()
			saveErr = s.Store.save()
		}
		s.Store.mu.Unlock()
		return false, errors.Join(errors.New(why), saveErr)
	}
	if len(held) == 0 {
		return false, nil
	}
	if first := *held[0].Awaiting; first.Host != "" && s.Options.CEO != nil {
		s.Options.CEO.typing.Lock()
		defer s.Options.CEO.typing.Unlock()
	}
	typed := make([]Awaiting, len(held))
	for i, a := range held {
		typed[i] = *a.Awaiting
	}
	if err := s.takeQueueBack(held, typed, task, record, screens); err != nil {
		return false, err
	}
	// The command is sent now before his words wait on the board again, so
	// the worker never types them back into that queue ahead of it.
	_, err := s.Store.SendQueuedMessageNow(id, task)
	return true, errors.Join(err, s.Store.settleSetAside(held, func(a *Action, _ Action) {
		a.Status, a.CanSendNow, a.SendNowWhy = "queued", true, ""
		a.Message = "Queued. It left its session's queue so the command he sent now runs first, and is typed there again after it."
	}))
}

// isCommandToSendNow reports whether message id to task is a command he may
// send now: one queued on the board with Send now, or one that reads Not
// sent, which Send now puts back in the queue to go at once.
func (s *Store) isCommandToSendNow(id, task string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.db.Actions, func(a Action) bool {
		return a.ID == id && a.TaskID == task && isHarnessCommand(a.Text) && (a.Kind == "message" && a.Status == "queued" && a.CanSendNow || isNotSent(a))
	})
}

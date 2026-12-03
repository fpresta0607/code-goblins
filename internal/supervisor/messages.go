package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// The Overlord types a message to a goblin or the CEO on the board whatever
// it is doing (the Overlord, 2026-10-08: "message queued to chief no matter
// whats running"). It is accepted at once as a message action and delivered
// once: typed into a goblin's terminal where its harness takes it, busy or
// not, kept with a paused goblin's resume, which it asks, for its resume
// prompt to carry, or typed into the CEO's terminal once a CEO runs and its
// input is ready. A session whose terminal is not running is started for it,
// and has it wait until it runs (message_starts.go). A goblin pausing,
// resuming or stopping has it wait; one that waits longer than messageWait,
// or is kept for a resume whose session a later start replaced, goes to the
// CEO with its words, so none is lost.

// messageWait is how long a message waits for its goblin's terminal before
// the CEO is given it instead.
const messageWait = 10 * time.Minute

// fromOverlord is how a message reads where it is delivered. A line that
// starts with / or ! is a command for the harness itself, so it goes as it
// was typed rather than behind the Overlord's stamp, which would make it
// plain words (the Overlord, 2026-10-26).
func fromOverlord(text string) string {
	trimmed := strings.TrimSpace(text)
	if isHarnessCommand(trimmed) {
		return trimmed
	}
	return routing.BoardMessagePrefix + trimmed
}

// isHarnessCommand reports whether text from the Overlord is a command for
// the session's harness, a slash or bang command, rather than words for the
// session; a line starting with $ is words.
func isHarnessCommand(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "!")
}

func (s *Service) deliverMessage(ctx context.Context, a Action) (Evaluation, error) {
	if s.Options.CEO == nil {
		return Evaluation{}, fmt.Errorf("%w: message transport is unavailable", ErrRejected)
	}
	if a.TaskID == "" {
		s.starts.Lock()
		isComingBack := s.isCEOComingBack
		s.starts.Unlock()
		if isComingBack {
			return startingFor("the CEO"), ErrDeferred
		}
		identity, isLive := s.Store.liveCEO()
		if !isLive {
			return s.startCEOForMessage(a)
		}
		// His message goes to the CEO exactly as he typed it, at once, a turn
		// under way or not: the CEO's harness takes a line typed during a turn
		// at its next step, as it takes one typed into its terminal (the
		// Overlord, 2026-10-28: "It should just be a direct message that gets
		// queued up and sent with the clawed code session. The terminal
		// already handles this."). What keeps it from the CEO's terminal keeps
		// it from Send now too. A message in shell mode is typed as the line
		// that runs its command in Windows PowerShell; the action, and any
		// hand-off of it, keeps what he typed.
		typed := strings.TrimSpace(a.Text)
		if line, isShell, err := shellMessageLine(s.Store.Home.State, a.ID, a.TaskID, a.Text); err != nil {
			return Evaluation{}, err
		} else if isShell {
			typed = line
		}
		result, err := s.Options.CEO.sendNative(ctx, identity, typed, a.IsSentNow, true)
		if errors.Is(err, ErrDeferred) {
			result.SendNowWhy = "Its terminal is not ready to take it yet."
			// No Send now is offered for a command that cannot go ahead of
			// what its harness holds in its queue (#2759).
			if result.CommandSendsNow {
				_, _, _, result.CommandSendsNow = s.queueAhead(a.TaskID)
			}
		}
		return result, err
	}
	// A line goblins send typed, which the board types again after taking its
	// queue back (#3337), goes as it was typed, the CEO's, not his.
	text, isHis := fromOverlord(a.Text), a.Kind == "message"
	if !isHis {
		text = a.Text
	}
	stateDir := s.Store.Home.State
	s.starts.Lock()
	isStarting := s.isStartUnderWay(a.TaskID)
	isMessageStarting := s.isMessageStarting(a.TaskID)
	s.starts.Unlock()
	meta, err := state.ReadTaskMeta(stateDir, a.TaskID)
	if errors.Is(err, os.ErrNotExist) && !isStarting {
		return Evaluation{}, s.messageToCEO(a, a.TaskID+" was not running and had no Start on its way")
	}
	if err != nil && !isStarting {
		return Evaluation{}, err
	}
	record, err := state.ReadLifecycle(stateDir, a.TaskID)
	if err != nil && !errors.Is(err, os.ErrNotExist) && !isStarting {
		return Evaluation{}, err
	}
	isRecorded := err == nil && isCurrentRecord(record, meta)
	// A note no resume has taken up yet still reaches the session, so a resume
	// under way takes the message here before it waits as a start does.
	if isRecorded && waitsForResume(record) {
		isKept, err := keepForResume(stateDir, a.TaskID, text)
		if err != nil {
			return Evaluation{}, err
		}
		if isKept {
			s.resumeForMessage(a, meta)
			return Evaluation{Reason: "Kept for its resume."}, nil
		}
	}
	if isStarting {
		// A start under way reads the branch too, so a message held by a gate
		// takes the same path across a restart as it does while it runs. No
		// message ages during a message's own start, since that start told its
		// goblin one follows, and how it ends decides where the message goes.
		result, err := s.waitForGoblin(a, isMessageStarting || isGateUnclearNow(ctx, s, meta))
		if errors.Is(err, ErrDeferred) {
			result = startingFor(a.TaskID)
		}
		return result, err
	}
	if isRecorded && record.Phase == "stopped" {
		return Evaluation{}, s.messageToCEO(a, a.TaskID+" was stopped before it could take it")
	}
	// A message a view typed as keys holds the goblin's prompt line until the
	// relay answers its Enter (CEOConnection.awaitEnter), and a gate taking the
	// branch is one way that wait ends, as the relay refuses the Enter on its
	// custody tick. So the message waits for the answer before custody is read:
	// read first, it let the message be typed into a goblin its gate then owned
	// (#2848's review). sendGoblin waits as well, for the notices, which read
	// no custody.
	if s.Options.CEO.awaitEntersAnswered(ctx, a.TaskID) != nil {
		return Evaluation{Reason: "Queued until " + a.TaskID + "'s prompt line is empty. It holds words that were never sent, and nothing is typed onto them.", SendNowWhy: "Its prompt line holds words that were never sent."}, ErrDeferred
	}
	// A goblin whose gate owns its branch takes no typing, so a message for it
	// is kept as a durable queued action and delivered once custody is released.
	// It never expires and is never handed to the CEO, because nothing is lost by
	// waiting for the gate (the Overlord, 2026-10-23). This holds whatever the
	// goblin is doing, a pause, resume or stop under way included, since a
	// transition reads no custody of its own.
	switch held, _ := gateCustody(ctx, s, meta); held {
	case gateHeld:
		return Evaluation{Reason: "Queued for " + a.TaskID + ". Its gate holds the branch, so it is delivered once the gate lets go, however long that takes.", SendNowWhy: "Its gate holds the branch."}, ErrDeferred
	case gateUnknown:
		// Custody nobody could read types nothing, so nothing can break a gate.
		// The message waits in the queue like one behind a gate and is delivered
		// the moment custody reads clear, and each attempt reads it again, so
		// nothing is lost while the check is failing. The words he reads are
		// plain, and no child output reaches them.
		return Evaluation{Reason: "Queued for " + a.TaskID + ". Delivery waits until its gate custody can be read.", SendNowWhy: "Its gate custody cannot be read."}, ErrDeferred
	}
	switch {
	case isRecorded && (record.Phase == "pausing" || record.Phase == "resuming" || record.Phase == "stopping"):
		// A transition under way has no terminal that takes typing now, and its
		// custody read clear above, so the ordinary wait applies. A resume is a
		// start, and its message says so.
		result, err := s.waitForGoblin(a, false)
		result.SendNowWhy = "It is pausing, resuming or stopping."
		if errors.Is(err, ErrDeferred) && record.Phase == "resuming" {
			result = startingFor(a.TaskID)
		}
		return result, err
	default:
		if NativeTerminalRuns(stateDir, a.TaskID) {
			typed := text
			if line, isShell, err := shellMessageLine(stateDir, a.ID, a.TaskID, a.Text); err != nil {
				return Evaluation{}, err
			} else if isShell {
				typed = line
			}
			sent := time.Now().UTC()
			// His words go into a goblin's turn at once, as they go into the
			// CEO's, for its harness to take at its next tool call. One held for
			// the turn's end reached a goblin that worked on only once it
			// stopped, and never while each turn ran into the next (the
			// Overlord, 2026-11-04: "Modern shat goblins that are not the CFO.
			// Never pick up their cube message when I send them."). A command
			// still waits for the turn to end, when its harness would run it,
			// but for one its harness runs at once beside a turn, which the
			// delivery types into the turn (spawn's SendNative, #2372).
			// The board reads it typed the moment its submit key went, not
			// once the wait to see it taken ends.
			typing := tellingSubmitted(ctx, func() {
				if err := s.Store.markTyped(a.ID, a.TaskID, awaitingGoblinDelivery(meta, sent, typed)); err != nil {
					s.publish(err)
					return
				}
				s.notify()
			})
			result, err := s.Options.CEO.sendGoblin(typing, a.TaskID, goblinIdentity(meta), typed, isHarnessCommand(a.Text), a.IsSentNow, isHis)
			// A message whose harness's send-now key went is taken at once;
			// one whose key never went, or whose harness has none, at its next
			// tool call.
			screens, _ := harness.NativeScreens(harness.Kind(meta.Harness))
			if errors.Is(err, fleet.ErrQueuedForToolCall) {
				if !errors.Is(err, spawn.ErrSentNow) {
					return s.behindGoblinsTurn(a.TaskID, sent, typed, "Typed while it was working; it takes the message at its next tool call, or as its current turn ends."), nil
				}
				result := s.behindGoblinsTurn(a.TaskID, sent, typed, sentNowInTurn)
				result.Reason = sentNowInTurn
				return result, nil
			}
			// A command held for the goblin's turn waits where he can edit or
			// cancel it, and holdCommand gives it words of its own, with a Send
			// now that runs it at once through its harness's send-now key
			// (#1915). What it says here is for the words queued behind it,
			// which wait after it unless Send now types them into the turn.
			if errors.Is(err, spawn.ErrInTurn) {
				sendNow := "Send now types it for the goblin to take at its next tool call."
				if screens.SendNow != "" {
					sendNow = "Send now has it take the message at once."
				}
				_, _, _, canGoAhead := s.queueAhead(a.TaskID)
				return Evaluation{Reason: "Queued until " + a.TaskID + "'s turn ends. " + sendNow, CanSendNow: true, CommandSendsNow: screens.SendNow != "" && canGoAhead}, ErrDeferred
			}
			if errors.Is(err, spawn.ErrUnsentWords) {
				return Evaluation{Reason: "Queued until " + a.TaskID + "'s prompt line is empty. It holds words that were never sent, and nothing is typed onto them.", SendNowWhy: "Its prompt line holds words that were never sent."}, ErrDeferred
			}
			if errors.Is(err, spawn.ErrTakenBack) {
				return Evaluation{}, fmt.Errorf("%w. It was typed for %s and never submitted. It was taken back off its prompt line, so nothing of it is left typed there.", ErrNotSent, a.TaskID)
			}
			if errors.Is(err, spawn.ErrLeftTyped) {
				return Evaluation{LeftTyped: awaitingGoblinDelivery(meta, sent, typed)}, fmt.Errorf("It was typed for %s and never submitted. It is taken back off its prompt line if it shows there.", a.TaskID)
			}
			if errors.Is(err, fleet.ErrNotTyped) {
				return Evaluation{Reason: "Queued until its terminal can take a message. Nothing was typed.", SendNowWhy: "Its terminal is not ready to take it yet."}, ErrDeferred
			}
			if errors.Is(err, ErrDeferred) {
				result.CanSendNow, result.SendNowWhy = true, "Its terminal is not ready to take it yet."
			}
			return result, err
		}
	}
	// A hold returned above, so nothing here is waiting behind one: a goblin
	// whose terminal is not running is started for the message.
	return s.startGoblinForMessage(a)
}

// gateState is what a check of a goblin's gate said: the branch is its
// goblin's, the gate owns it, or nobody could tell.
type gateState int

const (
	gateClear gateState = iota
	gateHeld
	gateUnknown
)

// gateCustody reads whether a goblin's gate owns its work, as its terminal
// reads it for typing, a new task's detached worktree included. Only the two
// refusals a gate makes for its own custody are a hold: a branch that cannot be
// read, a gate this home cannot ask, or any other failure is custody nobody
// could read, which is not a hold and is never reported as one.
func gateCustody(ctx context.Context, s *Service, meta state.TaskMeta) (gateState, error) {
	switch err := s.validateTerminalControl(ctx, meta); {
	case err == nil:
		return gateClear, nil
	case errors.Is(err, pipeline.ErrCustodyHeld), errors.Is(err, pipeline.ErrCustodyNotReturned):
		return gateHeld, nil
	default:
		return gateUnknown, err
	}
}

// isGateUnclearNow says a goblin's gate custody is not known to be clear at
// this moment: it owns the branch, or it could not be read. A message waits
// past the ordinary limit in both, since neither can type it, and a start
// under way that read custody as unreadable would otherwise expire a message
// the gate is holding.
func isGateUnclearNow(ctx context.Context, s *Service, meta state.TaskMeta) bool {
	held, _ := gateCustody(ctx, s, meta)
	return held != gateClear
}

// waitForGoblin has a message wait for its goblin, until messageWait has
// passed, when the CEO is given it instead. One isHeld does not age.
func (s *Service) waitForGoblin(a Action, isHeld bool) (Evaluation, error) {
	if !isHeld && time.Since(a.CreatedAt) > messageWait {
		return Evaluation{}, s.messageToCEO(a, a.TaskID+" could not take it for "+messageWait.String())
	}
	return Evaluation{Reason: "Waits for " + a.TaskID + "."}, ErrDeferred
}

// keepForResume adds text to what a paused goblin's resume, or a failed
// resume of its own, tells it, under its lifecycle lock, so a resume that
// starts meanwhile either carries it or starts after it is kept. A lock a
// resume holds says nothing is kept yet, and so does a record an earlier
// session left.
func keepForResume(stateDir, task, text string) (isKept bool, err error) {
	name := ".lifecycle-" + task + ".lock"
	if _, err := lock.AcquireExclusiveNamed(stateDir, name); err != nil {
		return false, nil
	}
	defer func() { err = errors.Join(err, lock.ReleaseExclusiveNamed(stateDir, name)) }()
	meta, err := state.ReadTaskMeta(stateDir, task)
	if err != nil {
		return false, err
	}
	record, err := state.ReadLifecycle(stateDir, task)
	if err != nil {
		return false, err
	}
	if !waitsForResume(record) || !isCurrentRecord(record, meta) {
		return false, nil
	}
	record.ResumeNote = strings.TrimSpace(record.ResumeNote + "\n" + text)
	return true, state.WriteLifecycle(stateDir, record)
}

// waitsForResume says a goblin's resume note waits for a resume to carry it:
// the goblin is paused, or its resume failed.
func waitsForResume(record state.Lifecycle) bool {
	return record.Phase == "paused" || record.Action == "resume" && record.Phase == "failed"
}

// handOverReplacedResumes gives the CEO the board messages each task's
// lifecycle record keeps for a resume whose session a later start replaced.
func handOverReplacedResumes(stateDir string) error {
	var problems error
	for _, meta := range liveTasks(stateDir) {
		problems = errors.Join(problems, handOverReplacedResume(stateDir, meta.ID))
	}
	return problems
}

// handOverReplacedResume takes the board messages task id's record keeps for
// a resume whose session a later start replaced out of its note once
// HandOverReplacedNote has given them to the CEO. The start publishes its
// session without the lifecycle lock, so a message is kept for the replaced
// session both before the start and while it runs. It works under the task's
// lifecycle lock, so a message kept meanwhile is either handed on here or
// never kept. A lock held by a pause or stop under way leaves the record to
// it, which hands the messages on before it writes its own record, and one
// held by a resume, refused for a replaced session, leaves them for the next
// reading. The messages are handed on before they leave the note, so a
// hand-off that fails leaves them for the next reading, and what the note
// held before them, such as an answer given while paused, stays.
func handOverReplacedResume(stateDir, id string) (err error) {
	if _, _, isReplaced, err := replacedResume(stateDir, id); err != nil || !isReplaced {
		return err
	}
	name := state.LifecycleLockName(id)
	if _, err := lock.AcquireExclusiveNamed(stateDir, name); err != nil {
		return nil
	}
	defer func() { err = errors.Join(err, lock.ReleaseExclusiveNamed(stateDir, name)) }()
	record, meta, isReplaced, err := replacedResume(stateDir, id)
	if err != nil || !isReplaced {
		return err
	}
	isHanded, err := HandOverReplacedNote(stateDir, meta, record)
	if !isHanded {
		return err
	}
	record.ResumeNote, _ = keptMessages(record.ResumeNote)
	return errors.Join(err, state.WriteLifecycle(stateDir, record))
}

// HandOverReplacedNote gives the CEO, with their words, the board messages
// record keeps for a resume once a later start, such as a goblins switch, has
// replaced the session that resume was for, since no resume of that record
// runs again. It takes no lock and writes nothing: its caller holds the
// task's lifecycle lock and takes the messages out of the note, or writes its
// own record over it, once they are handed on. It says whether each is on the
// CEO's notify wake, so a wake episode that fails to publish after them is
// said without handing them on twice.
func HandOverReplacedNote(stateDir string, meta state.TaskMeta, record state.Lifecycle) (isHanded bool, err error) {
	messages := replacedMessages(record, meta)
	if len(messages) == 0 {
		return true, nil
	}
	why := meta.ID + "'s session was replaced by a later start while it was paused, so the resume the message was kept for never runs"
	if record.Action == "resume" {
		why = meta.ID + "'s session was replaced by a later start after its resume failed, so that resume never runs again; a message kept before it began at " + record.Started.UTC().Format(time.RFC3339) + " went with it, and one kept after it failed did not"
	}
	for _, message := range messages {
		if err := handToCEO(stateDir, meta.ID, why, message); err != nil {
			return false, err
		}
	}
	_, err = wake.PublishEpisode(stateDir)
	return true, err
}

// replacedResume reads task id's lifecycle record and task metadata, and
// says whether the record keeps board messages for a resume a later start's
// session replaced.
func replacedResume(stateDir, id string) (state.Lifecycle, state.TaskMeta, bool, error) {
	var meta state.TaskMeta
	record, err := state.ReadLifecycle(stateDir, id)
	if errors.Is(err, os.ErrNotExist) {
		return record, meta, false, nil
	}
	if err != nil || !waitsForResume(record) {
		return record, meta, false, err
	}
	meta, err = state.ReadTaskMeta(stateDir, id)
	return record, meta, err == nil && len(replacedMessages(record, meta)) > 0, err
}

// replacedMessages are the board messages record keeps for a resume a later
// start's session replaced: record waits for a resume, as a paused goblin's
// or a failed resume's does, and is neither meta's session's nor its
// interrupted resume.
func replacedMessages(record state.Lifecycle, meta state.TaskMeta) []string {
	if !waitsForResume(record) || isCurrentRecord(record, meta) {
		return nil
	}
	_, messages := keptMessages(record.ResumeNote)
	return messages
}

// isCurrentRecord says record is meta's goblin's own: meta's session's, or
// the task's interrupted resume. A record an earlier session left says
// nothing of the goblin, and decides nothing of where its message goes: a
// failed resume whose session a later start replaced, as a goblins switch run to
// rescue the goblin does, can never be resumed again.
func isCurrentRecord(record state.Lifecycle, meta state.TaskMeta) bool {
	return record.Generation == meta.SpawnGen || record.IsInterruptedResume(meta)
}

// keptMessages reads a resume note as what came before the board's first
// message in it, such as an answer given while paused, and the board's
// messages after that, each as the Overlord wrote it: a message starts a line
// with routing.BoardMessagePrefix and runs to the next.
func keptMessages(note string) (before string, messages []string) {
	var lines []string
	for _, line := range strings.Split(note, "\n") {
		text, isMessage := strings.CutPrefix(line, routing.BoardMessagePrefix)
		switch {
		case isMessage:
			messages = append(messages, text)
		case len(messages) > 0:
			messages[len(messages)-1] += "\n" + line
		default:
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n"), messages
}

// withdrawMessage deletes a message kept for a paused goblin's resume when
// the board asks, so the resume never carries it (the Overlord, 2026-10-09:
// "why is there no delete button for paused queued messages?"). The resume
// note is what the resume carries, so the delete names the message by its
// words in the note, which outlast the message's own action. It is taken out
// here, under the store lock, so every board shows it gone at once, and
// under the goblin's lifecycle lock, so a resume either carried it already
// or starts without it. A message typed into a terminal, carried by a resume
// or never kept is refused. One held for the CEO, which has no goblin, is
// named by its own identity alone.
func (s *Store) withdrawMessage(a Action) (Action, error) {
	if a.TaskID == "" && a.Target == "" || strings.TrimSpace(a.Text) == "" || a.Generation != "" || a.File != "" || a.Head != "" || a.Revision != "" || a.DiffID != "" || a.Line != 0 || a.EndLine != 0 || a.Side != "" || a.Session != "" || a.EventID != "" || a.QuestionID != "" || a.ReviewID != "" || a.AnswerKind != "" {
		return Action{}, errors.New("a delete names only its goblin and the message's words")
	}
	// A message waiting for a gate to let go is withdrawn from the queue it
	// waits in, by the identity the board named, so two messages with the same
	// words are told apart and no other message is ever taken in its place.
	// One that reads Not sent or Not confirmed is taken off the board the same
	// way, so no bubble stays that neither he nor time can clear (the
	// Overlord, 2026-11-13: "There's no way to clear em out.", #2541).
	if a.Target != "" {
		at := slices.IndexFunc(s.db.Actions, func(queued Action) bool {
			return queued.ID == a.Target && queued.Kind == "message" && (queued.Status == "queued" || queued.Status == "uncertain" || isNotSent(queued)) && queued.TaskID == a.TaskID
		})
		if at < 0 {
			return Action{}, s.noLongerHeld(a.Target, a.TaskID)
		}
		deleted := "Deleted before its gate let go."
		switch {
		case isNotSent(s.db.Actions[at]):
			deleted = "Deleted unsent."
		case s.db.Actions[at].Status == "uncertain":
			deleted = "Dismissed, never seen taken."
		}
		delete(s.deferredUntil, s.db.Actions[at].ID)
		s.db.Actions = slices.Delete(s.db.Actions, at, at+1)
		now := time.Now().UTC()
		a.Status, a.Message, a.CreatedAt, a.UpdatedAt = "succeeded", deleted, now, now
		s.db.Actions = append(s.db.Actions, a)
		return a, nil
	}
	// A delete that names no action is one of a message kept for a resume, whose
	// own action is gone, so the note is read first: a queued message that
	// happens to say the same words is never taken in its place.
	noteErr := withdrawFromResume(s.Home.State, a.TaskID, a.Text)
	// A board from before a delete named its action has no target to give for
	// a queued message, so one is still read from its words when the note holds
	// nothing to withdraw.
	if noteErr != nil {
		if at := slices.IndexFunc(s.db.Actions, func(queued Action) bool {
			return queued.Kind == "message" && queued.Status == "queued" && queued.TaskID == a.TaskID && strings.TrimSpace(queued.Text) == strings.TrimSpace(a.Text)
		}); at >= 0 {
			delete(s.deferredUntil, s.db.Actions[at].ID)
			s.db.Actions = slices.Delete(s.db.Actions, at, at+1)
			now := time.Now().UTC()
			a.Status, a.Message, a.CreatedAt, a.UpdatedAt = "succeeded", "Deleted before its gate let go.", now, now
			s.db.Actions = append(s.db.Actions, a)
			return a, nil
		}
		return Action{}, noteErr
	}
	remove := -1
	if len(s.db.Actions) >= maxActions {
		if remove = slices.IndexFunc(s.db.Actions, isClosedHistory); remove < 0 {
			return Action{}, errors.New("action queue is full. Resolve pending actions")
		}
	}
	if remove >= 0 {
		s.db.Actions = slices.Delete(s.db.Actions, remove, remove+1)
	}
	a.Status, a.Message = "succeeded", "Deleted before its resume."
	a.CreatedAt = time.Now().UTC()
	a.UpdatedAt = a.CreatedAt
	s.db.Actions = append(s.db.Actions, a)
	return a, nil
}

// isNotSent says message a failed with its words delivered to nobody, the
// CEO included, so Cancel takes it off the board as it takes a queued one.
func isNotSent(a Action) bool {
	return a.Kind == "message" && a.Status == "failed" && !strings.Contains(a.Message, "the CEO has it")
}

// withdrawFromResume takes the message text out of task's resume note while
// the note still waits for a resume, under the goblin's lifecycle lock.
func withdrawFromResume(stateDir, task, text string) (err error) {
	name := ".lifecycle-" + task + ".lock"
	if _, err := lock.AcquireExclusiveNamed(stateDir, name); err != nil {
		return errors.New(task + "'s resume note is being changed right now, so the message was not deleted. Try again in a moment")
	}
	defer func() { err = errors.Join(err, lock.ReleaseExclusiveNamed(stateDir, name)) }()
	record, err := state.ReadLifecycle(stateDir, task)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	before, messages := keptMessages(record.ResumeNote)
	kept := slices.Index(messages, strings.TrimSpace(text))
	if err != nil || !waitsForResume(record) || kept < 0 {
		return errors.New(task + " has no such message kept for its resume, so it was delivered or never kept")
	}
	note := []string{}
	if before != "" {
		note = append(note, before)
	}
	for _, message := range slices.Delete(messages, kept, kept+1) {
		note = append(note, fromOverlord(message))
	}
	record.ResumeNote = strings.Join(note, "\n")
	return state.WriteLifecycle(stateDir, record)
}

// messageToCEO gives the CEO a message its goblin could not take, with its
// words, and says why the message itself failed.
func (s *Service) messageToCEO(a Action, why string) error {
	var handed error
	if a.Kind == "send" {
		handed = tellLostSend(s.Store.Home.State, "send-lost/"+a.ID, a.TaskID, a.Text, why)
	} else {
		handed = handToCEO(s.Store.Home.State, a.TaskID, why, a.Text)
	}
	if handed != nil {
		return handed
	}
	if _, err := wake.PublishEpisode(s.Store.Home.State); err != nil {
		s.publish(err)
	}
	return fmt.Errorf("%w: %s; the CEO has it", ErrRejected, why)
}

// tellLostSend tells the CEO, once for identity, on task's notify wake, of
// line, one goblins send typed into that goblin's queue that the board took
// back out of it with a message he took back to type it again (#3337), and
// why it may not have reached the goblin: the board shows no such line, so the
// CEO, who sent it, sends it again if it still holds.
func tellLostSend(stateDir, identity, task, line, why string) error {
	return wake.AppendFirstAndPublish(stateDir, identity, "notify", task, bounded(fmt.Sprintf("line may not have reached %s: %s. You sent it with goblins send, and the board took it back out of the goblin's queue with a message the Overlord took back, to type it again, so send it again if its session does not show it: %s", task, why, line), 4000))
}

// tellLostSends tells the CEO of each line goblins send typed that the board
// typed again (#3337) and that ended failed or in doubt, as tellLostSend
// does, and then lets it go, since nothing else reads it.
func (s *Service) tellLostSends() error {
	var lost []Action
	s.Store.mu.Lock()
	for _, a := range s.Store.db.Actions {
		if a.Kind == "send" && (a.Status == "failed" || a.Status == "uncertain") {
			lost = append(lost, a)
		}
	}
	s.Store.mu.Unlock()
	var told []string
	var problems []error
	for _, a := range lost {
		if err := tellLostSend(s.Store.Home.State, "send-lost/"+a.ID, a.TaskID, a.Text, a.Message); err != nil {
			problems = append(problems, err)
			continue
		}
		told = append(told, a.ID)
	}
	if len(told) == 0 {
		return errors.Join(problems...)
	}
	s.Store.mu.Lock()
	defer s.Store.mu.Unlock()
	s.Store.db.Actions = slices.DeleteFunc(s.Store.db.Actions, func(a Action) bool { return slices.Contains(told, a.ID) })
	return errors.Join(append(problems, s.Store.save())...)
}

// handToCEO puts a message to task that its goblin could not take on the
// task's notify wake, with its words and why it was not delivered.
func handToCEO(stateDir, task, why, text string) error {
	detail := fmt.Sprintf("message not delivered: %s, so it is yours to relay or answer. The Overlord wrote: %s", why, text)
	_, err := wake.Append(stateDir, "notify", task, bounded(detail, 4000))
	return err
}

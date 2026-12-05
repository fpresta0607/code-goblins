package supervisor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// Scheduling is what the scheduler made of its last reading with memory
// free, for the board's memory meter and the CEO's idle wake: Text says what
// it started or resumed, else why waiting work did not start, and is empty
// when nothing waits. Waiting is the work that could run now and did not,
// each with why.
type Scheduling struct {
	At      time.Time     `json:"at"`
	Text    string        `json:"text"`
	Waiting []WaitingWork `json:"waiting,omitempty"`
	// isWaitingForRoom says the work waits for memory to have room for its
	// start, which is no idling: the CEO's idle wake is for work that waits
	// with memory free.
	isWaitingForRoom bool
}

// WaitingWork is a queued task or a paused goblin that could run now and did
// not start, and why.
type WaitingWork struct {
	ID  string `json:"id"`
	Why string `json:"why"`
}

// schedule takes one free slot, in the fleet's order: a reported production
// defect, then the paused goblin highest in the Overlord's In progress order
// whose pause cleared, then the top of the queue, with a picked-up root issue
// after every other queued task, unless a goblin paused for memory comes back
// first. All it would start or resume waits while file access on the home's
// drive stalls (fileAccessStall), while hold says a new goblin would leave the
// machine's heavy line short of its next floor, and while room says the
// machine has no room for the start of the one it would pick. It says what it
// did, and what could run and did not, with why; a board that cannot start
// goblins schedules nothing and says nothing.
func (s *Service) schedule(ctx context.Context, now time.Time, watched *fleetWakes, memory Memory, room Room, hold string) (*Scheduling, error) {
	if s.Options.Dispatch.Spawn == nil {
		return nil, nil
	}
	record := &Scheduling{At: now}
	// A pull request a queued row waits on that merged lets the row start
	// at this reading. One that cannot be read holds its own row only, and
	// the CEO is told why once it stays unread, so the rest of the reading
	// and its wakes go on.
	if err := s.learnAwaitedPulls(ctx, watched); err != nil {
		s.publish(err)
	}
	reading := s.rowReading(now, &memory)
	s.starts.Lock()
	starting, changing := s.starting, maps.Clone(s.changing)
	failed, changeErrors := maps.Clone(s.startErrors), maps.Clone(s.changeErrors)
	retries := maps.Clone(s.startRetries)
	asked := slices.Clone(s.asked)
	s.starts.Unlock()
	finished := s.finishedWork()
	var queued, roots []string
	var foldProblems error
	defect := ""
	// placing is the first queued task whose project runs on another
	// machine, placingOn, which it goes to at once: this PC's room, cores
	// and test slots are not its to wait for.
	placing, placingOn := "", ""
	// harnesses is the harness each start or resume would run on, which the
	// room prices it by.
	harnesses := map[string]string{}
	readSpend := s.lastResortReading(ctx)
	for _, id := range queuedCandidates(s.Store.Home) {
		plan, err := planStart(s.Store.Home, id, finished, reading)
		harnesses[id] = room.startHarness(plan.harness)
		var refusal StartRefusal
		if errors.As(err, &refusal) && refusal.Held {
			continue
		}
		// A queued task whose last start failed waits for a Start, so it
		// neither holds the slot nor fails again every reading, unless the
		// network failed it and its wait to try again has passed.
		if failure, isFailed := failed[id]; isFailed {
			if retry, isRetrying := retries[id]; !isRetrying || now.Before(retry.at) {
				record.Waiting = append(record.Waiting, WaitingWork{ID: id, Why: "its last start failed: " + failure})
				continue
			}
		}
		if err != nil {
			record.Waiting = append(record.Waiting, WaitingWork{ID: id, Why: err.Error()})
			continue
		}
		if startHeldByAllowance(s.Store.Home, plan, watched, readSpend, now) {
			continue
		}
		isHeldByFold, foldErr := s.startHeldByFold(plan)
		foldProblems = errors.Join(foldProblems, foldErr)
		if isHeldByFold {
			continue
		}
		if plan.isRoot {
			roots = append(roots, id)
			continue
		}
		staysHere, err := s.Options.Dispatch.cloudPreflight(ctx, plan)
		if err != nil {
			record.Waiting = append(record.Waiting, WaitingWork{ID: id, Why: err.Error()})
			continue
		}
		if !staysHere && placing == "" && s.Options.Link != nil {
			// A task whose machine cannot be read starts no differently from
			// any other, and its start says what could not be read.
			if machine, err := s.Options.Link.Where(filepath.Base(filepath.Clean(plan.project)), memory.Available); err == nil && machine != "" {
				placing, placingOn = id, machine
			}
		}
		queued = append(queued, id)
		if plan.isProductionDefect && defect == "" {
			defect = id
		}
	}
	// A root issue the supervisor picked up waits behind every task the
	// Overlord or the CEO queued.
	queued = append(queued, roots...)
	// The fold check only advises: a start it cannot check goes ahead unheld,
	// and its failure is said on the board without failing the reading, so
	// the reading's wakes go on.
	if foldProblems != nil {
		s.publish(foldProblems)
	}
	problems := tellRetiredRows(s.Store.Home.State, finished.retired)
	var ready []state.Lifecycle
	// held is each paused goblin whose pause cleared and that this reading
	// does not resume, with why.
	var held []heldResume
	// readyBecause says, by task, why each ready goblin is ready to resume.
	readyBecause := map[string]string{}
	memoryPending := ""
	// unreadPauses holds each paused goblin whose condition could not be
	// read at this reading. It is read again at the next, and is a problem
	// once it went unread failingPasses readings in a row.
	unreadPauses := map[string]bool{}
	// The paused goblins are read in the Overlord's In progress order, so
	// the highest whose pause cleared resumes first, and the highest paused
	// for memory comes back before any queued task starts. An order that
	// cannot be read is said on the board and leaves them in name order.
	tasks, err := inProgressOrder(s.Store.Home)
	if err != nil {
		s.publish(err)
	}
	for _, meta := range tasks {
		record, err := state.ReadLifecycle(s.Store.Home.State, meta.ID)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			problems = errors.Join(problems, err)
			continue
		}
		if record.Phase != "paused" || record.Generation != meta.SpawnGen || record.Pause == nil {
			continue
		}
		// A goblin given new settings while paused resumes on them, as goblins
		// resume does, so it waits on their allowance and not on the one
		// it paused on.
		harness, model, err := ResumeEngine(s.Store.Home.State, meta)
		if err != nil {
			problems = errors.Join(problems, err)
			continue
		}
		// A goblin resumes on its own Claude account while it stays on Claude.
		account := ""
		if harness == meta.Harness {
			account = meta.Account
		}
		allowance := quota.Allowance(harness, account)
		isBlockedByAllowance := allowanceBlocked(watched, allowance, model, now)
		harnesses[meta.ID] = room.startHarness(harness)
		isRoomFree := room.Shortfall(memory, harnesses[meta.ID]) == ""
		var isReady bool
		prepared, preparedErr := state.ReadPreparedWait(s.Store.Home.State, meta.ID)
		if preparedErr == nil && prepared.Operation == record.Operation {
			isReady, err = s.preparedCleared(ctx, prepared, now, watched, isRoomFree)
			isReady = isReady && prepared.Phase == "paused"
		} else if preparedErr != nil && !errors.Is(preparedErr, os.ErrNotExist) {
			err = preparedErr
		} else {
			isReady, err = s.pauseCleared(ctx, *record.Pause, now, watched, isRoomFree)
		}
		if err != nil {
			unreadPauses[meta.ID] = true
			problems = errors.Join(problems, watched.failing("pause:"+meta.ID, fmt.Errorf("pause condition for %s: %w", meta.ID, err)))
			continue
		}
		// A goblin on an allowance at its floor never resumes, and is held
		// once its pause condition has cleared.
		if isBlockedByAllowance {
			if isReady {
				held = append(held, heldResume{id: record.ID, operation: record.Operation, ready: pauseClearedText(record), why: "its " + allowance + " allowance is at its floor"})
			}
			continue
		}
		isWithParent, err := s.resumesWithItsParent(meta, record)
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("parent of %s: %w", meta.ID, err))
			continue
		}
		// An allowance pause waits out the allowance of the harness it paused
		// on, which is no wait for a goblin resuming on another harness. One
		// resuming on another model of the same harness still waits, since
		// without a reading the account's own floor may be what paused it.
		isOtherAllowance := record.Pause.Reason == "allowance" && harness != meta.Harness
		switch {
		case isReady:
			readyBecause[record.ID] = pauseClearedText(record)
		case isWithParent:
			readyBecause[record.ID] = "it resumes with its parent " + meta.Parent
		case isOtherAllowance:
			readyBecause[record.ID] = "it resumes on " + harness + ", away from the " + meta.Harness + " allowance it paused on"
		}
		if isReady || isWithParent || isOtherAllowance {
			ready = append(ready, record)
		} else if record.Pause.Reason == "memory" && memoryPending == "" {
			memoryPending = meta.ID
		}
	}
	watched.stillFailing("pause:", unreadPauses)
	// A paused goblin whose last resume was refused for what no later reading
	// clears waits for a Resume, so it neither holds the slot nor is refused
	// again every reading.
	ready = slices.DeleteFunc(ready, func(paused state.Lifecycle) bool {
		failure, isFailed := changeErrors[paused.ID]
		if !isFailed || failure.Generation != paused.Generation {
			return false
		}
		record.Waiting = append(record.Waiting, WaitingWork{ID: paused.ID, Why: "its last resume failed: " + failure.Message})
		return failure.IsRefused && failure.Operation == paused.Operation && failure.Updated.Equal(paused.Updated)
	})
	// Every goblin it would start or resume, a reported production defect
	// included, waits while its session would leave the machine's heavy line
	// short of its next floor, so both test slots stay usable (#1926).
	isHeldByLine := hold != "" && (len(queued) > 0 || memoryPending != "" || len(ready) > 0)
	// Nor does any while file access on the home's drive stalls, since its
	// start would stall with it (#3214).
	fileStall := s.fileAccessStall()
	isHeldByStall := fileStall != "" && (len(queued) > 0 || memoryPending != "" || len(ready) > 0)
	cleared := slices.Clone(ready)
	if hold != "" || fileStall != "" {
		defect, queued, memoryPending, ready = "", nil, "", nil
	}
	// What would start by itself waits while the performance cores are busy.
	// A reported production defect does not, nor what the Overlord started.
	waitsOnProcessors, busy := "", ""
	switch {
	case len(ready) > 0:
		waitsOnProcessors = ready[0].ID
	case len(queued) > 0 && memoryPending == "":
		waitsOnProcessors = queued[0]
	}
	if waitsOnProcessors != "" && starting == "" && len(changing) == 0 && len(asked) == 0 && defect == "" {
		busy = s.processorsBusy()
	}
	// The one it would start or resume next, in the order the cases below take
	// them, waits while the machine has no room for its start.
	next := ""
	switch {
	case defect != "":
		next = defect
	case len(ready) > 0:
		next = ready[0].ID
	case len(queued) > 0 && memoryPending == "":
		next = queued[0]
	}
	roomShort := ""
	if next != "" {
		roomShort = room.Shortfall(memory, harnesses[next])
	}
	var startErr error
	isResumingReady := false
	switch {
	case starting != "":
		record.Text = starting + " is starting"
	case len(changing) > 0:
		id := slices.Sorted(maps.Keys(changing))[0]
		record.Text = id + " is " + changingVerbs[changing[id]]
	case len(asked) > 0:
		record.Text = "starting " + asked[0].task + ", which the Overlord started"
		if asked[0].isResume() {
			record.Text = "resuming " + asked[0].task + ", which the Overlord resumed"
		}
		s.runAsked()
	case placing != "":
		record.Text = "sending " + placing + " to the machine its project runs on"
		startErr = s.startQueued(placing, false, placingOn)
	case isHeldByStall:
		record.Text = "nothing starts while file access stalls: " + fileStall
	case isHeldByLine:
		record.Text = "nothing starts, keeping the test slots open: " + hold
	case roomShort != "":
		record.Waiting = append(record.Waiting, WaitingWork{ID: next, Why: roomShort})
		record.Text = "nothing starts: " + bounded(roomShort, 120)
		record.isWaitingForRoom = true
	case defect != "":
		record.Text = "starting " + defect + ", a reported production defect"
		startErr = s.startQueued(defect, false, "")
	case busy != "":
		record.Waiting = append(record.Waiting, WaitingWork{ID: waitsOnProcessors, Why: busy})
		record.Text = "nothing starts: " + bounded(busy, 120)
	case len(ready) > 0:
		record.Text = "resuming " + ready[0].ID
		isResumingReady = true
		problems = errors.Join(problems, s.resumeAutomatically(ready[0]))
	case len(queued) > 0 && memoryPending == "":
		record.Text = "starting " + queued[0]
		startErr = s.startQueued(queued[0], false, "")
	case memoryPending != "":
		shortfall := room.Shortfall(memory, harnesses[memoryPending])
		record.Text = memoryPending + " resumes first: " + bounded(shortfall, 120)
		record.isWaitingForRoom = shortfall != ""
	case len(record.Waiting) > 0:
		// The whole reason is on the task's card; the meter's line is short.
		record.Text = "nothing starts: " + record.Waiting[0].ID + ": " + bounded(record.Waiting[0].Why, 120)
		if len(record.Waiting) > 1 {
			record.Text += fmt.Sprintf(" (and %d more)", len(record.Waiting)-1)
		}
	default:
		// Nothing waits, so the board says nothing under its meters, as the
		// Overlord asked on 2026-10-08.
		record.Text = ""
	}
	var refusal StartRefusal
	if errors.As(startErr, &refusal) {
		record.Text = "nothing starts: " + bounded(refusal.Reason, 120)
		// A refusal that passes, such as memory the start's own reading
		// found short after this reading cleared it, is the start waiting
		// for the next reading, which tries it again: no error (#1203).
		if refusal.Passing {
			startErr = nil
		}
	}
	// A cleared pause waits for one reading's resume at a time, so the ones
	// behind the goblin that resumes are not held. Any other case leaves
	// every cleared goblin paused.
	if !isResumingReady {
		for _, paused := range cleared {
			held = append(held, heldResume{id: paused.ID, operation: paused.Operation, ready: readyBecause[paused.ID], why: record.Text})
		}
	}
	return record, errors.Join(problems, startErr, s.wakeWhenResumeHeld(watched, held, now))
}

// changingVerbs says what a task in the middle of a change is doing.
var changingVerbs = map[string]string{"resume": "resuming", "switch": "switching", "pause": "pausing", "handoff": "handing off", "stop": "stopping", "save": "being edited", "note": "being edited"}

// pauseCleared says whether the pause condition has cleared at this reading.
// A pause for memory clears at one reading, once isRoomFree says the machine
// has room for the start of the goblin that waits.
func (s *Service) pauseCleared(ctx context.Context, condition state.PauseCondition, now time.Time, watched *fleetWakes, isRoomFree bool) (bool, error) {
	switch condition.Reason {
	case "memory":
		return isRoomFree, nil
	case "allowance":
		return pauseClearedHere(s.Store.Home.State, condition, now)
	case "dependency":
		kind, target, _ := strings.Cut(condition.Until, ":")
		if kind != "pr" {
			return pauseClearedHere(s.Store.Home.State, condition, now)
		}
		if s.Options.PullRequestState == nil {
			return false, nil
		}
		probe, cancel := context.WithTimeout(ctx, ghCallTimeout)
		defer cancel()
		pull, err := s.Options.PullRequestState(probe, target)
		return err == nil && pull.State == "MERGED", err
	case "question":
		for _, question := range s.Store.Snapshot().Questions {
			if question.ID == condition.Until {
				return question.AnsweredBy == "overlord" && question.AnsweredAt != nil && question.Status == "succeeded", nil
			}
		}
	case "ci", "deploy":
		wait, head, _ := strings.Cut(condition.Until, "@")
		_, target, _ := strings.Cut(wait, ":")
		completed := watched.Checks[target]
		isCurrent := !completed.ReportedAt.Before(condition.At)
		return strings.HasPrefix(completed.Signature, head+"|") && !completed.ReportedAt.IsZero() && isCurrent, nil
	case "restart":
		return s.restartedSince(condition.Until)
	case "quit":
		return s.reopenedSince(condition.Until)
	case "overlord":
		return false, nil
	}
	return false, nil
}

// isRetiring says a resume of task id that failed with output is no failure
// of its goblin's, because the task is being cleaned up or already was. A
// cleanup holds its task against a resume, which then refuses naming the
// cleanup, and a resume that starts once the cleanup has ended finds no task
// record. Either way there is nothing left to resume, or will be nothing
// once the cleanup ends, so nothing is shown as failed and nobody is woken
// (2026-10-09). A cleanup that was refused in its turn leaves the goblin
// paused, and the next reading resumes it.
func isRetiring(stateDir, id, output string) bool {
	if strings.Contains(output, state.CleanupPurpose(id)) {
		return true
	}
	_, err := os.Stat(state.TaskMetaPath(stateDir, id))
	return errors.Is(err, os.ErrNotExist)
}

func (s *Service) resumeAutomatically(record state.Lifecycle) error {
	s.starts.Lock()
	defer s.starts.Unlock()
	if s.starting != "" || len(s.changing) > 0 {
		return nil
	}
	current, err := state.ReadLifecycle(s.Store.Home.State, record.ID)
	if err != nil {
		return err
	}
	if current.Phase != "paused" || current.Operation != record.Operation || current.Generation != record.Generation {
		return nil
	}
	s.markChanging(record.ID, "resume")
	delete(s.changeErrors, record.ID)
	operation, isAdmitted, err := s.admitPreparedResume(record)
	if err != nil || !isAdmitted {
		delete(s.changing, record.ID)
		return err
	}
	go func() {
		launched := make(chan struct{})
		go s.watchLaunch(record.ID, launched)
		args := []string{"resume", record.ID, "--generation", record.Generation, "--operation", operation, "--reason", "Pause condition cleared"}
		var output string
		var err error
		if operation == "resume-"+record.Operation {
			output, err = s.Options.Dispatch.Spawn(context.Background(), args)
		} else {
			output, err = s.runPastTheSpawnLock(s.Options.Dispatch, args)
		}
		if preparedErr := s.finishPreparedResume(record, operation, err); preparedErr != nil {
			s.publish(preparedErr)
		}
		close(launched)
		isFailed := err != nil && !isRetiring(s.Store.Home.State, record.ID, output)
		var failure taskChangeError
		if isFailed {
			failure = taskChangeError{Message: spawnFailure(output, err), Generation: record.Generation, Operation: record.Operation, Updated: record.Updated, IsRefused: strings.Contains(output, state.ErrResumeRefused.Error())}
		}
		// Nothing resumes a refused goblin again by itself, so the CEO is
		// told what to put right.
		if failure.IsRefused {
			s.tellCEOOfFailure(record.ID, "resume failed: "+failure.Message)
		}
		s.starts.Lock()
		delete(s.changing, record.ID)
		if isFailed {
			s.changeErrors[record.ID] = failure
		}
		s.starts.Unlock()
		s.notify()
		s.runAsked()
	}()
	s.notify()
	return nil
}

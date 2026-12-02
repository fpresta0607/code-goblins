package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// After a restart or sign-out, which end every terminal of the sign-in, the
// supervisor brings the fleet back by itself: first the gate daemon, once,
// and the CEO, in its terminal,
// on its own conversation where that is small enough and on a new one where
// not, then each goblin that was working, in its own
// session, one at a time as memory allows. What it brings back is what the
// sign-in before this one left: the CEO, when it ran in that sign-in or an
// earlier comeback had not reached it, and every goblin left meant to run
// whose terminal no longer runs, whatever its host's record says, except a
// goblin that finished, was paused or stopped, or is retired.

// Comeback is how the supervisor brings the fleet back after a restart or
// sign-out, and the CEO after its terminal ended unasked; without it nothing
// comes back by itself.
type Comeback struct {
	// SignedIn is when this Windows sign-in began.
	SignedIn func() (time.Time, error)
	// FleetEnded is when the fleet before this supervisor's had ended with
	// every process in it, as Task Manager's End task or a crash of its
	// supervisor ends it, and zero where it had not. Like a restart, that
	// ended every terminal of the fleet, so what it ended comes back.
	FleetEnded time.Time
	// GateDaemon starts the gate daemon, which every goblin's gate needs,
	// once, with a budget its startup finishes within, and returns once it
	// answers or says why it did not start. Nil leaves the daemon to the
	// first command that needs it.
	GateDaemon func(ctx context.Context) error
	// CEO brings the CEO back in its terminal after a restart or sign-out, on
	// its own conversation where that is small enough and on a new one where
	// not, and says why it did not come back.
	CEO func(ctx context.Context) error
	// CEOEnded brings the CEO back the same way, telling it why, after its
	// terminal ended in this sign-in while nobody asked it to stop or for a
	// message he sent it while none ran, and says why it did not come back.
	CEOEnded func(ctx context.Context, why string) error
	// Goblin brings one goblin back in place, in its own session, and tells
	// it the machine restarted or Code Goblins ended.
	Goblin func(ctx context.Context, id string) GoblinComeback
	// GoblinForMessage brings one goblin back in place, in its own session,
	// for a message he sent it while its terminal did not run, and tells it
	// his message follows. A goblin whose latest report delivered comes back
	// too, since his message is a prompt for it.
	GoblinForMessage func(ctx context.Context, id string) GoblinComeback
}

// GoblinComeback is what bringing one goblin back did, and Said the reason
// where it waits or did not come back.
type GoblinComeback struct {
	Outcome ComebackOutcome
	Said    string
}

// ComebackOutcome is how one goblin's comeback ended.
type ComebackOutcome int

const (
	// CameBack is a goblin back in its own session.
	CameBack ComebackOutcome = iota + 1
	// AlreadyRuns is a goblin whose terminal runs again, brought back by
	// something else first.
	AlreadyRuns
	// LeftAsItWas is a goblin paused or stopped since, which stays so.
	LeftAsItWas
	// WaitsForRoom is a goblin the machine has no room for yet.
	WaitsForRoom
	// DidNotComeBack is a goblin that could not come back; it stays stopped.
	DidNotComeBack
)

// comeBack takes the next step of the comeback checkMemory planned, at a
// memory reading at or above the floor: the gate daemon's start and the CEO
// first, then, once the gate daemon's start has ended, the next goblin once
// memory and commit read
// at or above the next-start mark twice in a row, hold, as SlotHold says it,
// is empty, the performance cores have room and a launch has room, one at a
// time. It reports whether anything still waits to come back, while which
// nothing else starts by itself.
func (s *Service) comeBack(memory Memory, w *fleetWakes, hold string) (bool, error) {
	comeback := s.Options.Comeback
	if comeback == nil || s.Options.Example {
		return false, nil
	}
	s.comeback.Lock()
	defer s.comeback.Unlock()
	record, err := state.ReadComeback(s.Store.Home.State)
	if err != nil {
		return false, err
	}
	next := slices.IndexFunc(record.Goblins, func(entry state.ComebackEntry) bool { return entry.State == state.ComebackWaiting })
	isCEOWaiting := record.CEO != nil && record.CEO.State == state.ComebackWaiting
	isGateWaiting := comeback.GateDaemon != nil && record.GateDaemon != nil && record.GateDaemon.State == state.ComebackWaiting
	if !isCEOWaiting && next < 0 && !isGateWaiting {
		return false, nil
	}
	// The CEO comes back whatever the processors and the heavy line do; a
	// goblin waits for room on the performance cores, so a restart does not
	// bring each back straight into the last one's builds, and for the memory
	// the heavy line keeps for its next test run, as a start does (#1926).
	isBusy := !isCEOWaiting && (s.processorsBusy() != "" || hold != "")
	s.starts.Lock()
	// The gate daemon starts once, before any goblin comes back to need it:
	// started by each goblin's first gate command instead, two starts on
	// 2026-12-02 were cut off partway through their startup (#3206).
	if isGateWaiting && !s.isGateComingBack {
		s.isGateComingBack = true
		go s.bringGateDaemonBack(comeback)
		s.notify()
	}
	if s.starting != "" || len(s.changing) > 0 || s.isCEOComingBack {
		s.starts.Unlock()
		return true, nil
	}
	if isCEOWaiting {
		s.isCEOComingBack = true
		s.starts.Unlock()
		go s.bringCEOBack(comeback)
		s.notify()
		return true, nil
	}
	if isGateWaiting || w.MemoryAbove < 2 || isBusy {
		s.starts.Unlock()
		return true, nil
	}
	id := record.Goblins[next].ID
	s.markChanging(id, "resume")
	delete(s.changeErrors, id)
	s.starts.Unlock()
	go s.bringGoblinBack(comeback, id, memory)
	s.notify()
	return true, nil
}

// launchRoom says why the machine has no room for one more goblin on harness,
// as a spawn admits one, or nil when it has.
func (s *Service) launchRoom(memory Memory, harness string) error {
	if s.Options.Dispatch == nil || s.Options.Dispatch.Disk == nil {
		return errors.New("free disk cannot be read")
	}
	disk, err := s.Options.Dispatch.Disk()
	if err != nil {
		return fmt.Errorf("free disk cannot be read: %w", err)
	}
	room, err := s.room(time.Now().UTC())
	if err != nil {
		return fmt.Errorf("the room for a start cannot be read: %w", err)
	}
	return CheckLaunch(memory, room, harness, disk)
}

// comebackSince is where the comeback's sign-in before ends: when this
// sign-in began, or the latest end of a fleet with every process in it since,
// which this supervisor found (Comeback.FleetEnded) or one before it in this
// sign-in recorded as its comeback's start. The caller holds s.comeback.
func (s *Service) comebackSince() (time.Time, error) {
	since, err := s.signInBegan()
	if err != nil {
		return time.Time{}, err
	}
	if fleetEnded := s.Options.Comeback.FleetEnded; fleetEnded.After(since) {
		since = fleetEnded
	}
	if prior, err := state.ReadComeback(s.Store.Home.State); err == nil && prior.SignedIn.After(since) {
		since = prior.SignedIn
	}
	return since, nil
}

// planComeback returns the comeback for this sign-in, planned and recorded
// the first time a supervisor asks in it. A home with no record has none from
// the sign-in before, so its first comeback brings nothing back and only
// marks where this sign-in began. The caller holds s.comeback.
func (s *Service) planComeback(now time.Time) (state.Comeback, bool, error) {
	directory := s.Store.Home.State
	since, err := s.comebackSince()
	if err != nil {
		return state.Comeback{}, false, fmt.Errorf("nothing comes back after a restart: %w", err)
	}
	prior, err := state.ReadComeback(directory)
	switch {
	case err == nil && prior.SignedIn.Equal(since):
		isChanged := false
		for index := range prior.Goblins {
			entry := &prior.Goblins[index]
			if entry.State != state.ComebackWaiting {
				continue
			}
			if meta, err := state.ReadTaskMeta(directory, entry.ID); err == nil && meta.SpawnGen != entry.Generation && !NativeTerminalRuns(directory, entry.ID) {
				entry.Generation = meta.SpawnGen
				isChanged = true
			}
		}
		if isChanged {
			err = state.WriteComeback(directory, prior)
		}
		return prior, false, err
	case errors.Is(err, os.ErrNotExist):
		record := state.Comeback{SignedIn: since, SignInBegan: s.signedIn, Planned: now}
		return record, true, state.WriteComeback(directory, record)
	case err != nil:
		return state.Comeback{}, false, fmt.Errorf("nothing comes back after a restart: %w", err)
	}
	record := state.Comeback{SignedIn: since, SignInBegan: s.signedIn, Planned: now}
	// What ended every terminal ended the gate daemon too, or a restart
	// did, which no-mistakes' own start at sign-in does not always undo:
	// on 2026-12-02 its task exited 1 at sign-in. A daemon that runs
	// already comes back at once.
	if s.Options.Comeback.GateDaemon != nil {
		record.GateDaemon = &state.ComebackEntry{ID: state.ComebackGateDaemon, State: state.ComebackWaiting}
	}
	// What ran in the sign-in before this one says so in two places that do
	// not outlast each other: its host's record, which the host removes when
	// its terminal's program ends first, as a restart can end it, and the
	// registration of the CEO's program, which stays. The sign-in before
	// began when the prior record's sign-in did, not at an end of the fleet
	// that record was planned for, since a CEO that outlived that end ran in
	// that sign-in from before it. A record an earlier build wrote has no
	// SignInBegan, and its SignedIn is when its sign-in began.
	signInBeforeBegan := prior.SignInBegan
	if signInBeforeBegan.IsZero() {
		signInBeforeBegan = prior.SignedIn
	}
	isSignInBefore := func(at time.Time) bool { return !at.Before(signInBeforeBegan) && at.Before(since) }
	if primary, _, err := readPrimary(directory); err == nil && !CEORuns(directory) {
		terminal, recordErr := host.ReadRecord(directory, NativeCEOTerminal)
		isEnded := prior.CEO != nil && prior.CEO.State == state.ComebackWaiting || recordErr == nil && isSignInBefore(terminal.Started) || primary.Host != "" && isSignInBefore(primary.Process.Start)
		if isEnded {
			record.CEO = &state.ComebackEntry{ID: NativeCEOTerminal, State: state.ComebackWaiting}
		}
	}
	// Every goblin left meant to run whose terminal is gone comes back,
	// whatever its host's record says, except one whose record names a
	// terminal of this sign-in, which the restart did not end. On 2026-10-14
	// Ursula's host had removed its record at the restart, and a comeback
	// that planned only goblins with a record left her behind. They come
	// back in the Overlord's In progress order, the highest first, and an
	// order that cannot be read is said on the board and leaves them in name
	// order. A failed resume its goblin took is finished first, so that
	// goblin comes back too. A goblin whose latest report delivered, and that
	// took no prompt since, stays down, since it waits on the merge or, once
	// it closed its issue, on nothing.
	if err := finishTakenResumes(directory); err != nil {
		s.publish(err)
	}
	evaluations := s.Store.Snapshot().Tasks
	tasks, err := inProgressOrder(s.Store.Home)
	if err != nil {
		s.publish(err)
	}
	for _, meta := range tasks {
		if meta.Backend != "native" || meta.SpawnGen == "" {
			continue
		}
		if evaluation := evaluations[meta.ID]; evaluation.Generation == meta.SpawnGen && (evaluation.Phase == "done" || evaluation.Phase == "merged") || s.hasDelivered(meta) {
			continue
		}
		if lifecycle, err := state.ReadLifecycle(directory, meta.ID); err == nil && !lifecycle.LeavesRunning(directory, meta) {
			continue
		}
		if terminal, err := host.ReadRecord(directory, meta.ID); err == nil && !terminal.Started.Before(since) || NativeTerminalRuns(directory, meta.ID) {
			continue
		}
		entry := state.ComebackEntry{ID: meta.ID, Generation: meta.SpawnGen, State: state.ComebackWaiting}
		if err := state.CheckPreparedComeback(directory, meta); err != nil {
			entry.State, entry.Reason, entry.At = state.ComebackStopped, err.Error(), now
		}
		record.Goblins = append(record.Goblins, entry)
	}
	return record, true, state.WriteComeback(directory, record)
}

// bringGateDaemonBack starts the gate daemon and records how it went. One
// that did not start is recorded with the reason, which the CEO is told; the
// goblins come back all the same, and the first gate command that needs the
// daemon starts it.
func (s *Service) bringGateDaemonBack(comeback *Comeback) {
	directory := s.Store.Home.State
	startErr := comeback.GateDaemon(context.Background())
	s.comeback.Lock()
	record, err := state.ReadComeback(directory)
	if err == nil && record.GateDaemon != nil {
		entry := record.GateDaemon
		entry.State, entry.Reason, entry.At = state.ComebackBack, "", time.Now().UTC()
		if startErr != nil {
			entry.State, entry.Reason = state.ComebackStopped, startErr.Error()
			err = raiseFleetWake(directory, "check", state.ComebackGateDaemon, "The gate daemon did not start when Code Goblins came back: "+startErr.Error()+". The goblins come back all the same, and the first gate command that needs the daemon starts it.")
		}
		err = errors.Join(err, state.WriteComeback(directory, record))
	}
	s.comeback.Unlock()
	s.starts.Lock()
	s.isGateComingBack = false
	s.starts.Unlock()
	s.reportComeback(err)
	s.runAsked()
}

// bringCEOBack brings the CEO back and records how it went.
func (s *Service) bringCEOBack(comeback *Comeback) {
	err := comeback.CEO(context.Background())
	s.comeback.Lock()
	if record, readErr := state.ReadComeback(s.Store.Home.State); readErr == nil && record.CEO != nil {
		record.CEO.State, record.CEO.Reason, record.CEO.At = state.ComebackBack, "", time.Now().UTC()
		if err != nil {
			record.CEO.State, record.CEO.Reason = state.ComebackStopped, err.Error()
		}
		err = state.WriteComeback(s.Store.Home.State, record)
	} else {
		err = errors.Join(err, readErr)
	}
	s.comeback.Unlock()
	s.starts.Lock()
	s.isCEOComingBack = false
	s.starts.Unlock()
	s.reportComeback(err)
}

// bringGoblinBack brings one goblin back and records how it went. One that
// could not come back stays stopped, with the reason on its card, and wakes
// the CEO; the next goblin's turn comes at the next reading either way.
func (s *Service) bringGoblinBack(comeback *Comeback, id string, memory Memory) {
	directory := s.Store.Home.State
	meta, metaErr := state.ReadTaskMeta(directory, id)
	evaluation := s.Store.Snapshot().Tasks[id]
	lifecycle, lifecycleErr := state.ReadLifecycle(directory, id)
	result := GoblinComeback{Outcome: LeftAsItWas}
	switch {
	case metaErr != nil && !errors.Is(metaErr, os.ErrNotExist):
		result = GoblinComeback{Outcome: DidNotComeBack, Said: "its task record cannot be read: " + metaErr.Error()}
	case metaErr != nil || meta.Backend != "native" || meta.SpawnGen == "":
	case evaluation.Generation == meta.SpawnGen && (evaluation.Phase == "done" || evaluation.Phase == "merged"), s.hasDelivered(meta):
	case lifecycleErr == nil && !lifecycle.LeavesRunning(directory, meta):
	case NativeTerminalRuns(directory, id):
		result.Outcome = AlreadyRuns
	default:
		// The relaunch takes the home's spawn lock itself, around its
		// terminal's launch only, and admits the goblin again under it.
		if err := s.launchRoom(memory, meta.Harness); err != nil {
			result = GoblinComeback{Outcome: WaitsForRoom, Said: err.Error()}
		} else if err := state.CheckPreparedComeback(directory, meta); err != nil {
			result = GoblinComeback{Outcome: DidNotComeBack, Said: err.Error()}
		} else {
			result = comeback.Goblin(context.Background(), id)
		}
	}
	s.comeback.Lock()
	record, err := state.ReadComeback(directory)
	if index := slices.IndexFunc(record.Goblins, func(entry state.ComebackEntry) bool { return entry.ID == id }); err == nil && index >= 0 {
		entry := &record.Goblins[index]
		entry.Reason, entry.At = result.Said, time.Now().UTC()
		switch result.Outcome {
		case CameBack, AlreadyRuns:
			entry.State = state.ComebackBack
		case LeftAsItWas:
			record.Goblins = slices.Delete(record.Goblins, index, index+1)
		case WaitsForRoom:
			entry.Reason = "Waits for room: " + result.Said
		default:
			entry.State = state.ComebackStopped
			// A switch that failed after it published a new session leaves
			// the card on that one, which is where the reason shows.
			meta, metaErr := state.ReadTaskMeta(directory, id)
			if metaErr == nil {
				entry.Generation = meta.SpawnGen
			}
			detail := fmt.Sprintf("%s did not come back after the restart: %s. It stays stopped, with this reason on its card", id, result.Said)
			if metaErr == nil && meta.Harness != "" {
				detail += fmt.Sprintf("; once the cause is fixed, goblins switch %s --harness %s brings it back in place", id, meta.Harness)
			}
			err = raiseFleetWake(directory, "check", id, detail)
		}
		err = errors.Join(err, state.WriteComeback(directory, record))
	}
	s.comeback.Unlock()
	s.starts.Lock()
	delete(s.changing, id)
	s.starts.Unlock()
	s.reportComeback(err)
	s.runAsked()
}

// reportComeback keeps what a comeback step met for the next recovery cycle,
// which shows it on the board, and tells the board the comeback moved.
func (s *Service) reportComeback(err error) {
	if err != nil {
		s.mu.Lock()
		s.fleetErr = errors.Join(s.fleetErr, err)
		s.mu.Unlock()
	}
	s.notify()
}

// comebackView is the comeback the board shows: the gate daemon, the CEO and
// the goblins this sign-in's comeback brings back, or nil when it brings
// none.
func (s *Service) comebackView() *state.Comeback {
	if s.Options.Comeback == nil || s.Options.Example {
		return nil
	}
	record, err := state.ReadComeback(s.Store.Home.State)
	if err != nil || record.GateDaemon == nil && record.CEO == nil && len(record.Goblins) == 0 {
		return nil
	}
	return &record
}

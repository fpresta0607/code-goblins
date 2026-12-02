package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/nativehook"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// The sign-in a restart ended began at lastSignIn; this one at thisSignIn.
var (
	lastSignIn = time.Date(2026, 10, 6, 8, 0, 0, 0, time.UTC)
	thisSignIn = time.Date(2026, 10, 6, 22, 0, 0, 0, time.UTC)
)

// comebackRecorder stands in for bringing the CEO and goblins back: it
// records the order they come back in and answers each goblin with its
// outcome, CameBack unless told otherwise.
type comebackRecorder struct {
	mu       sync.Mutex
	order    []string
	outcomes map[string]GoblinComeback
	ceoErr   error
}

func (r *comebackRecorder) ceo(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.order = append(r.order, NativeCEOTerminal)
	return r.ceoErr
}

func (r *comebackRecorder) goblin(_ context.Context, id string) GoblinComeback {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.order = append(r.order, id)
	if outcome, ok := r.outcomes[id]; ok {
		return outcome
	}
	return GoblinComeback{Outcome: CameBack, Said: "back on its conversation"}
}

func (r *comebackRecorder) came() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.order)
}

// readingsMeter reads each of readings in turn, [available, commit] in GB,
// and the last one again once they run out.
type readingsMeter struct {
	mu       sync.Mutex
	readings [][2]float64
}

func (m *readingsMeter) read() (Memory, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.readings[0]
	if len(m.readings) > 1 {
		m.readings = m.readings[1:]
	}
	return Memory{Available: uint64(next[0] * gigabyte), CommitAvailable: uint64(next[1] * gigabyte), Total: 32 * gigabyte, CommitLimit: 48 * gigabyte}, nil
}

// comebackBoard is a board whose last sign-in a restart ended, with a record
// of the comeback planned in it, so this sign-in's supervisor plans one.
func comebackBoard(t *testing.T, recorder *comebackRecorder, readings ...[2]float64) (*Service, home.Home, *spawnRecorder) {
	t.Helper()
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	service := handler.Service
	meter := &readingsMeter{readings: readings}
	service.Options.Dispatch.Memory = meter.read
	service.Options.Comeback = &Comeback{
		SignedIn: func() (time.Time, error) { return thisSignIn, nil },
		CEO:      recorder.ceo,
		Goblin:   recorder.goblin,
	}
	if err := state.WriteComeback(h.State, state.Comeback{SignedIn: lastSignIn, Planned: lastSignIn.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	return service, h, spawner
}

// terminalStarted records a native terminal for id whose host started at
// started and no longer answers.
func terminalStarted(t *testing.T, h home.Home, id string, started time.Time) {
	t.Helper()
	data, err := json.Marshal(host.Record{ID: id, Pipe: `\\.\pipe\code-goblins-test-ended-` + id, Token: "ended", HostPID: 999999, Started: started})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.State, "hosts", id+".json"), string(data))
}

// workingGoblin is a native goblin whose terminal started at started.
func workingGoblin(t *testing.T, h home.Home, id string, started time.Time) state.TaskMeta {
	t.Helper()
	meta := state.TaskMeta{ID: id, SpawnGen: "generation-" + id, Backend: "native", Harness: "claude", Project: h.Root, Worktree: filepath.Join(h.Root, ".worktrees", "gb-"+id), TaskTmp: filepath.Join(h.State, "tasktmp", id)}
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	terminalStarted(t, h, id, started)
	return meta
}

// promptedAfterItsReports records in the store that meta's session took a
// prompt a minute after the reports its status log holds, as a goblin the
// CEO steers back to work with goblins send takes one.
func promptedAfterItsReports(t *testing.T, store *Store, meta state.TaskMeta) {
	t.Helper()
	key := meta.Harness + "/" + meta.ID
	store.mu.Lock()
	store.db.Sessions[key] = Session{ID: key, NativeID: meta.ID, Harness: meta.Harness, Role: "goblin", TaskID: meta.ID, Generation: meta.SpawnGen, Phase: "settled", PromptAt: time.Now().UTC().Add(time.Minute)}
	store.db.TaskSessions[meta.ID] = key
	err := store.save()
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}

// awaitComeback waits until no comeback step is under way.
func awaitComeback(t *testing.T, service *Service) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		service.starts.Lock()
		isBusy := service.isCEOComingBack || len(service.changing) > 0
		service.starts.Unlock()
		if !isBusy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the comeback step did not finish")
}

// reading takes one memory reading at minute of this sign-in and waits for
// the comeback step it started.
func reading(t *testing.T, service *Service, minute int) {
	t.Helper()
	if err := service.checkFleet(t.Context(), thisSignIn.Add(time.Duration(minute)*time.Minute)); err != nil {
		t.Fatal(err)
	}
	awaitComeback(t, service)
}

func TestTheComebackRecordsTheSignInBeforeLowOrFailedMemoryReadings(t *testing.T) {
	for _, hasPriorPlan := range []bool{false, true} {
		for _, isReadingFailed := range []bool{false, true} {
			t.Run(fmt.Sprintf("prior plan %v, failed reading %v", hasPriorPlan, isReadingFailed), func(t *testing.T) {
				recorder := &comebackRecorder{}
				service, h, spawner := comebackBoard(t, recorder, [2]float64{4, 8}, [2]float64{8, 8}, [2]float64{8, 8})
				closedCEO(t, h.State)
				terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
				meta := workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
				if !hasPriorPlan {
					if err := os.Remove(state.ComebackPath(h.State)); err != nil {
						t.Fatal(err)
					}
				}
				readMemory := service.Options.Dispatch.Memory
				service.Options.Dispatch.Memory = func() (Memory, error) {
					record, err := state.ReadComeback(h.State)
					if err != nil || !record.SignedIn.Equal(thisSignIn) {
						t.Fatalf("before reading memory, comeback %+v, error %v", record, err)
					}
					if isReadingFailed {
						return Memory{}, errors.New("memory cannot be read")
					}
					return Memory{Available: 4*gigabyte - 1, CommitAvailable: 8 * gigabyte}, nil
				}

				reading(t, service, 0)

				record, err := state.ReadComeback(h.State)
				if err != nil || !record.SignedIn.Equal(thisSignIn) || !record.Planned.Equal(thisSignIn) {
					t.Fatalf("comeback %+v, error %v, want this sign-in recorded", record, err)
				}
				if hasPriorPlan {
					if record.CEO == nil || record.CEO.State != state.ComebackWaiting || len(record.Goblins) != 1 || !record.Waiting(meta.ID, meta.SpawnGen) {
						t.Fatalf("comeback %+v, want the CEO and alpha waiting", record)
					}
				} else if record.CEO != nil || len(record.Goblins) != 0 {
					t.Fatalf("first-run comeback %+v, want no returning terminals", record)
				}
				if len(recorder.came()) != 0 || len(spawner.recorded()) != 0 {
					t.Fatalf("without memory admission, resumed %v, dispatched %v", recorder.came(), spawner.recorded())
				}

				service.Options.Dispatch.Memory = readMemory
				reading(t, service, 1)
				afterFloor := recorder.came()
				reading(t, service, 2)
				afterFirstMark := recorder.came()
				reading(t, service, 3)
				if hasPriorPlan {
					if !slices.Equal(afterFloor, []string{NativeCEOTerminal}) || !slices.Equal(afterFirstMark, afterFloor) || !slices.Equal(recorder.came(), []string{NativeCEOTerminal, meta.ID}) {
						t.Fatalf("resumed at floor %v, first mark %v, second mark %v", afterFloor, afterFirstMark, recorder.came())
					}
				} else if len(recorder.came()) != 0 {
					t.Fatalf("first-run comeback resumed %v", recorder.came())
				}
			})
		}
	}
}

func TestAComebackPlanningErrorIsReportedWhenMemoryCannotBeRead(t *testing.T) {
	recorder := &comebackRecorder{}
	service, _, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	planningErr := errors.New("sign-in cannot be read")
	service.Options.Comeback.SignedIn = func() (time.Time, error) { return time.Time{}, planningErr }
	isMemoryRead := false
	service.Options.Dispatch.Memory = func() (Memory, error) {
		isMemoryRead = true
		return Memory{}, errors.New("memory cannot be read")
	}
	wakes := fleetWakes{MemoryAbove: 3}

	err := service.checkMemory(t.Context(), &wakes, thisSignIn)

	if !errors.Is(err, planningErr) || !isMemoryRead || wakes.MemoryAbove != 0 || len(recorder.came()) != 0 {
		t.Fatalf("error %v, memory read %v, readings %+v, resumed %v", err, isMemoryRead, wakes, recorder.came())
	}
}

func TestAComebackPlanningErrorDoesNotStopTheMemoryGuard(t *testing.T) {
	spawner := &spawnRecorder{}
	service, _, _, newer, now := floorBoard(t, true, spawner, [2]float64{3, 8}, [2]float64{3, 8})
	planningErr := errors.New("sign-in cannot be read")
	service.Options.Comeback = &Comeback{SignedIn: func() (time.Time, error) { return time.Time{}, planningErr }}
	wakes := fleetWakes{}

	if err := service.checkMemory(t.Context(), &wakes, now); !errors.Is(err, planningErr) {
		t.Fatalf("fleet reading error %v, want the planning error", err)
	}
	readGuard(t, service, now)

	calls := awaitDispatch(t, service, spawner, 1)
	if len(calls) != 1 || calls[0][0] != "pause" || calls[0][1] != newer.ID {
		t.Fatalf("dispatches %v, want the lowest goblin paused despite the planning error", calls)
	}
}

func TestAComebackPlanningErrorStillSchedulesWaitingWork(t *testing.T) {
	recorder := &comebackRecorder{}
	service, h, spawner := comebackBoard(t, recorder, [2]float64{16, 16})
	planningErr := errors.New("sign-in cannot be read")
	service.Options.Comeback.SignedIn = func() (time.Time, error) { return time.Time{}, planningErr }
	queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)
	wakes := fleetWakes{}

	err := service.checkMemory(t.Context(), &wakes, thisSignIn)

	if !errors.Is(err, planningErr) || wakes.MemoryAbove != 1 || len(recorder.came()) != 0 {
		t.Fatalf("error %v, readings %d, resumed %v", err, wakes.MemoryAbove, recorder.came())
	}
	calls := awaitDispatch(t, service, spawner, 1)
	if len(calls) != 1 || calls[0][0] != "spawn" || calls[0][1] != "next-task" {
		t.Fatalf("dispatches %v, want the queued task started despite the planning error", calls)
	}
}

// After a restart the CEO comes back first, then each goblin that was
// working, one at a time, a reading apart once memory has read at the
// next-start mark twice, one whose terminal ran in an older sign-in among
// them; a goblin that finished, was paused or stopped, or started in this
// sign-in stays as it is.
func TestARestartBringsTheCEOBackFirstThenEachWorkingGoblinOneAtATime(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, spawner := comebackBoard(t, recorder, [2]float64{8, 8})
	closedCEO(t, h.State)
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
	for _, id := range []string{"alpha", "bravo", "charlie"} {
		workingGoblin(t, h, id, lastSignIn.Add(time.Hour))
	}
	finished := workingGoblin(t, h, "finished", lastSignIn.Add(time.Hour))
	service.Store.mu.Lock()
	service.Store.db.Tasks[finished.ID] = Evaluation{Phase: "done", Generation: finished.SpawnGen, At: lastSignIn.Add(2 * time.Hour)}
	err := service.Store.save()
	service.Store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	pausedGoblin(t, h, "paused", "memory", "", lastSignIn.Add(time.Hour))
	terminalStarted(t, h, "paused", lastSignIn.Add(time.Hour))
	stopped := workingGoblin(t, h, "stopped", lastSignIn.Add(time.Hour))
	if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: stopped.ID, Generation: stopped.SpawnGen, Operation: "stop-1", Action: "stop", Phase: "stopped", Started: lastSignIn, Updated: lastSignIn}); err != nil {
		t.Fatal(err)
	}
	workingGoblin(t, h, "older", lastSignIn.Add(-time.Hour))
	workingGoblin(t, h, "this-sign-in", thisSignIn.Add(time.Minute))

	// Act
	reading(t, service, 0)
	afterFirst := recorder.came()
	for minute := 1; minute <= 5; minute++ {
		reading(t, service, minute)
	}

	// Assert
	if !slices.Equal(afterFirst, []string{NativeCEOTerminal}) {
		t.Errorf("the first reading brought back %v, want the CEO alone", afterFirst)
	}
	if came := recorder.came(); !slices.Equal(came, []string{NativeCEOTerminal, "alpha", "bravo", "charlie", "older"}) {
		t.Errorf("came back in order %v, want the CEO, then alpha, bravo, charlie and older", came)
	}
	record, err := state.ReadComeback(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if !record.SignedIn.Equal(thisSignIn) || record.CEO == nil || record.CEO.State != state.ComebackBack || len(record.Goblins) != 4 {
		t.Fatalf("the comeback record is %+v", record)
	}
	for _, entry := range record.Goblins {
		if entry.State != state.ComebackBack {
			t.Errorf("%s is %s, want back", entry.ID, entry.State)
		}
	}
	// The paused goblin's own pause resumes it only once nothing waits to
	// come back.
	if calls := spawner.recorded(); len(calls) != 1 || calls[0][0] != "resume" || calls[0][1] != "paused" {
		t.Errorf("dispatches %v, want the paused goblin resumed after the comeback", calls)
	}
}

// The goblins a restart ended come back one at a time in the Overlord's In
// progress order, the highest first, and those he has not placed after them.
func TestARestartBringsTheGoblinsBackInHisInProgressOrder(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	for _, id := range []string{"alpha", "bravo", "charlie"} {
		workingGoblin(t, h, id, lastSignIn.Add(time.Hour))
	}
	if err := fleet.WriteAttention(h, []string{"charlie", "alpha"}); err != nil {
		t.Fatal(err)
	}

	// Act
	for minute := 0; minute <= 5; minute++ {
		reading(t, service, minute)
	}

	// Assert
	if came := recorder.came(); !slices.Equal(came, []string{"charlie", "alpha", "bravo"}) {
		t.Fatalf("came back in order %v, want charlie, alpha, then bravo", came)
	}
}

// Every goblin a restart left meant to run comes back, whatever its host
// record says. On 2026-10-14 Ursula's host removed its record because her
// harness ended before her host did at the restart, and the comeback, which
// planned only goblins whose host record named the sign-in before, left her
// behind. A resume the restart cut short, before or after it published its
// generation, leaves its goblin meant to run too.
// A goblin paused or stopped, whose pause or stop was cut short, whose failed
// pause took hold once its terminal ended, or whose resume failed and waits
// for a Resume, stays as it was left, and so does a terminal of this
// sign-in, which the restart did not end.
func TestARestartBringsBackEveryGoblinLeftMeantToRunWhateverItsHostRecordSays(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	lifecycle := func(meta state.TaskMeta, operation, action, phase string) {
		t.Helper()
		if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, Operation: operation, Action: action, Phase: phase, Started: lastSignIn, Updated: lastSignIn}); err != nil {
			t.Fatal(err)
		}
	}
	withoutRecord := func(meta state.TaskMeta) {
		t.Helper()
		if err := os.Remove(filepath.Join(h.State, "hosts", meta.ID+".json")); err != nil {
			t.Fatal(err)
		}
	}
	interrupted := func(id, phase string) {
		t.Helper()
		meta := workingGoblin(t, h, id, lastSignIn.Add(time.Hour))
		meta.ResumeOperation = "resume-" + id
		if err := state.WriteTaskMeta(h.State, meta); err != nil {
			t.Fatal(err)
		}
		lifecycle(meta, meta.ResumeOperation, "resume", phase)
		withoutRecord(meta)
	}
	workingGoblin(t, h, "has-record", lastSignIn.Add(time.Hour))
	withoutRecord(workingGoblin(t, h, "no-record", lastSignIn.Add(time.Hour)))
	unreadable := workingGoblin(t, h, "unreadable-record", lastSignIn.Add(time.Hour))
	writeFile(t, filepath.Join(h.State, "hosts", unreadable.ID+".json"), "{")
	workingGoblin(t, h, "older-record", lastSignIn.Add(-time.Hour))
	interrupted("resume-cut-short", "resuming")
	interrupted("resume-failed", "failed")
	unpublished := workingGoblin(t, h, "resume-cut-before-publishing", lastSignIn.Add(time.Hour))
	lifecycle(unpublished, "resume-unpublished", "resume", "resuming")
	withoutRecord(unpublished)
	for _, left := range [][3]string{{"pause-failed", "pause", "failed"}, {"paused", "pause", "paused"}, {"pause-cut-short", "pause", "pausing"}, {"stopped", "stop", "stopped"}, {"stop-cut-short", "stop", "stopping"}, {"stop-failed", "stop", "failed"}} {
		meta := workingGoblin(t, h, left[0], lastSignIn.Add(time.Hour))
		lifecycle(meta, "operation-"+left[0], left[1], left[2])
		withoutRecord(meta)
	}
	workingGoblin(t, h, "this-sign-in", thisSignIn.Add(time.Minute))

	// Act
	for minute := range 12 {
		// Other checks name the unreadable record as a problem at every
		// reading, which is theirs to report and no reason to leave its
		// goblin behind.
		err := service.checkFleet(t.Context(), thisSignIn.Add(time.Duration(minute)*time.Minute))
		if err != nil && !strings.Contains(err.Error(), "record unreadable-record is unreadable") {
			t.Fatal(err)
		}
		awaitComeback(t, service)
	}

	// Assert
	want := []string{"has-record", "no-record", "older-record", "resume-cut-before-publishing", "resume-cut-short", "unreadable-record"}
	if came := slices.Sorted(slices.Values(recorder.came())); !slices.Equal(came, want) {
		t.Errorf("came back %v, want %v", came, want)
	}
	record, err := state.ReadComeback(h.State)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range record.Goblins {
		if entry.State != state.ComebackBack {
			t.Errorf("%s is %s, want back", entry.ID, entry.State)
		}
	}
}

// A goblin whose latest report delivered a pull request waits on its merge,
// not on a session: on 2026-10-27 a restart brought three such goblins back,
// and each spent a fresh session only to report the same pull request done
// again. The evaluation of a task in manual mode never reads done, so the
// report is what says it delivered. One the CEO steered back to work after
// its report took a prompt since, so it comes back to finish that work.
func TestARestartLeavesAGoblinThatDeliveredItsPullRequestDown(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	delivered := workingGoblin(t, h, "delivered", lastSignIn.Add(time.Hour))
	if err := state.AppendStatus(h.State, delivered.ID, "done: PR https://github.com/acme/api/pull/7"); err != nil {
		t.Fatal(err)
	}
	closed := workingGoblin(t, h, "closed", lastSignIn.Add(time.Hour))
	if err := state.AppendStatus(h.State, closed.ID, "done: closed https://github.com/acme/api/issues/7 (decision 7: Close it, no PR)"); err != nil {
		t.Fatal(err)
	}
	steered := workingGoblin(t, h, "steered", lastSignIn.Add(time.Hour))
	if err := state.AppendStatus(h.State, steered.ID, "done: PR https://github.com/acme/api/pull/8"); err != nil {
		t.Fatal(err)
	}
	promptedAfterItsReports(t, service.Store, steered)
	working := workingGoblin(t, h, "working", lastSignIn.Add(time.Hour))
	if err := state.AppendStatus(h.State, working.ID, "working: the invoice export"); err != nil {
		t.Fatal(err)
	}

	// Act
	for minute := range 8 {
		if err := service.checkFleet(t.Context(), thisSignIn.Add(time.Duration(minute)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		awaitComeback(t, service)
	}

	// Assert
	if came := slices.Sorted(slices.Values(recorder.came())); !slices.Equal(came, []string{"steered", "working"}) {
		t.Errorf("came back %v, want steered and working", came)
	}
	record, err := state.ReadComeback(h.State)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range record.Goblins {
		if entry.ID == delivered.ID || entry.ID == closed.ID {
			t.Errorf("the comeback planned %s, which delivered: %+v", entry.ID, entry)
		}
	}
}

// A goblin the CEO steered back to work just before a restart can have its
// prompt's hook event still waiting in the native inbox when the supervisor
// plans its comeback: the plan comes at its first memory reading, before a
// cycle takes the inbox in, and a cycle takes in at most 256 events. That
// prompt counts as one the store holds does, so the goblin comes back to
// finish its work. One that took no prompt since stays down.
func TestARestartBringsBackAGoblinWhosePromptStillWaitsInTheInbox(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	for id, report := range map[string]string{"delivered": "done: PR https://github.com/acme/api/pull/7", "steered-in-inbox": "done: PR https://github.com/acme/api/pull/9"} {
		meta := workingGoblin(t, h, id, lastSignIn.Add(time.Hour))
		if err := state.AppendStatus(h.State, meta.ID, report); err != nil {
			t.Fatal(err)
		}
	}
	payload, err := json.Marshal(map[string]string{"hook_event_name": "UserPromptSubmit", "session_id": "inbox-conversation", "cwd": h.Root})
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := nativehook.Normalize(bytes.NewReader(payload), nativehook.Context{Harness: "claude", Role: "goblin", TaskID: "steered-in-inbox", Generation: "generation-steered-in-inbox", Now: time.Now().UTC().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if err := nativehook.Spool(h.State, prompt); err != nil {
		t.Fatal(err)
	}

	// Act
	for minute := range 8 {
		reading(t, service, minute)
	}

	// Assert
	if _, err := os.Stat(filepath.Join(nativehook.SpoolDir(h.State), prompt.ID+".event.json")); err != nil {
		t.Fatalf("the prompt's event left the inbox before the comeback finished: %v", err)
	}
	if came := recorder.came(); !slices.Equal(came, []string{"steered-in-inbox"}) {
		t.Errorf("came back %v, want steered-in-inbox alone", came)
	}
}

// A goblin whose latest report delivered but whose record cannot be read
// may have taken a prompt since, so a restart brings it back rather than
// leave it down, and the board says why.
func TestARestartBringsBackADeliveredGoblinWhoseRecordCannotBeRead(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	meta := workingGoblin(t, h, "unreadable-record", lastSignIn.Add(time.Hour))
	if err := state.AppendStatus(h.State, meta.ID, "done: PR https://github.com/acme/api/pull/7"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.State, ".supervisor.json"), "not a record")

	// Act
	for minute := range 8 {
		reading(t, service, minute)
	}

	// Assert
	if came := recorder.came(); !slices.Equal(came, []string{"unreadable-record"}) {
		t.Errorf("came back %v, want unreadable-record", came)
	}
	service.mu.Lock()
	reported := service.lastError
	service.mu.Unlock()
	if !strings.Contains(reported, "unreadable-record took a prompt") {
		t.Errorf("board error %q, want the unreadable record said", reported)
	}
}

// A goblin that reported from the session its failed resume started took
// that resume, so it is meant to run: a restart before any reading finished
// the resume still plans it to come back at the first sign-in.
func TestARestartPlansTheGoblinOfAFailedResumeItTook(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	started := lastSignIn.Add(time.Hour)
	meta := workingGoblin(t, h, "resumed", started)
	meta.ResumeOperation = "resume-resumed"
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	failed := started.Add(3 * time.Minute)
	if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, Operation: meta.ResumeOperation, Action: "resume", Phase: "failed", Started: started, Updated: failed}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, state.StatusPath(h.State, meta.ID), failed.Format(time.RFC3339)+" lifecycle-failed: Pause condition cleared\n"+failed.Add(2*time.Minute).Format(time.RFC3339)+" working: Back after restart\n")

	// Act
	reading(t, service, 0)

	// Assert
	record, err := state.ReadComeback(h.State)
	if err != nil || len(record.Goblins) != 1 || !record.Waiting(meta.ID, meta.SpawnGen) {
		t.Fatalf("comeback %+v, %v; want %s planned to come back", record, err, meta.ID)
	}
}

// The CEO a restart ended comes back whatever its host record says: its
// registration names the program it ran in the sign-in before. One that
// registered in an older sign-in, or in this one, was not ended by the
// restart.
func TestARestartBringsTheCEOBackWhoseHostRecordIsGone(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		registered time.Time
		shouldCome bool
	}{
		{name: "registered in the sign-in before", registered: lastSignIn.Add(time.Minute), shouldCome: true},
		{name: "registered in an older sign-in", registered: lastSignIn.Add(-time.Minute)},
		{name: "registered in this sign-in", registered: thisSignIn.Add(time.Minute)},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			recorder := &comebackRecorder{}
			service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
			hostname, err := os.Hostname()
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(primaryRegistration{Host: NativeCEOTerminal, Agent: "claude", Process: lock.Info{PID: 999999, OwnerPID: 999999, Start: testCase.registered, Hostname: hostname}})
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(h.State, "primary.json"), string(data))

			// Act
			reading(t, service, 0)

			// Assert
			want := []string(nil)
			if testCase.shouldCome {
				want = []string{NativeCEOTerminal}
			}
			if came := recorder.came(); !slices.Equal(came, want) {
				t.Errorf("came back %v, want %v", came, want)
			}
		})
	}
}

// Memory gates the comeback as it gates a start: the CEO comes back at the
// first reading at or above the 4 GB floor, and a goblin only after memory
// and commit both read at the 5 GB next-start mark twice in a row.
func TestTheComebackWaitsForMemoryAndCommitAtTheMarks(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder,
		[2]float64{3.5, 8}, // under the floor: nothing
		[2]float64{4.5, 8}, // over the floor: the CEO
		[2]float64{8, 8},   // first reading at the mark
		[2]float64{8, 4.5}, // commit under the mark: the count starts again
		[2]float64{8, 8},   // first again
		[2]float64{8, 8},   // second: alpha
	)
	closedCEO(t, h.State)
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
	var came [][]string

	// Act
	for minute := range 6 {
		reading(t, service, minute)
		came = append(came, recorder.came())
	}

	// Assert
	want := [][]string{{}, {"ceo"}, {"ceo"}, {"ceo"}, {"ceo"}, {"ceo", "alpha"}}
	for index := range want {
		if !slices.Equal(came[index], want[index]) && !(len(came[index]) == 0 && len(want[index]) == 0) {
			t.Errorf("after reading %d came back %v, want %v", index+1, came[index], want[index])
		}
	}
}

// A goblin comes back by itself as one starts: only while memory and commit,
// less the about 1 GB its session takes, still meet the floor the machine's
// heavy line keeps for its next test run, so a restart does not bring a
// goblin back into the room a resumed gate run waits for (#1926). Behind a
// run waiting for 6 GB on a line of two slots that floor is 8 GB, so 6 GB
// free holds alpha while the CEO comes back, and 9.5 GB brings it back.
func TestTheComebackHoldsGoblinsButNotTheCEOWhileTheHeavyLineWaits(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{6, 6}, [2]float64{6, 6}, [2]float64{6, 6}, [2]float64{9.5, 9.5})
	service.Options.Dispatch.HeavyLine = MachineHeavyLine
	heavyLine(t, 2, 6*gigabyte)
	closedCEO(t, h.State)
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
	var came [][]string

	// Act
	for minute := range 4 {
		reading(t, service, minute)
		came = append(came, recorder.came())
	}

	// Assert
	want := [][]string{{"ceo"}, {"ceo"}, {"ceo"}, {"ceo", "alpha"}}
	for index := range want {
		if !slices.Equal(came[index], want[index]) {
			t.Errorf("after reading %d came back %v, want %v", index+1, came[index], want[index])
		}
	}
}

// A heavy line that cannot be read for a stall is reported once it stays
// unread, and holds back no goblin a restart ended from coming back, as a
// line that cannot be read for a hold holds back none.
func TestALineStallThatCannotBeReadLetsTheComebackGoOn(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	service.Options.Dispatch.LineStall = func(Memory) (string, error) { return "", errors.New("custody record incomplete") }
	closedCEO(t, h.State)
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
	for _, id := range []string{"alpha", "bravo", "charlie"} {
		workingGoblin(t, h, id, lastSignIn.Add(time.Hour))
	}
	var reported error

	// Act
	for minute := range 6 {
		if err := service.checkFleet(t.Context(), thisSignIn.Add(time.Duration(minute)*time.Minute)); err != nil {
			reported = err
		}
		awaitComeback(t, service)
	}

	// Assert
	if came := recorder.came(); !slices.Equal(came, []string{NativeCEOTerminal, "alpha", "bravo", "charlie"}) {
		t.Errorf("came back %v, want the CEO, then alpha, bravo and charlie", came)
	}
	if reported == nil || !strings.Contains(reported.Error(), "cannot be read for a stall") || !strings.Contains(reported.Error(), "custody record incomplete") {
		t.Errorf("reported %v, want the stall read's failure", reported)
	}
}

// A goblin that cannot come back stays stopped with the reason on its card
// and wakes the CEO, and the goblins after it still come back.
func TestAGoblinThatCannotComeBackStaysStoppedWithItsReasonAndBlocksNoOther(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{outcomes: map[string]GoblinComeback{
		"alpha": {Outcome: DidNotComeBack, Said: "Codex is not signed in"},
	}}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	alpha := workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
	workingGoblin(t, h, "bravo", lastSignIn.Add(time.Hour))

	// Act
	for minute := range 3 {
		reading(t, service, minute)
	}

	// Assert
	if came := recorder.came(); !slices.Equal(came, []string{"alpha", "bravo"}) {
		t.Fatalf("came back %v, want alpha tried and bravo back", came)
	}
	snapshot, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	cards := map[string]Task{}
	for _, task := range snapshot.Tasks {
		cards[task.ID] = task
	}
	card := cards["alpha"]
	if card.Comeback == nil || card.Comeback.State != state.ComebackStopped {
		t.Fatalf("alpha's card shows comeback %+v, want stopped", card.Comeback)
	}
	if card.ActionError != "Did not come back after the restart: Codex is not signed in. The CEO was told." {
		t.Errorf("alpha's card says %q", card.ActionError)
	}
	if cards["bravo"].Comeback != nil || cards["bravo"].ActionError != "" {
		t.Errorf("bravo, which came back, still shows %+v %q", cards["bravo"].Comeback, cards["bravo"].ActionError)
	}
	if snapshot.Comeback == nil || len(snapshot.Comeback.Goblins) != 2 {
		t.Fatalf("the board's comeback is %+v", snapshot.Comeback)
	}
	records, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	woke := slices.IndexFunc(records, func(record wake.Record) bool {
		return record.Kind == "check" && record.Key == alpha.ID && strings.Contains(record.Detail, "Codex is not signed in") && strings.Contains(record.Detail, "goblins switch alpha --harness claude")
	})
	if woke < 0 {
		t.Errorf("no wake told the CEO alpha did not come back: %+v", records)
	}
}

// The CEO that cannot come back on its own conversation stays closed with
// the reason, and the goblins still come back.
func TestACEOThatCannotComeBackLeavesTheGoblinsComingBack(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{ceoErr: errors.New("its conversation s-1 could not be resumed; Reopen on its bar tries its conversation again and starts it on a new one where that cannot be resumed")}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	closedCEO(t, h.State)
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))

	// Act
	for minute := range 2 {
		reading(t, service, minute)
	}

	// Assert
	if came := recorder.came(); !slices.Equal(came, []string{NativeCEOTerminal, "alpha"}) {
		t.Fatalf("came back %v", came)
	}
	record, err := state.ReadComeback(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if record.CEO == nil || record.CEO.State != state.ComebackStopped || !strings.Contains(record.CEO.Reason, "s-1 could not be resumed") {
		t.Errorf("the CEO's comeback is %+v", record.CEO)
	}
}

// awaitGateDaemon waits until the comeback's start of the gate daemon ended.
func awaitGateDaemon(t *testing.T, service *Service) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		service.starts.Lock()
		isStarting := service.isGateComingBack
		service.starts.Unlock()
		if !isStarting {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the gate daemon's start did not end")
}

// After a restart the gate daemon starts once, at the comeback's first
// reading beside the CEO, and no goblin comes back while it starts. Left to
// each goblin's first gate command, on 2026-12-02 two starts were ended
// partway through their startup and a third was needed (#3206). The board
// shows the start while it runs.
func TestARestartStartsTheGateDaemonOnceBeforeAnyGoblinComesBack(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	answered := make(chan struct{})
	var starts atomic.Int32
	service.Options.Comeback.GateDaemon = func(context.Context) error {
		starts.Add(1)
		<-answered
		return nil
	}
	closedCEO(t, h.State)
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
	workingGoblin(t, h, "bravo", lastSignIn.Add(time.Hour))

	// Act
	for minute := range 4 {
		reading(t, service, minute)
	}
	whileStarting := recorder.came()
	view := service.comebackView()
	close(answered)
	awaitGateDaemon(t, service)
	for minute := 4; minute < 8; minute++ {
		reading(t, service, minute)
	}

	// Assert
	if !slices.Equal(whileStarting, []string{NativeCEOTerminal}) {
		t.Errorf("while the gate daemon started, %v came back, want the CEO alone", whileStarting)
	}
	if view == nil || view.GateDaemon == nil || view.GateDaemon.State != state.ComebackWaiting {
		t.Errorf("while the gate daemon started the board showed %+v, want it waiting", view)
	}
	if came := recorder.came(); !slices.Equal(came, []string{NativeCEOTerminal, "alpha", "bravo"}) {
		t.Errorf("came back %v, want the CEO, then alpha and bravo once the gate daemon answered", came)
	}
	if count := starts.Load(); count != 1 {
		t.Errorf("the gate daemon was started %d times, want once", count)
	}
	record, err := state.ReadComeback(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if record.GateDaemon == nil || record.GateDaemon.State != state.ComebackBack || record.GateDaemon.At.IsZero() {
		t.Errorf("the gate daemon's comeback is %+v, want it back", record.GateDaemon)
	}
}

// A gate daemon that does not start holds no goblin back: the record keeps
// why, and the CEO is told, since the first gate command that needs the
// daemon starts it again.
func TestAGateDaemonThatDoesNotStartIsReportedAndTheGoblinsStillComeBack(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	service.Options.Comeback.GateDaemon = func(context.Context) error {
		return errors.New("the gate daemon ended before it answered")
	}
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))

	// Act
	reading(t, service, 0)
	awaitGateDaemon(t, service)
	for minute := 1; minute < 4; minute++ {
		reading(t, service, minute)
	}

	// Assert
	if came := recorder.came(); !slices.Equal(came, []string{"alpha"}) {
		t.Errorf("came back %v, want alpha", came)
	}
	record, err := state.ReadComeback(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if record.GateDaemon == nil || record.GateDaemon.State != state.ComebackStopped || record.GateDaemon.Reason != "the gate daemon ended before it answered" {
		t.Errorf("the gate daemon's comeback is %+v, want it stopped with its reason", record.GateDaemon)
	}
	pending, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(pending, func(record wake.Record) bool {
		return record.Kind == "check" && record.Key == state.ComebackGateDaemon && strings.Contains(record.Detail, "the gate daemon ended before it answered")
	}) {
		t.Errorf("the CEO's queue = %+v, want a check that names why the gate daemon did not start", pending)
	}
}

// A goblin there is no room for yet waits for its turn with the reason, and
// comes back once there is room.
func TestAGoblinWithNoRoomYetWaitsWithTheReason(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{outcomes: map[string]GoblinComeback{
		"alpha": {Outcome: WaitsForRoom, Said: "only 4.6 GB of memory is free"},
	}}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	alpha := workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))

	// Act
	for minute := range 2 {
		reading(t, service, minute)
	}
	snapshot, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	delete(recorder.outcomes, "alpha")
	reading(t, service, 2)

	// Assert
	card := slices.IndexFunc(snapshot.Tasks, func(task Task) bool { return task.ID == alpha.ID })
	if card < 0 || snapshot.Tasks[card].Comeback == nil || snapshot.Tasks[card].Comeback.State != state.ComebackWaiting || snapshot.Tasks[card].Comeback.Reason != "Waits for room: only 4.6 GB of memory is free" {
		t.Fatalf("alpha's card while it waits: %+v", snapshot.Tasks)
	}
	record, err := state.ReadComeback(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if record.Goblins[0].State != state.ComebackBack {
		t.Errorf("alpha is %s after room came, want back", record.Goblins[0].State)
	}
}

// The comeback no longer holds the home's spawn lock across a goblin's whole
// relaunch: the relaunch takes its own turn around its terminal's launch, so
// a start that holds the lock delays the relaunch by seconds, not the
// comeback by a whole startup.
func TestTheComebackLeavesTheSpawnLockToTheRelaunch(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
	reading(t, service, 0)
	if _, err := lock.AcquireExclusiveNamedFor(h.State, ".spawn.lock", "the start of beta"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lock.ReleaseExclusiveNamed(h.State, ".spawn.lock"); err != nil {
			t.Error(err)
		}
	})

	// Act
	reading(t, service, 1)

	// Assert
	if !slices.Equal(recorder.came(), []string{"alpha"}) {
		t.Fatalf("relaunched %v while another start held the lock; want alpha handed to its relaunch", recorder.came())
	}
	holder, err := lock.ReadNamed(h.State, ".spawn.lock")
	if err != nil || holder.Purpose != "the start of beta" {
		t.Fatalf("spawn lock after the comeback = %+v, %v; want the other start's, untouched", holder, err)
	}
}

func TestTheComebackLeavesAnUnregisteredCEOToFirstRunSetup(t *testing.T) {
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
	alpha := workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))

	reading(t, service, 0)
	record, err := state.ReadComeback(h.State)
	if err != nil || record.CEO != nil || !record.Waiting(alpha.ID, alpha.SpawnGen) || len(recorder.came()) != 0 {
		t.Fatalf("comeback %+v, error %v, resumed %v, want only alpha waiting", record, err, recorder.came())
	}
	snapshot, err := service.Snapshot()
	if err != nil || snapshot.CEOClosed || snapshot.CEORuns || snapshot.CEOStarting {
		t.Fatalf("CEO closed %v, runs %v, starting %v, error %v, want first-run setup", snapshot.CEOClosed, snapshot.CEORuns, snapshot.CEOStarting, err)
	}
	reading(t, service, 1)
	if !slices.Equal(recorder.came(), []string{alpha.ID}) {
		t.Fatalf("resumed %v, want alpha alone", recorder.came())
	}
}

// A home with no comeback record has no sign-in before to read, so its first
// supervisor brings nothing back and only marks this sign-in; a supervisor
// that starts again in the same sign-in carries on with what waits rather
// than planning again.
func TestTheFirstSupervisorBringsNothingBackAndALaterOneInTheSameSignInCarriesOn(t *testing.T) {
	t.Run("no record", func(t *testing.T) {
		// Arrange
		recorder := &comebackRecorder{}
		service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
		if err := os.Remove(state.ComebackPath(h.State)); err != nil {
			t.Fatal(err)
		}
		terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
		workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))

		// Act
		for minute := range 3 {
			reading(t, service, minute)
		}

		// Assert
		if came := recorder.came(); len(came) != 0 {
			t.Errorf("brought back %v with no record of the sign-in before", came)
		}
		record, err := state.ReadComeback(h.State)
		if err != nil || !record.SignedIn.Equal(thisSignIn) || record.CEO != nil || len(record.Goblins) != 0 {
			t.Errorf("the record is %+v, %v; want this sign-in with nothing to bring back", record, err)
		}
	})
	t.Run("same sign-in", func(t *testing.T) {
		// Arrange
		recorder := &comebackRecorder{}
		service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
		alpha := workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
		bravo := workingGoblin(t, h, "bravo", lastSignIn.Add(time.Hour))
		if err := state.WriteComeback(h.State, state.Comeback{SignedIn: thisSignIn, Goblins: []state.ComebackEntry{
			{ID: alpha.ID, Generation: alpha.SpawnGen, State: state.ComebackBack},
			{ID: bravo.ID, Generation: bravo.SpawnGen, State: state.ComebackWaiting},
		}}); err != nil {
			t.Fatal(err)
		}

		// Act
		for minute := range 3 {
			reading(t, service, minute)
		}

		// Assert
		if came := recorder.came(); !slices.Equal(came, []string{"bravo"}) {
			t.Errorf("came back %v, want bravo alone", came)
		}
	})
}

// The end of the fleet before this supervisor's with every process in it,
// as Task Manager's End task on the board ends it, ends every terminal of
// the fleet as a restart does, so what it ended comes back within the same
// sign-in: the CEO first, then each goblin. A terminal that ended after it
// is not the comeback's, and a fleet a stop let go, or that ended before
// this sign-in, brings nothing back that the sign-in did not. A supervisor
// an update or a stop restarts after that end carries on from it.
func TestTheEndOfTheFleetBeforeThisSupervisorsBringsBackWhatItEnded(t *testing.T) {
	fleetEnded := thisSignIn.Add(2 * time.Hour)
	for _, c := range []struct {
		name       string
		priorSince time.Time
		fleetEnded time.Time
		want       []string
		wantSince  time.Time
	}{
		{name: "a fleet that ended with every process in it", priorSince: thisSignIn, fleetEnded: fleetEnded, want: []string{NativeCEOTerminal, "ended"}, wantSince: fleetEnded},
		{name: "a fleet a stop let go", priorSince: thisSignIn, wantSince: thisSignIn},
		{name: "a fleet that ended before this sign-in", priorSince: thisSignIn, fleetEnded: lastSignIn.Add(time.Hour), wantSince: thisSignIn},
		{name: "a supervisor restarted after the fleet's end", priorSince: fleetEnded, wantSince: fleetEnded},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			recorder := &comebackRecorder{}
			service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
			service.Options.Comeback.FleetEnded = c.fleetEnded
			if err := state.WriteComeback(h.State, state.Comeback{SignedIn: c.priorSince, SignInBegan: thisSignIn, Planned: c.priorSince.Add(time.Minute)}); err != nil {
				t.Fatal(err)
			}
			closedCEO(t, h.State)
			terminalStarted(t, h, NativeCEOTerminal, thisSignIn.Add(time.Hour))
			workingGoblin(t, h, "ended", thisSignIn.Add(time.Hour))
			workingGoblin(t, h, "later", fleetEnded.Add(time.Hour))

			// Act
			for minute := range 4 {
				reading(t, service, minute)
			}

			// Assert
			if came := recorder.came(); !slices.Equal(came, c.want) {
				t.Errorf("came back %v, want %v", came, c.want)
			}
			record, err := state.ReadComeback(h.State)
			if err != nil || !record.SignedIn.Equal(c.wantSince) || !record.SignInBegan.Equal(thisSignIn) {
				t.Errorf("the comeback record is %+v, %v, want it to begin at %s in the sign-in that began at %s", record, err, c.wantSince, thisSignIn)
			}
		})
	}
}

// A CEO that outlived the end of the fleet in the sign-in before, its host
// held outside the fleet's job, and that the restart then ended comes back.
// The comeback that end planned began at it, but the CEO's terminal started
// earlier in that sign-in, which is where the sign-in before begins.
func TestARestartBringsBackTheCEOThatOutlivedAnEndOfTheFleetInTheSignInBefore(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	fleetEnded := lastSignIn.Add(2 * time.Hour)
	if err := state.WriteComeback(h.State, state.Comeback{SignedIn: fleetEnded, SignInBegan: lastSignIn, Planned: fleetEnded.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	closedCEO(t, h.State)
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Hour))

	// Act
	reading(t, service, 0)

	// Assert
	if came := recorder.came(); !slices.Equal(came, []string{NativeCEOTerminal}) {
		t.Errorf("came back %v, want the CEO", came)
	}
}

// A goblin an earlier comeback left waiting, brought back or could not bring
// back comes back at the next restart as its current generation: each
// restart brings back every goblin it left meant to run.
func TestTheComebackCarriesWaitingTaskIdentityAcrossGenerationPublication(t *testing.T) {
	for _, priorState := range []string{state.ComebackWaiting, state.ComebackBack, state.ComebackStopped} {
		t.Run(priorState, func(t *testing.T) {
			recorder := &comebackRecorder{}
			service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
			meta := workingGoblin(t, h, "alpha", lastSignIn.Add(-time.Hour))
			if err := state.WriteComeback(h.State, state.Comeback{SignedIn: lastSignIn, Goblins: []state.ComebackEntry{
				{ID: meta.ID, Generation: "before-switch", State: priorState},
			}}); err != nil {
				t.Fatal(err)
			}

			reading(t, service, 0)
			record, err := state.ReadComeback(h.State)
			if err != nil {
				t.Fatal(err)
			}
			reading(t, service, 1)

			if len(record.Goblins) != 1 || record.Goblins[0].Generation != meta.SpawnGen || !slices.Equal(recorder.came(), []string{meta.ID}) {
				t.Fatalf("planned %+v and resumed %v after an earlier %s entry, want the task's current generation", record.Goblins, recorder.came(), priorState)
			}
		})
	}
}

func TestTheComebackCountsOnlyTheCurrentSignInsMemoryReadings(t *testing.T) {
	for _, isSameSignIn := range []bool{false, true} {
		t.Run(fmt.Sprint(isSameSignIn), func(t *testing.T) {
			recorder := &comebackRecorder{}
			service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
			meta := workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
			if isSameSignIn {
				if err := state.WriteComeback(h.State, state.Comeback{SignedIn: thisSignIn, Goblins: []state.ComebackEntry{
					{ID: meta.ID, Generation: meta.SpawnGen, State: state.ComebackWaiting},
				}}); err != nil {
					t.Fatal(err)
				}
			}
			if err := writeFleetWakes(h.State, fleetWakes{MemoryAbove: 1, MemoryReadAt: thisSignIn.Add(-30 * time.Second)}); err != nil {
				t.Fatal(err)
			}

			reading(t, service, 0)
			first := recorder.came()
			reading(t, service, 1)

			if !isSameSignIn && len(first) != 0 || isSameSignIn && !slices.Equal(first, []string{meta.ID}) {
				t.Fatalf("first reading resumed %v, same sign-in %v", first, isSameSignIn)
			}
			if !slices.Equal(recorder.came(), []string{meta.ID}) {
				t.Fatalf("resumed %v, want alpha exactly once", recorder.came())
			}
		})
	}
}

func TestTheComebackKeepsTheReasonForAGoblinThatRunsAfterAnError(t *testing.T) {
	recorder := &comebackRecorder{outcomes: map[string]GoblinComeback{
		"alpha": {Outcome: CameBack, Said: "instruction confirmation timed out"},
	}}
	service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))

	reading(t, service, 0)
	reading(t, service, 1)

	record, err := state.ReadComeback(h.State)
	if err != nil || len(record.Goblins) != 1 || record.Goblins[0].State != state.ComebackBack || record.Goblins[0].Reason != "instruction confirmation timed out" {
		t.Fatalf("comeback %+v, error %v, want a running goblin with its error retained", record, err)
	}
	records, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(records, func(record wake.Record) bool { return record.Kind == "check" && record.Key == "alpha" }) {
		t.Fatalf("running goblin raised a failed-resume wake: %+v", records)
	}
}

func TestTheComebackDoesNotOverlapCompetingLaunchReservations(t *testing.T) {
	for _, kind := range []string{"start", "resume", "CEO"} {
		t.Run(kind, func(t *testing.T) {
			recorder := &comebackRecorder{outcomes: map[string]GoblinComeback{
				"alpha": {Outcome: WaitsForRoom, Said: "stand-in waits"},
			}}
			service, h, _ := comebackBoard(t, recorder, [2]float64{8, 8})
			alpha := workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
			if err := state.WriteComeback(h.State, state.Comeback{SignedIn: thisSignIn, Goblins: []state.ComebackEntry{
				{ID: alpha.ID, Generation: alpha.SpawnGen, State: state.ComebackWaiting},
			}}); err != nil {
				t.Fatal(err)
			}
			service.changing = map[string]string{}
			var admissions, overlaps atomic.Int32
			service.Options.Dispatch.Disk = func() (Disk, error) {
				admissions.Add(1)
				service.starts.Lock()
				if service.starting != "" || service.changing["manual"] != "" || service.isCEOComingBack {
					overlaps.Add(1)
				}
				service.starts.Unlock()
				return diskWithFree(200 * gigabyte), nil
			}
			stop := make(chan struct{})
			var workers sync.WaitGroup
			for range 3 {
				workers.Go(func() {
					for {
						select {
						case <-stop:
							return
						default:
						}
						service.starts.Lock()
						isReserved := service.starting == "" && len(service.changing) == 0 && !service.isCEOComingBack
						if isReserved {
							switch kind {
							case "start":
								service.starting = "manual"
							case "resume":
								service.changing["manual"] = "resume"
							case "CEO":
								service.isCEOComingBack = true
							}
						}
						service.starts.Unlock()
						if !isReserved {
							runtime.Gosched()
							continue
						}
						time.Sleep(5 * time.Millisecond)
						service.starts.Lock()
						service.starting = ""
						delete(service.changing, "manual")
						service.isCEOComingBack = false
						time.Sleep(2 * time.Millisecond)
						service.starts.Unlock()
					}
				})
			}
			finish := sync.OnceFunc(func() { close(stop); workers.Wait(); awaitComeback(t, service) })
			defer finish()
			memory := Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}
			wakes := fleetWakes{MemoryAbove: 2}

			for range 128 {
				isWaiting, err := service.comeBack(memory, &wakes, "")
				if err != nil || !isWaiting {
					t.Fatalf("comeback waiting %v, error %v", isWaiting, err)
				}
				runtime.Gosched()
			}
			finish()
			if _, err := service.comeBack(memory, &wakes, ""); err != nil {
				t.Fatal(err)
			}
			awaitComeback(t, service)

			if overlaps.Load() != 0 || admissions.Load() == 0 {
				t.Fatalf("%d of %d comeback admissions overlapped a competing %s", overlaps.Load(), admissions.Load(), kind)
			}
			record, err := state.ReadComeback(h.State)
			if err != nil || len(record.Goblins) != 1 || record.Goblins[0].State != state.ComebackWaiting {
				t.Fatalf("comeback %+v, error %v, want the entry still waiting", record, err)
			}
		})
	}
}

func TestManualStartRemainsAllowedWhileTheComebackWaits(t *testing.T) {
	recorder := &comebackRecorder{}
	service, h, spawner := comebackBoard(t, recorder, [2]float64{8, 8})
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
	reading(t, service, 0)
	queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)
	spawner.release = make(chan struct{})
	finish := sync.OnceFunc(func() { close(spawner.release) })
	defer finish()
	handler := NewHTTP(service, "board.local", nil)

	response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)
	if response.Code != 202 {
		t.Fatalf("manual Start = %d %s, want accepted while alpha waits", response.Code, response.Body)
	}
	isWaiting, err := service.comeBack(Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, &fleetWakes{MemoryAbove: 2}, "")
	finish()
	waitStarted(t, handler, "next-task")

	if err != nil || !isWaiting || len(recorder.came()) != 0 {
		t.Fatalf("comeback waiting %v, error %v, resumed %v during the manual Start", isWaiting, err, recorder.came())
	}
	record, err := state.ReadComeback(h.State)
	if err != nil || len(record.Goblins) != 1 || record.Goblins[0].State != state.ComebackWaiting {
		t.Fatalf("comeback %+v, error %v, want alpha waiting for the next reading", record, err)
	}
	reading(t, service, 2)
	if !slices.Equal(recorder.came(), []string{"alpha"}) {
		t.Fatalf("after the manual Start resumed %v, want alpha", recorder.came())
	}
}

// closedCEO registers, in native terminal ceo, a CEO process that is no
// longer running, as a CEO that was closed leaves its registration, and
// returns that registration's identity.
func closedCEO(t *testing.T, stateDir string) string {
	t.Helper()
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(primaryRegistration{Host: NativeCEOTerminal, Agent: "claude", Process: lock.Info{PID: 37680, OwnerPID: 37680, Start: time.Date(2026, 9, 15, 9, 0, 0, 0, time.UTC), Hostname: hostname}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "primary.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, identity, err := decodePrimary(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

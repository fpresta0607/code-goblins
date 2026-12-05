package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/verify"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// stalledHome stands in for file access whose looks at the home's folder
// stall until it is released and then fail with err, nil by default, while
// looks at any other folder pass at once. held counts the looks it holds now.
type stalledHome struct {
	root     string
	err      error
	release  chan struct{}
	released sync.Once
	held     atomic.Int32
}

func newStalledHome(t *testing.T, h home.Home) *stalledHome {
	t.Helper()
	stall := &stalledHome{root: h.Root, release: make(chan struct{})}
	t.Cleanup(stall.end)
	return stall
}

func (s *stalledHome) look(folder string) error {
	if folder == s.root {
		s.held.Add(1)
		defer s.held.Add(-1)
		<-s.release
		return s.err
	}
	return nil
}

func (s *stalledHome) end() { s.released.Do(func() { close(s.release) }) }

// holding is how many looks the stall holds now: none once it is released.
func (s *stalledHome) holding() int {
	select {
	case <-s.release:
		return 0
	default:
		return int(s.held.Load())
	}
}

// sampleEvery takes count samples of service's watch with watch, a
// resourceWatchEvery apart from start, waiting after each for the looks it
// started that stall does not hold, and returns the time of the last.
func sampleEvery(t *testing.T, service *Service, stall *stalledHome, watch *MachineWatch, start time.Time, count int) time.Time {
	t.Helper()
	at := start
	for sample := range count {
		at = start.Add(time.Duration(sample) * resourceWatchEvery)
		returned := make(chan struct{})
		go func() {
			defer close(returned)
			service.sampleResources(t.Context(), at, watch)
		}()
		select {
		case <-returned:
		case <-time.After(time.Minute):
			t.Fatal("a sample waited on a look")
		}
		awaitQuickLooks(t, service, stall)
	}
	return at
}

// homeDriveOf is the home's drive as service's watch names it: its first
// drive.
func homeDriveOf(service *Service) resourceDrive {
	return resourceDrives(fleetFolders(service.Store.Home))[0]
}

// awaitQuickLooks waits, for up to a minute, until every look of the
// watch's still out is one stall holds, so a look at the home's folder
// started after the stall's release has finished as well.
func awaitQuickLooks(t *testing.T, service *Service, stall *stalledHome) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		service.resources.mu.Lock()
		out := 0
		for _, probe := range service.resources.probes {
			probe.mu.Lock()
			if !probe.outSince.IsZero() {
				out++
			}
			probe.mu.Unlock()
		}
		service.resources.mu.Unlock()
		if out == stall.holding() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("a quick look did not finish within a minute")
}

// awaitEveryLook waits, for up to a minute, until every probe of the
// watch's has finished its look, the one at the home's folder among them.
func awaitEveryLook(t testing.TB, service *Service) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		service.resources.mu.Lock()
		isOut := false
		for _, probe := range service.resources.probes {
			probe.mu.Lock()
			isOut = isOut || !probe.outSince.IsZero()
			probe.mu.Unlock()
		}
		service.resources.mu.Unlock()
		if !isOut {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("a look did not finish within a minute")
}

// machineWakes are the machine wakes queued in stateDir.
func machineWakes(t *testing.T, stateDir string) []wake.Record {
	t.Helper()
	records, err := wake.Pending(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var machine []wake.Record
	for _, record := range records {
		if record.Kind == "machine" {
			machine = append(machine, record)
		}
	}
	return machine
}

// measureOf is the snapshot's measure named key.
func measureOf(t *testing.T, service *Service, key string) ResourceMeasure {
	t.Helper()
	snapshot, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Resources == nil {
		t.Fatal("the snapshot has no watch of the machine")
	}
	for _, measure := range snapshot.Resources.Measures {
		if measure.Key == key {
			return measure
		}
	}
	t.Fatalf("the snapshot's watch has no %s among %+v", key, snapshot.Resources.Measures)
	return ResourceMeasure{}
}

// A stall of file access on the home's drive raises one wake when it crosses
// its line, naming the measure, its value and what it holds up, however many
// samples it lasts, and one more when it clears; the board shows the crossing
// at the sample that crosses, before any wake is written, and no sample
// waits on the look that stalls.
func TestACrossingWakesOnceAndItsClearingOnceMore(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	service := handler.Service
	stall := newStalledHome(t, h)
	watch := &MachineWatch{FileAccess: stall.look}
	start := time.Now().UTC()
	service.restoreResourceWatch(start)
	drive := homeDriveOf(service)
	homeKey := fileAccessMeasure + drive.name
	service.mu.Lock()
	revision := service.revision
	service.mu.Unlock()

	// Act
	crossedAt := sampleEvery(t, service, stall, watch, start, 3)
	shown := measureOf(t, service, homeKey)
	service.mu.Lock()
	isNotified := service.revision > revision
	service.mu.Unlock()
	service.writeResourceWakes()
	lastStalled := sampleEvery(t, service, stall, watch, crossedAt.Add(resourceWatchEvery), 4)
	service.writeResourceWakes()
	whileStalled := machineWakes(t, h.State)
	stall.end()
	awaitEveryLook(t, service)
	sampleEvery(t, service, stall, watch, lastStalled.Add(resourceWatchEvery), 3)
	service.writeResourceWakes()
	cleared := measureOf(t, service, homeKey)

	// Assert
	if !shown.IsOver || !shown.Since.Equal(crossedAt) || shown.Value != milliseconds(2*resourceWatchEvery) || !isNotified {
		t.Fatalf("the board showed %+v (told %v) at the crossing, want it past its line since %s at 30 s, told at once", shown, isNotified, crossedAt)
	}
	if len(whileStalled) != 1 || !strings.HasPrefix(whileStalled[0].Detail, "machine_over: File access on "+drive.name+" reads 30.0 s, past its 1.0 s line") || !strings.Contains(whileStalled[0].Detail, "the scheduler starts and resumes no goblin by itself until it clears") || whileStalled[0].Key != homeKey {
		t.Fatalf("wakes while the stall lasted = %+v, want one that names the measure, its value and what it holds up", whileStalled)
	}
	all := machineWakes(t, h.State)
	if len(all) != 2 || !strings.HasPrefix(all[1].Detail, "machine_clear: File access on ") || !strings.Contains(all[1].Detail, "back within its 1.0 s line") {
		t.Fatalf("wakes = %+v, want the crossing's and one more for its clearing", all)
	}
	if cleared.IsOver || cleared.Holds != "" {
		t.Fatalf("the board shows %+v after the clearing, want it within its line", cleared)
	}
}

// One sample past its line is a spike, and wakes nobody.
func TestOneSamplePastItsLineWakesNobody(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	service := handler.Service
	stall := newStalledHome(t, h)
	watch := &MachineWatch{FileAccess: stall.look}
	start := time.Now().UTC()
	service.restoreResourceWatch(start)

	// Act
	at := sampleEvery(t, service, stall, watch, start, 2)
	stall.end()
	awaitEveryLook(t, service)
	sampleEvery(t, service, stall, watch, at.Add(resourceWatchEvery), 3)
	service.writeResourceWakes()

	// Assert
	if wakes := machineWakes(t, h.State); len(wakes) != 0 {
		t.Fatalf("wakes = %+v, want none for one sample past the line", wakes)
	}
}

// While file access on the home's drive stalls, the scheduler starts no
// queued task and resumes no paused goblin by itself, and its line says why;
// once the stall clears it starts again.
func TestTheSchedulerStartsAndResumesNothingWhileFileAccessOnTheHomesDriveStalls(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 16*gigabyte, spawner)
	service := handler.Service
	queueBriefedTask(t, h, "- **next-task** - Ship it (repo: code-goblins)", plainBrief)
	pausedGoblin(t, h, "paused-task", "dependency", "date:2000-01-01T00:00:00Z", time.Now().UTC().Add(-time.Hour))
	stall := newStalledHome(t, h)
	watch := &MachineWatch{FileAccess: stall.look}
	start := time.Now().UTC()
	service.restoreResourceWatch(start)
	crossedAt := sampleEvery(t, service, stall, watch, start, 3)
	drive := homeDriveOf(service).name

	// Act
	if err := service.checkFleet(t.Context(), crossedAt); err != nil {
		t.Fatal(err)
	}
	held, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	calls := spawner.recorded()
	stall.end()
	awaitEveryLook(t, service)
	sampleEvery(t, service, stall, watch, crossedAt.Add(resourceWatchEvery), 3)
	if err := service.checkFleet(t.Context(), crossedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	awaitDispatch(t, service, spawner, 1)

	// Assert
	want := "nothing starts while file access stalls: file access on " + drive + ", the home's drive, reads 30.0 s against its 1.0 s line"
	if held.Scheduling == nil || held.Scheduling.Text != want {
		t.Fatalf("scheduling = %+v, want %q", held.Scheduling, want)
	}
	if len(calls) != 0 {
		t.Fatalf("goblins ran %v while file access stalled, want nothing started or resumed", calls)
	}
	if calls := spawner.recorded(); len(calls) != 1 {
		t.Fatalf("goblins ran %v once the stall cleared, want the next start", calls)
	}
}

// A supervisor that starts again while file access on the home's drive is
// past its line holds its starts before its first look comes back, and says
// the drive is unread and why rather than a reading it never took.
func TestTheSchedulerSaysTheHomesDriveIsUnreadWhileARestoredStallHasNoReadingYet(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 16*gigabyte, spawner)
	service := handler.Service
	queueBriefedTask(t, h, "- **next-task** - Ship it (repo: code-goblins)", plainBrief)
	drive := homeDriveOf(service).name
	start := time.Now().UTC()
	record, err := json.Marshal(ResourceRecord{Schema: resourceRecordSchema, Crossings: []ResourceCrossing{
		{Key: fileAccessMeasure + drive, Name: "File access on " + drive, Unit: "ms", Line: 1000, At: start.Add(-time.Minute), Worst: 30_000},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, ResourceRecordPath(h.State), string(record))
	stall := newStalledHome(t, h)
	service.restoreResourceWatch(start)
	sampleEvery(t, service, stall, &MachineWatch{FileAccess: stall.look}, start, 1)

	// Act
	if err := service.checkFleet(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	held, err := service.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	want := "nothing starts while file access stalls: file access on " + drive + ", the home's drive, is unread (the first look is under way) against its 1.0 s line"
	if held.Scheduling == nil || held.Scheduling.Text != want {
		t.Fatalf("scheduling = %+v, want %q", held.Scheduling, want)
	}
	if calls := spawner.recorded(); len(calls) != 0 {
		t.Fatalf("goblins ran %v while file access stalled, want nothing started", calls)
	}
}

// A restart of the supervisor while a measure is past its line keeps it
// crossed, so the restart repeats no crossing's wake and still raises the
// one for its clearing.
func TestARestartKeepsAnOpenCrossingAndWakesOnlyForItsClearing(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	before := handler.Service
	stall := newStalledHome(t, h)
	watch := &MachineWatch{FileAccess: stall.look}
	start := time.Now().UTC()
	before.restoreResourceWatch(start)
	crossedAt := sampleEvery(t, before, stall, watch, start, 3)
	before.writeResourceWakes()
	if err := before.writeResourceRecord(); err != nil {
		t.Fatal(err)
	}
	stall.end()
	awaitEveryLook(t, before)
	after, _ := startBoard(t, 16*gigabyte, &spawnRecorder{})
	after.Service.Store.Home = h
	restarted := newStalledHome(t, h)
	restartedWatch := &MachineWatch{FileAccess: restarted.look}

	// Act
	after.Service.restoreResourceWatch(crossedAt.Add(resourceWatchEvery))
	at := sampleEvery(t, after.Service, restarted, restartedWatch, crossedAt.Add(resourceWatchEvery), 3)
	after.Service.writeResourceWakes()
	stillStalled := machineWakes(t, h.State)
	restarted.end()
	awaitEveryLook(t, after.Service)
	sampleEvery(t, after.Service, restarted, restartedWatch, at.Add(resourceWatchEvery), 3)
	after.Service.writeResourceWakes()

	// Assert
	if len(stillStalled) != 1 {
		t.Fatalf("wakes after the restart while the stall lasts = %+v, want only the crossing's from before it", stillStalled)
	}
	if all := machineWakes(t, h.State); len(all) != 2 || !strings.HasPrefix(all[1].Detail, "machine_clear: ") {
		t.Fatalf("wakes = %+v, want the clearing's after the crossing's", all)
	}
}

// A measure past its line whose reader then fails clears on two samples in a
// row it cannot read, with a wake that says why, so the home's drive holds
// the scheduler no longer than the watch can read it.
func TestACrossedMeasureThatCannotBeReadClearsAndHoldsNothing(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	service := handler.Service
	stall := newStalledHome(t, h)
	stall.err = errors.New("the device is not ready")
	watch := &MachineWatch{FileAccess: stall.look}
	start := time.Now().UTC()
	service.restoreResourceWatch(start)
	homeKey := fileAccessMeasure + homeDriveOf(service).name
	crossedAt := sampleEvery(t, service, stall, watch, start, 3)
	held := service.fileAccessStall()
	stall.end()
	awaitEveryLook(t, service)

	// Act
	sampleEvery(t, service, stall, watch, crossedAt.Add(resourceWatchEvery), 2)
	service.writeResourceWakes()

	// Assert
	if held == "" || service.fileAccessStall() != "" {
		t.Fatalf("the scheduler was held by %q while the stall lasted and is held by %q after its reader failed, want held only while it lasted", held, service.fileAccessStall())
	}
	if shown := measureOf(t, service, homeKey); shown.IsOver || shown.Unread != "the device is not ready" {
		t.Fatalf("the board shows %+v, want it unread and no longer past its line", shown)
	}
	if wakes := machineWakes(t, h.State); len(wakes) != 2 || !strings.Contains(wakes[1].Detail, " could not be read (the device is not ready), so it no longer counts as past its 1.0 s line on 2 samples in a row") {
		t.Fatalf("wakes = %+v, want the crossing's and a clearing that says it could not be read", wakes)
	}
}

// A crossing of a measure the watch no longer samples, such as the file
// access of a drive the fleet no longer writes to, closes at the next sample
// with a wake that says so, and the record keeps it cleared.
func TestACrossingOfAMeasureNoLongerWatchedClosesWithAWake(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	service := handler.Service
	stall := newStalledHome(t, h)
	start := time.Now().UTC()
	service.restoreResourceWatch(start)
	drive := homeDriveOf(service)
	crossedAt := sampleEvery(t, service, stall, &MachineWatch{FileAccess: stall.look}, start, 3)
	stall.end()
	awaitEveryLook(t, service)

	// Act
	service.sampleResources(t.Context(), crossedAt.Add(resourceWatchEvery), &MachineWatch{})
	service.writeResourceWakes()
	err := service.writeResourceRecord()
	record, readErr := ReadResourceRecord(h.State)

	// Assert
	if err := errors.Join(err, readErr); err != nil {
		t.Fatal(err)
	}
	if wakes := machineWakes(t, h.State); len(wakes) != 2 || !strings.HasPrefix(wakes[1].Detail, "machine_clear: File access on "+drive.name+" is no longer watched, after 15s past its 1.0 s line") {
		t.Fatalf("wakes = %+v, want the crossing's and one that says it is no longer watched", wakes)
	}
	if len(record.Crossings) != 1 || !record.Crossings[0].Cleared.Equal(crossedAt.Add(resourceWatchEvery)) {
		t.Fatalf("crossings = %+v, want the drive's closed at the sample that no longer watched it", record.Crossings)
	}
}

// A record written before the writer raised a crossing's wake keeps the wake,
// so a supervisor that restarts before raising it still raises it once.
func TestARestartRaisesTheWakeTheRecordKeptUnraised(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	before := handler.Service
	stall := newStalledHome(t, h)
	start := time.Now().UTC()
	before.restoreResourceWatch(start)
	sampleEvery(t, before, stall, &MachineWatch{FileAccess: stall.look}, start, 3)
	if err := before.writeResourceRecord(); err != nil {
		t.Fatal(err)
	}
	after, _ := startBoard(t, 16*gigabyte, &spawnRecorder{})
	after.Service.Store.Home = h

	// Act
	after.Service.restoreResourceWatch(start.Add(3 * resourceWatchEvery))
	after.Service.writeResourceWakes()

	// Assert
	if wakes := machineWakes(t, h.State); len(wakes) != 1 || !strings.HasPrefix(wakes[0].Detail, "machine_over: File access on ") {
		t.Fatalf("wakes after the restart = %+v, want the crossing's, raised once", wakes)
	}
}

// A look at the heavy line still out after a whole interval leaves the line's
// wait unread and says for how long, rather than its last reading as if
// current.
func TestALookAtTheLineStillOutLeavesItsWaitUnread(t *testing.T) {
	// Arrange
	handler, _ := startBoard(t, 16*gigabyte, &spawnRecorder{})
	service := handler.Service
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	watch := &MachineWatch{LineWait: func(time.Time) (LineWait, error) { <-release; return LineWait{}, nil }}
	start := time.Now().UTC()
	service.restoreResourceWatch(start)

	// Act
	service.sampleResources(t.Context(), start, watch)
	service.sampleResources(t.Context(), start.Add(resourceWatchEvery), watch)

	// Assert
	if shown := measureOf(t, service, lineWaitMeasure); shown.Unread != "its look at the line has been out 15s" {
		t.Fatalf("the line's wait shows %+v, want it unread, out 15s", shown)
	}
}

// watchUntilAWake runs service's watch of the machine with watch, a sample
// every millisecond, until it raised a machine wake, then stops it once its
// writer is done.
func watchUntilAWake(t *testing.T, service *Service, watch *MachineWatch) {
	t.Helper()
	service.Options.Watch = watch
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.keepResourceWatch(ctx, time.Millisecond)
	}()
	defer func() { stop(); <-done }()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		if len(machineWakes(t, service.Store.Home.State)) > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the watch raised no machine wake within a minute")
}

// The running supervisor's watch samples on its own clock against the line
// config/fleet.json sets: a stall of file access on the home's drive past it
// wakes the CEO naming that line, and the record goblins doctor reads holds
// the crossing against it.
func TestTheRunningWatchHoldsFileAccessToTheLineTheFleetsSettingsSet(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	service := handler.Service
	writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"resource_lines":{"file_access_ms":20}}`)
	stall := newStalledHome(t, h)
	homeKey := fileAccessMeasure + homeDriveOf(service).name

	// Act
	watchUntilAWake(t, service, &MachineWatch{FileAccess: stall.look})
	wakes := machineWakes(t, h.State)
	record, err := ReadResourceRecord(h.State)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 1 || wakes[0].Key != homeKey || !strings.HasPrefix(wakes[0].Detail, "machine_over: File access on ") || !strings.Contains(wakes[0].Detail, ", past its 20 ms line") {
		t.Fatalf("wakes = %+v, want one for the home's drive past the 20 ms line config/fleet.json sets", wakes)
	}
	if len(record.Crossings) != 1 || record.Crossings[0].Key != homeKey || record.Crossings[0].Line != 20 || !record.Crossings[0].Cleared.IsZero() {
		t.Fatalf("crossings = %+v, want the home's drive's, open against its 20 ms line", record.Crossings)
	}
}

// A restart right after a crossing's wake finds the crossing in the record,
// so the restarted watch raises no second wake for it while it lasts.
func TestARestartRightAfterACrossingRaisesNoSecondWake(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	stall := newStalledHome(t, h)
	watchUntilAWake(t, handler.Service, &MachineWatch{FileAccess: stall.look})
	after, _ := startBoard(t, 16*gigabyte, &spawnRecorder{})
	after.Service.Store.Home = h
	restarted := newStalledHome(t, h)
	start := time.Now().UTC()

	// Act
	after.Service.restoreResourceWatch(start)
	sampleEvery(t, after.Service, restarted, &MachineWatch{FileAccess: restarted.look}, start, 3)
	after.Service.writeResourceWakes()

	// Assert
	if wakes := machineWakes(t, h.State); len(wakes) != 1 {
		t.Fatalf("wakes after the restart while the stall lasts = %+v, want only the crossing's from before it", wakes)
	}
}

// The record goblins doctor reads keeps the last hour of samples, each
// measure's line and every crossing, and leaves out what is older.
func TestTheRecordKeepsTheLastHourOfSamplesAndTheCrossings(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 16*gigabyte, &spawnRecorder{})
	service := handler.Service
	stall := newStalledHome(t, h)
	watch := &MachineWatch{FileAccess: stall.look, LineWait: func(time.Time) (LineWait, error) {
		return LineWait{Longest: 12 * time.Minute, Waiting: 2, Who: "a gate's Test step"}, nil
	}, GateHealth: func(context.Context) error { return errors.New("the gate daemon's endpoint cannot be reached") }}
	start := time.Now().UTC().Add(-2 * resourceHistory)
	service.restoreResourceWatch(start)

	// Act
	sampleEvery(t, service, stall, watch, start, 2)
	recent := start.Add(resourceHistory + 30*time.Minute)
	sampleEvery(t, service, stall, watch, recent, 3)
	if err := service.writeResourceRecord(); err != nil {
		t.Fatal(err)
	}
	record, err := ReadResourceRecord(h.State)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(record.Samples) != 3 || !record.Samples[0].At.Equal(recent) {
		t.Fatalf("samples = %+v, want the three of the last hour", record.Samples)
	}
	keys := map[string]ResourceMeasure{}
	for _, measure := range record.Measures {
		keys[measure.Key] = measure
	}
	if keys[memoryMeasure].Value != 16 || keys[memoryMeasure].Line != 6 || !keys[memoryMeasure].IsFloor {
		t.Fatalf("memory = %+v, want 16 GB free against its 6 GB floor line", keys[memoryMeasure])
	}
	if keys[lineWaitMeasure].Value != 12 || keys[lineWaitMeasure].Line != 30 {
		t.Fatalf("the heavy line's wait = %+v, want 12 minutes against its 30-minute line", keys[lineWaitMeasure])
	}
	if reply := keys[gateReplyMeasure]; reply.Unread == "" || !strings.Contains(reply.Unread, "cannot be reached") {
		t.Fatalf("the gate daemon's reply = %+v, want it unread with why", reply)
	}
	if len(record.Crossings) != 1 || !record.Crossings[0].Cleared.IsZero() || record.Crossings[0].Key != fileAccessMeasure+homeDriveOf(service).name {
		t.Fatalf("crossings = %+v, want the home's drive's, still open", record.Crossings)
	}
}

// A look that has not returned counts as long as it has been out, so a stall
// shows while it lasts, and a look's error leaves its measure unread.
func TestAProbeReadsALookStillOutByHowLongItHasBeenOut(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		reading    probeReading
		want       float64
		wantUnread string
	}{
		{name: "the first look under way", reading: probeReading{out: time.Millisecond}, want: 1},
		{name: "the first look not yet out", reading: probeReading{}, wantUnread: "the first look is under way"},
		{name: "a look still out past the last one's time", reading: probeReading{took: time.Millisecond, out: 30 * time.Second, hasLooked: true}, want: 30_000},
		{name: "a finished look", reading: probeReading{took: 1500 * time.Microsecond, hasLooked: true}, want: 1.5},
		{name: "a failed look", reading: probeReading{err: os.ErrNotExist, hasLooked: true}, wantUnread: os.ErrNotExist.Error()},
		{name: "a failed look that stalls", reading: probeReading{err: os.ErrNotExist, out: 5 * time.Second, hasLooked: true}, want: 5000},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Act
			value, unread := testCase.reading.delay()

			// Assert
			if value != testCase.want || unread != testCase.wantUnread {
				t.Fatalf("delay = %v, %q, want %v, %q", value, unread, testCase.want, testCase.wantUnread)
			}
		})
	}
}

// The heavy line's wait is the longest any run waiting has waited, a run at
// the lowest priority left out since it waits by design.
func TestTheLineWaitIsTheLongestWaitOfARunThatDoesNotWaitByDesign(t *testing.T) {
	now := time.Now()
	for _, testCase := range []struct {
		name    string
		waiting []verify.Standing
		want    LineWait
	}{
		{name: "nothing waits", want: LineWait{}},
		{name: "the head waited longest", waiting: []verify.Standing{{Who: "head", Since: now.Add(-40 * time.Minute)}, {Who: "next", Since: now.Add(-time.Minute)}}, want: LineWait{Longest: 40 * time.Minute, Waiting: 2, Who: "head"}},
		{name: "a later run waited longest", waiting: []verify.Standing{{Who: "head", Since: now.Add(-time.Minute)}, {Who: "aged", Since: now.Add(-25 * time.Minute)}}, want: LineWait{Longest: 25 * time.Minute, Waiting: 2, Who: "aged"}},
		{name: "a low-priority run waits by design", waiting: []verify.Standing{{Who: "low", Since: now.Add(-3 * time.Hour), IsLowPriority: true}, {Who: "head", Since: now.Add(-2 * time.Minute)}}, want: LineWait{Longest: 2 * time.Minute, Waiting: 1, Who: "head"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Act
			got := lineWait(testCase.waiting, now)

			// Assert
			if got != testCase.want {
				t.Fatalf("line wait = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

// A measure's value reads in the unit a person reads it in.
func TestAMeasuresValueReadsInItsUnit(t *testing.T) {
	for _, testCase := range []struct {
		value float64
		unit  string
		want  string
	}{
		{0.031, "ms", "0.0 ms"},
		{3.25, "ms", "3.2 ms"},
		{850, "ms", "850 ms"},
		{1000, "ms", "1.0 s"},
		{12_400, "ms", "12.4 s"},
		{130_400, "ms", "2m10s"},
		{91.6, "%", "92%"},
		{6, "GB", "6.0 GB"},
		{30, "min", "30 min"},
	} {
		t.Run(testCase.want, func(t *testing.T) {
			// Act
			got := ResourceValue(testCase.value, testCase.unit)

			// Assert
			if got != testCase.want {
				t.Fatalf("value = %q, want %q", got, testCase.want)
			}
		})
	}
}

// A restart brings the CEO back while file access on the home's drive
// stalls, but no goblin it ended, which waits until the stall clears, as a
// start does.
func TestARestartBringsNoGoblinBackWhileFileAccessOnTheHomesDriveStalls(t *testing.T) {
	// Arrange
	recorder := &comebackRecorder{}
	service, h, _ := comebackBoard(t, recorder, [2]float64{16, 16})
	closedCEO(t, h.State)
	terminalStarted(t, h, NativeCEOTerminal, lastSignIn.Add(time.Minute))
	workingGoblin(t, h, "alpha", lastSignIn.Add(time.Hour))
	stall := newStalledHome(t, h)
	watch := &MachineWatch{FileAccess: stall.look}
	service.restoreResourceWatch(thisSignIn)
	crossedAt := sampleEvery(t, service, stall, watch, thisSignIn, 3)

	// Act
	reading(t, service, 0)
	reading(t, service, 1)
	whileStalled := recorder.came()
	stall.end()
	awaitEveryLook(t, service)
	sampleEvery(t, service, stall, watch, crossedAt.Add(resourceWatchEvery), 3)
	reading(t, service, 2)

	// Assert
	if want := []string{"ceo"}; !slices.Equal(whileStalled, want) {
		t.Fatalf("came back while file access stalled: %v, want %v", whileStalled, want)
	}
	if want := []string{"ceo", "alpha"}; !slices.Equal(recorder.came(), want) {
		t.Fatalf("came back once the stall cleared: %v, want %v", recorder.came(), want)
	}
}

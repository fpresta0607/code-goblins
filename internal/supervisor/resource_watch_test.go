package supervisor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/verify"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// stalledHome stands in for file access whose looks at the home's folder
// stall until it is released, while looks at any other folder pass at once.
type stalledHome struct {
	root     string
	release  chan struct{}
	released sync.Once
}

func newStalledHome(t *testing.T, h home.Home) *stalledHome {
	t.Helper()
	stall := &stalledHome{root: h.Root, release: make(chan struct{})}
	t.Cleanup(stall.end)
	return stall
}

func (s *stalledHome) look(folder string) error {
	if folder == s.root {
		<-s.release
	}
	return nil
}

func (s *stalledHome) end() { s.released.Do(func() { close(s.release) }) }

// sampleEvery takes count samples of service's watch with watch, a
// resourceWatchEvery apart from start, waiting after each for the looks it
// started that are not stalled, and returns the time of the last.
func sampleEvery(t *testing.T, service *Service, watch *MachineWatch, start time.Time, count int) time.Time {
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
		case <-time.After(10 * time.Second):
			t.Fatal("a sample waited on a look")
		}
		awaitQuickLooks(t, service)
	}
	return at
}

// awaitQuickLooks waits, for up to five seconds, until every probe of the
// watch's that is not looking at the home's folder has finished its look.
func awaitQuickLooks(t *testing.T, service *Service) {
	t.Helper()
	homeKey := fileAccessMeasure + strings.ToUpper(filepath.VolumeName(service.Store.Home.Root))
	if homeKey == fileAccessMeasure {
		homeKey += service.Store.Home.Root
	}
	for range 5000 {
		service.resources.mu.Lock()
		isOut := false
		for key, probe := range service.resources.probes {
			probe.mu.Lock()
			isOut = isOut || key != homeKey && !probe.outSince.IsZero()
			probe.mu.Unlock()
		}
		service.resources.mu.Unlock()
		if !isOut {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("a quick look did not finish within five seconds")
}

// awaitEveryLook waits, for up to five seconds, until every probe of the
// watch's has finished its look, the one at the home's folder among them.
func awaitEveryLook(t testing.TB, service *Service) {
	t.Helper()
	for range 5000 {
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
	t.Fatal("a look did not finish within five seconds")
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
	homeKey := fileAccessMeasure + strings.ToUpper(filepath.VolumeName(h.Root))
	service.mu.Lock()
	revision := service.revision
	service.mu.Unlock()

	// Act
	crossedAt := sampleEvery(t, service, watch, start, 3)
	shown := measureOf(t, service, homeKey)
	service.mu.Lock()
	isNotified := service.revision > revision
	service.mu.Unlock()
	service.writeResourceWakes()
	lastStalled := sampleEvery(t, service, watch, crossedAt.Add(resourceWatchEvery), 4)
	service.writeResourceWakes()
	whileStalled := machineWakes(t, h.State)
	stall.end()
	awaitEveryLook(t, service)
	sampleEvery(t, service, watch, lastStalled.Add(resourceWatchEvery), 3)
	service.writeResourceWakes()
	cleared := measureOf(t, service, homeKey)

	// Assert
	if !shown.IsOver || !shown.Since.Equal(crossedAt) || shown.Value != milliseconds(2*resourceWatchEvery) || !isNotified {
		t.Fatalf("the board showed %+v (told %v) at the crossing, want it past its line since %s at 30 s, told at once", shown, isNotified, crossedAt)
	}
	if len(whileStalled) != 1 || !strings.HasPrefix(whileStalled[0].Detail, "machine_over: File access on "+strings.TrimPrefix(homeKey, fileAccessMeasure)+" reads 30.0 s, past its 1.0 s line") || !strings.Contains(whileStalled[0].Detail, "the scheduler starts and resumes no goblin by itself until it clears") || whileStalled[0].Key != homeKey {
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
	at := sampleEvery(t, service, watch, start, 2)
	stall.end()
	awaitEveryLook(t, service)
	sampleEvery(t, service, watch, at.Add(resourceWatchEvery), 3)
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
	crossedAt := sampleEvery(t, service, watch, start, 3)
	drive := strings.ToUpper(filepath.VolumeName(h.Root))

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
	sampleEvery(t, service, watch, crossedAt.Add(resourceWatchEvery), 3)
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
	crossedAt := sampleEvery(t, before, watch, start, 3)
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
	at := sampleEvery(t, after.Service, restartedWatch, crossedAt.Add(resourceWatchEvery), 3)
	after.Service.writeResourceWakes()
	stillStalled := machineWakes(t, h.State)
	restarted.end()
	awaitEveryLook(t, after.Service)
	sampleEvery(t, after.Service, restartedWatch, at.Add(resourceWatchEvery), 3)
	after.Service.writeResourceWakes()

	// Assert
	if len(stillStalled) != 1 {
		t.Fatalf("wakes after the restart while the stall lasts = %+v, want only the crossing's from before it", stillStalled)
	}
	if all := machineWakes(t, h.State); len(all) != 2 || !strings.HasPrefix(all[1].Detail, "machine_clear: ") {
		t.Fatalf("wakes = %+v, want the clearing's after the crossing's", all)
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
	sampleEvery(t, service, watch, start, 2)
	recent := start.Add(resourceHistory + 30*time.Minute)
	sampleEvery(t, service, watch, recent, 3)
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
	if len(record.Crossings) != 1 || !record.Crossings[0].Cleared.IsZero() || record.Crossings[0].Key != fileAccessMeasure+strings.ToUpper(filepath.VolumeName(h.Root)) {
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

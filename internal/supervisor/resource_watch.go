package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/disk"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// The resource watch samples the machine on the supervisor's own clock,
// never waiting on the CEO's turn or a model, so the CEO and the board learn
// of a slowdown as it starts, not from failures one turn at a time (#3214).
// On 2026-12-02, from about 21:30 to 22:30 UTC, a folder listing on the
// system drive took over two minutes, git commands in a gate step and a merge
// train ran out their limits and free memory fell by half in 30 minutes,
// while the processor stayed mostly idle, and nothing native measured it.
//
// A sample reads the processors and memory through the readers the scheduler
// and the memory guard read them with, and its other measures from probes,
// each running one look at a time on a goroutine of its own: a look at a
// folder of the fleet's on each drive it writes to, the heavy line's wait as
// goblins gate turns shows it, and a health call to the gate daemon over its
// own endpoint. No sample starts a process or walks a folder. A look that
// stalls never holds a sample, which reads how long it has been out, and a
// sample does no file work of its own: the wakes it raises and the record
// goblins doctor reads, its writer writes.

const (
	// resourceWatchEvery is how often the watch samples. One sample took 2.5
	// to 5 ms of the supervisor's processor time on the Overlord's PC on
	// 2026-12-02, and 10 ms while its C: drive stalled, nearly all of the
	// watch's own share the process list the processors' reading names the
	// busiest apps from (BenchmarkResourceSample): under 0.1% of one core.
	// A sample sooner than the processors' own ten-second window would read
	// their last answer again.
	resourceWatchEvery = 15 * time.Second
	// resourceTurnSamples is how many samples in a row past its line a
	// measure takes to cross it, and back on its side to clear it, so one
	// spike wakes nobody.
	resourceTurnSamples = 2
	// resourceHistory is how long the samples and the crossings that ended
	// are kept.
	resourceHistory = time.Hour
	// resourceKeepEvery is how often the writer writes the record goblins
	// doctor reads and reads the lines again from the fleet's settings,
	// beside the record it writes at each crossing and clearing.
	resourceKeepEvery = time.Minute
	// resourceWakeTries bounds how often the writer tries one wake.
	resourceWakeTries    = 3
	resourceRecordSchema = "ceo-resource-watch.v1"
)

// The measures' keys: the file access of a drive is fileAccessMeasure and
// the drive's name.
const (
	processorMeasure  = "processor"
	memoryMeasure     = "memory"
	fileAccessMeasure = "file-access:"
	lineWaitMeasure   = "gate-wait"
	gateReplyMeasure  = "gate-reply"
)

// MachineWatch is what the watch of the machine reads beside the dispatch's
// memory and processors. A nil reader leaves its measure out.
type MachineWatch struct {
	// FileAccess takes one look at a folder, which the watch times as the
	// file access of its drive.
	FileAccess func(folder string) error
	// LineWait reads the machine's heavy line's wait at the given moment, as
	// MachineLineWait reads it.
	LineWait func(now time.Time) (LineWait, error)
	// GateHealth asks the gate daemon for its health once, which the watch
	// times as its reply.
	GateHealth func(ctx context.Context) error
}

// ResourceMeasure is one measure of the machine at the watch's latest
// sample: its value in its unit beside its line, whether it crossed the line
// and since when, the worst it read since, what it holds up, and why it was
// not read.
type ResourceMeasure struct {
	Key   string  `json:"key"`
	Name  string  `json:"name"`
	Unit  string  `json:"unit"`
	Value float64 `json:"value"`
	Line  float64 `json:"line"`
	// IsFloor says the measure is past its line under it, as free memory
	// is, rather than at or over it.
	IsFloor bool      `json:"is_floor,omitempty"`
	IsOver  bool      `json:"is_over,omitempty"`
	Since   time.Time `json:"since,omitzero"`
	Worst   float64   `json:"worst,omitempty"`
	Holds   string    `json:"holds,omitempty"`
	Unread  string    `json:"unread,omitempty"`
}

// ResourceWatch is the watch of the machine at its latest sample.
type ResourceWatch struct {
	At       time.Time         `json:"at"`
	Measures []ResourceMeasure `json:"measures"`
}

// ResourceSample is one sample's values by measure; a measure the sample
// could not read is left out.
type ResourceSample struct {
	At     time.Time          `json:"at"`
	Values map[string]float64 `json:"values"`
}

// ResourceCrossing is a measure that crossed its line: when, the worst it
// read past it, and when it cleared, zero while it has not.
type ResourceCrossing struct {
	Key     string    `json:"key"`
	Name    string    `json:"name"`
	Unit    string    `json:"unit"`
	Line    float64   `json:"line"`
	IsFloor bool      `json:"is_floor,omitempty"`
	At      time.Time `json:"at"`
	Worst   float64   `json:"worst"`
	Cleared time.Time `json:"cleared,omitzero"`
}

// ResourceRecord is state/resource-watch.json, which goblins doctor reads:
// the watch's measures at its latest sample, every sample of the last hour,
// and each crossing still open or cleared within it.
type ResourceRecord struct {
	Schema       string             `json:"schema"`
	EverySeconds float64            `json:"every_seconds"`
	Measures     []ResourceMeasure  `json:"measures"`
	Samples      []ResourceSample   `json:"samples"`
	Crossings    []ResourceCrossing `json:"crossings,omitempty"`
	// Wakes are the wakes the samples raised that the writer has yet to
	// write, so a restart still raises each.
	Wakes []ResourceWake `json:"wakes,omitempty"`
}

// ResourceWake is a wake the watch raised and has yet to write: its measure's
// key and what it says.
type ResourceWake struct {
	Key    string `json:"key"`
	Detail string `json:"detail"`
}

// ResourceRecordPath is the record's file in stateDir.
func ResourceRecordPath(stateDir string) string {
	return filepath.Join(stateDir, "resource-watch.json")
}

// ReadResourceRecord reads the record the watch keeps in stateDir.
func ReadResourceRecord(stateDir string) (ResourceRecord, error) {
	data, err := fsx.ReadFile(ResourceRecordPath(stateDir))
	if err != nil {
		return ResourceRecord{}, err
	}
	var record ResourceRecord
	if err := json.Unmarshal(data, &record); err != nil || record.Schema != resourceRecordSchema {
		return ResourceRecord{}, fmt.Errorf("the watch of the machine's record %s is unreadable", ResourceRecordPath(stateDir))
	}
	return record, nil
}

// resourceWatch is what the watch keeps between its samples, under its own
// mutex, which is never held while the service's is taken.
type resourceWatch struct {
	mu        sync.Mutex
	lines     fleetconfig.ResourceLines
	probes    map[string]*timedProbe
	turns     map[string]*resourceTurn
	view      *ResourceWatch
	samples   []ResourceSample
	crossings []ResourceCrossing
	// wakes are the wakes the samples raised that the writer has yet to
	// write, oldest first.
	wakes []resourceWake
	// homeDrive is the key of the file access of the home's drive.
	homeDrive string
}

// resourceWake is a wake for the writer to write, and how often it tried.
type resourceWake struct {
	key, detail string
	tries       int
}

// resourceTurn is where one measure stands against its line: how many
// samples in a row read it past its line, how many back on its side and how
// many could not read it, whether it crossed, since when, and the worst it
// read since.
type resourceTurn struct {
	past, back, unread int
	isOver             bool
	since              time.Time
	worst              float64
}

// take moves the turn by one sample at now that read value, past its line
// when isPast, and says whether the measure crossed its line at this sample
// (1), cleared it (-1) or neither (0). A sample that could not read the
// measure is no evidence of its reading either way, so it starts the count
// of samples past or back again, but a crossed measure that goes unread on
// resourceTurnSamples samples in a row no longer counts as past its line, so
// what it held up is not held up by a reader that fails.
func (t *resourceTurn) take(isRead, isPast, isFloor bool, value float64, now time.Time) int {
	if !isRead {
		t.past, t.back, t.unread = 0, 0, t.unread+1
		if t.isOver && t.unread >= resourceTurnSamples {
			t.isOver = false
			return -1
		}
		return 0
	}
	t.unread = 0
	if isPast {
		t.past, t.back = t.past+1, 0
	} else {
		t.past, t.back = 0, t.back+1
	}
	switch {
	case !t.isOver && t.past >= resourceTurnSamples:
		t.isOver, t.since, t.worst = true, now, value
		return 1
	case t.isOver && t.back >= resourceTurnSamples:
		t.isOver = false
		return -1
	case t.isOver && isPast && (isFloor && value < t.worst || !isFloor && value > t.worst):
		t.worst = value
	}
	return 0
}

// timedProbe runs one look at a time on a goroutine of its own, and keeps
// what the last look found and how long it took.
type timedProbe struct {
	mu        sync.Mutex
	outSince  time.Time
	took      time.Duration
	value     float64
	detail    string
	err       error
	hasLooked bool
}

// probeReading is what a probe says at a sample: what its last finished look
// found and how long it took, and how long the look still out has been out,
// zero when none is.
type probeReading struct {
	took, out time.Duration
	value     float64
	detail    string
	err       error
	hasLooked bool
}

// sample says what the probe found by now, and starts look when no look is
// out, so a look that never returns holds only its own goroutine.
func (p *timedProbe) sample(now time.Time, look func() (float64, string, error)) probeReading {
	p.mu.Lock()
	defer p.mu.Unlock()
	reading := probeReading{took: p.took, value: p.value, detail: p.detail, err: p.err, hasLooked: p.hasLooked}
	if !p.outSince.IsZero() {
		reading.out = max(now.Sub(p.outSince), 0)
		return reading
	}
	p.outSince = now
	go func() {
		began := time.Now()
		value, detail, err := look()
		took := time.Since(began)
		p.mu.Lock()
		p.outSince, p.took, p.value, p.detail, p.err, p.hasLooked = time.Time{}, took, value, detail, err, true
		p.mu.Unlock()
	}()
	return reading
}

// delay is how long a probe's look takes, in milliseconds: the last finished
// look's time, or how long the look still out has been out when that is
// longer, which tells a stall while it lasts; unread says why there is none.
func (r probeReading) delay() (float64, string) {
	switch {
	case r.out > 0 && r.out >= r.took:
		return milliseconds(r.out), ""
	case !r.hasLooked:
		return 0, "the first look is under way"
	case r.err != nil:
		return 0, r.err.Error()
	}
	return milliseconds(r.took), ""
}

func milliseconds(duration time.Duration) float64 {
	return roundTo(float64(duration)/float64(time.Millisecond), 3)
}

// roundTo rounds value to places decimal places.
func roundTo(value float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	return math.Round(value*scale) / scale
}

// latest is the watch's latest sample for the snapshot, or nil before its
// first.
func (w *resourceWatch) latest() *ResourceWatch {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.view == nil {
		return nil
	}
	view := *w.view
	view.Measures = slices.Clone(view.Measures)
	return &view
}

// keepResourceWatch samples the machine every `every` until ctx ends, after
// it has read the fleet's lines and the record of the hour before, so a
// restart neither repeats a crossing's wake nor loses its clearing. Its
// writer writes what the samples leave, on a goroutine of its own, and it
// returns once the writer has, so a stop waits for a write in progress.
func (s *Service) keepResourceWatch(ctx context.Context, every time.Duration) {
	s.restoreResourceWatch(time.Now().UTC())
	kick := make(chan struct{}, 1)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		s.keepResourceRecord(ctx, kick)
	}()
	defer func() { <-writerDone }()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		s.sampleResources(ctx, time.Now().UTC(), s.Options.Watch)
		select {
		case kick <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// restoreResourceWatch reads the fleet's lines and the record the watch kept
// before this supervisor started: its samples of the last hour, and each
// crossing still open, which stays crossed until it clears. A record that
// cannot be read starts afresh, and the board says why.
func (s *Service) restoreResourceWatch(now time.Time) {
	lines, linesErr := s.readResourceLines()
	record, err := ReadResourceRecord(s.Store.Home.State)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	w := &s.resources
	w.mu.Lock()
	w.lines = lines
	if err == nil {
		for _, sample := range record.Samples {
			if now.Sub(sample.At) < resourceHistory {
				w.samples = append(w.samples, sample)
			}
		}
		for _, crossing := range record.Crossings {
			if crossing.Cleared.IsZero() {
				if w.turns == nil {
					w.turns = map[string]*resourceTurn{}
				}
				w.turns[crossing.Key] = &resourceTurn{isOver: true, since: crossing.At, worst: crossing.Worst}
			}
			if crossing.Cleared.IsZero() || now.Sub(crossing.Cleared) < resourceHistory {
				w.crossings = append(w.crossings, crossing)
			}
		}
		for _, pending := range record.Wakes {
			w.wakes = append(w.wakes, resourceWake{key: pending.Key, detail: pending.Detail})
		}
	}
	w.mu.Unlock()
	if problems := errors.Join(linesErr, err); problems != nil {
		s.publish(problems)
	}
}

// readResourceLines reads the watch's lines from the fleet's settings, or
// their defaults beside the error when the settings cannot be read.
func (s *Service) readResourceLines() (fleetconfig.ResourceLines, error) {
	settings, err := fleetconfig.Read(s.Store.Home.Root)
	if err != nil {
		return fleetconfig.Defaults().ResourceLines, fmt.Errorf("the watch of the machine holds its measures to their default lines, since the settings cannot be read: %w", err)
	}
	return settings.ResourceLines, nil
}

// sampleResources takes one sample of the machine at now with watch's
// readers beside the dispatch's: it reads each measure, moves each against its
// line, and when one crosses or clears it, shows that on the board at once and
// leaves the writer its wake.
func (s *Service) sampleResources(ctx context.Context, now time.Time, watch *MachineWatch) {
	measures, homeDrive := s.readResourceMeasures(ctx, now, watch)
	w := &s.resources
	w.mu.Lock()
	w.homeDrive = homeDrive
	if w.turns == nil {
		w.turns = map[string]*resourceTurn{}
	}
	sample := ResourceSample{At: now, Values: map[string]float64{}}
	isTurned := false
	for i := range measures {
		measure := &measures[i]
		turn := w.turns[measure.Key]
		if turn == nil {
			turn = &resourceTurn{}
			w.turns[measure.Key] = turn
		}
		isRead := measure.Unread == ""
		if isRead {
			sample.Values[measure.Key] = measure.Value
		}
		isPast := measure.IsFloor && measure.Value < measure.Line || !measure.IsFloor && measure.Value >= measure.Line
		switch turn.take(isRead, isPast, measure.IsFloor, measure.Value, now) {
		case 1:
			isTurned = true
			w.crossings = append(w.crossings, ResourceCrossing{Key: measure.Key, Name: measure.Name, Unit: measure.Unit, Line: measure.Line, IsFloor: measure.IsFloor, At: now, Worst: measure.Value})
			w.wakes = append(w.wakes, resourceWake{key: measure.Key, detail: crossedDetail(*measure)})
		case -1:
			isTurned = true
			closed := ResourceCrossing{Key: measure.Key, Name: measure.Name, Unit: measure.Unit, Line: measure.Line, IsFloor: measure.IsFloor, At: turn.since, Worst: turn.worst, Cleared: now}
			if open := slices.IndexFunc(w.crossings, func(crossing ResourceCrossing) bool { return crossing.Key == measure.Key && crossing.Cleared.IsZero() }); open >= 0 {
				w.crossings[open] = closed
			} else {
				w.crossings = append(w.crossings, closed)
			}
			w.wakes = append(w.wakes, resourceWake{key: measure.Key, detail: clearedDetail(*measure, turn.since, turn.worst, now)})
		}
		if turn.isOver {
			measure.IsOver, measure.Since, measure.Worst = true, turn.since, turn.worst
			if open := slices.IndexFunc(w.crossings, func(crossing ResourceCrossing) bool { return crossing.Key == measure.Key && crossing.Cleared.IsZero() }); open >= 0 {
				w.crossings[open].Worst = turn.worst
			}
		} else {
			measure.Holds = ""
		}
	}
	// A crossing of a measure the watch no longer samples would stay open
	// for good, so it closes here with its wake.
	for key, turn := range w.turns {
		if slices.ContainsFunc(measures, func(measure ResourceMeasure) bool { return measure.Key == key }) {
			continue
		}
		delete(w.turns, key)
		open := slices.IndexFunc(w.crossings, func(crossing ResourceCrossing) bool { return crossing.Key == key && crossing.Cleared.IsZero() })
		if !turn.isOver || open < 0 {
			continue
		}
		isTurned = true
		w.crossings[open].Cleared, w.crossings[open].Worst = now, turn.worst
		w.wakes = append(w.wakes, resourceWake{key: key, detail: goneDetail(w.crossings[open], now)})
	}
	w.samples = append(w.samples, sample)
	w.samples = slices.DeleteFunc(w.samples, func(kept ResourceSample) bool { return now.Sub(kept.At) >= resourceHistory })
	w.crossings = slices.DeleteFunc(w.crossings, func(kept ResourceCrossing) bool {
		return !kept.Cleared.IsZero() && now.Sub(kept.Cleared) >= resourceHistory
	})
	w.view = &ResourceWatch{At: now, Measures: measures}
	w.mu.Unlock()
	if isTurned {
		s.notify()
	}
}

// readResourceMeasures reads every measure the dispatch and watch have a
// reader for at now, against the lines the watch last read, and names the key
// of the home's drive's file access.
func (s *Service) readResourceMeasures(ctx context.Context, now time.Time, watch *MachineWatch) ([]ResourceMeasure, string) {
	w := &s.resources
	w.mu.Lock()
	lines := w.lines
	w.mu.Unlock()
	dispatch := s.Options.Dispatch
	var measures []ResourceMeasure
	if dispatch != nil && dispatch.Processors != nil {
		measure := ResourceMeasure{Key: processorMeasure, Name: "Processors busy", Unit: "%", Line: lines.ProcessorBusyPercent, Holds: "every goblin's and the gate's work, which runs slower, and the scheduler starts nothing by itself while the performance cores are busy"}
		if processors, err := dispatch.Processors(); err != nil {
			measure.Unread = err.Error()
		} else {
			measure.Value = roundTo((1-processors.Free)*100, 1)
		}
		measures = append(measures, measure)
	}
	if dispatch != nil && dispatch.Memory != nil {
		measure := ResourceMeasure{Key: memoryMeasure, Name: "Free memory and commit", Unit: "GB", Line: lines.MemoryFreeGB, IsFloor: true, Holds: "new starts and resumes, which wait for room, and under the memory floor the memory guard pauses a goblin"}
		if memory, err := dispatch.Memory(); err != nil {
			measure.Unread = err.Error()
		} else {
			measure.Value = roundTo(float64(min(memory.Available, memory.CommitAvailable))/(1<<30), 2)
		}
		measures = append(measures, measure)
	}
	homeDrive := ""
	if watch != nil && watch.FileAccess != nil {
		for i, drive := range resourceDrives(fleetFolders(s.Store.Home)) {
			key := fileAccessMeasure + drive.name
			measure := ResourceMeasure{Key: key, Name: "File access on " + drive.name, Unit: "ms", Line: lines.FileAccessMS, Holds: "every git and file step of the goblins and the gate on " + drive.name}
			if i == 0 {
				homeDrive = key
				measure.Holds = "the supervisor's own reads, every git and file step of the goblins and the gate on " + drive.name + ", and the scheduler starts and resumes no goblin by itself until it clears"
			}
			folder := drive.folder
			measure.Value, measure.Unread = w.probeOf(key).sample(now, func() (float64, string, error) { return 0, "", watch.FileAccess(folder) }).delay()
			measures = append(measures, measure)
		}
	}
	if watch != nil && watch.LineWait != nil {
		measure := ResourceMeasure{Key: lineWaitMeasure, Name: "Heavy line wait", Unit: "min", Line: lines.GateWaitMinutes}
		reading := w.probeOf(lineWaitMeasure).sample(now, func() (float64, string, error) {
			wait, err := watch.LineWait(time.Now())
			return roundTo(wait.Longest.Minutes(), 1), lineWaitHolds(wait), err
		})
		switch {
		case reading.out >= resourceWatchEvery:
			measure.Unread = fmt.Sprintf("its look at the line has been out %s", reading.out.Round(time.Second))
		case !reading.hasLooked:
			measure.Unread = "the first look is under way"
		case reading.err != nil:
			measure.Unread = reading.err.Error()
		default:
			measure.Value, measure.Holds = reading.value, reading.detail
		}
		measures = append(measures, measure)
	}
	if watch != nil && watch.GateHealth != nil {
		measure := ResourceMeasure{Key: gateReplyMeasure, Name: "Gate daemon reply", Unit: "ms", Line: lines.GateReplyMS, Holds: "every gate command and step that asks the daemon, such as goblins pipeline run and respond"}
		measure.Value, measure.Unread = w.probeOf(gateReplyMeasure).sample(now, func() (float64, string, error) { return 0, "", watch.GateHealth(ctx) }).delay()
		measures = append(measures, measure)
	}
	return measures, homeDrive
}

// probeOf is the watch's probe of key, made on its first use.
func (w *resourceWatch) probeOf(key string) *timedProbe {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.probes == nil {
		w.probes = map[string]*timedProbe{}
	}
	if w.probes[key] == nil {
		w.probes[key] = &timedProbe{}
	}
	return w.probes[key]
}

// resourceDrive is one drive the fleet writes to and the folder the watch
// looks at on it.
type resourceDrive struct {
	name, folder string
}

// resourceDrives is each distinct drive of folders, in the order they first
// name it, with the first folder that names it: the home's drive first, then
// each work drive, as the disk meter shows them.
func resourceDrives(folders []disk.Folder) []resourceDrive {
	var drives []resourceDrive
	for _, folder := range folders {
		if folder.Path == "" {
			continue
		}
		name := strings.ToUpper(filepath.VolumeName(folder.Path))
		if name == "" {
			name = folder.Path
		}
		if !slices.ContainsFunc(drives, func(drive resourceDrive) bool { return drive.name == name }) {
			drives = append(drives, resourceDrive{name: name, folder: folder.Path})
		}
	}
	return drives
}

// lineWaitHolds says what the heavy line's wait holds up.
func lineWaitHolds(wait LineWait) string {
	switch wait.Waiting {
	case 0:
		return "no run: none waits in the heavy line"
	case 1:
		return "1 run waiting in the heavy line, " + wait.Who
	}
	return fmt.Sprintf("%d runs waiting in the heavy line, %s first", wait.Waiting, wait.Who)
}

// ResourceValue is a measure's value in words, as the board and the wakes
// say it.
func ResourceValue(value float64, unit string) string {
	switch unit {
	case "ms":
		switch {
		case value < 10:
			return fmt.Sprintf("%.1f ms", value)
		case value < 1000:
			return fmt.Sprintf("%.0f ms", value)
		case value < 60_000:
			return fmt.Sprintf("%.1f s", value/1000)
		}
		return (time.Duration(value) * time.Millisecond).Round(time.Second).String()
	case "%":
		return fmt.Sprintf("%.0f%%", value)
	case "GB":
		return fmt.Sprintf("%.1f GB", value)
	case "min":
		return fmt.Sprintf("%.0f min", value)
	}
	return fmt.Sprintf("%g %s", value, unit)
}

// crossedDetail is the wake for a measure that crossed its line.
func crossedDetail(measure ResourceMeasure) string {
	return fmt.Sprintf("machine_over: %s reads %s, past its %s line on %d samples in a row; it holds up %s. The board shows it until it clears, and one more wake says when. Next: goblins doctor shows the watch's last hour.",
		measure.Name, ResourceValue(measure.Value, measure.Unit), ResourceValue(measure.Line, measure.Unit), resourceTurnSamples, measure.Holds)
}

// clearedDetail is the wake for a measure back on its side of its line, or
// one that could not be read on the samples that cleared it.
func clearedDetail(measure ResourceMeasure, since time.Time, worst float64, now time.Time) string {
	reading := fmt.Sprintf("reads %s, back within its %s line", ResourceValue(measure.Value, measure.Unit), ResourceValue(measure.Line, measure.Unit))
	if measure.Unread != "" {
		reading = fmt.Sprintf("could not be read (%s), so it no longer counts as past its %s line", measure.Unread, ResourceValue(measure.Line, measure.Unit))
	}
	return fmt.Sprintf("machine_clear: %s %s on %d samples in a row, after %s past it, at worst %s.",
		measure.Name, reading, resourceTurnSamples, now.Sub(since).Round(time.Second), ResourceValue(worst, measure.Unit))
}

// goneDetail is the wake for a crossed measure the watch no longer samples,
// such as the file access of a drive the fleet no longer writes to.
func goneDetail(crossing ResourceCrossing, now time.Time) string {
	return fmt.Sprintf("machine_clear: %s is no longer watched, after %s past its %s line, at worst %s.",
		crossing.Name, now.Sub(crossing.At).Round(time.Second), ResourceValue(crossing.Line, crossing.Unit), ResourceValue(crossing.Worst, crossing.Unit))
}

// fileAccessStall says how file access on the home's drive stalls, while it
// is past its line, or is empty when it is not or is not watched: the
// scheduler starts and resumes no goblin by itself meanwhile.
func (s *Service) fileAccessStall() string {
	w := &s.resources
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.homeDrive == "" || w.view == nil {
		return ""
	}
	for _, measure := range w.view.Measures {
		if measure.Key == w.homeDrive && measure.IsOver {
			reading := "reads " + ResourceValue(measure.Value, measure.Unit)
			if measure.Unread != "" {
				reading = "is unread (" + measure.Unread + ")"
			}
			return fmt.Sprintf("%s, the home's drive, %s against its %s line", strings.ToLower(measure.Name[:1])+measure.Name[1:], reading, ResourceValue(measure.Line, measure.Unit))
		}
	}
	return ""
}

// keepResourceRecord writes what the samples leave until ctx ends: each
// wake, oldest first, at each kick, then the record goblins doctor reads, at
// a kick that took a wake off the queue, so a restart finds each crossing and
// clearing its CEO heard of, and every resourceKeepEvery, when it also reads
// the lines again. A write a stalled drive holds holds only this goroutine,
// and a stop of the supervisor, which waits for it.
func (s *Service) keepResourceRecord(ctx context.Context, kick <-chan struct{}) {
	var kept time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-kick:
		}
		hasTaken := s.writeResourceWakes()
		var linesErr error
		isDue := time.Since(kept) >= resourceKeepEvery
		if isDue {
			kept = time.Now()
			var lines fleetconfig.ResourceLines
			lines, linesErr = s.readResourceLines()
			s.resources.mu.Lock()
			s.resources.lines = lines
			s.resources.mu.Unlock()
		}
		if hasTaken || isDue {
			if err := errors.Join(linesErr, s.writeResourceRecord()); err != nil {
				s.publish(err)
			}
		}
	}
}

// writeResourceWakes raises each wake the samples left, oldest first, and
// says whether it took any off the queue. A wake that cannot be written stays
// first for the next kick, and after resourceWakeTries tries the board says
// why it was let go.
func (s *Service) writeResourceWakes() bool {
	w := &s.resources
	hasTaken := false
	for {
		w.mu.Lock()
		if len(w.wakes) == 0 {
			w.mu.Unlock()
			return hasTaken
		}
		next := w.wakes[0]
		w.mu.Unlock()
		err := raiseFleetWake(s.Store.Home.State, "machine", next.key, next.detail)
		w.mu.Lock()
		if err == nil || next.tries+1 >= resourceWakeTries {
			w.wakes = w.wakes[1:]
			hasTaken = true
		} else {
			w.wakes[0].tries++
		}
		w.mu.Unlock()
		if err != nil {
			if next.tries+1 >= resourceWakeTries {
				s.publish(fmt.Errorf("the watch of the machine could not tell the CEO %q after %d tries: %w", next.detail, resourceWakeTries, err))
			}
			return hasTaken
		}
	}
}

// writeResourceRecord writes the watch's record for goblins doctor.
func (s *Service) writeResourceRecord() error {
	w := &s.resources
	w.mu.Lock()
	record := ResourceRecord{Schema: resourceRecordSchema, EverySeconds: resourceWatchEvery.Seconds(), Samples: slices.Clone(w.samples), Crossings: slices.Clone(w.crossings)}
	if w.view != nil {
		record.Measures = slices.Clone(w.view.Measures)
	}
	for _, pending := range w.wakes {
		record.Wakes = append(record.Wakes, ResourceWake{Key: pending.key, Detail: pending.detail})
	}
	w.mu.Unlock()
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := fsx.AtomicWriteFile(ResourceRecordPath(s.Store.Home.State), data); err != nil {
		return fmt.Errorf("the watch of the machine's record cannot be written: %w", err)
	}
	return nil
}

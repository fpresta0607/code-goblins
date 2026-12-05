package supervisor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/disk"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/handoff"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/janitor"
	"github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/tickets"
	"github.com/fpresta0607/code-goblins/internal/train"
	"github.com/fpresta0607/code-goblins/internal/update"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// The fleet wakes are the ones the supervisor raises about the machine and
// the forge rather than about one goblin's screen: memory come back while
// work waits for it, and CI that finished on a goblin's pull request or went
// red on main, and pull requests that conflict or fall behind. They go
// through the wake queue like every other wake, so the CEO hears them
// however it is woken and goblins drain shows them.
const (
	fleetWakesSchema = "ceo-fleet-wakes.v1"
	// fleetWatchEvery is how often memory is read for memory_ready, the
	// cadence of the memory meter's own readings.
	fleetWatchEvery = time.Minute
	// ciPollEvery is how often GitHub is asked about CI. Every call counts
	// against the 5,000 an hour every goblin, gate and the CEO share (they
	// ran out on 2026-09-23). A poll lists PRs and main's runs once each,
	// compares open PRs in one batch, and reads details for each red run.
	ciPollEvery = 2 * time.Minute
	// ciPollSlack is how far short of ciPollEvery a reading may land and
	// still poll, since the readings come off a ticker whose jitter would
	// otherwise push every other poll a whole reading later.
	ciPollSlack = fleetWatchEvery / 2
	// memoryWakeGap is the least time between two memory wakes. ciWakeGap is
	// the least time between two wakes for one pull request, and between two
	// for one workflow on one repository's default branch, so a push that
	// turns two workflows red raises two wakes. A wake its gap holds waits
	// for the gap; it is never dropped.
	memoryWakeGap = 15 * time.Minute
	ciWakeGap     = 5 * time.Minute
	// workflowStartGrace is how long a pull request whose other checks have
	// all concluded waits for its repository's workflows to report. GitHub
	// queues them within seconds of a push, so a head none reports for by
	// then ran none: a path filter or a condition skipped them.
	workflowStartGrace = 10 * time.Minute
	// diskWakeGap is the least time between two disk wakes.
	diskWakeGap = 15 * time.Minute
	// repoWatchFor is how long a repository stays watched for its main's push
	// CI after the last goblin in it is gone, since a merge's CI usually ends
	// after the goblin that made it is retired.
	repoWatchFor = 6 * time.Hour
	// ciRecordFor is how long a pull request's reported checks are kept
	// after a live goblin last owned it open, and how long a key's last wake
	// is kept.
	ciRecordFor = 7 * 24 * time.Hour
	// ghCallTimeout bounds one gh or git call.
	ghCallTimeout = 30 * time.Second
	// failingPasses is how many passes in a row a read the supervisor makes
	// on a timer fails before the CEO hears of it. On 2026-10-08 single
	// reads timed out under the fleet's load and each woke the CEO, and
	// minutes later the same reads took about 600 ms: a read that fails once
	// is read again on the next pass.
	failingPasses = 3
)

// fleetWakes is what the fleet wakes remember between readings, in
// state/fleet-wakes.json, so a restart neither repeats a wake nor loses one.
type fleetWakes struct {
	Schema    string                  `json:"schema"`
	Progress  map[string]WorkProgress `json:"progress,omitempty"`
	Durations []CIDuration            `json:"durations,omitempty"`
	// MemoryAbove counts readings in a row with memory and commit both at or
	// above what a start of the costliest harness needs (Room.Need).
	// MemorySpent says memory_ready woke since a reading last fell under the
	// floor.
	MemoryAbove  int       `json:"memory_above,omitempty"`
	MemorySpent  bool      `json:"memory_spent,omitempty"`
	MemoryReadAt time.Time `json:"memory_read_at,omitzero"`
	// MemoryLow says the latest reading found memory or commit under the
	// floor, where every read slows and a slow one tells nothing of what
	// it reads.
	MemoryLow bool `json:"memory_low,omitempty"`
	// ProgressUnreadSince is when the passes began on which most goblins'
	// progress reads ran out of time together, zero once a pass reads one
	// and finishes at least half its reads in time, or has none to read, or
	// after a gap in the passes, and ProgressUnreadWoke
	// says the CEO was told of those passes. ProgressPassAt is when the latest
	// reading that read progress ended, by the time the machine was awake
	// through it, which tells that gap.
	ProgressUnreadSince time.Time `json:"progress_unread_since,omitzero"`
	ProgressUnreadWoke  bool      `json:"progress_unread_woke,omitempty"`
	ProgressPassAt      time.Time `json:"progress_pass_at,omitzero"`
	// IdleSince is when the scheduler first found work it could not start
	// while memory was free, for the idle wake.
	IdleSince time.Time `json:"idle_since,omitzero"`
	// HeldResumes holds, by task and the pause operation it waits on, when a
	// paused goblin whose condition had cleared was first found held back, and
	// whether the CEO was told.
	HeldResumes map[string]heldResumeSince `json:"held_resumes,omitempty"`
	// LineStallSince is when the readings in a row began that found the heavy
	// line standing still, a turn free with runs waiting and memory enough, or
	// its lock held long, and LineStallWoke says the CEO was told of them.
	LineStallSince time.Time          `json:"line_stall_since,omitzero"`
	LineStallWoke  bool               `json:"line_stall_woke,omitempty"`
	RootReadings   []rootStartReading `json:"root_readings,omitempty"`
	// LongTurnWaitsWoke names the goblins' own turns, by pid and the moment
	// they joined the line, still waiting at the latest reading that the CEO
	// was woken for as waiting longTurnWait.
	LongTurnWaitsWoke []string `json:"long_turn_waits_woke,omitempty"`
	// DiskLow says disk_low woke since a reading was last at or above the
	// disk floor.
	DiskLow bool `json:"disk_low,omitempty"`
	// GateCauses names each cause of the gate's home keeping finished runs'
	// checkouts past its retention that gate_growth woke for, until a sweep
	// finds it no more.
	GateCauses []string `json:"gate_causes,omitempty"`
	// GoblinFolders holds, by task and the generation it was first spawned
	// on, each live goblin told its folders passed goblin_disk_gb, and how
	// many sends to it failed.
	GoblinFolders map[string]folderNotice `json:"goblin_folders,omitempty"`
	// TaskSpend holds, by task and generation, each live Pi goblin told its
	// session passed the OpenRouter task stop, and how many sends failed.
	TaskSpend map[string]folderNotice `json:"task_spend,omitempty"`
	// HandleHolder names the process past the handle line the CEO was woken
	// for, by its pid and start, until a reading finds none past it.
	HandleHolder string `json:"handle_holder,omitempty"`
	// Scrawl is the Scrawl server as the latest reading found it, which the
	// next reading measures its processor use against, and ScrawlSpin the
	// spin the CEO was last woken for.
	Scrawl     ScrawlServer   `json:"scrawl,omitzero"`
	ScrawlSpin scrawlSpinWake `json:"scrawl_spin,omitzero"`
	// DefenderSince is the time Microsoft Defender's records are read from:
	// when the watch began, then an hour back of each reading.
	DefenderSince time.Time `json:"defender_since,omitzero"`
	// Checks deduplicates CI wakes by PR or awaited run URL. Hosted holds
	// the latest PR check status for the goblin's card.
	Checks map[string]reportedChecks `json:"checks,omitempty"`
	Hosted map[string]HostedChecks   `json:"hosted,omitempty"`
	// KeptOff holds, by goblin pull request, why no merge train takes it as
	// the last poll that listed it read it: a draft, or one held.
	KeptOff map[string]string `json:"kept_off,omitempty"`
	// Unstarted holds, by pull request, the head whose checks all concluded
	// before any of its repository's workflows reported, and when a poll
	// first saw that.
	Unstarted map[string]unstartedWorkflows `json:"unstarted,omitempty"`
	// Deploys holds, by pull request, how the deploy of its merge stands, as
	// the default branch's push runs said at the last poll.
	Deploys         map[string]Deployment       `json:"deploys,omitempty"`
	Health          map[string]reportedPRHealth `json:"health,omitempty"`
	BackOff         map[string]time.Time        `json:"backoff,omitempty"`
	AllowanceFloors map[string]allowanceFloor   `json:"allowance_floors,omitempty"`
	// AllowanceWalls holds, by provider and window, each session window seen
	// used up while goblins ran on it, until it renews.
	AllowanceWalls map[string]allowanceWall `json:"allowance_walls,omitempty"`
	// CodexUsedUpUntil is when the window that used up Codex's included
	// allowance renews, as the last reading that measured Codex said, and
	// zero while Codex has its allowance: until then every goblin's codex
	// guard is armed.
	CodexUsedUpUntil time.Time `json:"codex_used_up_until,omitzero"`
	// RedRuns holds, by repository, the red push runs of its main the CEO
	// was woken for.
	RedRuns map[string][]int64 `json:"red_runs,omitempty"`
	// NewestRuns holds, by repository, the newest push run of its main any
	// poll listed. It outlives the repository's watch, so a listing older
	// than one read before is known for one when the repository is watched
	// again.
	NewestRuns map[string]int64 `json:"newest_runs,omitempty"`
	// Unreadable holds, by repository, why its CI could not be read on its
	// last poll.
	Unreadable map[string]unreadableRepo `json:"unreadable,omitempty"`
	// PRUnread holds, by repository, why the health of its listed pull
	// requests was not all read on its last poll.
	PRUnread       map[string]unreadPRs     `json:"pr_unread,omitempty"`
	OverlapPolled  map[string]time.Time     `json:"overlap_polled,omitempty"`
	OverlapUnread  map[string]string        `json:"overlap_unread,omitempty"`
	OverlapNotices map[string]overlapNotice `json:"overlap_notices,omitempty"`
	// Failing counts, by read, the passes in a row on which a read failed,
	// until a pass reads it again: the overlap read of a repository, an
	// awaited run, the account gh works as for a merge train, a repository's
	// origin, a goblin's progress, a paused goblin's condition, and the pull
	// request a queued row waits on.
	Failing map[string]int `json:"failing,omitempty"`
	// SharedRaised holds, by shared service, the next step (wait or ask) its
	// outage last woke the CEO with for the goblins waiting on it, SharedTold
	// the goblins the CEO was asked to tell, once, that a service they wait
	// on is usable again, and SharedNext the next step each service's last
	// reading gave.
	SharedRaised map[string]string   `json:"shared_raised,omitempty"`
	SharedTold   map[string][]string `json:"shared_told,omitempty"`
	SharedNext   map[string]string   `json:"shared_next,omitempty"`
	// SameArea holds, by task, the teammates' open work each live goblin's
	// area meets, for its card.
	SameArea map[string]sameArea `json:"same_area,omitempty"`
	// Repos holds each repository watched and when a live goblin was last
	// seen working in it.
	Repos    map[string]time.Time `json:"repos,omitempty"`
	CIPolled time.Time            `json:"ci_polled,omitzero"`
	// CloudPolled is when the tasks at cloud places were last read.
	CloudPolled time.Time `json:"cloud_polled,omitzero"`
	// Woke holds when each key last woke the CEO.
	Woke map[string]time.Time `json:"woke,omitempty"`
	// Scheduled holds, by rule, the scheduled ask's last run.
	Scheduled map[string]ScheduledRun `json:"scheduled,omitempty"`
}

// reportedChecks records the last CI result reported for a PR or awaited run.
// Only completion signatures start with the head followed by "|", which
// lets the scheduler distinguish a completion from an incomplete rollup.
// For an open PR, At tracks when a live goblin last owned it.
type reportedChecks struct {
	Signature  string    `json:"signature"`
	At         time.Time `json:"at"`
	ReportedAt time.Time `json:"reported_at,omitzero"`
}

// unstartedWorkflows is a pull request head none of whose workflows has
// reported, and when a poll first found its other checks all concluded.
type unstartedWorkflows struct {
	Head  string    `json:"head"`
	Since time.Time `json:"since"`
}

// unreadableRepo is the failure a repository's last poll met, on how many
// polls in a row it was met, and whether the CEO was woken for it.
type unreadableRepo struct {
	Failure string `json:"failure"`
	Polls   int    `json:"polls,omitempty"`
	Woke    bool   `json:"woke,omitempty"`
}

func fleetWakesPath(stateDir string) string {
	return filepath.Join(stateDir, "fleet-wakes.json")
}

// readFleetWakes reads what the fleet wakes remember. A missing record is a
// fresh start; one that cannot be read is also started afresh, and the error
// says so, since a lost record can repeat a wake it already raised.
func readFleetWakes(stateDir string) (fleetWakes, error) {
	fresh := fleetWakes{Schema: fleetWakesSchema}
	data, err := fsx.ReadFile(fleetWakesPath(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return fresh, nil
	}
	if err != nil {
		return fresh, fmt.Errorf("fleet wakes: %w", err)
	}
	var w fleetWakes
	if err := json.Unmarshal(data, &w); err != nil || w.Schema != fleetWakesSchema {
		return fresh, fmt.Errorf("fleet wakes: %s is unreadable and starts afresh", fleetWakesPath(stateDir))
	}
	return w, nil
}

func writeFleetWakes(stateDir string, w fleetWakes) error {
	w.Schema = fleetWakesSchema
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(fleetWakesPath(stateDir), data)
}

// due reports whether key may wake the CEO again at now.
func (w *fleetWakes) due(key string, gap time.Duration, now time.Time) bool {
	last, ok := w.Woke[key]
	return !ok || now.Sub(last) >= gap
}

func (w *fleetWakes) woke(key string, now time.Time) {
	if w.Woke == nil {
		w.Woke = map[string]time.Time{}
	}
	w.Woke[key] = now
}

// failing counts one more pass in a row on which the read named read failed
// with err, or forgets the read on a pass err is nil, and returns err once
// the read has failed failingPasses passes in a row, nil before.
func (w *fleetWakes) failing(read string, err error) error {
	if err == nil {
		delete(w.Failing, read)
		return nil
	}
	if w.Failing == nil {
		w.Failing = map[string]int{}
	}
	w.Failing[read]++
	if w.Failing[read] < failingPasses {
		return nil
	}
	return err
}

// stillFailing forgets each read named prefix and an id that is not in
// failed, the reads of that name which failed at this pass: one the pass
// read, or no longer makes, has no run of failing passes.
func (w *fleetWakes) stillFailing(prefix string, failed map[string]bool) {
	maps.DeleteFunc(w.Failing, func(read string, _ int) bool {
		id, isNamed := strings.CutPrefix(read, prefix)
		return isNamed && !failed[id]
	})
}

// keepFleetWakes reads memory every fleetWatchEvery and CI every ciPollEvery
// until ctx ends. It runs apart from the supervisor's loop, since a GitHub
// call can take seconds, and each reading hands what went wrong to the
// recovery cycle itself.
func (s *Service) keepFleetWakes(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		_ = s.checkFleet(ctx, time.Now().UTC())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// machineClocks reads the machine's wall clock and how long it has been awake.
func machineClocks() (time.Time, time.Duration) {
	return time.Now(), awakeTime()
}

// checkFleet takes one memory reading and, when it is due, one CI poll. A
// supervisor that reads neither writes nothing. It returns what went wrong
// and hands it to the recovery cycle, which shows it on the board: what this
// reading met once, however many readings met it, and each repository whose
// CI cannot be read at every cycle until a poll reads it again.
func (s *Service) checkFleet(ctx context.Context, now time.Time) error {
	if (s.Options.Dispatch == nil || s.Options.Dispatch.Memory == nil && s.Options.Dispatch.LongTurnWaits == nil) && s.Options.CI == nil && s.Options.Progress == nil && s.Options.Defender == nil && s.Options.Shared == nil && s.Options.Tree == nil && s.Options.Zone == nil && s.Options.CEO == nil && s.Options.CloudPlaces == nil {
		return nil
	}
	clocks := s.Options.Clocks
	if clocks == nil {
		clocks = machineClocks
	}
	readingStarted, awakeStarted := clocks()
	currentTime := func() time.Time {
		wall, _ := clocks()
		return now.Add(wall.Sub(readingStarted))
	}
	stateDir := s.Store.Home.State
	w, readErr := readFleetWakes(stateDir)
	err := errors.Join(readErr, s.pauseAtAllowanceFloor(ctx, &w, now), s.pollCI(ctx, &w, now, currentTime))
	err = errors.Join(err, s.reconcilePreparedWaits(ctx, &w, now))
	err = errors.Join(err, s.checkMemory(ctx, &w, now), s.checkHandles(&w, now), s.checkDisk(&w, now), s.checkGateGrowth(&w, now), s.checkGoblinFolders(ctx, &w), s.checkTaskSpend(ctx, &w), s.checkLongTurnWaits(&w, now), s.checkProgress(ctx, &w, now), s.checkDefender(ctx, &w, now), s.checkCEOWaits(&w, now), s.checkSharedServices(ctx, &w, now), s.checkRepeatedCalls(ctx, &w), s.checkScheduledAsks(&w, now), s.checkDefaultAnswers(ctx, &w, now), s.checkCloudPlaces(ctx, &w, now))
	w.RootReadings = s.currentRootReadings()
	// The reading's end is its start and the time the machine was awake
	// through it: a sleep that fell inside the reading, in its progress probe
	// or a read after it, is a gap in the passes as one between readings is,
	// while a reading that is only slow is not (#2053).
	if s.Options.Progress != nil {
		_, awakeEnded := clocks()
		w.ProgressPassAt = now.Add(awakeEnded - awakeStarted)
	}
	err = errors.Join(err, writeFleetWakes(stateDir, w))
	var unreadable error
	if s.Options.CI != nil {
		repos := make([]string, 0, len(w.Unreadable))
		for repo := range w.Unreadable {
			repos = append(repos, repo)
		}
		sort.Strings(repos)
		for _, repo := range repos {
			unreadable = errors.Join(unreadable, errors.New(w.Unreadable[repo].Failure))
		}
		for _, repo := range slices.Sorted(maps.Keys(w.PRUnread)) {
			unreadable = errors.Join(unreadable, errors.New(w.PRUnread[repo].Failure))
		}
		for _, repo := range slices.Sorted(maps.Keys(w.OverlapUnread)) {
			unreadable = errors.Join(unreadable, errors.New(w.OverlapUnread[repo]))
		}
	}
	s.mu.Lock()
	if err != nil && (s.fleetErr == nil || !strings.Contains(s.fleetErr.Error(), err.Error())) {
		s.fleetErr = errors.Join(s.fleetErr, err)
	}
	s.ciUnreadable = unreadable
	s.mu.Unlock()
	return errors.Join(err, unreadable)
}

// checkMemory raises memory_ready once memory and commit both read at or
// above what a start of the costliest harness needs on two readings in a row
// while work waits for
// memory: a queued task a Start could start now, or a live goblin whose latest
// report is a wait on memory, and a new goblin would still leave the
// machine's heavy line its next floor. It wakes once per crossing: not
// again until a reading falls under the floor and crosses back, and never
// twice within memoryWakeGap. A reading under the floor schedules nothing:
// the memory guard (guardMemory) pauses a goblin at it.
// Every check first plans the comeback for this sign-in, before memory is
// read, so a sign-in that never reaches the floor still records itself; a
// planning error is reported and the rest of the check still runs. Each
// reading at or above the floor then reads the machine's heavy line once and
// takes the comeback's next step after a restart, and while anything waits to
// come back nothing else starts by itself and memory_ready waits.
func (s *Service) checkMemory(ctx context.Context, w *fleetWakes, now time.Time) error {
	w.MemoryLow = false
	heldResumes := w.HeldResumes
	w.HeldResumes = nil
	dispatch := s.Options.Dispatch
	if dispatch == nil || dispatch.Memory == nil {
		return nil
	}
	var planningErr error
	if s.Options.Comeback != nil && !s.Options.Example {
		var isNewPlan bool
		s.comeback.Lock()
		_, isNewPlan, planningErr = s.planComeback(now)
		s.comeback.Unlock()
		if isNewPlan {
			w.MemoryAbove = 0
		}
	}
	memory, err := dispatch.Memory()
	if err != nil {
		// No reading is no evidence either way: the next two decide.
		w.MemoryAbove = 0
		w.LineStallSince, w.LineStallWoke = time.Time{}, false
		return planningErr
	}
	if err := s.keepPools(memory, now); err != nil {
		s.publish(err)
	}
	// While the fleet stops for the PC's restart, nothing pauses at the
	// floor, comes back or starts by itself, and its readings count for
	// nothing once a restart that stopped short is over.
	s.starts.Lock()
	isRestarting := s.isStoppingFleet()
	s.starts.Unlock()
	if isRestarting {
		w.MemoryAbove = 0
		w.LineStallSince, w.LineStallWoke = time.Time{}, false
		return planningErr
	}
	if w.MemoryReadAt.IsZero() || now.Sub(w.MemoryReadAt) > 2*fleetWatchEvery || !now.After(w.MemoryReadAt) {
		w.MemoryAbove = 0
		w.LineStallSince, w.LineStallWoke = time.Time{}, false
	}
	w.MemoryReadAt = now
	low := min(memory.Available, memory.CommitAvailable)
	// Only a reading that schedules keeps the idle clock running, and only
	// one that schedules says what the scheduler did.
	idleSince := w.IdleSince
	w.IdleSince = time.Time{}
	var scheduled *Scheduling
	defer func() { s.setScheduling(scheduled) }()
	// A floor or a record that cannot be read leaves nothing admitted: no
	// default stands in for it.
	floor, err := MachineMemoryFloor(s.Store.Home)
	if err != nil {
		w.MemoryAbove = 0
		w.LineStallSince, w.LineStallWoke = time.Time{}, false
		return errors.Join(planningErr, err)
	}
	if low < floor {
		w.MemorySpent, w.MemoryAbove, w.MemoryLow = false, 0, true
		w.LineStallSince, w.LineStallWoke = time.Time{}, false
		return planningErr
	}
	room, err := s.room(now)
	if err != nil {
		w.MemoryAbove = 0
		w.LineStallSince, w.LineStallWoke = time.Time{}, false
		return errors.Join(planningErr, err)
	}
	stallErr := s.checkLineStall(w, memory, now)
	if low < room.Need(room.costliest()) {
		w.MemoryAbove = 0
	} else {
		w.MemoryAbove++
	}
	// An update of this home that installs is about to stop this supervisor
	// and swap the programs a start runs a terminal from, and the command a
	// start would dispatch is refused meanwhile, so nothing comes back or
	// starts by itself at this reading.
	if update.Installing(s.Store.Home.State) {
		return errors.Join(planningErr, stallErr)
	}
	lineRoom, lineErr := s.heavyLineRoom(w, memory)
	hold := lineRoom.Hold
	// While file access on the home's drive stalls, every start and resume
	// would stall with it, so none begins by itself (#3214).
	fileStall := s.fileAccessStall()
	// What a restart ended comes back before anything else starts by itself, and no
	// memory wake offers its room to other work while it does.
	if planningErr == nil {
		if isComing, err := s.comeBack(memory, w, cmp.Or(fileStall, hold)); isComing || err != nil {
			return errors.Join(lineErr, stallErr, err)
		}
	}
	planningErr = errors.Join(planningErr, lineErr, stallErr)
	w.HeldResumes = heldResumes
	scheduled, err = s.schedule(ctx, now, w, memory, room, hold)
	if err != nil {
		return errors.Join(planningErr, err)
	}
	if scheduled != nil && !scheduled.isWaitingForRoom {
		w.IdleSince = idleSince
		if err := s.wakeWhenStalled(w, scheduled, memory, now); err != nil {
			return errors.Join(planningErr, err)
		}
	}
	// Memory a new goblin would take from the heavy line's next floor is the
	// test slots', so memory_ready offers it to nothing.
	if hold != "" || w.MemoryAbove < 2 || w.MemorySpent || !w.due("memory", memoryWakeGap, now) {
		return planningErr
	}
	queued, waiting := memoryWork(s.Store.Home, s.finishedWork(), s.rowReading(now, &memory))
	if len(queued) == 0 && len(waiting) == 0 {
		return planningErr
	}
	if err := raiseFleetWake(s.Store.Home.State, "memory", "memory", memoryReadyDetail(memory, room.Need(room.costliest()), lineRoom, queued, waiting)); err != nil {
		return errors.Join(planningErr, err)
	}
	w.MemorySpent = true
	w.woke("memory", now)
	return planningErr
}

// lineStallAfter is how long the heavy line stands still, a turn free with
// runs waiting and memory enough, or its lock held long, before the CEO is
// woken: longer than any run takes to see its turn and take it.
const lineStallAfter = 5 * time.Minute

// checkLineStall wakes the CEO once when the readings in a row have found the
// heavy line standing still for lineStallAfter, as on 2026-11-11 when one
// process kept the line's lock for over 40 minutes while goblins gate turns read
// "turn: free" (#2377), or one keeps it with nobody in line or the only turn
// held, when no run can join the line or give its turn back (#2433). It wakes
// again only after a reading finds the line moving, waiting on memory or a
// turn with the lock not held long, or unread.
func (s *Service) checkLineStall(w *fleetWakes, memory Memory, now time.Time) error {
	dispatch := s.Options.Dispatch
	if dispatch == nil || dispatch.LineStall == nil {
		return nil
	}
	stall, err := dispatch.LineStall(memory)
	if err != nil {
		err = fmt.Errorf("the machine's heavy line cannot be read for a stall, so none is told: %w", err)
	}
	if err = w.failing("line-stall", err); err != nil || stall == "" {
		w.LineStallSince, w.LineStallWoke = time.Time{}, false
		return err
	}
	if w.LineStallSince.IsZero() {
		w.LineStallSince = now
	}
	if w.LineStallWoke || now.Sub(w.LineStallSince) < lineStallAfter {
		return nil
	}
	detail := fmt.Sprintf("heavy_line_stalled: for %s the machine's heavy line has had %s, and no run took the turn. Next: goblins gate turns names who waits and any lock held long; a lock's owner is ended by its pid once its run is known stuck.", now.Sub(w.LineStallSince).Round(time.Minute), stall)
	if err := raiseFleetWake(s.Store.Home.State, "idle", "heavy-line", detail); err != nil {
		return err
	}
	w.LineStallWoke = true
	return nil
}

// checkLongTurnWaits wakes the CEO once for each goblin's own turn that has
// waited in the machine's heavy line longTurnWait, naming the run and its task,
// so a turn that starves is told rather than found. A reading that fails
// forgets none it woke for.
func (s *Service) checkLongTurnWaits(w *fleetWakes, now time.Time) error {
	dispatch := s.Options.Dispatch
	if dispatch == nil || dispatch.LongTurnWaits == nil {
		return nil
	}
	runs, err := dispatch.LongTurnWaits(now)
	if err != nil {
		return w.failing("long-turn-waits", fmt.Errorf("the machine's heavy line cannot be read for turns waiting long, so none is told: %w", err))
	}
	w.failing("long-turn-waits", nil)
	var woken []string
	for _, run := range runs {
		key := fmt.Sprintf("%d@%s", run.PID, run.Since.UTC().Format(time.RFC3339Nano))
		if !slices.Contains(w.LongTurnWaitsWoke, key) {
			detail := fmt.Sprintf("heavy_line_turn_waits: %s (pid %d) has waited %s in the machine's heavy line for its own turn. Next: goblins gate turns says what stands ahead of it and what holds the turns.", run.Who, run.PID, now.Sub(run.Since).Round(time.Minute))
			if err := raiseFleetWake(s.Store.Home.State, "idle", "heavy-line-turn-wait", detail); err != nil {
				return err
			}
			w.LongTurnWaitsWoke = append(w.LongTurnWaitsWoke, key)
		}
		woken = append(woken, key)
	}
	w.LongTurnWaitsWoke = woken
	return nil
}

// checkDisk wakes the CEO once when the home's drive falls under the mark the
// CEO is woken at, with the free space, the floor and what the janitor last
// found. It wakes again only after a reading is back at or above the floor
// and falls under the mark again, and never twice within diskWakeGap.
func (s *Service) checkDisk(w *fleetWakes, now time.Time) error {
	dispatch := s.Options.Dispatch
	if dispatch == nil || dispatch.Disk == nil {
		return nil
	}
	reading, err := dispatch.Disk()
	if err != nil {
		return nil
	}
	if reading.Free >= reading.Floor {
		w.DiskLow = false
		return nil
	}
	if reading.Free >= reading.Wake || w.DiskLow || !w.due("disk", diskWakeGap, now) {
		return nil
	}
	if err := raiseFleetWake(s.Store.Home.State, "disk", "disk", diskLowDetail(s.Store.Home, reading, now)); err != nil {
		return err
	}
	w.DiskLow = true
	w.woke("disk", now)
	return nil
}

// diskLowDetail is the disk wake's text: the free space against the floor and
// the mark, what the home and the gate's home hold, the largest bucket, and
// what the janitor last did.
func diskLowDetail(h home.Home, reading Disk, now time.Time) string {
	detail := fmt.Sprintf("disk_low: free disk on %s is %.1f GB, under the %.0f GB mark; no goblin or gate test run starts under the %.0f GB floor.", reading.Drive, disk.GB(reading.Free), disk.GB(reading.Wake), disk.GB(reading.Floor))
	if record, err := janitor.ReadRecord(h.State); err == nil {
		b := record.Buckets
		detail += fmt.Sprintf(" The home holds %.1f GB: worktrees %.1f, scratch %.1f, caches %.1f, state %.1f, data %.1f, bin %.1f; the janitor last swept %s ago and freed %.1f GB.",
			disk.GB(uint64(b.Total())), disk.GB(uint64(janitor.Sum(b.Worktrees))), disk.GB(uint64(janitor.Sum(b.Scratch))), disk.GB(uint64(janitor.Sum(b.Caches))), disk.GB(uint64(b.State)), disk.GB(uint64(b.Data)), disk.GB(uint64(b.Bin)), now.Sub(record.Time).Round(time.Minute), disk.GB(uint64(record.Freed())))
		if record.Gate != nil {
			detail += fmt.Sprintf(" The gate's home at %s holds %.1f GB.", strings.Join(record.Gate.Folders, " and "), disk.GB(uint64(record.Gate.Bytes)))
		}
		if name, bytes := largestBucket(record); bytes > 0 {
			detail += fmt.Sprintf(" The largest bucket is %s, at %.1f GB.", name, disk.GB(uint64(bytes)))
		}
	}
	return detail + " Next: goblins runtime names every bucket and Docker's share; clean up finished goblins with goblins cleanup, and put the caches and Docker beyond the home to the Overlord, whose they are."
}

// largestBucket is the bucket the sweep measured that holds the most, the
// verification store and the gate's home among them, named as goblins
// runtime's table names it.
func largestBucket(record janitor.Record) (name string, bytes int64) {
	consider := func(candidate string, size int64) {
		if size > bytes {
			name, bytes = candidate, size
		}
	}
	b := record.Buckets
	for _, group := range []struct {
		prefix, suffix string
		sizes          map[string]int64
	}{{"task ", " worktrees", b.Worktrees}, {"task ", " scratch", b.Scratch}, {`caches\`, "", b.Caches}} {
		for _, key := range slices.Sorted(maps.Keys(group.sizes)) {
			consider(group.prefix+key+group.suffix, group.sizes[key])
		}
	}
	consider("bin", b.Bin)
	consider("state", b.State)
	consider("data", b.Data)
	consider("the verification store", b.Verification)
	if record.Gate != nil {
		consider("the gate's home", record.Gate.Bytes)
	}
	return name, bytes
}

// memoryWork is the work waiting on memory: the queued tasks a Start could
// start at reading, top of the queue first, which leaves out a task whose
// start is under way, and the live goblins whose latest report is a wait on
// memory.
func memoryWork(h home.Home, finished *finishedWork, reading rowReading) (queued, waiting []string) {
	queued = startableQueued(h, finished, reading)
	for _, meta := range liveTasks(h.State) {
		if waitsOn(h.State, meta, "memory") {
			waiting = append(waiting, meta.ID)
		}
	}
	return queued, waiting
}

// waitsOn reports whether the task meta names waits on target now. Its
// lifecycle record of its current generation says so first, whatever an older
// report said: a paused task waits on what its pause in force names, and a
// task being changed or already over waits on nothing. No record of this
// generation, or a paused one that names no condition, says nothing, so the
// task's latest report is the only evidence there is, and missing evidence
// never drops a real waiter.
func waitsOn(stateDir string, meta state.TaskMeta, target string) bool {
	if record, err := state.ReadLifecycle(stateDir, meta.ID); err == nil && record.Generation == meta.SpawnGen {
		switch record.Phase {
		case "paused":
			if record.Pause != nil {
				return record.Pause.Reason == target
			}
		case "pausing", "resuming", "stopping", "stopped", "done", "failed":
			return false
		}
	}
	lines, _ := state.TailStatus(stateDir, meta.ID, 200)
	_, report := latestReport(lines, spawnTime(meta.SpawnGen))
	return strings.HasPrefix(report, "waiting on "+target+": ")
}

// queuedCandidates names the queued work in queue order: each structured row
// under ## Queued, then each brief no row names and nothing dispatched.
func queuedCandidates(h home.Home) []string {
	var candidates []string
	if backlog, err := fleet.ReadBacklog(h); err == nil {
		for _, row := range backlog.Queued {
			if row.Structured && state.ValidTaskID(row.ID) == nil {
				candidates = append(candidates, row.ID)
			}
		}
	}
	for _, task := range queuedBriefs(h, diskBriefs) {
		if !slices.Contains(candidates, task.ID) {
			candidates = append(candidates, task.ID)
		}
	}
	return candidates
}

// liveTasks reads every live task record in stateDir, in name order.
func liveTasks(stateDir string) []state.TaskMeta {
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return nil
	}
	var tasks []state.TaskMeta
	for _, entry := range entries {
		id, isMeta := strings.CutSuffix(entry.Name(), ".meta")
		if entry.IsDir() || !isMeta || state.ValidTaskID(id) != nil {
			continue
		}
		if meta, err := state.ReadTaskMeta(stateDir, id); err == nil {
			tasks = append(tasks, meta)
		}
	}
	return tasks
}

// inProgressOrder reads every live task record in h in the board's In
// progress order, top first: the Overlord's attention order, then the
// goblins he has not placed, in name order. An attention order that cannot
// be read leaves them in name order and is returned beside them.
func inProgressOrder(h home.Home) ([]state.TaskMeta, error) {
	tasks := liveTasks(h.State)
	attention, err := fleet.ReadAttention(h)
	fleet.SortByAttention(tasks, attention, func(meta state.TaskMeta) string { return meta.ID })
	return tasks, err
}

// memoryReadyDetail is the memory_ready wake, which names the free memory a
// start needs, the floor it kept for the heavy line's next test run and how
// many runs wait there, the rule it woke by, and says what to do next. On
// 2026-11-11 a wake that named only the free memory a start needs read as a
// start the line refused (#2369).
func memoryReadyDetail(memory Memory, need uint64, room LineRoom, queued, waiting []string) string {
	var next []string
	if len(queued) > 0 {
		step := "dispatch the next queued task, " + queued[0]
		if len(queued) > 1 {
			step += " (also startable: " + strings.Join(queued[1:min(len(queued), 4)], ", ") + ")"
		}
		next = append(next, step)
	}
	if len(waiting) > 0 {
		next = append(next, "tell "+strings.Join(waiting, ", ")+" that the memory its heavy work waits on is free")
	}
	kept := ""
	if room.Floor > 0 {
		runs := fmt.Sprintf("%d runs", room.Waiting)
		if room.Waiting == 1 {
			runs = "1 run"
		}
		kept = fmt.Sprintf(", and they keep the next test run's %.1f GB floor and 1 GB for a new goblin, with %s waiting in the test line", gigabytes(room.Floor), runs)
	}
	return fmt.Sprintf("memory_ready: %.1f GB of memory and %.1f GB of commit are free, both at or above the %.1f GB a start needs on two readings in a row%s; next: %s",
		gigabytes(memory.Available), gigabytes(memory.CommitAvailable), gigabytes(need), kept, strings.Join(next, ", and "))
}

// gigabytes rounds bytes down to a tenth of a gigabyte, so memory just under
// a mark never reads as the mark itself.
func gigabytes(bytes uint64) float64 {
	return math.Floor(float64(bytes)/(1<<30)*10) / 10
}

// raiseFleetWake appends one wake and publishes its episode, the way every
// other wake reaches the CEO.
func raiseFleetWake(stateDir, kind, key, detail string) error {
	if _, err := wake.Append(stateDir, kind, key, detail); err != nil {
		return err
	}
	_, err := wake.PublishEpisode(stateDir)
	return err
}

// ciGoblin is a live goblin whose pull requests' CI is watched: its
// repository, the branch its worktree has checked out, the branches its
// worktrees had checked out before, and the pull requests it recorded or
// reported.
type ciGoblin struct {
	id, repo, branch string
	held             []string
	pullRequests     []string
	// target is the ref the goblin's pull request targets, as a local remote
	// and branch, such as fork/main. It is read from the pull request's own
	// base and repository, never from the branch's tracking ref, which is the
	// published feature itself and would erase the whole real change.
	target string
	// targetUnread names the pull request whose base could not be read, so the
	// overlap read says it could not be measured instead of using another base.
	targetUnread string
	meta         state.TaskMeta
}

// pollCI asks GitHub, every ciPollEvery, about the open pull requests of the
// repositories live goblins work in and about their main's push CI, and
// raises ci_finished for each goblin pull request whose checks have all
// concluded since it was last reported, for each red push run of main, and
// pr_health for each conflicting or behind pull request head.
// A repository with no origin remote is a local one, and one whose origin is
// a path or a host GitHub does not serve is hosted elsewhere: neither has CI
// here to read, so neither is asked of GitHub and neither is answered with
// gh's sign-in advice. One whose directory is gone, one that is no Git
// checkout, one that is only a folder inside another repository, one git
// refuses to read, and one whose origin names a GitHub host but no repository
// are reported with what repairs them, since GitHub is what would otherwise be
// read. One whose origin git did
// not answer for is asked again on the next poll, and is an error once that
// failed failingPasses polls in a row.
// One with an origin whose CI cannot be read is remembered in w.Unreadable
// until a poll reads it again, and raises ci_unreadable; one whose pull
// request health is not all read is remembered in w.PRUnread and raises
// pr_unread. A poll the supervisor's stop cuts short leaves both as they
// were.
func (s *Service) pollCI(ctx context.Context, w *fleetWakes, now time.Time, currentTime func() time.Time) error {
	runner := s.Options.CI
	if runner == nil || s.Options.GitHub == nil || now.Sub(w.CIPolled) < ciPollEvery-ciPollSlack {
		return nil
	}
	w.CIPolled = now
	goblins := ciGoblins(ctx, runner, s.Store.Home.State)
	settings, settingsErr := fleetconfig.Read(s.Store.Home.Root)
	owners := &fleetOwners{named: settings.GitHubOwners}
	errs := errors.Join(settingsErr, s.pollAwaitedRuns(ctx, w, now))
	repos := w.watch(goblins, now)
	for _, repo := range repos {
		if currentTime().Before(w.BackOff[repo]) {
			continue
		}
		delete(w.BackOff, repo)
		// The checkout comes before its origin: git answers from the nearest
		// repository above a directory as well as from the one in it, so a
		// checkout that moved leaving its old path inside another checkout
		// would otherwise be read, and polled, as that other project.
		root, refusal, rootErr := checkoutRoot(ctx, runner, repo)
		if ctx.Err() != nil {
			return errs
		}
		if rootErr != nil {
			if _, statErr := os.Stat(repo); errors.Is(statErr, os.ErrNotExist) {
				failure := fmt.Errorf("ci wakes: checkout %s is missing", repo)
				errs = errors.Join(errs, reportUnreadable(s.Store.Home.State, w, repo, failure, "restore the checkout at its recorded path or correct the project path", now))
				delete(w.Failing, "origin:"+repo)
			} else {
				failure := fmt.Errorf("ci wakes: read the checkout of %s: %s", repo, redact(rootErr.Error()))
				errs = errors.Join(errs, reportUnreadable(s.Store.Home.State, w, repo, failure, "check the checkout's Git repository, its ownership and its access", now))
			}
			continue
		}
		if refusal != nil {
			failure := fmt.Errorf("ci wakes: read the checkout of %s: %s", repo, refusal.Error())
			errs = errors.Join(errs, reportUnreadable(s.Store.Home.State, w, repo, failure, "check the checkout's Git repository, its ownership and its access", now))
			continue
		}
		if root == "" {
			failure := fmt.Errorf("ci wakes: %s is not a Git checkout", repo)
			errs = errors.Join(errs, reportUnreadable(s.Store.Home.State, w, repo, failure, "restore the checkout at its recorded path or correct the project path", now))
			continue
		}
		if !fsx.SamePath(root, repo) {
			failure := fmt.Errorf("ci wakes: %s is not a checkout of its own, only a folder inside the repository at %s", repo, root)
			errs = errors.Join(errs, reportUnreadable(s.Store.Home.State, w, repo, failure, "restore the checkout at its recorded path or correct the project path", now))
			continue
		}
		probe, cancel := context.WithTimeout(ctx, ghCallTimeout)
		origin, err := runner.Run(probe, execx.Request{Dir: repo, Name: "git", Args: []string{"config", "--get", "remote.origin.url"}})
		cancel()
		if ctx.Err() != nil {
			return errs
		}
		if err != nil {
			errs = errors.Join(errs, w.failing("origin:"+repo, fmt.Errorf("ci wakes: read the origin of %s: %s", repo, redact(err.Error()))))
			continue
		}
		delete(w.Failing, "origin:"+repo)
		// git config --get exits 1 with nothing to say when the key is not set,
		// which is a local repository; every other non-zero exit is the
		// checkout's own.
		if origin.ExitCode != 0 && (origin.ExitCode != 1 || strings.TrimSpace(string(origin.Stderr)) != "") {
			failure := fmt.Errorf("ci wakes: read the origin of %s: git config exited %d: %s", repo, origin.ExitCode, bounded(redact(strings.TrimSpace(string(origin.Stderr))), 300))
			errs = errors.Join(errs, reportUnreadable(s.Store.Home.State, w, repo, failure, "repair the checkout's Git configuration", now))
			continue
		}
		if origin.ExitCode != 0 {
			forgetUnreadable(w, repo)
			continue
		}
		remote := strings.TrimSpace(string(origin.Stdout))
		host, _, hasRemote := githubapi.SplitRemote(remote)
		// A repository with no origin, one kept on this machine and one hosted
		// outside GitHub have no CI here to read, so GitHub is asked nothing
		// about them and gh's sign-in advice is never given for one of them. An
		// origin git reads as none of its forms but whose host is GitHub's is a
		// broken origin of this monitor's own, reported below rather than
		// forgotten as a repository kept elsewhere.
		if !githubapi.IsGitHubHost(host) && (hasRemote || !namesGitHubHost(remote)) {
			forgetUnreadable(w, repo)
			continue
		}
		// A remote that names a GitHub host but no repository is a checkout
		// whose origin is broken, which is reported rather than read as a
		// repository that is merely somewhere else.
		slug, isSlug := githubapi.RemoteRepository(remote)
		if !isSlug {
			failure := fmt.Errorf("ci wakes: the origin of %s names no repository", repo)
			errs = errors.Join(errs, reportUnreadable(s.Store.Home.State, w, repo, failure, "set origin to the repository's own URL", now))
			continue
		}
		var mine []ciGoblin
		for _, goblin := range goblins {
			if fsx.SamePath(goblin.repo, repo) {
				mine = append(mine, goblin)
			}
		}
		hold := githubHold{state: w, repo: repo, now: currentTime}
		github := s.Options.GitHub.Guarded(hold)
		pollRunner := githubPollRunner{commands: runner, hold: hold}
		handedOff := handedOffGoblins(s.Store.Home.State, mine)
		listed, pullsUnreadable, pullsErr := pollPullRequests(ctx, runner, github, slug, s.Store.Home.State, w, repo, mine, handedOff, owners, now)
		// A record that cannot be read starts no train, which runTrain
		// reports; here it only words why a pull request waits.
		manifest, _, _ := project.LoadForCheckout(s.Store.Home.Data, repo)
		for i := range listed {
			listed[i].LandsHeld = manifest.Delivery.PullRequestsLandHeld
		}
		if listed != nil {
			w.recordKeptOff(mine, listed)
			errs = errors.Join(errs, s.sightCloudWork(ctx, github, w, repo, mine, handedOff, listed, owners, now))
		}
		mainUnreadable, mainErr := pollMain(ctx, runner, github, slug, s.Store.Home.State, w, repo, now, s.fileFoundRoot)
		// A refusal one of these reads met holds the overlap read and the
		// train as it holds the next polls: the hold refused the train's read
		// of the account gh works as on 2026-10-17 (#1085) and the overlap
		// read's page (#1160), and each counted as a failing read.
		var overlapErr, trainErr error
		if !currentTime().Before(w.BackOff[repo]) {
			overlapErr = s.pollOverlaps(ctx, runner, github, w, repo, mine, currentTime)
		}
		if !currentTime().Before(w.BackOff[repo]) {
			trainErr = s.runTrain(ctx, pollRunner, github, w, repo, listed)
		}
		// What GitHub answered is in these, and is shown as gh's output was:
		// with every credential it names redacted.
		pullsErr, mainErr = redactedError(pullsErr), redactedError(mainErr)
		if ctx.Err() != nil {
			return errors.Join(errs, pullsErr, mainErr)
		}
		errs = errors.Join(errs, pullsErr, mainErr, overlapErr, trainErr, reportUnreadable(s.Store.Home.State, w, repo, redactedError(errors.Join(pullsUnreadable, mainUnreadable)), "sign gh in with gh auth login, or point origin at GitHub, or set origin's default branch with git remote set-head origin -a", now))
	}
	errs = errors.Join(errs, s.advanceUnwatchedTrains(ctx, runner, w, repos, currentTime), s.keepTrains(now), s.watchShipped(ctx, w, now))
	maps.DeleteFunc(w.SameArea, func(id string, _ sameArea) bool {
		return !slices.ContainsFunc(goblins, func(goblin ciGoblin) bool { return goblin.id == id })
	})
	maps.DeleteFunc(w.KeptOff, func(url string, _ string) bool {
		return !slices.ContainsFunc(goblins, func(goblin ciGoblin) bool { return slices.Contains(goblin.pullRequests, url) })
	})
	for url, checks := range w.Checks {
		if now.Sub(checks.At) >= ciRecordFor {
			delete(w.Checks, url)
		}
	}
	for url, unstarted := range w.Unstarted {
		if now.Sub(unstarted.Since) >= ciRecordFor {
			delete(w.Unstarted, url)
		}
	}
	for url, health := range w.Health {
		if now.Sub(health.At) >= ciRecordFor {
			delete(w.Health, url)
		}
	}
	for url, hosted := range w.Hosted {
		if now.Sub(hosted.At) >= ciRecordFor {
			delete(w.Hosted, url)
		}
	}
	for url, deployment := range w.Deploys {
		if now.Sub(deployment.At) >= ciRecordFor {
			delete(w.Deploys, url)
		}
	}
	for key, last := range w.Woke {
		if now.Sub(last) >= ciRecordFor {
			delete(w.Woke, key)
		}
	}
	return errs
}

// checkoutRoot reads the root of the Git repository a recorded checkout is in,
// which is empty when git finds none. Git answers from the nearest repository
// above a directory as well as from the one in it, which is why the caller
// compares this root with the checkout it recorded rather than trusting the
// answer. A folder holding its own .git is a checkout, so git refusing to read
// that one is returned as the refusal it is rather than read as no checkout:
// which of the two happened is decided by what is on disk, never by the words
// of a message git may print in another language.
func checkoutRoot(ctx context.Context, runner execx.Runner, dir string) (root string, refusal error, err error) {
	probe, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	result, err := runner.Run(probe, execx.Request{Dir: dir, Name: "git", Args: []string{"rev-parse", "--show-toplevel"}})
	if err != nil {
		return "", nil, err
	}
	if result.ExitCode == 0 {
		return strings.TrimSpace(string(result.Stdout)), nil, nil
	}
	if _, statErr := os.Stat(filepath.Join(dir, ".git")); statErr == nil {
		detail := bounded(redact(strings.TrimSpace(string(result.Stderr))), 300)
		return "", fmt.Errorf("git rev-parse --show-toplevel exited %d: %s", result.ExitCode, detail), nil
	}
	return "", nil, nil
}

// forgetUnreadable clears what a repository's earlier failing reads
// remembered, so a repository that reads again wakes nobody.
func forgetUnreadable(w *fleetWakes, repo string) {
	delete(w.Unreadable, repo)
	delete(w.PRUnread, repo)
	delete(w.OverlapUnread, repo)
}

// namesGitHubHost reports whether remote names a GitHub host where its host
// belongs, even when git reads the address as none of its forms: GitHub
// spelled wrongly is a broken origin of a repository this monitor reads, not a
// repository kept somewhere else.
func namesGitHubHost(remote string) bool {
	hostAndPath := remote
	if _, after, found := strings.Cut(hostAndPath, "@"); found {
		hostAndPath = after
	}
	host, _, _ := strings.Cut(hostAndPath, "/")
	if strings.ContainsAny(host, `\`) {
		return false
	}
	host, _, _ = strings.Cut(host, ":")
	return githubapi.IsGitHubHost(host)
}

// reportUnreadable remembers why repo's CI could not be read and raises
// ci_unreadable once the same failure was met on failingPasses polls in a
// row: once for as long as it stays the same, and again for a different
// failure or for one that cleared and came back. A repository that reads
// again is forgotten and wakes nobody.
func reportUnreadable(stateDir string, w *fleetWakes, repo string, failure error, next string, now time.Time) error {
	if failure == nil {
		delete(w.Unreadable, repo)
		return nil
	}
	if w.Unreadable == nil {
		w.Unreadable = map[string]unreadableRepo{}
	}
	record, key := w.Unreadable[repo], "ci:repo:"+repo
	if record.Failure != failure.Error() {
		record = unreadableRepo{Failure: failure.Error()}
	}
	record.Polls++
	w.Unreadable[repo] = record
	if record.Woke || record.Polls < failingPasses || !w.due(key, ciWakeGap, now) {
		return nil
	}
	detail := fmt.Sprintf("ci_unreadable: %s; next: %s; no CI wake comes from this repository until it reads again", record.Failure, next)
	if err := raiseFleetWake(stateDir, "ci", "repo:"+filepath.Base(repo), detail); err != nil {
		return err
	}
	record.Woke = true
	w.Unreadable[repo] = record
	w.woke(key, now)
	return nil
}

// heldBranches names every branch worktree had checked out, read from the
// worktree's own reflog, which git keeps for that worktree alone and which
// outlasts a supervisor and a goblin's terminal: a checkout is recorded there
// as "checkout: moving from <one> to <another>". On 2026-10-10 a goblin's
// pull request was its own only while its branch was the one checked out at
// the poll, so each one a goblin left for its next branch read as nobody's.
// A commit a checkout names in place of a branch is returned with the
// branches, and is the head branch of no pull request.
func heldBranches(ctx context.Context, runner execx.Runner, worktree string) []string {
	entries, err := runOutput(ctx, runner, worktree, "git", "reflog", "--format=%gs")
	if err != nil {
		return nil
	}
	var held []string
	for _, entry := range strings.Split(entries, "\n") {
		moved, isCheckout := strings.CutPrefix(strings.TrimSpace(entry), "checkout: moving from ")
		if from, to, ok := strings.Cut(moved, " to "); isCheckout && ok {
			held = append(held, from, to)
		}
	}
	return held
}

// prOwner names the live goblin whose pull request pr is, or nobody: the
// goblin that recorded or reported it, else the one whose worktree has its
// head branch checked out, else the one whose worktrees had that branch
// checked out before, when isFleets says the account the fleet works as
// opened it. A goblin that only looked at a teammate's branch does not own
// the teammate's pull request, and a pull request from another repository is
// a goblin's only when the goblin said so.
func prOwner(goblins []ciGoblin, pr ghPullRequest, isFleets func() bool) string {
	for _, goblin := range goblins {
		if slices.Contains(goblin.pullRequests, pr.URL) {
			return goblin.id
		}
	}
	if pr.IsCrossRepository {
		return ""
	}
	for _, goblin := range goblins {
		if goblin.branch != "" && goblin.branch == pr.HeadRefName {
			return goblin.id
		}
	}
	for _, goblin := range goblins {
		if slices.Contains(goblin.held, pr.HeadRefName) && isFleets() {
			return goblin.id
		}
	}
	return ""
}

// projectWorktrees lists the worktrees git registers for project by their
// physical paths, leaving out one that is gone from disk. A project git
// cannot list has none: its goblins' own worktrees and extras are read as
// before.
func projectWorktrees(ctx context.Context, runner execx.Runner, project string) []string {
	out, err := runOutput(ctx, runner, project, "git", "worktree", "list", "--porcelain")
	if err != nil {
		return nil
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		if path, isWorktree := strings.CutPrefix(strings.TrimSpace(line), "worktree "); isWorktree {
			if canonical, err := fsx.Canonical(path); err == nil {
				paths = append(paths, canonical)
			}
		}
	}
	return paths
}

// ownWorktrees are the worktrees of listed, meta's project's, that lie in the
// task's own folders, its worktree and its scratch folder, other than its
// worktree and extras themselves. A task an older build spawned records no
// scratch folder, and its scratch folder is state.TaskScratch's. On 2026-10-14 three pull requests of live
// goblins came from branches made in worktrees they added in their scratch
// folders, and pr_health called each the Overlord's own (#847). A worktree
// Claude Code makes for a session lies inside the checkout it runs in.
func ownWorktrees(stateDir string, meta state.TaskMeta, listed []string) []string {
	known := slices.DeleteFunc(append([]string{meta.Worktree}, meta.Extras...), func(worktree string) bool { return worktree == "" })
	scratch, _ := state.TaskScratch(stateDir, meta)
	var own []string
	for _, path := range listed {
		if slices.ContainsFunc(known, func(worktree string) bool { return fsx.SamePath(worktree, path) }) {
			continue
		}
		if isInside(path, meta.Worktree) || isInside(path, scratch) {
			own = append(own, path)
		}
	}
	return own
}

// isInside says whether path, a physical path, lies under folder.
func isInside(path, folder string) bool {
	if folder == "" {
		return false
	}
	folder, err := fsx.Canonical(folder)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(folder, path)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// prBaseBranch reads the base and head branch names of a pull request on
// github.com. The pull request's own URL names the repository its base lives
// in. It is called only from the guarded overlap path, so its read waits out
// a GitHub refusal and never runs on the collection pass.
func prBaseBranch(ctx context.Context, github *githubapi.Client, url string) (base, head string, err error) {
	_, repository, ok := pullRequestBaseRepository(url)
	if !ok {
		return "", "", fmt.Errorf("%s is not a github.com pull request's address", url)
	}
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	var read struct {
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
	}
	if err := github.Get(ctx, "repos/"+repository+"/pulls/"+path.Base(url), &read); err != nil {
		return "", "", err
	}
	if read.Base.Ref == "" || read.Head.Ref == "" {
		return "", "", errors.New("the pull request names no base or head branch")
	}
	return read.Base.Ref, read.Head.Ref, nil
}

// pullRequestBaseRepository names the repository a pull request URL lives in,
// which is the repository its base branch is in, and the host it was opened on.
func pullRequestBaseRepository(url string) (host, repository string, ok bool) {
	trimmed, isGitHub := strings.CutPrefix(url, "https://")
	if !isGitHub {
		return "", "", false
	}
	parts := strings.Split(trimmed, "/")
	// Only the host the remotes are parsed for is a base a local remote can
	// hold, so a pull request opened anywhere else names no base here.
	if len(parts) != 5 || parts[0] != "github.com" || parts[3] != "pull" || parts[1] == "" || parts[2] == "" || parts[4] == "" {
		return "", "", false
	}
	for _, digit := range parts[4] {
		if digit < '0' || digit > '9' {
			return "", "", false
		}
	}
	return parts[0], parts[1] + "/" + parts[2], true
}

// prBaseRemote names the remote that holds the pull request's base repository,
// or reports that none does. That is a local question answered from the parsed
// remotes, so a project whose base repository is not checked out here costs no
// hosted read at all.
func prBaseRemote(ctx context.Context, runner execx.Runner, repo, prURL string) (string, bool, error) {
	_, repository, ok := pullRequestBaseRepository(prURL)
	if !ok {
		return "", false, nil
	}
	remotes, err := (tickets.GitHub{Commands: runner}).Remotes(ctx, repo)
	if err != nil {
		return "", false, err
	}
	for _, remote := range remotes {
		if strings.EqualFold(remote.Repository, repository) {
			return remote.Name, true, nil
		}
	}
	return "", false, nil
}

// baseTarget is the local ref a pull request targets, such as fork/main, from
// the pull request's own URL and base branch. The remote is the one whose
// parsed repository is exactly that repository, so a suffix or an owner alone
// never matches, and a base no remote holds is an error rather than a guess.
func baseTarget(ctx context.Context, runner execx.Runner, repo, prURL, baseBranch string) (string, error) {
	_, repository, ok := pullRequestBaseRepository(prURL)
	if !ok {
		return "", fmt.Errorf("%s is not a GitHub pull request URL", prURL)
	}
	remotes, err := (tickets.GitHub{Commands: runner}).Remotes(ctx, repo)
	if err != nil {
		return "", err
	}
	for _, remote := range remotes {
		if strings.EqualFold(remote.Repository, repository) {
			return remote.Name + "/" + baseBranch, nil
		}
	}
	return "", fmt.Errorf("no remote of %s holds %s, the base repository of %s", repo, repository, prURL)
}

// ciGoblins reads every live goblin's repository, branches and pull requests.
func ciGoblins(ctx context.Context, runner execx.Runner, stateDir string) []ciGoblin {
	var goblins []ciGoblin
	worktrees := map[string][]string{}
	for _, meta := range liveTasks(stateDir) {
		if meta.Project == "" {
			continue
		}
		if _, isListed := worktrees[meta.Project]; !isListed {
			worktrees[meta.Project] = projectWorktrees(ctx, runner, meta.Project)
		}
		goblin := ciGoblin{id: meta.ID, repo: filepath.Clean(meta.Project), meta: meta}
		if record, err := state.ReadLifecycle(stateDir, meta.ID); err == nil && record.Generation == meta.SpawnGen && record.Pause != nil && (record.Pause.Reason == "ci" || record.Pause.Reason == "deploy") {
			wait, _, _ := strings.Cut(record.Pause.Until, "@")
			if target, isPR := strings.CutPrefix(wait, "pr:"); isPR {
				goblin.pullRequests = append(goblin.pullRequests, target)
			}
		}
		if meta.Worktree != "" {
			goblin.branch, _ = runOutput(ctx, runner, meta.Worktree, "git", "branch", "--show-current")
			goblin.held = heldBranches(ctx, runner, meta.Worktree)
		}
		// An extra worktree is the task's own, and so is one the goblin added
		// in its own folders, so the branch it has checked out is held as
		// those the others had.
		for _, extra := range append(slices.Clone(meta.Extras), ownWorktrees(stateDir, meta, worktrees[meta.Project])...) {
			if current, err := runOutput(ctx, runner, extra, "git", "branch", "--show-current"); err == nil && current != "" {
				goblin.held = append(goblin.held, current)
			}
			goblin.held = append(goblin.held, heldBranches(ctx, runner, extra)...)
		}
		if kv, err := state.ReadMeta(filepath.Join(stateDir, meta.ID+".meta")); err == nil && kv["pr"] != "" {
			goblin.pullRequests = append(goblin.pullRequests, kv["pr"])
		}
		lines, _ := state.TailStatus(stateDir, meta.ID, 200)
		spawned := lifeStart(meta)
		for _, line := range lines {
			stamp, event := state.SplitStatus(line)
			if !spawned.IsZero() && stamp.Before(spawned.Truncate(time.Second)) {
				continue
			}
			if rest, ok := strings.CutPrefix(strings.TrimSpace(event), "done: PR "); ok {
				if fields := strings.Fields(rest); len(fields) > 0 && githubPullRequest.MatchString(fields[0]) {
					goblin.pullRequests = append(goblin.pullRequests, fields[0])
				}
			}
		}
		goblins = append(goblins, goblin)
	}
	return goblins
}

// watch records the repositories live goblins work in, forgets those no
// goblin has worked in for repoWatchFor, and returns the ones to poll, in
// name order.
func (w *fleetWakes) watch(goblins []ciGoblin, now time.Time) []string {
	if w.Repos == nil {
		w.Repos = map[string]time.Time{}
	}
	seen := func(repo string) {
		for known := range w.Repos {
			if fsx.SamePath(known, repo) {
				w.Repos[known] = now
				return
			}
		}
		w.Repos[repo] = now
	}
	for _, goblin := range goblins {
		seen(goblin.repo)
	}
	repos := make([]string, 0, len(w.Repos))
	for repo, last := range w.Repos {
		if now.Sub(last) >= repoWatchFor {
			delete(w.Repos, repo)
			delete(w.RedRuns, repo)
			delete(w.Unreadable, repo)
			delete(w.PRUnread, repo)
			delete(w.OverlapPolled, repo)
			delete(w.OverlapUnread, repo)
			delete(w.Failing, "overlap:"+repo)
			delete(w.Failing, "train viewer:"+repo)
			delete(w.Failing, "cloud viewer:"+repo)
			delete(w.Failing, "cloud pull request:"+repo)
			delete(w.Failing, "train repository:"+repo)
			delete(w.Failing, "origin:"+repo)
			delete(w.BackOff, repo)
			continue
		}
		repos = append(repos, repo)
	}
	sort.Strings(repos)
	return repos
}

// ghPullRequest is one open pull request as the poll reads it.
type ghPullRequest struct {
	Number      int
	URL         string
	HeadRefName string
	HeadRefOid  string
	// Checks is the head's check rollup less the workflows' draft job's
	// check, which reads whether the pull request is a draft and tests
	// nothing (train.DraftStateCheck), whatever it concluded, and less each
	// check a newer run of it superseded. An incomplete rollup keeps only
	// visible running checks so PR health can defer a behind-base wake.
	// On a complete read, Unfinished holds the workflow runs on the head
	// that did not create every job, whose jobs all passed.
	Checks                  []ghCheck
	Unfinished              []train.UnfinishedRun
	Mergeable               string
	IsDraft                 bool
	IsCheckRollupIncomplete bool
	ReviewDecision          string
	BaseRefName             string
	IsCrossRepository       bool
	Author                  struct {
		Login string
	}
}

// ghPullRequestOf is pr, as GitHub listed it, as the poll reads it: its
// checks are only each check's newest run (train.GraphPullRequest.NewestChecks),
// so a cancelled draft run's jobs do not read as failed beside the ready
// run that passed them on the same head.
func ghPullRequestOf(pr train.GraphPullRequest, isCheckRollupIncomplete bool) ghPullRequest {
	read := ghPullRequest{Number: pr.Number, URL: pr.URL, HeadRefName: pr.HeadRefName, HeadRefOid: pr.HeadRefOid, Mergeable: pr.Mergeable, IsDraft: pr.IsDraft, ReviewDecision: pr.ReviewDecision, BaseRefName: pr.BaseRefName, IsCrossRepository: pr.IsCrossRepository}
	read.IsCheckRollupIncomplete = isCheckRollupIncomplete
	read.Author.Login = pr.Author.Login
	for _, entry := range pr.NewestChecks() {
		check := entry.Check()
		read.Checks = append(read.Checks, ghCheck{Kind: check.Kind, Name: check.Name, Context: check.Context, Status: check.Status, Conclusion: check.Conclusion, State: check.State, CompletedAt: check.CompletedAt, StartedAt: check.StartedAt, DetailsURL: check.DetailsURL, TargetURL: check.TargetURL, WorkflowName: entry.WorkflowName()})
	}
	if isCheckRollupIncomplete {
		read.Checks = slices.DeleteFunc(read.Checks, ghCheck.concluded)
	} else {
		read.Unfinished = pr.UnfinishedRuns()
	}
	return read
}

// ghCheck is one entry of a pull request's check rollup: a check run, with a
// status and a conclusion, or a commit status context, with a state.
type ghCheck struct {
	Kind        string
	Name        string
	Context     string
	Status      string
	Conclusion  string
	State       string
	CompletedAt string
	StartedAt   string
	DetailsURL  string
	TargetURL   string
	// WorkflowName names the GitHub Actions workflow a check run belongs to,
	// and is empty for another app's check, such as GitGuardian's.
	WorkflowName string
}

func (c ghCheck) name() string {
	if c.Kind == "StatusContext" {
		return c.Context
	}
	return c.Name
}

// concluded reports whether the check has finished.
func (c ghCheck) concluded() bool {
	if c.Kind == "StatusContext" {
		return c.State != "" && c.State != "PENDING" && c.State != "EXPECTED"
	}
	return c.Status == "COMPLETED"
}

// rateLimited reports whether the check is a deploy the host rate limited
// (train.IsRateLimitedDeploy).
func (c ghCheck) rateLimited() bool {
	return c.Kind == "StatusContext" && train.IsRateLimitedDeploy(c.State, c.TargetURL)
}

// passed reports whether a finished check passed: a success, or a check that
// was skipped or neutral, as GitHub's own merge box counts them, or a deploy
// the host rate limited, which never ran.
func (c ghCheck) passed() bool {
	if c.Kind == "StatusContext" {
		return c.State == "SUCCESS" || c.rateLimited()
	}
	switch c.Conclusion {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return true
	}
	return false
}

// link is the check's own page: a check run's details, or the target a
// commit status names.
// hasRun says whether a concluded check ran: one that was skipped or
// neutral tested nothing, though GitHub's merge box counts it as passing,
// and a deploy the host rate limited never built the head.
func (c ghCheck) hasRun() bool {
	if c.Kind == "StatusContext" {
		return !c.rateLimited()
	}
	return c.Conclusion != "SKIPPED" && c.Conclusion != "NEUTRAL"
}

func (c ghCheck) link() string {
	if c.Kind == "StatusContext" {
		return c.TargetURL
	}
	return c.DetailsURL
}

func (c ghCheck) outcome() string {
	if c.Kind == "StatusContext" {
		return c.State
	}
	return c.Conclusion
}

// pollPullRequests lists repo's open pull requests once and raises
// ci_finished for each one of goblins whose checks have all concluded with
// a result it was not woken for: its head and each check's conclusion, and
// pr_health or pr_unread for every open pull request the fleet watches but a
// merge train's own and those a running train carries, which the train tests
// on the current base itself. Whose a pull request is prOwner says, and when
// a head behind its base is worth telling healthChange says. The fleet
// watches a goblin's own pull requests wherever they are, and every pull
// request in a repository owners says the fleet owns, a teammate's too;
// another owner's are none of its business.
// It returns the pull requests as a merge train reads them, and why they
// could not be listed, apart from what went wrong raising a wake; health
// left unread stays in w.PRUnread.
func pollPullRequests(ctx context.Context, runner execx.Runner, github *githubapi.Client, repository, stateDir string, w *fleetWakes, repo string, goblins []ciGoblin, handedOff map[string]handoff.Record, owners *fleetOwners, now time.Time) (listed []train.PullRequest, unreadable, err error) {
	probe, cancel := context.WithTimeout(ctx, ghCallTimeout)
	read, err := train.ListPullRequests(probe, github, repository, "", "")
	cancel()
	if err != nil {
		return nil, fmt.Errorf("ci wakes: list the open pull requests of %s: %w", repo, err), nil
	}
	if read == nil {
		return nil, fmt.Errorf("ci wakes: the open pull requests of %s were not read", repo), nil
	}
	open := make([]ghPullRequest, 0, len(read))
	for _, pr := range read {
		if pr.Number <= 0 || pr.HeadRefOid == "" || !githubPullRequest.MatchString(pr.URL) {
			return nil, fmt.Errorf("ci wakes: an invalid pull request was listed for %s", repo), nil
		}
		pullRequest := pr.PullRequest()
		open = append(open, ghPullRequestOf(pr, pullRequest.IsCheckRollupIncomplete))
		listed = append(listed, pullRequest)
	}
	carried := carriedByTrains(stateDir)
	var errs error
	isRunningWorkflows := runsPullRequestWorkflows(repo)
	isFleets := func(pr ghPullRequest) bool { return owners.isAccount(ctx, github, pr.Author.Login) }
	goblinOf := map[string]string{}
	for _, pr := range open {
		if owner := prOwner(goblins, pr, func() bool { return isFleets(pr) }); owner != "" {
			goblinOf[pr.URL] = owner
		}
	}
	for _, goblin := range goblins {
		for _, pr := range open {
			if goblinOf[pr.URL] != goblin.id {
				continue
			}
			if reported, ok := w.Checks[pr.URL]; ok {
				reported.At = now
				w.Checks[pr.URL] = reported
			}
			recordHostedChecks(w, pr, now)
			owner, name := pullRequestRepository(pr.URL)
			readRuns := func() ([]ghRun, error) {
				probe, cancel := context.WithTimeout(ctx, ghCallTimeout)
				defer cancel()
				var listed struct {
					Runs []ghRun `json:"workflow_runs"`
				}
				err := github.Get(probe, fmt.Sprintf("repos/%s/%s/actions/runs?%s", owner, name, url.Values{"head_sha": {pr.HeadRefOid}, "per_page": {"20"}}.Encode()), &listed)
				return listed.Runs, err
			}
			errs = errors.Join(errs, reportChecks(stateDir, w, goblin.id, pr, isRunningWorkflows, now, readRuns, func() ([]string, error) {
				return train.FailedOnce(ctx, github, owner+"/"+name, pr.HeadRefOid, 0)
			}))
		}
	}
	var watched []ghPullRequest
	var ownersErr error
	for _, pr := range open {
		isWatched := goblinOf[pr.URL] != ""
		if !isWatched {
			var err error
			if isWatched, err = owners.owns(ctx, github, pr); err != nil {
				ownersErr = fmt.Errorf("PR health: the account gh works as could not be read, so only goblins' pull requests in %s were read: %w", repo, err)
			}
		}
		if isWatched {
			watched = append(watched, pr)
		}
	}
	comparisons, unreadComparisons, branch, unread := comparePullRequests(ctx, runner, github, repo, watched)
	if ctx.Err() != nil {
		return listed, nil, errs
	}
	unread = errors.Join(ownersErr, unread)
	isCapped := len(open) >= 100
	if isCapped {
		unread = errors.Join(unread, fmt.Errorf("PR health: %s listed the first 100 open pull requests; any further pull requests were not read", repo))
	}
	if w.Health == nil {
		w.Health = map[string]reportedPRHealth{}
	}
	var unreadHeads []ghPullRequest
	var changes []prHealthChange
	trainGoblins := sync.OnceValue(func() []train.Goblin { return TrainGoblins(stateDir, repo) })
	for _, pr := range watched {
		record := w.Health[pr.URL]
		if record.Head != pr.HeadRefOid {
			record = reportedPRHealth{Head: pr.HeadRefOid}
		}
		record.At = now
		if pr.Mergeable != "UNKNOWN" {
			record.UnknownSince = time.Time{}
		} else if record.UnknownSince.IsZero() {
			record.UnknownSince = now
		}
		if !slices.ContainsFunc(pr.Checks, func(check ghCheck) bool { return !check.concluded() }) {
			record.RunningSince = time.Time{}
		} else if record.RunningSince.IsZero() {
			record.RunningSince = now
		}
		w.Health[pr.URL] = record
		if !record.HasUnreadWake && slices.ContainsFunc(unreadComparisons, func(unread ghPullRequest) bool { return unread.URL == pr.URL }) {
			unreadHeads = append(unreadHeads, pr)
		}
		comparison := comparisons[pr.Number]
		if comparison == nil && pr.Mergeable != "CONFLICTING" || carried[pr.URL] || strings.HasPrefix(pr.HeadRefName, train.BranchPrefix) || isHandedOffWork(handedOff, goblinOf[pr.URL], pr) {
			continue
		}
		behind := 0
		if comparison != nil {
			behind = *comparison.BehindBy
		}
		goblin := goblinOf[pr.URL]
		// A pull request a train takes is never next to land with no train
		// to test it, since one alone rides a train of its own once it waited
		// as long as ridesAlone asks, and one no train takes is next once its
		// goblin reported it done.
		isNextToLand := func() bool {
			if !pr.IsCrossRepository && isFleets(pr) {
				return false
			}
			return slices.ContainsFunc(trainGoblins(), func(goblin train.Goblin) bool { _, isDone := goblin.Done[pr.URL]; return isDone })
		}
		if change, isNew := healthChange(record, pr, behind, now, goblin != "", isNextToLand); isNew {
			change.goblin = goblin
			if goblin == "" {
				viewer, err := owners.account(ctx, github)
				change.isFleets = err == nil && strings.EqualFold(viewer, pr.Author.Login)
				change.isTeammates = err == nil && !change.isFleets
			}
			changes = append(changes, change)
		}
	}
	errs = errors.Join(errs, reportPRHealth(stateDir, w, changes, branch, now))
	return listed, nil, errors.Join(errs, reportPRUnread(stateDir, w, repo, unreadHeads, isCapped, unread, now))
}

// runsPullRequestWorkflows reports whether repo's checkout has a GitHub
// Actions workflow its pull requests trigger.
func runsPullRequestWorkflows(repo string) bool {
	workflows, _ := filepath.Glob(filepath.Join(repo, ".github", "workflows", "*.y*ml"))
	for _, workflow := range workflows {
		if data, err := fsx.ReadFile(workflow); err == nil && strings.Contains(string(data), "pull_request") {
			return true
		}
	}
	return false
}

// reportChecks raises ci_finished for pr once every check on it has
// concluded, unless the CEO was already woken for this very result. In a
// repository whose pull requests run workflows, the checks other apps report
// are not the whole result: on 2026-10-07 a wake said "all 1 passed" with
// only GitGuardian's in. So pr finishes once a workflow has reported too, or
// says no workflow ran once workflowStartGrace has passed without one, unless
// readRuns finds a run of its head that has not started: under a long runner
// queue a run waits for a runner, or for its concurrency group, before it
// makes any check run, so it reads the same as one that never started. Such a
// head, while every check that reported passed, raises no wake and its card
// says it waits for runners. A
// workflow check that was skipped ran nothing: a draft's run skips its jobs,
// so a pull request marked ready shows them until its ready run registers. A
// draft is not yet the head its goblin means to merge and finishes nothing. A
// pull request that conflicts with its base runs no workflows at all, and its
// pr_health wake says so instead. readOnce reads the tests that failed once
// and passed on their second try in the head's workflow runs, which the wake
// names: it is asked only when a wake is raised, and nil reads none. readRuns
// lists the workflow runs of the head, and nil lists none.
func reportChecks(stateDir string, w *fleetWakes, goblin string, pr ghPullRequest, isRunningWorkflows bool, now time.Time, readRuns func() ([]ghRun, error), readOnce func() ([]string, error)) error {
	isReportable := pr.Mergeable != "CONFLICTING" && !pr.IsDraft
	key := "ci:" + pr.URL
	if pr.IsCheckRollupIncomplete {
		signature := "incomplete|" + pr.HeadRefOid
		if w.Checks[pr.URL].Signature == signature {
			return nil
		}
		delete(w.Checks, pr.URL)
		if !isReportable || !w.due(key, ciWakeGap, now) {
			return nil
		}
		detail := fmt.Sprintf("ci_unreadable: %s's PR #%d (%s) check rollup is incomplete at %s; next: read all checks before deciding whether to merge (%s)", goblin, pr.Number, pr.HeadRefName, pr.HeadRefOid, pr.URL)
		if err := raiseFleetWake(stateDir, "ci", goblin, detail); err != nil {
			return err
		}
		if w.Checks == nil {
			w.Checks = map[string]reportedChecks{}
		}
		w.Checks[pr.URL] = reportedChecks{Signature: signature, At: now, ReportedAt: now}
		w.woke(key, now)
		return nil
	}
	if !isReportable || len(pr.Checks) == 0 {
		return nil
	}
	var parts, failed, reported, limited []string
	hasWorkflow := false
	for _, check := range pr.Checks {
		if !check.concluded() {
			return nil
		}
		parts = append(parts, check.name()+"="+check.outcome()+"@"+check.CompletedAt)
		reported = append(reported, check.name())
		hasWorkflow = hasWorkflow || check.WorkflowName != "" && check.hasRun()
		if !check.passed() {
			failed = append(failed, check.name())
		}
		if check.rateLimited() {
			limited = append(limited, check.name())
		}
	}
	for _, run := range pr.Unfinished {
		parts = append(parts, "unfinished="+run.URL)
	}
	isUnstarted := isRunningWorkflows && !hasWorkflow
	if !isUnstarted {
		delete(w.Unstarted, pr.URL)
	} else {
		if w.Unstarted == nil {
			w.Unstarted = map[string]unstartedWorkflows{}
		}
		unstarted := w.Unstarted[pr.URL]
		if unstarted.Head != pr.HeadRefOid {
			unstarted = unstartedWorkflows{Head: pr.HeadRefOid, Since: now}
			w.Unstarted[pr.URL] = unstarted
		}
		if now.Sub(unstarted.Since) < workflowStartGrace {
			return nil
		}
	}
	sort.Strings(parts)
	signature := pr.HeadRefOid + "|" + strings.Join(parts, "|")
	if completed := w.Checks[pr.URL]; completed.Signature == signature {
		completed.ReportedAt = now
		w.Checks[pr.URL] = completed
		return nil
	}
	unreadRuns := ""
	if isUnstarted && len(failed) == 0 && readRuns != nil {
		runs, err := readRuns()
		if waiting := slices.IndexFunc(runs, func(run ghRun) bool { return run.HeadSHA == pr.HeadRefOid && run.waitsForRunners() }); waiting >= 0 {
			recordWaitingForRunners(w, pr, runs[waiting].URL, now)
			return nil
		}
		if err != nil {
			if now.Sub(w.Unstarted[pr.URL].Since) < 2*workflowStartGrace {
				return nil
			}
			unreadRuns = fmt.Sprintf(", and its workflow runs could not be read (%v)", err)
		}
	}
	if !w.due(key, ciWakeGap, now) {
		return nil
	}
	head := pr.HeadRefOid
	if len(head) > 7 {
		head = head[:7]
	}
	detail := fmt.Sprintf("ci_finished: %s's PR #%d (%s) finished its checks at %s: ", goblin, pr.Number, pr.HeadRefName, head)
	once := ""
	if hasWorkflow && readOnce != nil {
		once = failedOnceClause(readOnce())
	}
	if len(limited) > 0 {
		once += "; the host rate limited the deploy of " + strings.Join(limited, ", ") + ", which never built this head and counts as not run, and pushing again for a fresh one only spends another build"
	}
	switch {
	case isUnstarted:
		sort.Strings(reported)
		detail += fmt.Sprintf("no workflow ran for this head in %s, only %s reported, and a workflow's skipped check ran nothing (%d of %d failed)%s%s; next: check why its workflows did not start, such as a path filter, a skipped trigger or a workflow that does not run on ready_for_review, before merging it (%s)", workflowStartGrace, strings.Join(reported, ", "), len(failed), len(pr.Checks), unreadRuns, once, pr.URL)
	case len(limited) == len(pr.Checks):
		detail += fmt.Sprintf("no check ran on it%s; next: leave it until a check runs on it, since there is nothing yet that tested it (%s)", once, pr.URL)
	case len(failed) == 0 && len(pr.Unfinished) > 0:
		detail += fmt.Sprintf("%s, so nothing proves this head yet%s; next: rerun that run in full with gh run rerun and leave the pull request unmerged until it passes (%s)", pr.Unfinished[0], once, pr.URL)
	case len(failed) == 0:
		detail += fmt.Sprintf("all %d passed%s; next: check the base and the merge ref's first parent, then merge it with a merge commit if its work is done (%s)", len(pr.Checks)-len(limited), once, pr.URL)
	default:
		sort.Strings(failed)
		detail += fmt.Sprintf("%d of %d failed (%s)%s; next: tell %s which checks failed with goblins send %s \"...\" so it fixes them (%s)", len(failed), len(pr.Checks), strings.Join(failed, ", "), once, goblin, goblin, pr.URL)
	}
	if err := raiseFleetWake(stateDir, "ci", goblin, detail); err != nil {
		return err
	}
	if w.Checks == nil {
		w.Checks = map[string]reportedChecks{}
	}
	w.Checks[pr.URL] = reportedChecks{Signature: signature, At: now, ReportedAt: now}
	for _, check := range pr.Checks {
		started, _ := time.Parse(time.RFC3339, check.StartedAt)
		finished, _ := time.Parse(time.RFC3339, check.CompletedAt)
		kind := "ci"
		if strings.Contains(strings.ToLower(check.name()), "deploy") {
			kind = "deploy"
		}
		recordCIDuration(w, pr.URL, kind, check.name(), started, finished)
	}
	w.woke(key, now)
	return nil
}

// ghRun is one workflow run as GitHub's API gives it.
type ghRun struct {
	ID         int64     `json:"id"`
	Workflow   string    `json:"name"`
	Title      string    `json:"display_title"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	HeadSHA    string    `json:"head_sha"`
	URL        string    `json:"html_url"`
	Attempt    int       `json:"run_attempt"`
	StartedAt  time.Time `json:"run_started_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// waitsForRunners reports whether r has not started yet: GitHub holds a run
// queued behind the account's concurrent job limit, or waiting on its
// concurrency group or an approval, before it makes any check run.
func (r ghRun) waitsForRunners() bool {
	switch r.Status {
	case "queued", "pending", "waiting", "requested":
		return true
	}
	return false
}

// red reports whether a finished run failed. A cancelled run was superseded
// or stopped by hand, which is not main breaking.
func (r ghRun) red() bool {
	switch r.Conclusion {
	case "failure", "timed_out", "startup_failure":
		return r.Status == "completed"
	}
	return false
}

// defaultBranch names repo's default branch from its own refs, asking GitHub
// nothing: the branch origin's HEAD names, else main, else master, whichever
// origin has. A repository with none of them is an error, never taken for
// main, since its red runs would then go unseen in silence.
func defaultBranch(ctx context.Context, runner execx.Runner, repo string) (string, error) {
	if head, err := runOutput(ctx, runner, repo, "git", "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if name, ok := strings.CutPrefix(head, "origin/"); ok && name != "" {
			return name, nil
		}
	}
	for _, name := range []string{"main", "master"} {
		if _, err := runOutput(ctx, runner, repo, "git", "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+name); err == nil {
			return name, nil
		}
	}
	return "", fmt.Errorf("ci wakes: the default branch of %s cannot be found: its origin has no HEAD, no main and no master", repo)
}

// pollMain raises ci_finished for each workflow whose newest push run on
// repo's default branch finished red and was not reported yet, naming the
// workflow, the jobs that failed and the run. On 2026-09-30 main's install
// workflow stayed red for hours before the CEO noticed. GitHub sometimes
// answers the newest-first listing with an older page: on 2026-10-06 it gave
// a deploy run of 2026-03-01 as PrecisionDocs-AI's newest while every deploy
// that day had passed. So the runs are judged newest first by their IDs,
// which GitHub gives out in order, and a listing whose newest run is older
// than one a poll already read is passed over until the next poll. It
// returns why the runs could not be read, apart from what went wrong raising
// a wake. Each red run it wakes for whose failed jobs it read is also a root
// issue, handed to found, when set, with the repository's checkout.
func pollMain(ctx context.Context, runner execx.Runner, github *githubapi.Client, repository, stateDir string, w *fleetWakes, repo string, now time.Time, found func(project string, root tickets.Root)) (unreadable, err error) {
	branch, err := defaultBranch(ctx, runner, repo)
	if err != nil {
		return err, nil
	}
	probe, cancel := context.WithTimeout(ctx, ghCallTimeout)
	var listed struct {
		Runs []ghRun `json:"workflow_runs"`
	}
	err = github.Get(probe, fmt.Sprintf("repos/%s/actions/runs?%s", repository, url.Values{"branch": {branch}, "event": {"push"}, "per_page": {"20"}}.Encode()), &listed)
	cancel()
	if err != nil {
		return fmt.Errorf("ci wakes: list the push runs of %s's %s: %w", repo, branch, err), nil
	}
	runs := listed.Runs
	slices.SortStableFunc(runs, func(a, b ghRun) int { return cmp.Compare(b.ID, a.ID) })
	if len(runs) > 0 {
		if runs[0].ID < w.NewestRuns[repo] {
			return nil, nil
		}
		if w.NewestRuns == nil {
			w.NewestRuns = map[string]int64{}
		}
		w.NewestRuns[repo] = runs[0].ID
	}
	recordDeployments(w, runs, now)
	// Two checkouts of one GitHub repository list the same runs, and a run's
	// id is GitHub's own, so a run reported for either is reported.
	reportedRuns := map[int64]bool{}
	for _, ids := range w.RedRuns {
		for _, id := range ids {
			reportedRuns[id] = true
		}
	}
	newest := map[string]bool{}
	var errs error
	for _, run := range runs {
		if newest[run.Workflow] {
			continue
		}
		newest[run.Workflow] = true
		key := "ci:main:" + repo + ":" + run.Workflow
		if !run.red() || reportedRuns[run.ID] || !w.due(key, ciWakeGap, now) {
			continue
		}
		jobs, jobsErr := failedJobs(ctx, github, repository, repo, run)
		unreadable = errors.Join(unreadable, jobsErr)
		head := run.HeadSHA
		if len(head) > 7 {
			head = head[:7]
		}
		owner, name := pullRequestRepository(run.URL)
		detail := fmt.Sprintf("ci_finished: %s's push CI is red in %s: workflow %s, %s%s, run %d at %s (%s); next: read it with gh run view %d --attempt %d --log-failed and dispatch a fix",
			branch, filepath.Base(repo), run.Workflow, jobs, failedOnceClause(train.FailedOnce(ctx, github, owner+"/"+name, run.HeadSHA, run.ID)), run.ID, head, run.URL, run.ID, run.Attempt)
		if err := raiseFleetWake(stateDir, "ci", "main:"+filepath.Base(repo), detail); err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if found != nil && jobsErr == nil {
			found(repo, tickets.RedMainRoot(run.Workflow, jobs, run.URL))
		}
		if w.RedRuns == nil {
			w.RedRuns = map[string][]int64{}
		}
		kind := "ci"
		if strings.Contains(strings.ToLower(run.Workflow), "deploy") {
			kind = "deploy"
		}
		recordCIDuration(w, run.URL, kind, run.Workflow, run.StartedAt, run.UpdatedAt)
		reported := append(w.RedRuns[repo], run.ID)
		w.RedRuns[repo] = reported[max(0, len(reported)-20):]
		w.woke(key, now)
	}
	return unreadable, errs
}

// failedJobs names the jobs of run, a workflow run of repository, the
// GitHub repository of the checkout repo, that failed, as the wake reads
// them. It reads the jobs of the attempt the run's red conclusion came from,
// never the run's latest: on 2026-10-28 a red run was re-run before the wake
// read its jobs, which were then the new attempt's queued ones (issue 2057).
func failedJobs(ctx context.Context, github *githubapi.Client, repository, repo string, run ghRun) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	var view struct {
		Jobs []struct {
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
		} `json:"jobs"`
	}
	if err := github.Get(ctx, fmt.Sprintf("repos/%s/actions/runs/%d/attempts/%d/jobs?per_page=100", repository, run.ID, run.Attempt), &view); err != nil {
		return "its failing jobs unread", fmt.Errorf("ci wakes: read the failing jobs of %s's run %d attempt %d: %w", repo, run.ID, run.Attempt, err)
	}
	var failed []string
	for _, job := range view.Jobs {
		if job.Conclusion == "failure" || job.Conclusion == "timed_out" {
			failed = append(failed, job.Name)
		}
	}
	switch len(failed) {
	case 0:
		return "no job marked failed", nil
	case 1:
		return "job " + failed[0], nil
	}
	return "jobs " + strings.Join(failed, ", "), nil
}

// runOutput runs name with args in dir, bounded by ghCallTimeout, and returns
// its trimmed output, or an error naming what it printed to stderr.
func runOutput(ctx context.Context, runner execx.Runner, dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	result, err := runner.Run(ctx, execx.Request{Dir: dir, Name: name, Args: args})
	if err != nil {
		return "", redactedError(err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("%s %s exited %d: %s", name, args[0], result.ExitCode, bounded(redact(strings.TrimSpace(string(result.Stderr))), 300))
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

// runQuery is runOutput for a git query whose exit code 1 with nothing on
// stderr answers none, as symbolic-ref -q does for a detached HEAD and
// rev-parse --verify -q for a ref that does not exist: that answer is empty
// output and no error.
func runQuery(ctx context.Context, runner execx.Runner, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	result, err := runner.Run(ctx, execx.Request{Dir: dir, Name: "git", Args: args})
	if err != nil {
		return "", redactedError(err)
	}
	stderr := strings.TrimSpace(string(result.Stderr))
	switch {
	case result.ExitCode == 1 && stderr == "":
		return "", nil
	case result.ExitCode != 0:
		return "", fmt.Errorf("git %s exited %d: %s", args[0], result.ExitCode, bounded(redact(stderr), 300))
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

// redactedError is err with every credential its text names redacted, or err
// itself, which keeps what it wraps, when its text names none.
func redactedError(err error) error {
	if err == nil {
		return nil
	}
	if safe := redact(err.Error()); safe != err.Error() {
		return errors.New(safe)
	}
	return err
}

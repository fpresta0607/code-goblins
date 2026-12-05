package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
)

const (
	PROGRESS_THRESHOLD    = 20 * time.Minute
	PROGRESS_PASS_TIMEOUT = 10 * time.Second
)

// evidenceFresh is how old the monitor's look at a goblin's screen, or the
// board's reading of its family tree, may be and still count as a reading.
const evidenceFresh = 2 * time.Minute

// selfEndingWaits are the --waiting-on targets that end and report by
// themselves, none of them another task or a gate run: CI, a deploy, the
// Overlord, memory, and the gate daemon and the Docker engine, whose return
// the shared check tells the CEO.
var selfEndingWaits = []string{"ci", "deploy", "overlord", "memory", SharedGateDaemon, SharedDocker}

// waitsOnWhatEndsItself reports whether a goblin's latest report is a wait that
// ends and reports by itself, so nothing of the goblin's own is expected
// meanwhile: one of selfEndingWaits. A run is not read from here
// at all. A goblin waiting on one is paused with a record that names the run,
// and pollAwaitedRuns watches that record, while a pause already keeps the
// stall check off. No status line is therefore read as a run identifier, and a
// bare number is not evidence of anything: a task ID may be numeric, so a wait
// on a task is judged by the goblin's own progress.
func waitsOnWhatEndsItself(report string) bool {
	if !strings.HasPrefix(report, "waiting on ") {
		return false
	}
	target, _, ok := strings.Cut(strings.TrimPrefix(report, "waiting on "), ":")
	if !ok {
		return false
	}
	return slices.Contains(selfEndingWaits, strings.TrimSpace(target))
}

type WorkProgress struct {
	Generation string    `json:"generation"`
	At         time.Time `json:"at"`
	Source     string    `json:"source"`
	Seconds    int64     `json:"seconds"`
	Head       string    `json:"head,omitempty"`
	Pushed     string    `json:"pushed,omitempty"`
	Gate       string    `json:"gate,omitempty"`
	Report     string    `json:"report,omitempty"`
	// Screen is the digest of the output on the goblin's terminal, Records
	// the latest write its harness's records show, and Busy the latest
	// moment a job of its own processes started or used the processor, each
	// as the last reading that could read it found it.
	Screen  string    `json:"screen,omitempty"`
	Records time.Time `json:"records,omitzero"`
	Busy    time.Time `json:"busy,omitzero"`
	Woken   bool      `json:"woken,omitempty"`
}

func (s *Service) checkProgress(ctx context.Context, watched *fleetWakes, now time.Time) error {
	if s.Options.Progress == nil {
		return nil
	}
	// A blind spell counts only time the supervisor watched: a gap from one
	// reading's end to the next reading, the supervisor stopped or the
	// machine asleep, starts it again, as it does memory's readings. Unlike
	// memory's stamp, this one is a reading's end, so the next reading can
	// start at that same moment, or a few milliseconds before it on a slewed
	// clock: only a clock stepped back as far as such a gap starts it again.
	if gap := now.Sub(watched.ProgressPassAt); gap > 2*fleetWatchEvery || gap < -2*fleetWatchEvery {
		watched.ProgressUnreadSince, watched.ProgressUnreadWoke = time.Time{}, false
	}
	probe, cancel := context.WithTimeout(ctx, PROGRESS_PASS_TIMEOUT)
	defer cancel()
	if watched.Progress == nil {
		watched.Progress = map[string]WorkProgress{}
	}
	var problems error
	database := s.Store.Snapshot()
	type observation struct {
		meta               state.TaskMeta
		prior              WorkProgress
		isNew              bool
		head, pushed, gate string
		err                error
	}
	tasks := liveTasks(s.Store.Home.State)
	observations := make(chan observation, len(tasks))
	pending := map[string]bool{}
	seen := map[string]bool{}
	for _, meta := range tasks {
		seen[meta.ID] = true
		prior := watched.Progress[meta.ID]
		isNew := prior.Generation != meta.SpawnGen || prior.At.IsZero()
		if isNew {
			prior = WorkProgress{Generation: meta.SpawnGen, At: now, Source: "watch started"}
		}
		record, err := state.ReadLifecycle(s.Store.Home.State, meta.ID)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			problems = errors.Join(problems, err)
			continue
		}
		if record.Generation == meta.SpawnGen && record.SuppressesMonitoring(s.Store.Home.State) {
			watched.Progress[meta.ID] = prior
			continue
		}
		pending[meta.ID] = true
		go func() {
			head, pushed, gate, err := s.observeWork(probe, meta, database.Tasks[meta.ID].GateStep)
			observations <- observation{meta: meta, prior: prior, isNew: isNew, head: head, pushed: pushed, gate: gate, err: err}
		}()
	}
	for id := range watched.Progress {
		if !seen[id] {
			delete(watched.Progress, id)
		}
	}
	// Every goblin's own progress is measured before any stall is judged, so
	// a parent waiting on its helper can take the helper's as its own.
	s.mu.Lock()
	trees := s.trees
	s.mu.Unlock()
	unread := map[string][]string{}
	// failed holds each goblin whose read failed at this pass. Such a read
	// is made again on the next: on 2026-10-10, with every processor busy,
	// three goblins' reads ran out of time once and woke the CEO twice in
	// minutes. It is an error once it failed failingPasses passes in a row.
	failed := map[string]bool{}
	// ranOut holds why each read that ran out of time, or that the
	// supervisor's own stop cut short, at this pass failed, which is told
	// only once the pass shows whether the machine or the goblin was slow.
	ranOut := map[string]error{}
	reads := len(pending)
	gateSteps := map[string]fleettree.GateStep{}
	waits := map[string][]string{}
	atAPIError := map[string]bool{}
	measured := map[string]bool{}
	awaitedHelper := map[string]string{}
	// A task id is a name in the state folder, so its file system's case rule
	// keys and compares it.
	taskPath := func(id string) string { return s.Store.Home.State + string(filepath.Separator) + id }
	helpers := map[string]state.TaskMeta{}
	for _, meta := range tasks {
		if meta.Parent != "" {
			helpers[fsx.PathKey(taskPath(meta.ID))] = meta
		}
	}
measuring:
	for len(pending) > 0 {
		var observed observation
		select {
		case observed = <-observations:
			delete(pending, observed.meta.ID)
		case <-probe.Done():
			for id := range pending {
				ranOut[id] = fmt.Errorf("progress for %s: %w", id, probe.Err())
			}
			break measuring
		}
		if errors.Is(observed.err, context.DeadlineExceeded) || errors.Is(observed.err, context.Canceled) {
			ranOut[observed.meta.ID] = observed.err
			continue
		}
		if observed.err != nil {
			failed[observed.meta.ID] = true
			problems = errors.Join(problems, watched.failing("progress:"+observed.meta.ID, observed.err))
			continue
		}
		meta, prior, isNew := observed.meta, observed.prior, observed.isNew
		head, pushed, gate := observed.head, observed.pushed, observed.gate
		lines, err := state.TailStatus(s.Store.Home.State, meta.ID, 200)
		if err != nil {
			problems = errors.Join(problems, err)
			continue
		}
		reportedAt, report := ownReport(lines, spawnTime(meta.SpawnGen))
		tree, isTreeRead := trees[meta.ID]
		screen, isAtAPIError, records, busy, gateStep, waiting, missing := s.workEvidence(meta, tree, isTreeRead, now)
		source := ""
		if !isNew && head != prior.Head {
			source = "commit"
		} else if !isNew && pushed != prior.Pushed {
			source = "push"
		} else if !isNew && gate != prior.Gate {
			source = "gate run change"
		} else if report != prior.Report && !reportedAt.IsZero() && !reportedAt.After(now) && !reportedAt.Before(prior.At) {
			source = "status report"
		} else if screen != "" && prior.Screen != "" && screen != prior.Screen {
			source = "screen output"
		} else if !prior.Records.IsZero() && records.After(prior.Records) {
			source = "transcript"
		} else if !prior.Busy.IsZero() && busy.After(prior.Busy) {
			source = "its own processes"
		} else if gateStep.Run != "" && gateStep.Step == "" && strings.HasPrefix(report, "waiting on "+gateStep.Run+": ") {
			source = "waiting on gate run " + gateStep.Run
		} else if gateStep.Run != "" && !gateStep.Parked && now.Sub(gateStep.Round) < gateStep.Usual {
			// The step runs in the no-mistakes daemon, not in the goblin's
			// own processes, and its agent may write nothing for half an
			// hour: the goblin waiting on it is working while it runs in
			// its usual time.
			source = "gate run " + gateStep.Run + " running its " + gateStep.Step + " step"
		}
		if source != "" {
			prior.At, prior.Source, prior.Woken = now, source, false
		}
		// A card reads its gate from the task's evaluation, which the end of
		// a turn asks for and a turn at work does not: a decision its goblin
		// answered mid-turn held the card at Blocked until the turn ended
		// (#1305). A gate run that moved has it read again.
		if !isNew && meta.Mode == "no-mistakes" && gate != prior.Gate {
			if _, err := s.Store.Queue(Action{ID: fmt.Sprintf("gate-%s-%d", meta.ID, now.UnixNano()), Kind: "evaluate", TaskID: meta.ID, Generation: meta.SpawnGen}); err != nil {
				problems = errors.Join(problems, fmt.Errorf("evaluation of %s after its gate run moved: %w", meta.ID, err))
			}
		}
		prior.Head, prior.Pushed, prior.Gate, prior.Report = head, pushed, gate, report
		if screen != "" {
			prior.Screen = screen
		}
		if records.After(prior.Records) {
			prior.Records = records
		}
		if busy.After(prior.Busy) {
			prior.Busy = busy
		}
		unread[meta.ID] = missing
		gateSteps[meta.ID] = gateStep
		waits[meta.ID] = waiting
		atAPIError[meta.ID] = isAtAPIError
		watched.Progress[meta.ID] = prior
		measured[meta.ID] = true
		standingAt, standing := standingReport(lines, spawnTime(meta.SpawnGen))
		phase, _, target, isReported := reportedProgress(s.statusTail, meta.ID, database.Reviews, standingAt, standing)
		if helper, isHelper := helpers[fsx.PathKey(taskPath(target))]; isReported && phase == "waiting" && isHelper && fsx.EqualPath(taskPath(helper.Parent), taskPath(meta.ID)) {
			awaitedHelper[meta.ID] = helper.ID
		}
	}
	// A pass the supervisor's own stop cut short read neither the machine
	// nor any goblin: it starts no blind spell and counts against no goblin.
	if ctx.Err() != nil {
		return problems
	}
	// Every read of a pass starts at once against its one deadline, so when
	// most reads ran out together the machine was slow, not any goblin: on
	// 2026-11-04 at 01:10Z ten goblins' reads ran out in one pass while two
	// test runs held the machine (#1630). The reads are not the same size: a
	// no-mistakes goblin's also asks the gate for its run, so on a loaded
	// machine those run out while a plain goblin's finishes (#2039). A read
	// that ran out counts against its goblin only when at least half the
	// pass's reads finished in time. Any other pass tells nothing of the
	// goblins whose reads ran out, so it neither counts nor ends their runs
	// of failed passes, and the CEO hears of it once, when such passes have
	// lasted as long as a stall takes to tell: no goblin that went quiet
	// during them can be stalled before then, and one that went quiet before
	// them keeps its clock, so its stall is raised by the first pass that
	// reads it. One read alone cannot tell the machine from its goblin and
	// stays the goblin's.
	isMachineSlow := reads > 1 && (reads-len(ranOut))*2 < reads
	if isMachineSlow {
		if watched.ProgressUnreadSince.IsZero() {
			watched.ProgressUnreadSince = now
		}
		if lasted := now.Sub(watched.ProgressUnreadSince); lasted >= PROGRESS_THRESHOLD && !watched.ProgressUnreadWoke {
			detail := fmt.Sprintf("progress_unread: most live goblins' progress reads have run out of time together on every pass for %d minutes, since %s, so the machine is too slow to read them, not any one goblin, and no stall has been judged since for a goblin whose read ran out; next: see what holds the machine with goblins gate turns and goblins runtime", int(lasted/time.Minute), watched.ProgressUnreadSince.UTC().Format("15:04Z"))
			if err := raiseFleetWake(s.Store.Home.State, "check", "progress", detail); err != nil {
				problems = errors.Join(problems, err)
			} else {
				watched.ProgressUnreadWoke = true
			}
		}
		for id := range ranOut {
			failed[id] = true
		}
	} else if len(measured) > 0 || reads == 0 {
		watched.ProgressUnreadSince, watched.ProgressUnreadWoke = time.Time{}, false
	}
	// A memory low slows every read at once: on 2026-10-08 the supervisor
	// woke the CEO with every goblin's read run out of time while 1.9 GB was
	// free. Those goblins wait for a reading that can see them.
	if !isMachineSlow && !watched.MemoryLow {
		for _, id := range slices.Sorted(maps.Keys(ranOut)) {
			failed[id] = true
			problems = errors.Join(problems, watched.failing("progress:"+id, ranOut[id]))
		}
	}
	watched.stillFailing("progress:", failed)
	for id := range measured {
		prior := watched.Progress[id]
		// While a goblin waits on its helper, the helper's progress is its
		// own, and a helper that stalls reports that itself; a paused one
		// reports nothing, so its parent's stall is the parent's to report.
		helper, isWaiting := awaitedHelper[id]
		if progress := watched.Progress[helper]; isWaiting && progress.At.After(prior.At) {
			prior.At, prior.Source, prior.Woken = progress.At, progress.Source+" (helper "+helper+")", false
		}
		prior.Seconds = max(0, int64(now.Sub(prior.At)/time.Second))
		// done and failed carry their own wake, and so does a parked decision
		// the CEO already owns, whether it reads blocked, needs-decision or
		// checks-passed. A declared wait carries one too when it names CI, a
		// deploy, the Overlord or memory. A wait on a task, or on a bare target
		// no record names, is judged by the goblin's own progress instead, so
		// one that never moves still reports a stall. A turn that ended on an
		// API error carries the monitor's wake naming the error, and the
		// supervisor carries the goblin on (#2863).
		kind := reportKind(prior.Report)
		isParkedNotWaiting := monitor.IsParkedDecisionVerb(kind) && kind != "waiting"
		isReportedElsewhere := monitor.IsTerminalVerb(kind) || isParkedNotWaiting || waitsOnWhatEndsItself(prior.Report) || atAPIError[id]
		// Evidence a memory low left unread says nothing of the goblin.
		isStarved := watched.MemoryLow && len(unread[id]) > 0
		// A goblin waiting by design, on what resumes it when it ends, is
		// stalled only once that wait has shown nothing new for the busy
		// budget the monitor gives the same wait.
		threshold := PROGRESS_THRESHOLD
		if len(waits[id]) > 0 {
			threshold = monitor.DefaultBusyTurnMax
		}
		if now.Sub(prior.At) >= threshold && !prior.Woken && !(isWaiting && measured[helper]) && !isReportedElsewhere && !isStarved {
			missing := bounded(strings.Join(unread[id], ", "), 400)
			detail := fmt.Sprintf("progress_stalled: %s has shown no new commit, push, gate run change, status report, screen output, transcript write or processor use by its own processes for %d minutes; last progress: %s; next: inspect its work and decide whether it should pause", id, prior.Seconds/60, prior.Source)
			if len(waits[id]) > 0 {
				detail += "; it waits on " + bounded(strings.Join(waits[id], ", "), 400) + ", which has shown nothing new either"
			}
			if missing != "" {
				detail += "; not read: " + missing
			}
			// A goblin waiting on a gate run that is itself stuck is told as
			// that, with the run and its step.
			if gateStep := gateSteps[id]; gateStep.Step != "" {
				if gateStep.Parked {
					detail = fmt.Sprintf("gate_parked: %s waits on gate run %s, parked at its %s step on an answer, and the goblin has shown nothing new for %d minutes. Next: see what the step asks with goblins pipeline status %s --run %s, then answer it or tell %s to", id, gateStep.Run, gateStep.Step, prior.Seconds/60, id, gateStep.Run, id)
				} else if gateStep.Round.IsZero() {
					detail = fmt.Sprintf("gate_stuck: %s waits on gate run %s, whose %s step has no recorded start and has shown no progress for %d minutes. Check it with goblins pipeline status %s --run %s", id, gateStep.Run, gateStep.Step, prior.Seconds/60, id, gateStep.Run)
				} else {
					detail = fmt.Sprintf("gate_stuck: %s waits on gate run %s, whose %s step has run for %d minutes, past the %s nine in ten of its rounds take on this machine, and neither the step nor the goblin has shown anything new for %d minutes. Next: see what the step is doing with goblins pipeline status %s --run %s and decide whether the run is still at work", id, gateStep.Run, gateStep.Step, int(now.Sub(gateStep.Round)/time.Minute), gateStep.Usual, prior.Seconds/60, id, gateStep.Run)
				}
				if missing != "" {
					detail += ". Not read: " + missing
				}
			}
			if err := raiseFleetWake(s.Store.Home.State, "check", id, detail); err != nil {
				problems = errors.Join(problems, err)
			} else {
				prior.Woken = true
			}
		}
		watched.Progress[id] = prior
	}
	return problems
}

// workEvidence is what the goblin's terminal and harness show of its work,
// read where the rest of the supervisor reads it: the digest of the output on
// its screen from the monitor's last look at it and whether that look found
// its turn ended on an API error, and from the board's last
// reading of its family tree the latest write its own records show (its
// conversation, or a sub-agent, shell, monitor or gate step under it) and the
// latest moment a job of its own processes started or used the processor, its
// gate run at a step it runs or is parked at, and what it waits on by design
// (fleettree.Tree.Waits). A helper hanging under it is a goblin of its own,
// whose progress its parent takes only while it waits on it. Evidence that
// could not be read is left empty and named in missing.
func (s *Service) workEvidence(meta state.TaskMeta, tree fleettree.Tree, isTreeRead bool, now time.Time) (screen string, isAtAPIError bool, records, busy time.Time, gate fleettree.GateStep, waits, missing []string) {
	observation, err := monitor.ReadObservation(s.Store.Home.State, meta.ID)
	if err != nil || observation.EndpointVerdict != monitor.ProbePresent || observation.ScreenUnreadSince != nil ||
		observation.Endpoint != (herdr.Target{Session: meta.HerdrSession, Pane: meta.HerdrPaneID}).String() ||
		observation.LastObserved.Before(spawnTime(meta.SpawnGen)) || now.Sub(observation.LastObserved) > evidenceFresh || observation.LastObserved.After(now.Add(time.Minute)) {
		missing = append(missing, "its screen, which the monitor has not read in the last two minutes")
	} else {
		screen, isAtAPIError = observation.OutputDigest, observation.Reason == monitor.APIError
	}
	if !isTreeRead || tree.Generation != meta.SpawnGen || now.Sub(tree.FetchedAt) > evidenceFresh {
		return screen, isAtAPIError, records, busy, gate, waits, append(missing, "its transcript and processes, which the board has not read in the last two minutes")
	}
	missing = append(missing, tree.Unread...)
	tree.Children = slices.DeleteFunc(slices.Clone(tree.Children), func(child fleettree.Node) bool { return child.Kind == fleettree.KindHelper })
	gate, _ = tree.Gate()
	return screen, isAtAPIError, tree.ActivityAt(), tree.Busy(), gate, tree.Waits(), missing
}

// ownReport is the goblin's latest report in lines, from the generation
// spawned at born when that is known: what it said it works on or waits on,
// or that it is done, blocked or failed.
func ownReport(lines []string, born time.Time) (time.Time, string) {
	for index := len(lines) - 1; index >= 0; index-- {
		stamp, event := state.SplitStatus(lines[index])
		if !born.IsZero() && stamp.Before(born.Truncate(time.Second)) {
			break
		}
		if reportKind(event) != "" {
			return stamp, event
		}
	}
	return time.Time{}, ""
}

// awaited is what the goblin's latest report says it waits on, which the
// family tree reads as its gate run when it names one: empty when it reports
// no wait, or a wait on one of selfEndingWaits, none of which is a run. A
// status log that cannot be read names no wait here, and the
// stall check, which reads the same log, reports it.
func (s *Service) awaited(meta state.TaskMeta) string {
	lines, _ := s.statusTail(meta.ID)
	_, report := ownReport(lines, spawnTime(meta.SpawnGen))
	rest, isWaiting := strings.CutPrefix(report, "waiting on ")
	target, _, _ := strings.Cut(rest, ": ")
	if !isWaiting || slices.Contains(selfEndingWaits, target) {
		return ""
	}
	return target
}

func (s *Service) observeWork(ctx context.Context, meta state.TaskMeta, gate string) (string, string, string, error) {
	head, err := runOutput(ctx, s.Options.Progress, meta.Worktree, "git", "rev-parse", "HEAD")
	if err != nil {
		return "", "", "", fmt.Errorf("progress for %s: %w", meta.ID, err)
	}
	// Only the branch checked out and the ref it was pushed to are read. A
	// listing of every ref opened each loose ref of the repository the
	// worktrees share, 2,923 files on 2026-12-02, and while an open on the
	// system drive took tens of milliseconds most goblins' progress reads ran
	// out of time together on every pass (#3217).
	ref, err := runQuery(ctx, s.Options.Progress, meta.Worktree, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return "", "", "", fmt.Errorf("push progress for %s: %w", meta.ID, err)
	}
	branch, isBranch := strings.CutPrefix(ref, "refs/heads/")
	pushed := ""
	if !isBranch {
		branch = ""
	} else if pushed, err = runQuery(ctx, s.Options.Progress, meta.Worktree, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+branch); err != nil {
		return "", "", "", fmt.Errorf("push progress for %s: %w", meta.ID, err)
	}
	if meta.Mode == "no-mistakes" && branch != "" && s.Options.Gate != nil {
		progress, err := s.Options.Gate.Progress(ctx, meta.Project, branch)
		if err != nil && !errors.Is(err, pipeline.ErrNoProgress) {
			return "", "", "", fmt.Errorf("gate progress for %s: %w", meta.ID, err)
		}
		// The whole run, as the task's evaluation reads it: a run that
		// ended, or whose pull request merged, with no step changing moved
		// on all the same.
		if err == nil {
			run, err := json.Marshal(progress)
			if err != nil {
				return "", "", "", err
			}
			gate = string(run)
		}
	}
	return head, pushed, gate, nil
}

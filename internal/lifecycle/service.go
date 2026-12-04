package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/state"
)

type Request struct {
	ID         string
	Generation string
	Operation  string
	Action     string
	Reason     string
	Until      string
	Session    string
	// ResumeNote is told to a goblin a resume brings back, after what its
	// record kept for it: the comeback after a restart says the machine
	// restarted.
	ResumeNote string
	// IsWatched says whoever asked reads the outcome from the command they
	// typed, so finishing the operation sends no notice: the CEO retiring a
	// goblin must not be woken by its own pause.
	IsWatched bool
	// IsHandoffEnd says the resume is goblins handoff return or cancel, the
	// only resumes that clear a handoff pause.
	IsHandoffEnd bool
}

type Operations struct {
	// Helpers pauses or stops the task's helpers as the task itself is
	// paused or stopped, first, so each gets its own record, and says what
	// became of each; one that fails is the task's problem to name, never a
	// reason to keep it running.
	Helpers func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error)
	Prepare func(context.Context, state.TaskMeta, string) error
	// Handoff is the handoff of a goblin that wrote none by its pause's
	// deadline, as its task stands before the stop (HandoffWriter).
	Handoff func(context.Context, state.TaskMeta) []byte
	// Withdraw tells a goblin whose pause failed while it ran that it is
	// not paused, taking back the instruction Prepare typed.
	Withdraw   func(context.Context, state.TaskMeta) error
	Stop       func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error)
	Checkpoint func(context.Context, state.TaskMeta, *state.Lifecycle) error
	// Resume relaunches the paused task its record describes. It names in
	// that record's gate fields the validation run the task resumes with,
	// which the resumed task's record keeps.
	Resume    func(context.Context, state.TaskMeta, *state.Lifecycle) error
	IsRunning func(context.Context, state.TaskMeta) (bool, error)
	Archive   func(context.Context, state.TaskMeta, *state.Lifecycle) (Preservation, error)
	// Admit says why the machine has no room for the resumed goblin's start,
	// or nil when it has.
	Admit  func() error
	Notify func(state.Lifecycle) error
	// HandOver hands on what the task's record keeps for a resume that
	// never runs, as a resume whose session a later start replaced, before
	// the operation writes its own record over it, and says whether it did:
	// one that did not leaves the record as it was, and what one that did
	// met after it is named in the operation's problems.
	HandOver func(state.TaskMeta, state.Lifecycle) (bool, error)
	// HandOverRelaunched hands on what an interrupted resume's record keeps
	// once a Resume finds the terminal its relaunch started already up, as
	// the board messages kept since that resume failed: the Resume relaunches
	// nothing, so no instruction carries them. It runs and answers as
	// HandOver does.
	HandOverRelaunched func(state.Lifecycle) (bool, error)
	// HandOverEnded hands on what the goblin's own record keeps for its
	// resume once a stop or a pause, as the action names, writes its own
	// record over it before that resume runs, as the board messages kept for
	// a paused goblin: the stop's record keeps no note and no resume runs
	// after it, and a pause over a failed resume's record replaces the
	// resume it waited for. It runs and answers as HandOver does.
	HandOverEnded func(meta state.TaskMeta, prior state.Lifecycle, action string) (bool, error)
}

type Service struct {
	StateDir    string
	PrepareWait time.Duration
	PauseWait   time.Duration
	Operations  Operations
}

func (service Service) Run(ctx context.Context, request Request) (result state.Lifecycle, err error) {
	if err := state.ValidTaskID(request.ID); err != nil {
		return result, err
	}
	if err := state.ValidTaskID(request.Operation); err != nil {
		return result, fmt.Errorf("operation identity: %w", err)
	}
	if request.Action != "pause" && request.Action != "resume" && request.Action != "stop" {
		return result, errors.New("action must be pause, resume or stop")
	}
	var pause *state.PauseCondition
	if request.Action == "pause" {
		condition, err := state.NewPauseCondition(request.Reason, request.Until, time.Now().UTC())
		if err != nil {
			return result, err
		}
		if condition.Reason == "dependency" && condition.Until == "task:"+request.ID {
			return result, errors.New("a paused task cannot wait on itself")
		}
		pause = &condition
	}
	lockName := ".lifecycle-" + request.ID + ".lock"
	if _, err := lock.AcquireExclusiveNamed(service.StateDir, lockName); err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, lock.ReleaseExclusiveNamed(service.StateDir, lockName)) }()
	prior, priorErr := state.ReadLifecycle(service.StateDir, request.ID)
	// A stop retires its task whatever its record holds, or no command could:
	// the cleanup refuses a record that is no valid record, since the gate run
	// a pause saved in it cannot be read either. So a stop writes a fresh
	// record over one, with nothing saved in it, and finds the task's gate run
	// by its branch, which its checkpoint aborts after keeping its commits
	// (#2263). A read that failed refuses, since a later one can find the
	// record whole.
	var invalid error
	if errors.Is(priorErr, state.ErrInvalidLifecycle) && request.Action == "stop" {
		prior, invalid, priorErr = state.Lifecycle{}, priorErr, nil
	}
	if priorErr != nil && !errors.Is(priorErr, os.ErrNotExist) {
		return result, priorErr
	}
	if prior.Operation == request.Operation {
		if prior.RequestGeneration != request.Generation || prior.Action != request.Action {
			return result, errors.New("operation identity was already used for another request")
		}
		if pause != nil && (prior.Pause == nil || prior.Pause.Reason != pause.Reason || prior.Pause.Until != pause.Until) {
			return result, errors.New("operation identity was already used for another pause condition")
		}
		if prior.Phase == "paused" || prior.Phase == "running" || prior.Phase == "stopped" || prior.Phase == "failed" {
			finished, finishErr := service.finish(prior)
			if prior.Phase == "failed" {
				finishErr = errors.Join(finishErr, errors.New(strings.Join(prior.Problems, "; ")))
			}
			return finished, finishErr
		}
	}
	if request.Action != "resume" {
		metadataLock := state.MetadataLockName(request.ID)
		if _, err := lock.AcquireExclusiveNamed(service.StateDir, metadataLock); err != nil {
			return result, err
		}
		defer func() { err = errors.Join(err, lock.ReleaseExclusiveNamed(service.StateDir, metadataLock)) }()
	}
	meta, err := state.ReadTaskMeta(service.StateDir, request.ID)
	if err != nil {
		return result, err
	}
	isSameResume := request.Action == "resume" && prior.Action == "resume" && prior.Phase == "resuming" && prior.Operation == request.Operation && meta.ResumeOperation == request.Operation
	if meta.SpawnGen != request.Generation && !isSameResume {
		return result, errors.New("task session changed; refresh before trying again")
	}
	// A handed-off task's branch is the cloud session's to build on until
	// goblins handoff return or cancel resumes it, so nothing else resumes it
	// or turns its pause into one that something else resumes. An earlier
	// session's record holds none of the session that runs now.
	isCurrentSession := prior.Generation == meta.SpawnGen
	if isCurrentSession && prior.IsHandedOff() {
		if request.Action == "resume" && !request.IsHandoffEnd {
			return result, errors.New("the task is handed off to a cloud session: goblins handoff return brings its work back and resumes it, and goblins handoff cancel resumes it without that work")
		}
		if request.Action == "pause" && pause.Reason != "handoff" {
			return result, errors.New("the task is handed off to a cloud session, so its handoff pause stays until goblins handoff return or cancel")
		}
	}
	// A handoff pause taken in place would keep the handoff the earlier pause
	// asked for, which was not written for publication.
	if request.Action == "pause" && pause.Reason == "handoff" && !state.IsHelperOperation(request.Operation) && isCurrentSession && prior.Phase == "paused" && prior.Pause != nil && prior.Pause.Reason != "handoff" {
		return result, fmt.Errorf("the task is paused for %s, and a handoff needs a handoff written for publication, which only a running goblin writes: resume it first", prior.Pause.Reason)
	}
	// A paused task paused again takes the new condition in place, so what
	// resumes it can be changed; what its pause stopped and kept stays, and
	// nothing is stopped again.
	if request.Action == "pause" && prior.Generation == meta.SpawnGen && prior.Phase == "paused" {
		result = prior
		result.Operation, result.RequestGeneration, result.Reason, result.Pause = request.Operation, request.Generation, request.Reason, pause
		result.Watched, result.NoticeSent = request.IsWatched, false
		return service.finish(result)
	}
	isAlreadyRunning := false
	if request.Action == "resume" {
		isInterruptedResume := prior.IsInterruptedResume(meta)
		// A pause that failed while its goblin ran took effect once its
		// terminal ended, so the goblin resumes as a paused one does.
		isEndedPause := false
		if prior.Action == "pause" && prior.Phase == "failed" && prior.Generation == meta.SpawnGen && service.Operations.IsRunning != nil {
			isRunning, err := service.Operations.IsRunning(ctx, meta)
			if err != nil {
				return result, fmt.Errorf("read whether the goblin's terminal runs: %w", err)
			}
			isEndedPause = !isRunning
		}
		if prior.Generation != meta.SpawnGen && !isInterruptedResume || prior.Phase != "paused" && !isEndedPause && !(prior.Action == "resume" && (prior.Phase == "failed" || prior.Phase == "resuming")) {
			return result, errors.New("only a paused task can resume")
		}
		// These checks refuse early, before the record changes. The relaunch
		// itself takes the home's spawn lock only around its terminal's
		// launch and admits it again under it, so a gate restart or a slow
		// harness startup here holds up no other start.
		if isInterruptedResume && service.Operations.IsRunning != nil {
			isAlreadyRunning, err = service.Operations.IsRunning(ctx, meta)
			if err != nil {
				return result, fmt.Errorf("verify the previous Resume launch: %w", err)
			}
		}
		if !isAlreadyRunning {
			if service.Operations.Admit != nil {
				if err := service.Operations.Admit(); err != nil {
					return result, err
				}
			}
		}
	}
	var handedOver error
	if service.Operations.HandOver != nil {
		var isHanded bool
		if isHanded, handedOver = service.Operations.HandOver(meta, prior); !isHanded {
			return result, handedOver
		}
	}
	// A Resume that finds its interrupted resume's terminal already up
	// relaunches nothing, so what that resume's record kept since its
	// relaunch began is handed on here or never.
	if isAlreadyRunning && service.Operations.HandOverRelaunched != nil {
		isHanded, err := service.Operations.HandOverRelaunched(prior)
		if !isHanded {
			return result, err
		}
		handedOver = errors.Join(handedOver, err)
	}
	// A stop's record keeps no note and no resume runs after it, and a pause
	// reaches here over its goblin's own record waiting for a resume only when
	// that record is a failed resume, since a paused goblin is paused again in
	// place above: the pause's record replaces it, so that resume never runs
	// again. What the record keeps for its resume is handed on here or never.
	if request.Action != "resume" && service.Operations.HandOverEnded != nil {
		isHanded, err := service.Operations.HandOverEnded(meta, prior, request.Action)
		if !isHanded {
			return result, err
		}
		handedOver = errors.Join(handedOver, err)
	}
	result = state.Lifecycle{ID: request.ID, Generation: meta.SpawnGen, RequestGeneration: request.Generation, Operation: request.Operation, Action: request.Action, Started: time.Now().UTC(), Reason: request.Reason, Title: meta.Title, GoblinName: meta.GoblinName, GoblinTitle: meta.GoblinTitle, Project: meta.Project, Kept: []string{"worktree " + meta.Worktree, "task session and branch"}, Session: prior.Session, Watched: request.IsWatched}
	if invalid != nil {
		result.Problems = append(result.Problems, "the task's lifecycle record could not be read, so whatever it kept, as a gate run its pause saved or messages kept for its resume, is lost: the stop wrote a fresh one and read the task's gate run by its branch, which a worktree gone or no longer a Git worktree does not name: "+invalid.Error())
	}
	if handedOver != nil {
		result.Problems = append(result.Problems, handedOver.Error())
	}
	// A stop of a running goblin keeps the run its resume carried on from as
	// well: while its worktree is gone or no longer a Git worktree, that run
	// is the only way left to find its gate run, and a stop retires the task,
	// so no resume ever takes it for its own (#2246).
	if (prior.Phase != "running" || request.Action == "stop") && (prior.Generation == meta.SpawnGen || prior.IsInterruptedResume(meta)) {
		result.GateRun, result.GateIntent, result.GateHead = prior.GateRun, prior.GateIntent, prior.GateHead
	}
	if request.Session != "" {
		result.Session = request.Session
	}
	result.Teardown = prior.Teardown
	result.Pause = prior.Pause
	switch request.Action {
	case "pause":
		result.Pause = pause
		result.Phase = "pausing"
		result.Handoff = filepath.Join(meta.TaskTmp, "pause-"+request.Operation+".md")
		// A pause cut short is retried with its own operation and finds at
		// its handoff's place whatever it wrote there before.
		if prior.Operation == request.Operation && prior.Phase == "pausing" {
			if info, statErr := os.Stat(result.Handoff); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
				result.HandoffFallback = prior.HandoffFallback
			}
		}
	case "stop":
		result.Phase = "stopping"
	case "resume":
		result.Phase = "resuming"
		result.ResumeNote = prior.ResumeNote
		result.Handoff, result.HandoffSaved, result.HandoffFallback = prior.Handoff, prior.HandoffSaved, prior.HandoffFallback
	}
	if err := service.save(&result); err != nil {
		return result, err
	}
	if request.Action == "resume" {
		if !isAlreadyRunning {
			told := prior
			if request.ResumeNote != "" {
				told.ResumeNote = strings.TrimPrefix(prior.ResumeNote+"\n"+request.ResumeNote, "\n")
			}
			err = service.Operations.Resume(ctx, meta, &told)
			// A relaunch refused for room started nothing, so the record
			// goes back to what it was, as for a Resume refused before the
			// record changed: a goblin paused for memory stays paused for
			// memory, the scheduler resumes it before it starts anything
			// new, and nobody is woken. On 2026-10-09 Pablo's resume was
			// recorded failed for 4.9 GB read under the spawn lock, so
			// nothing tried him again and three new tasks started first.
			if errors.Is(err, state.ErrNoRoom) {
				return prior, errors.Join(err, state.WriteLifecycle(service.StateDir, prior))
			}
			// So does a relaunch refused for anything else before it
			// published its replacement generation, which it does before it
			// starts a terminal: the pause, its reason and its condition
			// stay, and the status log says why. On 2026-10-10 a resume
			// refused for a gate policy older than the machine's was
			// recorded failed, so pd-whats-new stopped reading paused and a
			// wake said its host does not answer.
			if err != nil && !service.hasRelaunched(meta) {
				err = fmt.Errorf("%w: %w", state.ErrResumeRefused, err)
				return prior, errors.Join(err, state.WriteLifecycle(service.StateDir, prior), state.AppendStatus(service.StateDir, meta.ID, "lifecycle-refused: "+state.NormalizeStatusDetail(err.Error())))
			}
			// The run the relaunch resumed with is the task's, as the ended
			// run an authored admission continued its saved run with (#2462).
			result.GateRun, result.GateIntent, result.GateHead = told.GateRun, told.GateIntent, told.GateHead
		}
		if current, readErr := state.ReadTaskMeta(service.StateDir, meta.ID); readErr == nil {
			result.Generation = current.SpawnGen
		}
		result.Phase = "running"
	} else {
		var helpers []string
		if service.Operations.Helpers != nil {
			var helperErr error
			if helpers, helperErr = service.Operations.Helpers(ctx, meta, &result); helperErr != nil {
				result.Problems = append(result.Problems, helperErr.Error())
			}
		}
		if request.Action == "pause" {
			wait := service.PauseWait
			if wait <= 0 {
				wait = 5 * time.Second
			}
			prepare, cancelPrepare := context.WithTimeout(ctx, service.deliveryWait())
			prepared := make(chan error, 1)
			go func() { prepared <- service.Operations.Prepare(prepare, meta, result.Handoff) }()
			waiting, cancelWait := prepare, cancelPrepare
			ticker := time.NewTicker(20 * time.Millisecond)
		waitForHandoff:
			for {
				// A published final handoff proves completion even if native delivery missed the working screen.
				if info, statErr := os.Stat(result.Handoff); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
					result.HandoffSaved = true
					break
				}
				select {
				case prepareErr := <-prepared:
					prepared = nil
					if prepareErr != nil {
						break waitForHandoff
					}
					cancelPrepare()
					waiting, cancelWait = context.WithTimeout(ctx, wait)
				case <-waiting.Done():
					break waitForHandoff
				case <-ticker.C:
				}
			}
			ticker.Stop()
			cancelWait()
			cancelPrepare()
			if prepared != nil {
				<-prepared
			}
			if info, statErr := os.Stat(result.Handoff); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
				result.HandoffSaved = true
			}
			if !result.HandoffSaved {
				service.writeHandoff(ctx, meta, &result)
			}
		}
		result.Stopped, err = service.Operations.Stop(ctx, meta, &result)
		result.Stopped = append(result.Stopped, helpers...)
		// A pause takes effect once the goblin's terminal has ended, whatever
		// the sweep for its other processes met: a busy goblin that missed
		// its stopping point is the one holding the memory a pause is for,
		// and its session is kept for its resume.
		if request.Action == "pause" && errors.As(err, new(UnfinishedStop)) {
			result.Problems = append(result.Problems, err.Error())
			err = nil
		}
		if err == nil && service.Operations.Checkpoint != nil {
			err = service.Operations.Checkpoint(ctx, meta, &result)
		}
		// A pause whose goblin's terminal no longer runs took effect,
		// whatever the rest of its stop met: the goblin is paused, what its
		// stop met is named, and its session is kept for its resume.
		if err != nil && request.Action == "pause" && service.Operations.IsRunning != nil {
			if isRunning, runErr := service.Operations.IsRunning(ctx, meta); runErr == nil && !isRunning {
				result.Problems = append(result.Problems, err.Error())
				err = nil
			}
		}
		if err == nil {
			if request.Action == "pause" {
				result.Phase = "paused"
			} else {
				var kept Preservation
				kept, err = service.Operations.Archive(ctx, meta, &result)
				result.Kept = kept.Kept
				result.Phase = "stopped"
			}
		}
	}
	if err != nil {
		result.Phase = "failed"
		result.Problems = append(result.Problems, err.Error())
		// The goblin was told to stop at its stopping point and believes
		// it is paused once it has, while its session runs on: on
		// 2026-10-08 Shirley sat idle at her prompt "still paused" until
		// the CEO told her otherwise.
		if request.Action == "pause" && service.Operations.Withdraw != nil {
			withdraw, cancel := context.WithTimeout(ctx, service.deliveryWait())
			if withdrawErr := service.Operations.Withdraw(withdraw, meta); withdrawErr != nil {
				result.Problems = append(result.Problems, "could not tell the goblin it is not paused: "+withdrawErr.Error())
			} else {
				result.Problems = append(result.Problems, "told the goblin it is not paused, so it carries on")
			}
			cancel()
		}
	}
	finished, finishErr := service.finish(result)
	return finished, errors.Join(err, finishErr)
}

// hasRelaunched says whether a resume's relaunch of meta's task published a
// replacement generation, from which point its terminal may run. A record that
// cannot be read proves nothing, so it counts as relaunched.
func (service Service) hasRelaunched(meta state.TaskMeta) bool {
	current, err := state.ReadTaskMeta(service.StateDir, meta.ID)
	return err != nil || current.SpawnGen != meta.SpawnGen
}

// PauseInstruction asks the task to reach its stopping point. The handoff's
// appearance ends the pause wait, so it is published last, after any push,
// and by rename so a partly written file never counts.
func PauseInstruction(handoff string) string {
	return "Pause requested. You have five seconds to reach a stopping point: finish the step in hand, then push your branch if its mode allows. As your very last action, write your handoff to " + handoff + ".partial and rename it to " + handoff + "; that file ends the wait, and your session and processes stop right after it appears. Retain all work and never bypass a gate."
}

// HandoffPauseInstruction asks the task handed off to a cloud session for
// its handoff as PauseInstruction does, written for the pull request body it
// is published in.
func HandoffPauseInstruction(handoff string) string {
	return "Pause requested: your task is being handed off to a cloud session, which reads your handoff in a pull request body anyone with access to the repository can see. You have five seconds to reach a stopping point: finish the step in hand and commit it. As your very last action, write your handoff to " + handoff + ".partial and rename it to " + handoff + "; that file ends the wait, and your session and processes stop right after it appears. Write it as you would write a public issue: what is done and what is left, with no path on this machine, no credential, no brief text and no private project's name, since a handoff that holds one is refused rather than published. Retain all work and never bypass a gate."
}

// writeHandoff writes the handoff of record's goblin, which wrote none by its
// pause's deadline, before the stop ends the runs it names, and says so in
// record's problems. A handoff the goblin published meanwhile is its own and
// is never replaced.
func (service Service) writeHandoff(ctx context.Context, meta state.TaskMeta, record *state.Lifecycle) {
	if service.Operations.Handoff == nil {
		record.Problems = append(record.Problems, "Stopping-point deadline reached or request failed; no new handoff was saved")
		return
	}
	// The handoff is staged beside its place and put there only if nothing
	// is, so it is there whole or not at all: one created and then written
	// was left empty by a pause ended between the two, and every later pause
	// could neither count it nor write over it (#1707).
	// The mark is saved before the fallback is, so a pause cut short after it
	// and retried never takes the fallback for the goblin's own.
	staged, err := fsx.Stage(record.Handoff, service.Operations.Handoff(ctx, meta))
	if err == nil {
		defer staged.Discard()
		record.HandoffFallback = true
		err = service.save(record)
	}
	if err == nil {
		writingHandoff()
		err = staged.CommitNewContext(ctx)
	}
	if err != nil {
		record.HandoffFallback = false
		if saveErr := service.save(record); saveErr != nil {
			record.Problems = append(record.Problems, "the pause's record could not be saved without its fallback handoff mark: "+saveErr.Error())
		}
	}
	if errors.Is(err, os.ErrExist) {
		if info, statErr := os.Stat(record.Handoff); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
			record.HandoffSaved = true
			return
		}
	}
	if err != nil {
		record.Problems = append(record.Problems, "Stopping-point deadline reached or request failed, and the handoff the pause wrote for the goblin was not saved: "+err.Error())
		return
	}
	record.HandoffSaved = true
	record.Problems = append(record.Problems, "the goblin wrote no handoff by its stopping-point deadline, so the pause wrote one for it from the task's record")
}

// writingHandoff runs as the handoff the pause wrote is about to be put in
// place, for a test that ends its writer there.
var writingHandoff = func() {}

// PAUSE_WITHDRAWAL takes back a PauseInstruction whose pause failed while the
// goblin's session ran on.
const PAUSE_WITHDRAWAL = "The pause did not take effect: your session was not stopped, so you are not paused. Carry on with your work from where you stopped."

// deliveryWait bounds typing a line into the goblin's terminal.
func (service Service) deliveryWait() time.Duration {
	if service.PrepareWait <= 0 {
		return time.Minute
	}
	return service.PrepareWait
}

func (service Service) save(record *state.Lifecycle) error {
	record.Updated = time.Now().UTC()
	return state.WriteLifecycle(service.StateDir, *record)
}

func (service Service) finish(record state.Lifecycle) (state.Lifecycle, error) {
	if record.NoticeSent {
		return record, nil
	}
	if err := service.save(&record); err != nil {
		return record, err
	}
	if record.Phase == "stopped" && record.Generation == "queued" {
		if err := state.WriteOutcome(service.StateDir, state.Outcome{ID: record.ID, Generation: record.Generation, Title: record.Title, GoblinName: record.GoblinName, GoblinTitle: record.GoblinTitle, Project: record.Project, Phase: "stopped", Reason: record.Reason, At: record.Updated}); err != nil {
			return record, err
		}
	}
	if record.Generation != "queued" || record.Phase == "stopped" {
		detail := "lifecycle-" + record.Phase + ": " + state.NormalizeStatusDetail(strings.Join(append([]string{record.Reason}, record.Kept...), "; "))
		if status := record.TeardownStatus(); status != "" {
			detail += "; " + status
		}
		if err := state.AppendStatus(service.StateDir, record.ID, detail); err != nil {
			return record, err
		}
	}
	if !record.Watched {
		if err := service.Operations.Notify(record); err != nil {
			return record, err
		}
	}
	record.NoticeSent = true
	return record, service.save(&record)
}

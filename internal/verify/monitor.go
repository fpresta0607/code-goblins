package verify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/awake"
	"github.com/fpresta0607/code-goblins/internal/execx"
)

type ExecutionState string

const (
	Queued           ExecutionState = "queued"
	Admitted         ExecutionState = "admitted"
	Running          ExecutionState = "running"
	Completed        ExecutionState = "completed"
	Interrupted      ExecutionState = "interrupted"
	CleanupUncertain ExecutionState = "cleanup_uncertain"
)

type Headroom struct {
	PhysicalAvailable uint64 `json:"physical_available_bytes"`
	CommitAvailable   uint64 `json:"commit_available_bytes"`
}

type Measurement struct {
	State                             ExecutionState  `json:"state"`
	Usage                             execx.TreeUsage `json:"usage"`
	MinimumHeadroom                   Headroom        `json:"minimum_headroom"`
	SampledPeakPrivateWorkingSetBytes uint64          `json:"sampled_peak_private_working_set_bytes"`
	Samples                           uint64          `json:"samples"`
	WallSeconds                       float64         `json:"wall_seconds"`
	CleanupConfirmed                  bool            `json:"cleanup_confirmed"`
	// Leftovers are what the command left running once its own process had
	// exited and its linger had passed, which the run then ended.
	Leftovers []Leftover `json:"leftovers,omitempty"`
	// Spared are the machine services the command started, with what runs
	// under them, which the run's end left running: Docker Desktop, the
	// no-mistakes daemon or the page server serves the whole machine
	// (proc.ServiceOf).
	Spared []Leftover `json:"spared,omitempty"`
}

// ErrLimit is the failure of a command that ran past its limit.
var ErrLimit = errors.New("verify: the command ran past its limit")

// ErrIdle is the failure of a run that held its turn and did no work for its
// hold's Idle, and ErrCap that of one that held it past its hold's Cap.
var (
	ErrIdle = errors.New("verify: the run did no work while it held its turn")
	ErrCap  = errors.New("verify: the run held its turn past its cap")
)

// ErrNoTurn is the failure of a run that took no turn, or one interrupted
// once it had taken it, so its command never started, and ErrNotStarted that
// of one that took its turn and gave it back because its command could not
// start.
var (
	ErrNoTurn     = errors.New("verify: the run took no turn")
	ErrNotStarted = errors.New("verify: the command did not start")
)

// ErrPressure is the failure of a run free memory or commit stayed under its
// desktop reserve through: the run ended its command for the machine's sake,
// so its exit code is no result of the command's own.
var ErrPressure = errors.New("verify: reserve pressure")

// Leftover is a process a command left running, by image name and pid.
type Leftover struct {
	Name string `json:"name"`
	PID  int    `json:"pid"`
}

// MeasuredJob retains custody until cleanup is confirmed. A caller must not
// give its admission turn back when EndAndWait fails. EndAndWait spares a
// machine service and what runs under it, and returns them once nothing
// else is left in the job.
type MeasuredJob interface {
	Usage() (execx.TreeUsage, error)
	Members() ([]execx.EndedProcess, error)
	EndAndWait(context.Context) (execx.TreeUsage, []execx.EndedProcess, error)
}

// Monitor observes an admitted job. Reserve is the memory the run leaves
// the desktop, a cancellation threshold, not a memory reservation or a
// kernel limit. It sits under the admission floor, since a run admitted at
// the floor uses the memory between the two, and a dimension left at zero
// takes DefaultDesktopReserve's.
type Monitor struct {
	Reserve  Headroom
	Headroom func() (Headroom, error)
	// Sustain, ten seconds unless set, is how long free memory must stay
	// under the reserve before the run is cancelled. Free memory is the
	// whole machine's, so one sample under it can be another program's
	// spike.
	Sustain time.Duration
	Poll    time.Duration
	Grace   time.Duration
	// Exited is closed once the command's own process has exited. Linger,
	// ten seconds unless set, is how long what it left running may run on
	// after it. What still runs then, or once free memory has stayed under
	// the reserve for Sustain after the exit, is ended and named as a
	// leftover, and the run keeps the command's own result. Without Exited
	// the run waits for the whole job, and pressure fails it.
	Exited <-chan struct{}
	Linger time.Duration
	// Cancel requests graceful cancellation and must return promptly.
	Cancel func() error
	// Observe persists a sample. Failure interrupts the run.
	Observe func(Measurement) error
	// Hold bounds how long the run holds its turn while its command runs.
	Hold Hold
}

// Hold bounds how long a run holds its turn of the machine's heavy line by
// the processor time its job uses, which a run stuck at a prompt or on a
// wait with no end does not use: on 2026-11-12 one such run held the line
// for 31 minutes, the last 17 of them idle, while eight runs waited (#2409).
// The run is quiet for as long as its job has not used another Work of
// processor time, so a Work of zero has it never quiet, as a run whose work
// runs outside its job, in Docker's or WSL's virtual machine, must be. A
// zero Idle, Cap or Busy bounds nothing of its own.
type Hold struct {
	Work time.Duration
	// Idle ends a run once it has been quiet that long, at any age (ErrIdle).
	Idle time.Duration
	// Cap is how long a run holds its turn. Past it, a run is ended once it
	// has been quiet for Busy, so a run that is still working when it
	// reaches its cap runs on and keeps its result, and once it has held its
	// turn for Overtime more whatever it does (ErrCap).
	Cap, Busy, Overtime time.Duration
	// PassedCap, when set, is told once that the run passed its cap still
	// working.
	PassedCap func()
}

func (monitor Monitor) Watch(ctx context.Context, tree MeasuredJob) (Measurement, error) {
	start := time.Now()
	result := Measurement{State: Running}
	if monitor.Reserve.PhysicalAvailable == 0 {
		monitor.Reserve.PhysicalAvailable = DefaultDesktopReserve.PhysicalAvailable
	}
	if monitor.Reserve.CommitAvailable == 0 {
		monitor.Reserve.CommitAvailable = DefaultDesktopReserve.CommitAvailable
	}
	if monitor.Poll <= 0 {
		monitor.Poll = time.Second
	}
	if monitor.Grace <= 0 {
		monitor.Grace = 2 * time.Second
	}
	monitor.Grace = min(monitor.Grace, 30*time.Second)
	if monitor.Linger <= 0 {
		monitor.Linger = 10 * time.Second
	}
	if monitor.Sustain <= 0 {
		monitor.Sustain = 10 * time.Second
	}
	var exitedAt, pressedSince time.Time
	hold := monitor.Hold
	heldFrom, workedAt, polledAt := start, start, start
	worked, hasPassedCap := time.Duration(0), false
	ticker := time.NewTicker(monitor.Poll)
	defer ticker.Stop()
	var failure error
	for {
		if failure = ctx.Err(); failure != nil {
			break
		}
		// A machine that paused, as a laptop that sleeps does, stopped the
		// run with it, so the hold counts none of a poll that came more than
		// awake.PauseAfter late, as an awake timeout does.
		polled := time.Now()
		if late := polled.Sub(polledAt) - monitor.Poll; late > awake.PauseAfter {
			heldFrom, workedAt = heldFrom.Add(late), workedAt.Add(late)
		}
		polledAt = polled
		if monitor.Headroom == nil {
			failure = errors.New("verify: machine headroom cannot be read")
			break
		}
		headroom, err := monitor.Headroom()
		if err != nil {
			failure = fmt.Errorf("verify: read machine headroom: %w", err)
			break
		}
		usage, err := tree.Usage()
		if err != nil {
			failure = fmt.Errorf("verify: read job usage: %w", err)
			break
		}
		result.Usage = usage
		if result.Samples == 0 {
			result.MinimumHeadroom = headroom
		} else {
			result.MinimumHeadroom.PhysicalAvailable = min(result.MinimumHeadroom.PhysicalAvailable, headroom.PhysicalAvailable)
			result.MinimumHeadroom.CommitAvailable = min(result.MinimumHeadroom.CommitAvailable, headroom.CommitAvailable)
		}
		result.Samples++
		result.SampledPeakPrivateWorkingSetBytes = max(result.SampledPeakPrivateWorkingSetBytes, usage.SampledPrivateWorkingSetBytes)
		result.WallSeconds = time.Since(start).Seconds()
		if monitor.Observe != nil {
			if failure = monitor.Observe(result); failure != nil {
				break
			}
		}
		if exitedAt.IsZero() && monitor.Exited != nil {
			select {
			case <-monitor.Exited:
				exitedAt = time.Now()
			default:
			}
		}
		if headroom.PhysicalAvailable >= monitor.Reserve.PhysicalAvailable && headroom.CommitAvailable >= monitor.Reserve.CommitAvailable {
			pressedSince = time.Time{}
		} else if pressedSince.IsZero() {
			pressedSince = time.Now()
		}
		isPressed := !pressedSince.IsZero() && time.Since(pressedSince) >= monitor.Sustain
		// Once the command's own process has exited, its result is its own,
		// so pressure then ends what it left as the linger's end does and
		// fails nothing.
		if isPressed && exitedAt.IsZero() {
			failure = fmt.Errorf("%w for %s: %.1f GB of memory and %.1f GB of commit available, under the desktop reserve of %.1f GB and %.1f GB", ErrPressure, monitor.Sustain, Gigabytes(headroom.PhysicalAvailable), Gigabytes(headroom.CommitAvailable), Gigabytes(monitor.Reserve.PhysicalAvailable), Gigabytes(monitor.Reserve.CommitAvailable))
			break
		}
		if usage.CPU-worked >= hold.Work {
			worked, workedAt = usage.CPU, time.Now()
		}
		// What the command left once its own process exited is the linger's.
		if exitedAt.IsZero() {
			held, quiet := time.Since(heldFrom), time.Since(workedAt)
			if hold.Idle > 0 && quiet >= hold.Idle {
				failure = fmt.Errorf("%w: its processes used under %s of processor time in %s", ErrIdle, hold.Work, quiet.Round(time.Second))
				break
			}
			if hold.Cap > 0 && held >= hold.Cap {
				if held >= hold.Cap+hold.Overtime {
					failure = fmt.Errorf("%w of %s and its %s of overtime", ErrCap, hold.Cap, hold.Overtime)
					break
				}
				if hold.Busy > 0 && quiet >= hold.Busy {
					failure = fmt.Errorf("%w of %s, and its processes used under %s of processor time in %s", ErrCap, hold.Cap, hold.Work, quiet.Round(time.Second))
					break
				}
				if !hasPassedCap && hold.PassedCap != nil {
					hold.PassedCap()
				}
				hasPassedCap = true
			}
		}
		if failure = ctx.Err(); failure != nil {
			break
		}
		if usage.ActiveProcesses == 0 {
			break
		}
		if !exitedAt.IsZero() && (isPressed || time.Since(exitedAt) >= monitor.Linger) {
			members, err := tree.Members()
			if err != nil {
				failure = fmt.Errorf("verify: read what the command left running: %w", err)
				break
			}
			// Windows can count an exited process in its job for a moment
			// after, and Members names only what still runs.
			for _, member := range members {
				result.Leftovers = append(result.Leftovers, Leftover{Name: member.Name, PID: member.PID})
			}
			break
		}
		// The command's exit is sampled at once, so a quick command does not
		// wait out a whole poll before its run can end.
		var exit <-chan struct{}
		if exitedAt.IsZero() {
			exit = monitor.Exited
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-exit:
		}
	}
	result.State = Completed
	if failure != nil {
		result.State = Interrupted
		if monitor.Cancel != nil {
			failure = errors.Join(failure, monitor.Cancel())
			// The caller's context is already canceled. The grace interval is
			// separate, bounded, and followed by verified whole-job termination.
			timer := time.NewTimer(monitor.Grace)
			<-timer.C
		}
	}
	cleanupContext, cancel := awake.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	usage, spared, cleanupError := tree.EndAndWait(cleanupContext)
	if cleanupError == nil && len(spared) == 0 && usage.ActiveProcesses != 0 {
		cleanupError = errors.New("verify: cleanup returned active workers")
	}
	if cleanupError != nil {
		result.State = CleanupUncertain
		failure = errors.Join(failure, fmt.Errorf("verify: cleanup uncertain: %w", cleanupError))
	} else {
		result.CleanupConfirmed = true
		result.Usage = usage
		// A service the end spared is no leftover it ended.
		for _, process := range spared {
			result.Spared = append(result.Spared, Leftover{Name: process.Name, PID: process.PID})
			result.Leftovers = slices.DeleteFunc(result.Leftovers, func(leftover Leftover) bool {
				return leftover.PID == process.PID && strings.EqualFold(leftover.Name, process.Name)
			})
		}
	}
	result.WallSeconds = time.Since(start).Seconds()
	if monitor.Observe != nil {
		if err := monitor.Observe(result); err != nil {
			failure = errors.Join(failure, fmt.Errorf("verify: record final measurement: %w", err))
			if result.State == Completed {
				result.State = Interrupted
			}
		}
	}
	if err := ctx.Err(); err != nil {
		failure = errors.Join(failure, err)
		if result.State == Completed {
			result.State = Interrupted
		}
	}
	return result, failure
}

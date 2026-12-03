package supervisor

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// CheckLaunch refuses a start, a resume or a spawn of harness while memory or
// commit is under what room says it needs, or the disk under its floor. A
// harness not chosen yet is priced as the costliest. No count of goblins
// refuses one: memory alone says whether another fits.
func CheckLaunch(memory Memory, room Room, harness string, disk Disk) error {
	if short := room.Shortfall(memory, room.startHarness(harness)); short != "" {
		return errors.New(short)
	}
	if short := disk.Shortfall(); short != "" {
		return errors.New(diskRefusal(short))
	}
	return nil
}

// processorsBusy says why the supervisor starts no goblin by itself at this
// reading, the performance cores being too busy to leave the Overlord's own
// apps room, or "" when they have room or are not read. A Start or Resume he
// clicks does not ask it, and neither does a spawn typed at the command line.
// A reading that fails is reported and holds nothing: memory and disk are the
// floors, and this is a courtesy to his apps.
func (s *Service) processorsBusy() string {
	dispatch := s.Options.Dispatch
	if dispatch == nil || dispatch.Processors == nil {
		return ""
	}
	processors, err := dispatch.Processors()
	if err != nil {
		s.publish(fmt.Errorf("the processors cannot be read, so no start waits on them: %w", err))
		return ""
	}
	return processors.shortfall()
}

// SlotHold says why no goblin starts or resumes by itself at the reading
// memory, or "" when one may: a new session takes about 1 GB (a start
// not yet measured costs unmeasuredStartCost), and memory and
// commit less that must still meet floor, what the machine's heavy line keeps
// for its next test run as goblins gate turns shows it, so both test slots stay
// usable. The Overlord set this rule on 2026-11-02, by free memory and no
// count of goblins, after goblins started over the next-start mark were
// paused at the memory floor minutes later while heavy steps waited (#1926).
func SlotHold(floor uint64, memory Memory) string {
	free := min(memory.Available, memory.CommitAvailable)
	if free >= floor+unmeasuredStartCost {
		return ""
	}
	return fmt.Sprintf("%.1f GB of memory and commit is free; the next test run needs %.1f GB and a new goblin 1 GB", gigabytes(free), gigabytes(floor))
}

// LineRoom is the room the machine's heavy line keeps at a reading of
// memory: Hold, as SlotHold says it, the Floor its next test run needs free,
// which is zero when the line is not read, and how many runs are Waiting in
// it.
type LineRoom struct {
	Hold    string
	Floor   uint64
	Waiting int
}

// MachineHeavyLine is the room the machine's heavy line keeps at the reading
// memory for its next run: the run at its head, or one of the default
// estimate when none waits.
func MachineHeavyLine(memory Memory) (LineRoom, error) {
	dir, err := verify.AdmissionDir()
	if err != nil {
		return LineRoom{}, err
	}
	_, waiting, err := verify.Line(dir)
	if err != nil {
		return LineRoom{}, err
	}
	var head verify.Standing
	if len(waiting) > 0 {
		head = waiting[0]
	}
	floor, err := verify.HeadFloor(dir, head, 0)
	if err != nil {
		return LineRoom{}, err
	}
	return LineRoom{Hold: SlotHold(floor, memory), Floor: floor, Waiting: len(waiting)}, nil
}

// MachineLineStall says how the machine's heavy line stands still at the
// reading memory: a turn free, runs waiting and memory and commit at the
// floor of the run at its head, which should then take its turn, or the
// line's lock held long by a live process, whether or not a turn is free or
// a run waits, since a run joins the line and gives its turn back only while
// it holds that lock (#2433). It names that lock whenever it is held long,
// and says "" when the line moves or, with the lock not held long, waits for
// memory or a turn. A light run beside the slots holds no turn of the line's,
// so only the slots' holders are counted against it.
func MachineLineStall(memory Memory) (string, error) {
	dir, err := verify.AdmissionDir()
	if err != nil {
		return "", err
	}
	capacity, _, err := verify.AdmissionLimits(dir)
	if err != nil {
		return "", err
	}
	holding, waiting, err := verify.Line(dir)
	if err != nil {
		return "", err
	}
	holding = slices.DeleteFunc(holding, func(run verify.Standing) bool { return run.IsLight })
	stuck, err := verify.StuckLock(dir, time.Now())
	if err != nil {
		return "", err
	}
	var held string
	if stuck != nil {
		held = fmt.Sprintf("; the line's lock (custody-mutation) has been held by pid %d for %s, and no run can join the line while it is held", stuck.PID, time.Since(stuck.Acquired).Round(time.Second))
	}
	if len(holding) >= capacity || len(waiting) == 0 {
		if stuck == nil {
			return "", nil
		}
		return fmt.Sprintf("%d of %d turns free and %d in line%s", max(capacity-len(holding), 0), capacity, len(waiting), held), nil
	}
	floor, err := verify.HeadFloor(dir, waiting[0], 0)
	if err != nil {
		return "", err
	}
	free := min(memory.Available, memory.CommitAvailable)
	if free < floor && stuck == nil {
		return "", nil
	}
	return fmt.Sprintf("%d of %d turns free and %d in line, %s first, with %.1f GB of memory and commit free against its %.1f GB floor%s", capacity-len(holding), capacity, len(waiting), waiting[0].Who, gigabytes(free), gigabytes(floor), held), nil
}

// longTurnWait is how long a goblin's own turn waits in the heavy line before
// the CEO is woken for it: the line's aging limit of 20 minutes puts it ahead
// of every gate Test step that asks after it, so a turn still waiting an hour
// on is held by something the line does not order (#2416).
const longTurnWait = time.Hour

// MachineLongTurnWaits reads the goblins' own turns that have waited in the
// machine's heavy line longTurnWait or longer at now: neither a gate's Test
// step nor a run at the lowest priority, which waits by design.
func MachineLongTurnWaits(now time.Time) ([]verify.Standing, error) {
	dir, err := verify.AdmissionDir()
	if err != nil {
		return nil, err
	}
	_, waiting, err := verify.Line(dir)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(waiting, func(run verify.Standing) bool {
		return run.IsTestStep || run.IsLowPriority || now.Sub(run.Since) < longTurnWait
	}), nil
}

// LineWait is the machine's heavy line's wait at one moment: how long the
// run that has waited longest has waited, how many runs wait, and who that
// run is.
type LineWait struct {
	Longest time.Duration
	Waiting int
	Who     string
}

// MachineLineWait reads the machine's heavy line's wait at now, each run's
// wait as goblins gate turns shows it, from when it joined the line. A run at
// the lowest priority waits by design and is left out.
func MachineLineWait(now time.Time) (LineWait, error) {
	dir, err := verify.AdmissionDir()
	if err != nil {
		return LineWait{}, err
	}
	_, waiting, err := verify.Line(dir)
	if err != nil {
		return LineWait{}, err
	}
	return lineWait(waiting, now), nil
}

// lineWait is the wait of the runs waiting at now, those at the lowest
// priority left out.
func lineWait(waiting []verify.Standing, now time.Time) LineWait {
	var wait LineWait
	for _, run := range waiting {
		if run.IsLowPriority {
			continue
		}
		wait.Waiting++
		if waited := now.Sub(run.Since); waited > wait.Longest || wait.Waiting == 1 {
			wait.Longest, wait.Who = max(waited, 0), run.Who
		}
	}
	return wait
}

// MachineTurnHolders reads the tasks whose goblins hold a turn of the
// machine's heavy line, a slot or a light turn beside them, any verification
// a gate's Test step included: the task each holder's card names, as goblins
// gate turn names its run's, or else the one its environment names in
// GOBLINS_TASK_ID, which every run a goblin starts inherits from its
// terminal, a detached run whose starter has ended too. A holder whose card
// names none and whose environment cannot be read, or names none, is no
// goblin's, as is one whose environment sets NO_MISTAKES_GATE: a gate's step
// runs in the gate daemon's environment, which can be another goblin's.
func MachineTurnHolders() ([]string, error) {
	dir, err := verify.AdmissionDir()
	if err != nil {
		return nil, err
	}
	holding, _, err := verify.Line(dir)
	if err != nil {
		return nil, err
	}
	var tasks []string
	for _, run := range holding {
		if run.Task != "" {
			tasks = append(tasks, run.Task)
			continue
		}
		environment, err := proc.Environment(run.PID)
		if err != nil {
			continue
		}
		var task string
		isUnderGate := false
		for _, entry := range environment {
			name, value, _ := strings.Cut(entry, "=")
			switch {
			case strings.EqualFold(name, "GOBLINS_TASK_ID"):
				task = value
			case strings.EqualFold(name, "NO_MISTAKES_GATE") && value != "":
				isUnderGate = true
			}
		}
		if task != "" && !isUnderGate {
			tasks = append(tasks, task)
		}
	}
	return tasks, nil
}

// heavyLineRoom is the room the machine's heavy line keeps at this reading,
// whose Hold says why the supervisor starts and resumes no goblin by itself,
// as SlotHold says it, or is "" when it may or the line is not read. A line
// that cannot be read holds nothing, as processors that cannot be read hold
// nothing, and is reported once it stays unread failingPasses readings in a
// row.
func (s *Service) heavyLineRoom(w *fleetWakes, memory Memory) (LineRoom, error) {
	dispatch := s.Options.Dispatch
	if dispatch == nil || dispatch.HeavyLine == nil {
		return LineRoom{}, nil
	}
	room, err := dispatch.HeavyLine(memory)
	if err != nil {
		err = fmt.Errorf("the machine's heavy line cannot be read, so no start waits on it: %w", err)
	}
	return room, w.failing("heavy-line", err)
}

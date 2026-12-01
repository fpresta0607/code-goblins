package verify

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

type measuredTree struct {
	usage        execx.TreeUsage
	readError    error
	members      []execx.EndedProcess
	membersError error
	cleanupError error
	spared       []execx.EndedProcess
	wasCleaned   bool
}

func (tree *measuredTree) Usage() (execx.TreeUsage, error) { return tree.usage, tree.readError }
func (tree *measuredTree) Members() ([]execx.EndedProcess, error) {
	return tree.members, tree.membersError
}
func (tree *measuredTree) EndAndWait(context.Context) (execx.TreeUsage, []execx.EndedProcess, error) {
	tree.wasCleaned = true
	usage := tree.usage
	if tree.cleanupError != nil {
		return usage, nil, tree.cleanupError
	}
	usage.ActiveProcesses = uint32(len(tree.spared))
	return usage, tree.spared, nil
}

func TestMonitorInterruptsOnPressureAndUnavailableMeasurements(t *testing.T) {
	for _, test := range []struct {
		name         string
		memory       Headroom
		memoryError  error
		usageError   error
		wantPressure bool
	}{
		{name: "physical reserve", memory: Headroom{PhysicalAvailable: 3 << 30, CommitAvailable: 8 << 30}, wantPressure: true},
		{name: "commit reserve", memory: Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 3 << 30}, wantPressure: true},
		{name: "unreadable headroom", memoryError: errors.New("headroom unavailable")},
		{name: "unreadable job", memory: Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, usageError: errors.New("job unavailable")},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 2, TotalProcesses: 3, CPU: time.Second, PeakCommitBytes: 8 << 20}, readError: test.usageError}
			wasCanceled := false
			monitor := Monitor{Reserve: Headroom{PhysicalAvailable: 4 << 30, CommitAvailable: 4 << 30}, Sustain: time.Millisecond, Poll: time.Millisecond, Grace: time.Millisecond,
				Headroom: func() (Headroom, error) { return test.memory, test.memoryError },
				Cancel:   func() error { wasCanceled = true; return nil },
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()

			// Act
			result, err := monitor.Watch(ctx, tree)

			// Assert
			if err == nil || result.State != Interrupted || !result.CleanupConfirmed || !tree.wasCleaned || !wasCanceled {
				t.Fatalf("result = %+v, err = %v, cleaned = %v, canceled = %v", result, err, tree.wasCleaned, wasCanceled)
			}
			if result.Usage.CPU != time.Second || result.Usage.PeakCommitBytes != 8<<20 {
				t.Fatalf("cleanup lost cumulative usage: %+v", result)
			}
			if isPressure := strings.Contains(err.Error(), "reserve pressure"); isPressure != test.wantPressure {
				t.Fatalf("err = %v, want reserve pressure %v", err, test.wantPressure)
			}
		})
	}
}

func TestMonitorNeverCallsUncertainCleanupCompleted(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1}, cleanupError: errors.New("job still occupied")}
	monitor := Monitor{Headroom: func() (Headroom, error) { return Headroom{}, errors.New("unreadable") }, Grace: time.Millisecond}

	// Act
	result, err := monitor.Watch(context.Background(), tree)

	// Assert
	if err == nil || result.State != CleanupUncertain || result.CleanupConfirmed || !tree.wasCleaned {
		t.Fatalf("uncertain cleanup = %+v, %v", result, err)
	}
}

func TestMonitorCompletesOnlyOnceTheWholeTreeIsEmpty(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 2, TotalProcesses: 3, CPU: time.Second, SampledPrivateWorkingSetBytes: 32 << 20}}
	samples := 0
	monitor := Monitor{Poll: time.Millisecond, Headroom: func() (Headroom, error) {
		samples++
		if samples == 2 {
			tree.usage.ActiveProcesses = 0
		}
		return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 9 << 30}, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Act
	result, err := monitor.Watch(ctx, tree)

	// Assert
	if err != nil || samples < 2 || result.State != Completed || !result.CleanupConfirmed || !tree.wasCleaned {
		t.Fatalf("completion = %+v, %v, samples = %d", result, err, samples)
	}
	if result.SampledPeakPrivateWorkingSetBytes != 32<<20 || result.MinimumHeadroom.PhysicalAvailable != 8<<30 {
		t.Fatalf("lost measurement: %+v", result)
	}
}

func TestMonitorRetainsFailuresFromCancellationCleanupAndRecording(t *testing.T) {
	for _, test := range []struct {
		name         string
		isCanceled   bool
		cleanupError error
		recordAt     int
	}{
		{name: "caller cancellation", isCanceled: true},
		{name: "cleanup error", cleanupError: errors.New("cannot prove cleanup")},
		{name: "sample write error", recordAt: 1},
		{name: "final write error", recordAt: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			tree := &measuredTree{cleanupError: test.cleanupError}
			records := 0
			monitor := Monitor{Headroom: func() (Headroom, error) { return Headroom{PhysicalAvailable: 4 << 30, CommitAvailable: 4 << 30}, nil },
				Observe: func(Measurement) error {
					records++
					if records == test.recordAt {
						return errors.New("write failed")
					}
					return nil
				},
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if test.isCanceled {
				cancel()
			}

			// Act
			result, err := monitor.Watch(ctx, tree)

			// Assert
			if err == nil || result.State == Completed || !tree.wasCleaned {
				t.Fatalf("failure became a pass: %+v, %v", result, err)
			}
		})
	}
}

func TestMonitorDoesNotCompleteWhenTheFinalSampleCancels(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tree := &measuredTree{}
	monitor := Monitor{Headroom: func() (Headroom, error) {
		return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, nil
	}, Observe: func(measurement Measurement) error {
		if measurement.State == Running {
			cancel()
		}
		return nil
	}}

	// Act
	result, err := monitor.Watch(ctx, tree)

	// Assert
	if !errors.Is(err, context.Canceled) || result.State != Interrupted || !result.CleanupConfirmed {
		t.Fatalf("final sample cancellation = %+v, %v", result, err)
	}
}

func TestMonitorEndsAndNamesWhatTheCommandLeftOnceItsLingerPasses(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1, TotalProcesses: 2}, members: []execx.EndedProcess{{Name: "node.exe", PID: 4242}}}
	exited := make(chan struct{})
	close(exited)
	monitor := Monitor{Reserve: Headroom{PhysicalAvailable: 2 << 30, CommitAvailable: 2 << 30}, Poll: time.Millisecond, Exited: exited, Linger: 20 * time.Millisecond,
		Headroom: func() (Headroom, error) { return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, nil },
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Act
	result, err := monitor.Watch(ctx, tree)

	// Assert
	if err != nil || result.State != Completed || !result.CleanupConfirmed || !tree.wasCleaned {
		t.Fatalf("result = %+v, err = %v, want the command's own result with what it left ended", result, err)
	}
	if len(result.Leftovers) != 1 || result.Leftovers[0] != (Leftover{Name: "node.exe", PID: 4242}) {
		t.Fatalf("leftovers = %+v, want node.exe pid 4242", result.Leftovers)
	}
}

func TestMonitorWaitsForTheWholeJobUntilTheCommandExits(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1}}
	monitor := Monitor{Reserve: Headroom{PhysicalAvailable: 2 << 30, CommitAvailable: 2 << 30}, Poll: time.Millisecond, Grace: time.Millisecond, Exited: make(chan struct{}), Linger: time.Millisecond,
		Headroom: func() (Headroom, error) { return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, nil },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond) // stall-accepted: the test means this context to run out.
	defer cancel()

	// Act
	result, err := monitor.Watch(ctx, tree)

	// Assert
	if !errors.Is(err, context.DeadlineExceeded) || result.State != Interrupted || len(result.Leftovers) != 0 {
		t.Fatalf("a command still running was cut short as finished: %+v, %v", result, err)
	}
}

func TestMonitorInterruptsWhenItCannotNameWhatTheCommandLeft(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1}, membersError: errors.New("job members unreadable")}
	exited := make(chan struct{})
	close(exited)
	monitor := Monitor{Reserve: Headroom{PhysicalAvailable: 2 << 30, CommitAvailable: 2 << 30}, Poll: time.Millisecond, Grace: time.Millisecond, Exited: exited, Linger: time.Millisecond,
		Headroom: func() (Headroom, error) { return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, nil },
	}

	// Act
	result, err := monitor.Watch(context.Background(), tree)

	// Assert
	if err == nil || result.State != Interrupted || !tree.wasCleaned {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}

func TestMonitorLetsARunUseTheMemoryBetweenTheFloorAndItsReserve(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1}}
	samples := 0
	monitor := Monitor{Reserve: Headroom{PhysicalAvailable: 2 << 30, CommitAvailable: 2 << 30}, Poll: time.Millisecond,
		Headroom: func() (Headroom, error) {
			samples++
			if samples == 3 {
				tree.usage.ActiveProcesses = 0
			}
			return Headroom{PhysicalAvailable: 3 << 30, CommitAvailable: 3 << 30}, nil
		},
	}

	// Act
	result, err := monitor.Watch(context.Background(), tree)

	// Assert
	if err != nil || result.State != Completed {
		t.Fatalf("a run above its reserve and under the admission floor was cut: %+v, %v", result, err)
	}
}

// exitingTree holds one process until its command exits, and none after.
type exitingTree struct{ exited chan struct{} }

func (tree exitingTree) Usage() (execx.TreeUsage, error) {
	select {
	case <-tree.exited:
		return execx.TreeUsage{TotalProcesses: 1}, nil
	default:
		return execx.TreeUsage{ActiveProcesses: 1, TotalProcesses: 1}, nil
	}
}
func (exitingTree) Members() ([]execx.EndedProcess, error) { return nil, nil }
func (exitingTree) EndAndWait(context.Context) (execx.TreeUsage, []execx.EndedProcess, error) {
	return execx.TreeUsage{TotalProcesses: 1}, nil, nil
}

func TestMonitorSamplesAgainAsSoonAsTheCommandExits(t *testing.T) {
	// Arrange
	tree := exitingTree{exited: make(chan struct{})}
	monitor := Monitor{Poll: time.Minute, Exited: tree.exited,
		Headroom: func() (Headroom, error) { return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, nil },
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(tree.exited)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	started := time.Now()

	// Act
	result, err := monitor.Watch(ctx, tree)

	// Assert
	if err != nil || result.State != Completed || time.Since(started) > 30*time.Second {
		t.Fatalf("a command that exited waited for the next poll: %+v, %v after %s", result, err, time.Since(started))
	}
}

func TestMonitorEndsWithoutFailureWhenNothingTheCommandLeftStillRuns(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1, TotalProcesses: 2}}
	exited := make(chan struct{})
	close(exited)
	monitor := Monitor{Reserve: Headroom{PhysicalAvailable: 2 << 30, CommitAvailable: 2 << 30}, Poll: time.Millisecond, Exited: exited, Linger: 5 * time.Millisecond,
		Headroom: func() (Headroom, error) { return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, nil },
	}

	// Act
	result, err := monitor.Watch(context.Background(), tree)

	// Assert
	if err != nil || result.State != Completed || len(result.Leftovers) != 0 || !tree.wasCleaned {
		t.Fatalf("a job counting only exited processes = %+v, %v, want a completed run with nothing left", result, err)
	}
}

// pressureAt answers headroom for each sample in turn, under the reserve
// where pressed says so, and ends the job after its last sample.
type pressureAt struct {
	tree    *measuredTree
	pressed []bool
	sample  int
}

func (sampler *pressureAt) headroom() (Headroom, error) {
	if sampler.sample >= len(sampler.pressed)-1 {
		sampler.tree.usage.ActiveProcesses = 0
	}
	isPressed := sampler.pressed[min(sampler.sample, len(sampler.pressed)-1)]
	sampler.sample++
	if isPressed {
		return Headroom{PhysicalAvailable: 1 << 30, CommitAvailable: 8 << 30}, nil
	}
	return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, nil
}

func TestMonitorCancelsOnlyOnPressureThatLasts(t *testing.T) {
	spikes := make([]bool, 40)
	for index := range spikes {
		spikes[index] = index%2 == 0
	}
	lasting := make([]bool, 40)
	for index := range lasting {
		lasting[index] = index >= 5
	}
	for _, test := range []struct {
		name         string
		pressed      []bool
		wantPressure bool
	}{
		{name: "spikes under the reserve", pressed: spikes},
		{name: "pressure that lasts", pressed: lasting, wantPressure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1}}
			sampler := &pressureAt{tree: tree, pressed: test.pressed}
			monitor := Monitor{Sustain: 50 * time.Millisecond, Poll: 5 * time.Millisecond, Grace: time.Millisecond, Headroom: sampler.headroom}

			// Act
			result, err := monitor.Watch(context.Background(), tree)

			// Assert
			isPressure := err != nil && strings.Contains(err.Error(), "reserve pressure")
			if isPressure != test.wantPressure || (result.State == Completed) == test.wantPressure {
				t.Fatalf("result = %+v, %v, want cancelled for pressure %v", result, err, test.wantPressure)
			}
		})
	}
}

// The default sustain outlasts a few samples under the reserve, which a
// short burst of another program's memory gives.
func TestMonitorKeepsARunThroughABriefPressureByDefault(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1}}
	sampler := &pressureAt{tree: tree, pressed: []bool{true, true, true, true, false}}
	monitor := Monitor{Poll: time.Millisecond, Grace: time.Millisecond, Headroom: sampler.headroom}

	// Act
	result, err := monitor.Watch(context.Background(), tree)

	// Assert
	if err != nil || result.State != Completed {
		t.Fatalf("a brief pressure under the default sustain = %+v, %v, want the run kept", result, err)
	}
}

// A machine service the end spared is named apart from the leftovers the run
// ended, and the run's cleanup is confirmed though the job still holds it. A
// leftover whose pid a service's process took after it is still a leftover.
func TestMonitorNamesAServiceItsEndSparedApartFromItsLeftovers(t *testing.T) {
	worker := execx.EndedProcess{Name: "worker.exe", PID: 42}
	for _, test := range []struct {
		name          string
		spared        execx.EndedProcess
		wantLeftovers []Leftover
	}{
		{name: "the service itself", spared: execx.EndedProcess{Name: "Docker Desktop.exe", PID: 41}, wantLeftovers: []Leftover{{Name: "worker.exe", PID: 42}}},
		{name: "a service's process with a leftover's pid", spared: execx.EndedProcess{Name: "com.docker.backend.exe", PID: 42}, wantLeftovers: []Leftover{{Name: "Docker Desktop.exe", PID: 41}, {Name: "worker.exe", PID: 42}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 2, TotalProcesses: 3}, members: []execx.EndedProcess{{Name: "Docker Desktop.exe", PID: 41}, worker}, spared: []execx.EndedProcess{test.spared}}
			exited := make(chan struct{})
			close(exited)
			monitor := Monitor{Poll: time.Millisecond, Exited: exited, Linger: 5 * time.Millisecond,
				Headroom: func() (Headroom, error) { return Headroom{PhysicalAvailable: 8 << 30, CommitAvailable: 8 << 30}, nil },
			}

			// Act
			result, err := monitor.Watch(context.Background(), tree)

			// Assert
			if err != nil || result.State != Completed || !result.CleanupConfirmed {
				t.Fatalf("result = %+v, %v, want a confirmed cleanup beside the spared service", result, err)
			}
			if len(result.Spared) != 1 || result.Spared[0] != (Leftover{Name: test.spared.Name, PID: test.spared.PID}) {
				t.Fatalf("spared = %+v, want %+v", result.Spared, test.spared)
			}
			if !slices.Equal(result.Leftovers, test.wantLeftovers) {
				t.Fatalf("leftovers = %+v, want %+v", result.Leftovers, test.wantLeftovers)
			}
		})
	}
}

// Once the command's own process has exited, its result is its own: memory
// under the reserve then ends what it left, as the linger's end does, names
// it, and fails nothing.
func TestMonitorEndsWhatAnExitedCommandLeftUnderPressureWithoutFailing(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1, TotalProcesses: 2}, members: []execx.EndedProcess{{Name: "helper.exe", PID: 42}}}
	exited := make(chan struct{})
	close(exited)
	monitor := Monitor{Reserve: Headroom{PhysicalAvailable: 2 << 30, CommitAvailable: 2 << 30}, Poll: time.Millisecond, Sustain: 10 * time.Millisecond, Exited: exited, Linger: time.Minute,
		Headroom: func() (Headroom, error) { return Headroom{PhysicalAvailable: 1 << 30, CommitAvailable: 8 << 30}, nil },
	}
	started := time.Now()

	// Act
	result, err := monitor.Watch(context.Background(), tree)

	// Assert
	if err != nil || result.State != Completed || !result.CleanupConfirmed {
		t.Fatalf("result = %+v, %v; want a completed run that failed nothing", result, err)
	}
	if len(result.Leftovers) != 1 || result.Leftovers[0] != (Leftover{Name: "helper.exe", PID: 42}) {
		t.Fatalf("leftovers = %+v; want the helper named", result.Leftovers)
	}
	if took := time.Since(started); took > 30*time.Second {
		t.Fatalf("the run took %s, waiting out its linger under pressure", took)
	}
}

// The command's exit is read before the pressure is judged, so a command
// that exits in the very sample its pressure comes of age keeps its result.
func TestMonitorReadsTheCommandsExitBeforeItsPressure(t *testing.T) {
	// Arrange
	tree := &measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1, TotalProcesses: 2}, members: []execx.EndedProcess{{Name: "helper.exe", PID: 42}}}
	exited := make(chan struct{})
	sustain := 50 * time.Millisecond
	var pressedSince time.Time
	monitor := Monitor{Reserve: Headroom{PhysicalAvailable: 2 << 30, CommitAvailable: 2 << 30}, Poll: time.Millisecond, Sustain: sustain, Exited: exited, Linger: time.Minute,
		Headroom: func() (Headroom, error) {
			if pressedSince.IsZero() {
				pressedSince = time.Now()
			} else if time.Since(pressedSince) >= sustain { // stall-accepted: it closes the exit as the monitor's pressure comes of age, and only a stall between this reading and the monitor's own can part the two.
				select {
				case <-exited:
				default:
					close(exited)
				}
			}
			return Headroom{PhysicalAvailable: 1 << 30, CommitAvailable: 8 << 30}, nil
		},
	}

	// Act
	result, err := monitor.Watch(context.Background(), tree)

	// Assert
	if err != nil || result.State != Completed || len(result.Leftovers) != 1 {
		t.Fatalf("result = %+v, %v; want the command's own result, the helper named", result, err)
	}
}

// workingTree is a job that uses work more processor time at each reading,
// and whose processes have all ended once endsAt has passed, when it is set.
type workingTree struct {
	measuredTree
	work   time.Duration
	endsAt time.Time
}

func (tree *workingTree) Usage() (execx.TreeUsage, error) {
	tree.usage.CPU += tree.work
	if !tree.endsAt.IsZero() && time.Now().After(tree.endsAt) {
		tree.usage.ActiveProcesses = 0
	}
	return tree.usage, nil
}

// A run that holds its turn and does no work is ended, and one still working
// at its cap runs on and keeps its result until its overtime is spent (#2409).
func TestMonitorHoldsATurnOnlyWhileItsRunWorks(t *testing.T) {
	for _, test := range []struct {
		name          string
		hold          Hold
		work          time.Duration
		endsAfter     time.Duration
		want          error
		wantPassedCap bool
	}{
		{name: "an idle run is ended at its idle limit", hold: Hold{Work: time.Second, Idle: 100 * time.Millisecond}, want: ErrIdle},
		{name: "a quiet run is ended at its cap", hold: Hold{Work: time.Second, Cap: 100 * time.Millisecond, Busy: 50 * time.Millisecond, Overtime: time.Minute}, want: ErrCap},
		{name: "a run still working at its cap keeps its result", hold: Hold{Work: time.Second, Cap: 100 * time.Millisecond, Busy: 30 * time.Second, Overtime: time.Minute}, work: time.Second, endsAfter: 400 * time.Millisecond, wantPassedCap: true},
		{name: "a working run is ended once its overtime is spent", hold: Hold{Work: time.Second, Cap: 100 * time.Millisecond, Busy: 30 * time.Second, Overtime: 200 * time.Millisecond}, work: time.Second, want: ErrCap, wantPassedCap: true},
		{name: "a run whose work cannot be read is never idle", hold: Hold{Idle: 50 * time.Millisecond}, endsAfter: 400 * time.Millisecond},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			tree := &workingTree{measuredTree: measuredTree{usage: execx.TreeUsage{ActiveProcesses: 1, TotalProcesses: 1}}, work: test.work}
			if test.endsAfter > 0 {
				tree.endsAt = time.Now().Add(test.endsAfter) // stall-accepted: a stall only ends the job sooner in the monitor's time, and no case's verdict turns on how soon.
			}
			passedCap := 0
			test.hold.PassedCap = func() { passedCap++ }
			monitor := Monitor{Poll: time.Millisecond, Headroom: plentyOfMemory, Hold: test.hold}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()

			// Act
			result, err := monitor.Watch(ctx, tree)

			// Assert
			if test.want == nil && (err != nil || result.State != Completed) || test.want != nil && (!errors.Is(err, test.want) || result.State != Interrupted) {
				t.Fatalf("result = %+v, %v; want %v", result, err, test.want)
			}
			if isPassed := passedCap == 1; isPassed != test.wantPassedCap || passedCap > 1 {
				t.Fatalf("the run was told %d times that it passed its cap; want told once %v", passedCap, test.wantPassedCap)
			}
		})
	}
}

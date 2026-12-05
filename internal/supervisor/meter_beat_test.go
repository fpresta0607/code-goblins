package supervisor

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// beatBoard is a board open with its first snapshot on a machine with 8 GB
// of memory free and half its processors, one app the busiest, whose beat
// runs every 10 ms and finds three quarters of the processors free: the
// service, the memory it reads, the snapshots it built and the board's
// events, the first beat's taken.
func beatBoard(t *testing.T) (*Service, *atomic.Uint64, *atomic.Int32, <-chan streamEvent, streamEvent) {
	t.Helper()
	s, _, url := boardFixture(t, 100)
	available := &atomic.Uint64{}
	available.Store(8 << 30)
	s.Options.Dispatch = &Dispatch{
		Memory: func() (Memory, error) {
			return Memory{Available: available.Load(), Total: 32 << 30, CommitAvailable: 64 << 30, CommitLimit: 96 << 30}, nil
		},
		Processors: func() (Processors, error) {
			return Processors{PerformanceCores: 8, Free: 0.5, Busiest: []BusyApp{{Name: "Chrome", Cores: 2}}}, nil
		},
		ProcessorsNow: func() (Processors, error) { return Processors{PerformanceCores: 8, Free: 0.75}, nil },
	}
	builds := &atomic.Int32{}
	build := s.buildSnapshot
	s.buildSnapshot = func() (Snapshot, error) {
		builds.Add(1)
		return build()
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	events := openBoard(t, ctx, url)
	nextEvent(t, events, "its first snapshot")
	go s.keepMeterBeat(ctx, 10*time.Millisecond)
	first := nextEvent(t, events, "the first beat")
	if first.name != "live" || first.live.Memory == nil || first.live.Memory.Available != 8<<30 || first.live.Processors == nil || first.live.Processors.Free != 0.75 {
		t.Fatalf("the first beat sent a %s holding %+v, want a live event with 8 GB of memory free and three quarters of the processors", first.name, first.live)
	}
	return s, available, builds, events, first
}

// The Overlord asked on 2026-12-03 for faster realtime stats (#3395): a
// meter's reading waited on a snapshot build, which reads the fleet from disk,
// built on a change of the fleet and at least every 15 seconds, and seconds
// long, 5 to 55 seconds on 2026-12-02. While a board is open, a beat reads the
// machine each second and sends what moved as an event of its own.
func TestAMeterReadingReachesAnOpenBoardOnTheBeatWithoutABuild(t *testing.T) {
	// Arrange
	_, available, builds, events, first := beatBoard(t)
	built := builds.Load()

	// Act: memory falls to 6 GB free.
	available.Store(6 << 30)

	// Assert: the next beat to read memory sends that alone, the marks the
	// build set and the busiest app it named kept, and nothing was built.
	read := nextEvent(t, events, "the beat's next reading")
	if read.name != "live" || read.size > 100 {
		t.Fatalf("the stream sent a %s of %d bytes for a new reading, want a live event of 100 bytes at most", read.name, read.size)
	}
	if read.live.Memory.Available != 6<<30 || read.live.Memory.Floor != first.live.Memory.Floor || read.live.Memory.Next != first.live.Memory.Next || read.live.Processors.Next != processorsNext || len(read.live.Processors.Busiest) != 1 {
		t.Errorf("the board holds memory %+v and processors %+v, want 6 GB free under the build's marks, and Chrome named the busiest", *read.live.Memory, *read.live.Processors)
	}
	if got := builds.Load(); got != built {
		t.Errorf("the reading took %d snapshot builds, want none", got-built)
	}
}

// A beat that moves no meter sends the board nothing, so an idle machine costs
// a board no bytes and no redraw.
func TestABeatThatMovesNoMeterSendsTheBoardNothing(t *testing.T) {
	// Arrange
	_, _, _, events, _ := beatBoard(t)

	// Act: thirty beats pass, each reading the same.
	quiet := time.After(300 * time.Millisecond)

	// Assert
	select {
	case event := <-events:
		t.Fatalf("the stream sent a %s of %d bytes for readings that did not move", event.name, event.size)
	case <-quiet:
	}
}

// The beat reads the machine only while a board is open: no board, no read.
func TestTheMeterBeatReadsTheMachineOnlyWhileABoardIsOpen(t *testing.T) {
	// Arrange: a service whose last build showed memory, its beat every
	// millisecond.
	var reads atomic.Int32
	s := &Service{Options: Options{Dispatch: &Dispatch{Memory: func() (Memory, error) {
		reads.Add(1)
		return Memory{Available: 8 << 30}, nil
	}}}}
	s.keepMeterFrame(liveMeters{Memory: &Memory{Available: 7 << 30}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.keepMeterBeat(ctx, time.Millisecond)

	// Act: fifty beats pass with no board open, and then one opens.
	time.Sleep(50 * time.Millisecond)
	unwatched := reads.Load()
	beats, unwatch := s.watchMeters()
	defer unwatch()
	select {
	case <-beats:
	case <-time.After(time.Minute):
		t.Fatal("no beat came while a board was open")
	}

	// Assert
	if unwatched != 0 || reads.Load() == 0 {
		t.Fatalf("the beat read memory %d times with no board open and %d once one was, want none and then at least once", unwatched, reads.Load())
	}
}

// A ticker's tick comes a moment less than a beat after one that came late,
// and a beat that kept the late tick's memory reading for a whole beat moved
// the meter only every other second: each beat reads memory again.
func TestEachBeatReadsMemoryThoughItsTickComesAMomentEarly(t *testing.T) {
	// Arrange
	reads := 0
	s := &Service{Options: Options{Dispatch: &Dispatch{Memory: func() (Memory, error) {
		reads++
		return Memory{Available: uint64(reads) << 30}, nil
	}}}}
	s.keepMeterFrame(liveMeters{Memory: &Memory{Available: 7 << 30}})
	began := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC)

	// Act: the second tick comes 2 ms late and the third on time.
	for _, at := range []time.Duration{0, liveBeat + 2*time.Millisecond, 2 * liveBeat} {
		s.readMeters(began.Add(at), liveBeat)
	}

	// Assert
	if reads != 3 || s.beat.last.Memory.Available != 3<<30 {
		t.Fatalf("three beats read memory %d times and hold %d bytes free, want 3 reads and the third's 3 GB", reads, s.beat.last.Memory.Available)
	}
}

// A beat lays its readings over the last build's meters: the marks the fleet
// sets, the holders and the busiest apps that build named stay, and a reading
// that fails keeps the build's, so a meter never leaves the board for one.
func TestABeatKeepsWhatTheLastBuildNamedAndTheBuildsReadingForAFailedOne(t *testing.T) {
	built := liveMeters{
		Memory:     &Memory{Available: 8 << 30, Total: 32 << 30, Floor: 4 << 30, Next: 5 << 30, Holders: []CommitHolder{{Name: "Chrome"}}},
		Processors: &Processors{PerformanceCores: 8, Free: 0.5, Next: processorsNext, Busiest: []BusyApp{{Name: "Chrome", Cores: 2}}},
		GPU:        &GPU{Adapters: []GPUAdapter{{Name: "NVIDIA", Memory: 8 << 30, MemoryUsed: 2 << 30}}},
	}
	for _, test := range []struct {
		name     string
		isFailed bool
		want     liveMeters
	}{
		{"every reading taken", false, liveMeters{
			Memory:     &Memory{Available: 6 << 30, Total: 32 << 30, Floor: 4 << 30, Next: 5 << 30, Holders: []CommitHolder{{Name: "Chrome"}}},
			Processors: &Processors{PerformanceCores: 8, Free: 0.75, Next: processorsNext, Busiest: []BusyApp{{Name: "Chrome", Cores: 2}}},
			GPU:        &GPU{Adapters: []GPUAdapter{{Name: "NVIDIA", Memory: 8 << 30, MemoryUsed: 3 << 30}}},
		}},
		{"every reading failed", true, built},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			var failure error
			if test.isFailed {
				failure = errors.New("unreadable")
			}
			s := &Service{Options: Options{Dispatch: &Dispatch{
				Memory: func() (Memory, error) { return Memory{Available: 6 << 30, Total: 32 << 30}, failure },
				ProcessorsNow: func() (Processors, error) {
					return Processors{PerformanceCores: 8, Free: 0.75}, failure
				},
				GPU: func() (GPU, error) {
					return GPU{Adapters: []GPUAdapter{{Name: "NVIDIA", Memory: 8 << 30, MemoryUsed: 3 << 30}}}, failure
				},
			}}}
			s.keepMeterFrame(built)

			// Act
			s.readMeters(time.Now().UTC(), liveBeat)

			// Assert
			if got := s.beat.last; !reflect.DeepEqual(got, test.want) {
				t.Fatalf("the beat holds memory %+v, processors %+v and GPU %+v, want %+v, %+v and %+v", *got.Memory, *got.Processors, *got.GPU, *test.want.Memory, *test.want.Processors, *test.want.GPU)
			}
		})
	}
}

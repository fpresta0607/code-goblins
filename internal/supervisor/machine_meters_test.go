package supervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/disk"
)

// The Overlord asked on 2026-10-09 for CPU and GPU meters beside memory and
// disk in Tasks, and on 2026-12-03 for both in cores and gigabytes rather
// than percentages (#3385). The snapshot carries what they show: how free the
// performance cores are against the mark at which the supervisor starts a
// goblin by itself, the efficiency cores beside them, the apps using the most
// with the cores each used, and each graphics adapter's own memory with how
// much of it is in use and the program holding most of it.
func TestSnapshotShowsTheProcessorsAgainstTheNextStartAndTheGraphicsAdapters(t *testing.T) {
	// Arrange
	handler, _ := startBoard(t, 9*gigabyte, &spawnRecorder{})
	handler.Service.Options.Dispatch.Processors = func() (Processors, error) {
		return Processors{PerformanceCores: 6, EfficiencyCores: 4, Free: 0.55, EfficiencyFree: 0.125, Busiest: []BusyApp{{Name: "WmiPrvSE", Cores: 1.3}}}, nil
	}
	adapters := GPU{Adapters: []GPUAdapter{{Name: "Intel(R) Graphics", Memory: 128 << 20}, {Name: "NVIDIA GeForce RTX 5060 Laptop GPU", Memory: 8_279_556_096, MemoryUsed: 1 << 30, Busiest: "siqshift-desktop.exe", BusiestMemory: 768 << 20}}}
	handler.Service.Options.Dispatch.GPU = func() (GPU, error) { return adapters, nil }

	// Act
	snapshot, err := handler.Service.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	wantProcessors := Processors{PerformanceCores: 6, EfficiencyCores: 4, Free: 0.55, EfficiencyFree: 0.125, Next: 0.25, Busiest: []BusyApp{{Name: "WmiPrvSE", Cores: 1.3}}}
	if !reflect.DeepEqual(snapshot.Processors, &wantProcessors) {
		t.Fatalf("processors = %+v, want %+v", snapshot.Processors, wantProcessors)
	}
	if !reflect.DeepEqual(snapshot.GPU, &adapters) {
		t.Fatalf("gpu = %+v, want %+v", snapshot.GPU, adapters)
	}
	for name, test := range map[string]struct {
		value any
		want  string
	}{
		"processors": {snapshot.Processors, `{"performance_cores":6,"efficiency_cores":4,"free":0.55,"efficiency_free":0.125,"next":0.25,"busiest":[{"name":"WmiPrvSE","cores":1.3}]}`},
		"gpu":        {snapshot.GPU, `{"adapters":[{"name":"Intel(R) Graphics","memory":134217728,"memory_used":0},{"name":"NVIDIA GeForce RTX 5060 Laptop GPU","memory":8279556096,"memory_used":1073741824,"busiest":"siqshift-desktop.exe","busiest_memory":805306368}]}`},
	} {
		if got, err := json.Marshal(test.value); err != nil || string(got) != test.want {
			t.Errorf("%s reaches the board as %s (%v), want %s", name, got, err, test.want)
		}
	}
}

// A board that cannot read the processors or the graphics adapters shows no
// meter for them, and still shows the rest.
func TestSnapshotLeavesOutTheProcessorsAndGraphicsAdaptersItCannotRead(t *testing.T) {
	for _, test := range []struct {
		name       string
		processors func() (Processors, error)
		gpu        func() (GPU, error)
	}{
		{"neither is read", nil, nil},
		{"both fail", func() (Processors, error) { return Processors{}, errors.New("no reading") }, func() (GPU, error) { return GPU{}, ErrNoGPU }},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			handler, _ := startBoard(t, 9*gigabyte, &spawnRecorder{})
			handler.Service.Options.Dispatch.Processors = test.processors
			handler.Service.Options.Dispatch.GPU = test.gpu

			// Act
			snapshot, err := handler.Service.Snapshot()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Processors != nil || snapshot.GPU != nil {
				t.Fatalf("processors = %+v and gpu = %+v, want neither", snapshot.Processors, snapshot.GPU)
			}
			if snapshot.Memory == nil || snapshot.Disk == nil {
				t.Fatalf("memory = %+v and disk = %+v, want both still shown", snapshot.Memory, snapshot.Disk)
			}
		})
	}
}

// The disk meter shows each drive the fleet writes to: a Dev Drive that
// cannot be read reaches the board as its error line beside the home's
// drive, where a disk that cannot be read at all shows no meter.
func TestSnapshotShowsEachDriveAndAnUnreadableOneAsItsError(t *testing.T) {
	unreadable := errors.New("the device is not ready")
	drives := []disk.Drive{{Reading: disk.Reading{Drive: "C:", Free: 300 * gigabyte, Total: 900 * gigabyte}}, {Reading: disk.Reading{Drive: "D:"}, IsDevDrive: true, Error: unreadable.Error()}}
	for _, test := range []struct {
		name string
		read func() (Disk, error)
		want string
	}{
		{"an unreadable Dev Drive", func() (Disk, error) {
			return Disk{Floor: 15 * gigabyte, Wake: 10 * gigabyte, Drives: drives}, unreadable
		}, `{"drive":"","free":0,"total":0,"floor":16106127360,"wake":10737418240,"drives":[{"drive":"C:","free":322122547200,"total":966367641600},{"drive":"D:","free":0,"total":0,"dev_drive":true,"error":"the device is not ready"}]}`},
		{"no drive read", func() (Disk, error) { return Disk{}, unreadable }, `null`},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			handler, _ := startBoard(t, 9*gigabyte, &spawnRecorder{})
			handler.Service.Options.Dispatch.Disk = test.read

			// Act
			snapshot, err := handler.Service.Snapshot()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if got, err := json.Marshal(snapshot.Disk); err != nil || string(got) != test.want {
				t.Errorf("disk reaches the board as %s (%v), want %s", got, err, test.want)
			}
		})
	}
}

// The Overlord asked on 2026-12-03 why the memory meter is not smooth
// (#3393). A snapshot is built on every change, as often as several a second
// while the fleet works, and memory and disk were read at every build, so
// their readings reached the board at the builds' uneven pace. They now keep
// one reading for the window the processor and GPU meters already keep
// theirs, so every meter in the box reads on one steady beat.
func TestSnapshotsBuiltWithinOneBeatShowOneMemoryAndDiskReading(t *testing.T) {
	// Arrange
	handler, _ := startBoard(t, 9*gigabyte, &spawnRecorder{})
	dispatch := handler.Service.Options.Dispatch
	reads := 0
	dispatch.Memory = func() (Memory, error) {
		reads++
		return Memory{Available: uint64(9+reads) * gigabyte, Total: 32 * gigabyte, CommitAvailable: 40 * gigabyte, CommitLimit: 48 * gigabyte}, nil
	}
	dispatch.Disk = func() (Disk, error) {
		return Disk{Floor: 15 * gigabyte, Wake: 10 * gigabyte, Drives: []disk.Drive{{Reading: disk.Reading{Drive: "C:", Free: uint64(300+reads) * gigabyte, Total: 900 * gigabyte}}}}, nil
	}

	// Act
	first, firstErr := handler.Service.Snapshot()
	second, secondErr := handler.Service.Snapshot()

	// Assert
	if firstErr != nil || secondErr != nil {
		t.Fatal(firstErr, secondErr)
	}
	if first.Memory.Available != second.Memory.Available || first.Disk.Drives[0].Free != second.Disk.Drives[0].Free {
		t.Fatalf("two builds a moment apart read memory %d then %d and disk %d then %d, want one reading of each", first.Memory.Available, second.Memory.Available, first.Disk.Drives[0].Free, second.Disk.Drives[0].Free)
	}
}

// A reading is taken again once its beat has passed, at the next build after
// one that failed, as before #3393 kept a reading for its beat, and once the
// clock is set back, which would otherwise hold the reading until the clock
// caught up.
func TestASteadyReadingIsTakenAgainAfterItsBeatAFailureOrAClockSetBack(t *testing.T) {
	// Arrange
	var reading steadyReading[int]
	began := time.Date(2026, 12, 3, 22, 0, 0, 0, time.UTC)
	reads := 0
	read := func() (int, error) {
		reads++
		if reads == 2 {
			return 0, errors.New("no reading")
		}
		return reads, nil
	}

	// Act
	got := []string{}
	for _, at := range []time.Duration{0, processorWindow - time.Millisecond, processorWindow, processorWindow + time.Second, 2 * processorWindow, -time.Hour} {
		value, err := reading.read(began.Add(at), read)
		got = append(got, fmt.Sprint(value, err))
	}

	// Assert
	want := []string{"1 <nil>", "1 <nil>", "0 no reading", "3 <nil>", "3 <nil>", "4 <nil>"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("readings = %v, want %v", got, want)
	}
}

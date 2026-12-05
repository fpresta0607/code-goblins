package fleetlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/state"
)

// home is a machine that works for the board: its link folder, data and
// state, and the goblins spawn runs its worker made.
type home struct {
	worker *Worker
	mu     sync.Mutex
	spawns [][]string
}

// pairedHome pairs a home on host with the board, whose spawn answers with
// fail, or starts the goblin.
func (f *fleet) pairedHome(t *testing.T, host string, reading Reading, fail error) *home {
	t.Helper()
	root := t.TempDir()
	link, err := f.board.NewLink(boardOrigin)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "state", "fleetlink")
	if _, err := Join(context.Background(), dir, link, machine(host), f.caller); err != nil {
		t.Fatal(err)
	}
	h := &home{}
	h.worker = f.worker(dir, reading)
	h.worker.DataDir, h.worker.StateDir = filepath.Join(root, "data"), filepath.Join(root, "state")
	h.worker.Spawn = func(_ context.Context, args []string) (string, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.spawns = append(h.spawns, args)
		if fail != nil {
			return "goblins spawn: project \"demo\" is not under the projects root", fail
		}
		return "started", nil
	}
	return h
}

// beat beats the board once and waits, at most a minute, for the start
// it made to end.
func (h *home) beat(t *testing.T) {
	t.Helper()
	if err := h.worker.Beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		h.worker.mu.Lock()
		running := h.worker.running
		h.worker.mu.Unlock()
		if running == "" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the start never ended")
}

func (h *home) started() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.spawns)
}

func (f *fleet) placed(t *testing.T, id string) Placement {
	t.Helper()
	placement, isPlaced, err := f.board.Placed(id)
	if err != nil || !isPlaced {
		t.Fatalf("%s placed: %t, %v", id, isPlaced, err)
	}
	return placement
}

func writeJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fleet) place(t *testing.T, id, on string) {
	t.Helper()
	if err := f.board.Place(Placement{ID: id, Machine: on, Project: "demo", Brief: "# Brief " + id, Title: "Fix the total", Harness: "codex", Mode: "no-mistakes"}); err != nil {
		t.Fatal(err)
	}
}

// The owner's word for #3031: spawn sends the brief to the machine the
// project runs on, whose own goblins spawn starts the goblin with its own
// project checkout, and the board hears that it started.
func TestATaskPlacedOnAMachineStartsThereWithItsOwnSpawn(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	if err := f.board.SetRunsOn("demo", "desk"); err != nil {
		t.Fatal(err)
	}
	where, err := f.board.Where("demo", 64<<30)
	if err != nil || where != "desk" {
		t.Fatalf("Where = %q, %v; want desk", where, err)
	}
	f.place(t, "task", where)

	// Act
	desk.beat(t)
	waits := f.placed(t, "task").State
	desk.beat(t)
	desk.beat(t)

	// Assert
	brief := filepath.Join(desk.worker.DataDir, "task", "brief.md")
	want := [][]string{{"spawn", "task", "--project", "demo", "--brief", brief, "--title=Fix the total", "--harness=codex", "--mode=no-mistakes"}}
	if got := desk.started(); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("the desk ran %q, want %q", got, want)
	}
	if data, err := os.ReadFile(brief); err != nil || string(data) != "# Brief task" {
		t.Errorf("the desk keeps the brief %q, %v; want the board's", data, err)
	}
	if waits != Waiting {
		t.Errorf("after the desk's first beat the task is %s, want it waiting to be taken", waits)
	}
	if got := f.placed(t, "task"); got.State != Started || got.Error != "" {
		t.Errorf("the board says the task is %s %q, want started", got.State, got.Error)
	}
}

// A task placed on a machine out of reach waits for it, however long and
// however much memory this PC has free, and never starts on this PC
// instead. Once the machine is back it takes it.
func TestATaskWaitsWhileItsMachineIsOutOfReach(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	if err := f.board.SetRunsOn("demo", "desk"); err != nil {
		t.Fatal(err)
	}
	f.place(t, "task", "desk")

	// Act
	f.clock.pass(24 * time.Hour)
	where, whereErr := f.board.Where("demo", 1<<40)
	machines := f.machines(t)
	waiting := f.placed(t, "task").State
	desk.beat(t)
	desk.beat(t)
	desk.beat(t)

	// Assert
	if whereErr != nil || where != "desk" {
		t.Errorf("a day out of reach, a new task of the project goes to %q, %v; want the desk still", where, whereErr)
	}
	if len(machines) != 1 || machines[0].State != "out_of_reach" || waiting != Waiting {
		t.Errorf("machines %+v, task %s; want the desk out of reach and the task waiting", machines, waiting)
	}
	if got := f.placed(t, "task").State; got != Started || len(desk.started()) != 1 {
		t.Errorf("back in reach the desk ran %q and the task is %s, want it started there once", desk.started(), got)
	}
}

// Automatic starts each new task on the machine with the most free memory:
// this PC or one in reach, never one out of reach.
func TestAutomaticPicksTheMachineWithTheMostFreeMemory(t *testing.T) {
	for name, c := range map[string]struct {
		thisPC uint64
		want   string
	}{
		"this PC has the most":         {thisPC: 64 << 30, want: ""},
		"the laptop in reach has most": {thisPC: 4 << 30, want: "laptop"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			f.pairedHome(t, deskHost, Reading{FreeMemory: 32 << 30}, nil).beat(t)
			f.clock.pass(reachFor)
			f.pairedHome(t, laptopHost, Reading{FreeMemory: 16 << 30}, nil).beat(t)
			if err := f.board.SetRunsOn("demo", Automatic); err != nil {
				t.Fatal(err)
			}

			// Act
			where, err := f.board.Where("demo", c.thisPC)

			// Assert
			if err != nil || where != c.want {
				t.Errorf("Where = %q, %v; want %q, and never the desk out of reach", where, err, c.want)
			}
		})
	}
}

// Where a project runs is this PC, automatic or a machine paired with the
// board, and this PC unless set.
func TestAProjectRunsOnThisPCAutomaticOrAPairedMachine(t *testing.T) {
	// Arrange
	f := newFleet(t)
	f.pairedHome(t, deskHost, Reading{}, nil)
	unset, unsetErr := f.board.RunsOn("demo")

	// Act
	strangerErr := f.board.SetRunsOn("demo", "laptop")
	pathErr := f.board.SetRunsOn("../demo", "desk")
	deskErr := f.board.SetRunsOn("demo", "desk")
	desk, _ := f.board.RunsOn("demo")
	backErr := f.board.SetRunsOn("demo", ThisPC)
	back, _ := f.board.RunsOn("demo")

	// Assert
	if unset != ThisPC || unsetErr != nil || desk != "desk" || back != ThisPC || deskErr != nil || backErr != nil {
		t.Errorf("runs on %q (%v), then %q, then %q; want this PC, the desk, this PC", unset, unsetErr, desk, back)
	}
	if strangerErr == nil || !strings.Contains(strangerErr.Error(), `no machine named "laptop"`) || pathErr == nil {
		t.Errorf("a machine never paired: %v; a path for a project: %v; want both refused", strangerErr, pathErr)
	}
}

// A project's tasks can be set to run at a cloud place (#3400), which no
// machine is: Where leaves such a project's start to the cloud places'
// chooser, as it does for this PC, so a cloud word never reaches Place.
func TestAProjectRunsAtACloudPlaceWhichWhereNeverNamesAsAMachine(t *testing.T) {
	for _, word := range []string{ClaudeCloud, CodexCloud, GitHubRunner, Cloud} {
		t.Run(word, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			f.pairedHome(t, deskHost, Reading{FreeMemory: 32 << 30}, nil).beat(t)

			// Act
			setErr := f.board.SetRunsOn("demo", word)
			runsOn, runsOnErr := f.board.RunsOn("demo")
			where, whereErr := f.board.Where("demo", 1<<30)

			// Assert
			if setErr != nil || runsOnErr != nil || runsOn != word {
				t.Errorf("runs on %q (%v, %v), want %q", runsOn, setErr, runsOnErr, word)
			}
			if whereErr != nil || where != "" {
				t.Errorf("Where = %q, %v; want \"\" so the chooser decides and no machine is named", where, whereErr)
			}
		})
	}
}

// A machine paired under a word that now names a cloud place, before #3400
// reserved it, is never silently read as that place: setting or reading
// Runs on with that word says to pair it again under another name.
func TestAMachinePairedUnderACloudWordIsNamedNotOverridden(t *testing.T) {
	// Arrange
	f := newFleet(t)
	if err := f.board.save(Machine{Name: Cloud}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.board.Dir, runsOnDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.board.Dir, runsOnDir, "kept"), []byte(Cloud), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	setErr := f.board.SetRunsOn("demo", Cloud)
	where, whereErr := f.board.Where("kept", 1<<30)

	// Assert
	for _, err := range []error{setErr, whereErr} {
		if err == nil || !strings.Contains(err.Error(), "pair it again under another name") {
			t.Errorf("err = %v, want it to say the machine named cloud must be paired again", err)
		}
	}
	if where != "" {
		t.Errorf("Where = %q, want no machine", where)
	}
}

// A task waiting for its machine can be taken back, as can one whose start
// failed there, but one its machine took stays there: started work never
// moves by itself. A task is placed once.
func TestStartedWorkNeverMovesByItself(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.pairedHome(t, laptopHost, Reading{}, nil)
	f.place(t, "parked", "desk")
	f.place(t, "running", "desk")

	// Act
	twiceErr := f.board.Place(Placement{ID: "parked", Machine: "laptop", Project: "demo"})
	backErr := f.board.Forget("parked")
	_, isStillPlaced, _ := f.board.Placed("parked")
	desk.beat(t)
	desk.beat(t)
	desk.beat(t)
	movedErr := f.board.Forget("running")
	againErr := f.board.Place(Placement{ID: "running", Machine: "laptop", Project: "demo"})

	// Assert
	if twiceErr == nil || !strings.Contains(twiceErr.Error(), "parked waits for desk already") {
		t.Errorf("placing a waiting task again: %v; want it refused", twiceErr)
	}
	if backErr != nil || isStillPlaced {
		t.Errorf("taking back a waiting task: %v, still placed %t; want it gone", backErr, isStillPlaced)
	}
	for _, err := range []error{movedErr, againErr} {
		if err == nil || !strings.Contains(err.Error(), "never moves by itself") || f.placed(t, "running").State != Started || f.placed(t, "running").Machine != "desk" {
			t.Errorf("taking back or placing again a started task: %v; want it refused and the task left started on the desk", err)
		}
	}
}

// A start that fails on the machine is said on the board with what its
// spawn said, and the task can be placed again.
func TestAStartThatFailsOnItsMachineIsSaidOnTheBoard(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, errors.New("goblins spawn exited 1"))
	f.place(t, "task", "desk")

	// Act
	desk.beat(t)
	desk.beat(t)
	desk.beat(t)
	failed := f.placed(t, "task")
	againErr := f.board.Place(Placement{ID: "task", Machine: "desk", Project: "demo"})

	// Assert
	if failed.State != Failed || !strings.Contains(failed.Error, "is not under the projects root") || !strings.Contains(failed.Error, "exited 1") {
		t.Errorf("the board says %s %q, want it failed with what the spawn said", failed.State, failed.Error)
	}
	if againErr != nil || f.placed(t, "task").State != Waiting {
		t.Errorf("placing it again: %v; want it waiting again", againErr)
	}
}

// A machine whose own start check refuses a goblin, as its goblins spawn
// would, takes nothing: the task waits for room on it, and the board hears
// why, rather than failing it for good. Once the check passes, the next
// beat takes it and starts it.
func TestAMachineWithNoRoomTakesNothingAndTheTaskWaitsForIt(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	short := "Only 1.0 GB of memory is free"
	desk.worker.Admit = func() (string, error) { return short, nil }
	f.place(t, "task", "desk")

	// Act
	for range 3 {
		desk.beat(t)
	}
	full, fullMachines, fullStarts := f.placed(t, "task"), f.machines(t), desk.started()
	short = ""
	for range 3 {
		desk.beat(t)
	}

	// Assert
	if full.State != Waiting || len(fullStarts) != 0 {
		t.Errorf("with no room the task is %s and the desk ran %q, want it waiting and nothing run", full.State, fullStarts)
	}
	if len(fullMachines) != 1 || fullMachines[0].State != "connected" || !fullMachines[0].IsFull {
		t.Errorf("with no room the board lists %+v, want the desk connected and full", fullMachines)
	}
	if got := f.placed(t, "task"); got.State != Started || len(desk.started()) != 1 || f.machines(t)[0].IsFull {
		t.Errorf("with room the task is %s, the desk ran %q and is listed %+v; want it started once and the desk not full", got.State, desk.started(), f.machines(t))
	}
}

// A start check that cannot read how its machine stands, as off Windows,
// where free memory is not read, says nothing of room: the machine takes
// the task, whose own goblins spawn then fails with its own words, and the
// board says it did not start, never that it waits for room.
func TestAStartCheckThatCannotReadItsMachineLeavesTheStartToSayWhy(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, errors.New("goblins spawn exited 1"))
	desk.worker.Admit = func() (string, error) { return "", errors.New("free memory is read only on Windows") }
	f.place(t, "task", "desk")

	// Act
	for range 3 {
		desk.beat(t)
	}

	// Assert
	if got := f.placed(t, "task"); got.State != Failed || !strings.Contains(got.Error, "exited 1") || len(desk.started()) != 1 {
		t.Errorf("the task is %s %q and the desk ran %q, want it taken once and failed with what its spawn said", got.State, got.Error, desk.started())
	}
	if machines := f.machines(t); len(machines) != 1 || machines[0].IsFull {
		t.Errorf("the board lists %+v, want the desk never full", machines)
	}
}

// A machine takes one task at a time, and starts each once however often
// it beats, while another machine's task is never its to take.
func TestAMachineTakesItsOwnTasksOneAtATimeAndStartsEachOnce(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.pairedHome(t, laptopHost, Reading{}, nil)
	f.place(t, "first", "desk")
	f.place(t, "second", "desk")
	f.place(t, "laptops", "laptop")

	// Act
	desk.beat(t)
	desk.beat(t)
	afterOne := []string{f.placed(t, "first").State, f.placed(t, "second").State}
	f.board.take("desk", "laptops")
	for range 4 {
		desk.beat(t)
	}

	// Assert
	if want := []string{Taken, Waiting}; !slices.Equal(afterOne, want) {
		t.Errorf("after the first take the tasks are %q, want %q", afterOne, want)
	}
	if got := desk.started(); len(got) != 2 || got[0][1] != "first" || got[1][1] != "second" {
		t.Errorf("the desk ran %q, want first then second, once each", got)
	}
	if got := f.placed(t, "laptops").State; got != Waiting {
		t.Errorf("the laptop's task is %s after the desk asked for it, want it waiting for the laptop", got)
	}
}

// A start that a stop of the machine's Code Goblins cut short counts as
// started when the task's record is there, and failed otherwise, so the
// board never waits on it forever.
func TestAStartCutShortCountsByTheTasksRecord(t *testing.T) {
	for name, c := range map[string]struct {
		hasRecord bool
		want      string
	}{
		"the goblin started": {hasRecord: true, want: Started},
		"nothing started":    {hasRecord: false, want: Failed},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := f.pairedHome(t, deskHost, Reading{}, nil)
			f.place(t, "task", "desk")
			desk.beat(t)
			f.board.take("desk", "task")
			if err := desk.worker.keep("task", tookRecord{PlacedAt: f.placed(t, "task").PlacedAt}); err != nil {
				t.Fatal(err)
			}
			if c.hasRecord {
				if err := os.MkdirAll(desk.worker.StateDir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(state.TaskMetaPath(desk.worker.StateDir, "task"), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			desk.beat(t)
			desk.beat(t)

			// Assert
			if got := f.placed(t, "task").State; got != c.want || len(desk.started()) != 0 {
				t.Errorf("the task is %s and the desk ran %q, want %s and no second start", got, desk.started(), c.want)
			}
		})
	}
}

// A task goes only to a machine paired with this board, and only with a
// brief small enough to travel in a beat's answer once written as JSON,
// which writes each of < > & as six characters.
func TestATaskIsPlacedOnlyOnAPairedMachineAndOnlyWhenItCanTravel(t *testing.T) {
	for name, c := range map[string]struct {
		machine, brief, want string
	}{
		"a machine never paired":            {machine: "laptop", brief: "# Brief", want: `no machine named "laptop" is paired`},
		"a brief too large once it travels": {machine: "desk", brief: strings.Repeat("<", maxPlacement/6+1), want: "too large to send"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			f.pairedHome(t, deskHost, Reading{}, nil)

			// Act
			err := f.board.Place(Placement{ID: "task", Machine: c.machine, Project: "demo", Brief: c.brief})

			// Assert
			if _, isPlaced, _ := f.board.Placed("task"); err == nil || !strings.Contains(err.Error(), c.want) || isPlaced {
				t.Errorf("Place = %v, placed %t; want it refused with %q", err, isPlaced, c.want)
			}
		})
	}
}

// A machine checks each task the board's answer names before it writes
// anything for it, so a name that is not a task's name never becomes a
// path outside its own folder.
func TestAMachineRefusesAnAnswerNamingNoTask(t *testing.T) {
	for name, folder := range map[string]string{"taken": "placed", "waiting": "waiting"} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := f.pairedHome(t, deskHost, Reading{}, nil)
			writeJSON(t, filepath.Join(f.board.Dir, folder, "escape.json"), Placement{ID: `..\..\escape`, Machine: "desk", Project: "demo", State: Waiting})

			// Act
			first := desk.worker.Beat(context.Background())
			second := desk.worker.Beat(context.Background())

			// Assert
			for _, err := range []error{first, second} {
				if err == nil || !strings.Contains(err.Error(), `the board's answer names`) {
					t.Errorf("Beat = %v, want the answer refused", err)
				}
			}
			if entries, _ := os.ReadDir(filepath.Join(desk.worker.Dir, tookDir)); len(entries) != 0 || len(desk.started()) != 0 {
				t.Errorf("the desk kept %d records and ran %q, want nothing", len(entries), desk.started())
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(desk.worker.Dir), "escape.json")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a record outside the desk's folder: %v", err)
			}
		})
	}
}

// A task travels only with a project's name every home takes as one, the
// name of a credential scope, which never starts with a dot, ends with a
// dot or a space, or starts with a dash a spawn would read as a flag: the
// board places none with another name, and a machine refuses an answer
// that names one, writing nothing.
func TestAProjectsNameNoHomeTakesNeverTravels(t *testing.T) {
	for _, project := range []string{".demo", "demo.", "demo ", "-demo"} {
		t.Run(project, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := f.pairedHome(t, deskHost, Reading{}, nil)
			writeJSON(t, filepath.Join(f.board.Dir, "placed", "sent.json"), Placement{ID: "sent", Machine: "desk", Project: project, PlacedAt: f.clock.now(), State: Waiting})

			// Act
			placeErr := f.board.Place(Placement{ID: "task", Machine: "desk", Project: project, Brief: "# Brief"})
			beatErr := desk.worker.Beat(context.Background())

			// Assert
			if _, isPlaced, _ := f.board.Placed("task"); placeErr == nil || !strings.Contains(placeErr.Error(), "is not a project's name") || isPlaced {
				t.Errorf("Place = %v, placed %t; want it refused", placeErr, isPlaced)
			}
			if beatErr == nil || !strings.Contains(beatErr.Error(), "the board's answer names") {
				t.Errorf("Beat = %v, want the answer refused", beatErr)
			}
			if entries, _ := os.ReadDir(filepath.Join(desk.worker.Dir, tookDir)); len(entries) != 0 || len(desk.started()) != 0 {
				t.Errorf("the desk kept %d records and ran %q, want nothing", len(entries), desk.started())
			}
		})
	}
}

// While a machine's goblins spawn still runs, it takes no other task,
// however often it beats, and takes the next once that start ends.
func TestAMachineTakesNoOtherTaskWhileAStartRuns(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	release := make(chan struct{})
	spawn := desk.worker.Spawn
	desk.worker.Spawn = func(ctx context.Context, args []string) (string, error) {
		if args[1] == "first" {
			<-release
		}
		return spawn(ctx, args)
	}
	f.place(t, "first", "desk")
	f.place(t, "second", "desk")

	// Act
	for range 4 {
		if err := desk.worker.Beat(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	whileRunning := f.placed(t, "second").State
	close(release)
	for range 4 {
		desk.beat(t)
	}

	// Assert
	if whileRunning != Waiting {
		t.Errorf("while the first start runs the second task is %s, want it waiting", whileRunning)
	}
	if got := desk.started(); len(got) != 2 || got[0][1] != "first" || got[1][1] != "second" {
		t.Errorf("the desk ran %q, want first, then second once it ended", got)
	}
}

// A beat's answer carries one taken task at a time and at most mostWaiting
// waiting ones, so it stays within what a machine reads.
func TestABeatsAnswerStaysWithinWhatAMachineReads(t *testing.T) {
	// Arrange
	f := newFleet(t)
	f.pairedHome(t, deskHost, Reading{}, nil)
	for i := range mostWaiting + 3 {
		f.place(t, fmt.Sprintf("task-%03d", i), "desk")
	}
	f.board.take("desk", "task-000")
	f.board.take("desk", "task-001")

	// Act
	answer, err := f.board.placedOn("desk")

	// Assert
	if err != nil || len(answer.Taken) != 1 || len(answer.Waiting) != mostWaiting {
		t.Errorf("the answer carries %d taken and %d waiting of %d, %v; want 1 and %d", len(answer.Taken), len(answer.Waiting), mostWaiting+1, err, mostWaiting)
	}
}

// goblins link cancel takes back a task its machine took once that machine
// no longer works for this board, and says so of a task never placed.
func TestATaskOfARemovedMachineCanBeTakenBack(t *testing.T) {
	// Arrange
	f := newFleet(t)
	f.pairedHome(t, deskHost, Reading{}, nil)
	f.place(t, "task", "desk")
	f.board.take("desk", "task")
	pairedErr := f.board.Forget("task")
	if err := f.board.Remove("desk"); err != nil {
		t.Fatal(err)
	}

	// Act
	removedErr := f.board.Forget("task")
	neverErr := f.board.Forget("never")

	// Assert
	if pairedErr == nil || !strings.Contains(pairedErr.Error(), "never moves by itself") {
		t.Errorf("taking back a task the paired desk took: %v; want it refused", pairedErr)
	}
	if _, isPlaced, _ := f.board.Placed("task"); removedErr != nil || isPlaced {
		t.Errorf("taking back the removed desk's task: %v, placed %t; want it gone", removedErr, isPlaced)
	}
	if neverErr == nil || !strings.Contains(neverErr.Error(), "never is not placed") {
		t.Errorf("taking back a task never placed: %v; want it said", neverErr)
	}
}

// started brings task to started on the desk, as its beats do.
func (f *fleet) started(t *testing.T, desk *home, id string) {
	t.Helper()
	f.place(t, id, "desk")
	for range 3 {
		desk.beat(t)
	}
	if got := f.placed(t, id).State; got != Started {
		t.Fatalf("%s is %s, want started", id, got)
	}
}

// A machine tells the board, at each beat, how each task it started for
// it stands, as the machine's own board reads it, until the task finished
// there. The board then follows it no more.
func TestAMachineReportsEachTaskItStartedUntilItFinishes(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	var asked []map[string]time.Time
	isFinished := false
	desk.worker.Report = func(started map[string]time.Time) (map[string]Report, error) {
		asked = append(asked, started)
		return map[string]Report{"task": {Task: []byte(`{"phase":"working","activity":"writing tests"}`), IsFinished: isFinished}}, nil
	}

	// Act
	desk.beat(t)
	working, _ := f.board.Reported("task")
	isFinished = true
	desk.beat(t)
	desk.beat(t)

	// Assert
	if string(working) != `{"phase":"working","activity":"writing tests"}` {
		t.Errorf("the board keeps %s, want what the desk said", working)
	}
	if got := f.placed(t, "task"); got.State != Finished || got.FinishedAt.IsZero() {
		t.Errorf("the task is %s at %v, want finished", got.State, got.FinishedAt)
	}
	if placedAt := f.placed(t, "task").PlacedAt; len(asked) != 2 || len(asked[0]) != 1 || !asked[0]["task"].Equal(placedAt) {
		t.Errorf("the desk was asked about %v, want the task placed at %v twice, until it finished", asked, placedAt)
	}
}

// The board keeps only what a machine says of a task that machine started,
// as it was placed this time, within the most a report may hold.
func TestTheBoardKeepsOnlyAMachinesWordOnItsOwnStartedTasks(t *testing.T) {
	row := []byte(`{"phase":"done"}`)
	for name, c := range map[string]struct {
		machine string
		report  func(placedAt time.Time) Report
	}{
		"another machine's word": {machine: "laptop", report: func(at time.Time) Report { return Report{ID: "task", PlacedAt: at, Task: row, IsFinished: true} }},
		"an earlier placement's word": {machine: "desk", report: func(at time.Time) Report {
			return Report{ID: "task", PlacedAt: at.Add(-time.Hour), Task: row, IsFinished: true}
		}},
		"a row too large": {machine: "desk", report: func(at time.Time) Report {
			return Report{ID: "task", PlacedAt: at, Task: []byte(`"` + strings.Repeat("x", MaxReport) + `"`)}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := f.pairedHome(t, deskHost, Reading{}, nil)
			f.pairedHome(t, laptopHost, Reading{}, nil)
			f.started(t, desk, "task")

			// Act
			err := f.board.report(c.machine, c.report(f.placed(t, "task").PlacedAt))

			// Assert
			if kept, _ := f.board.Reported("task"); err != nil || kept != nil || f.placed(t, "task").State != Started {
				t.Errorf("report = %v, the board keeps %q and the task is %s; want nothing kept and the task started", err, kept, f.placed(t, "task").State)
			}
		})
	}
}

// A machine whose board cannot read how its tasks stand still beats: the
// board hears it, and its starts go on, and the failure is said.
func TestAMachineBeatsWhileItsReportsCannotBeRead(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	desk.worker.Report = func(map[string]time.Time) (map[string]Report, error) { return nil, errors.New("the snapshot failed") }
	f.place(t, "next", "desk")

	// Act
	var errs []error
	for range 3 {
		errs = append(errs, desk.worker.Beat(context.Background()))
	}

	// Assert
	for _, err := range errs {
		if err == nil || !strings.Contains(err.Error(), "the snapshot failed") {
			t.Errorf("Beat = %v, want the failure said", err)
		}
	}
	if got := f.placed(t, "next").State; got != Taken && got != Started {
		t.Errorf("the next task is %s, want it taken while the reports fail", got)
	}
}

// Tasks that finished on their machines a week ago are put away: the board
// reads them no more, and they stay out of its queue.
func TestTasksThatFinishedLongAgoArePutAway(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "old")
	f.started(t, desk, "recent")
	desk.worker.Report = func(map[string]time.Time) (map[string]Report, error) {
		return map[string]Report{"old": {Task: []byte(`{}`), IsFinished: true}, "recent": {Task: []byte(`{}`), IsFinished: true}}, nil
	}
	desk.beat(t)
	desk.beat(t)
	old := f.placed(t, "old")
	old.FinishedAt = old.FinishedAt.Add(-8 * 24 * time.Hour)
	writeJSON(t, filepath.Join(f.board.Dir, placedDir, "old.json"), old)

	// Act
	err := f.board.Prune(f.board.now().Add(-7 * 24 * time.Hour))

	// Assert
	placements, _ := f.board.Placements()
	ids := []string{}
	for _, placement := range placements {
		ids = append(ids, placement.ID)
	}
	var putAway Placement
	data, finishedErr := os.ReadFile(filepath.Join(f.board.Dir, finishedDir, "old.json"))
	if finishedErr == nil {
		finishedErr = json.Unmarshal(data, &putAway)
	}
	if kept, _ := f.board.Reported("old"); err != nil || !slices.Equal(ids, []string{"recent"}) || kept != nil {
		t.Errorf("Prune = %v, the board reads %q and keeps %q of old; want only recent", err, ids, kept)
	}
	if finishedErr != nil || putAway.ID != "old" || putAway.Brief != "" {
		t.Errorf("old left %+v (%v), want a record that keeps it out of the queue, without its brief", putAway, finishedErr)
	}
}

// The Overlord's replies on the board to the cards a task raised on its
// machine reach that machine at its next beat, which takes each as its own
// board takes his press, and the board hears how each went: one it took
// goes, and one it refused keeps why. A reply for a task the machine did
// not start for the board is refused.
func TestTheOverlordsRepliesReachTheMachineWhoseTaskRaisedTheCard(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	f.started(t, desk, "lost")
	if err := os.Remove(filepath.Join(desk.worker.Dir, tookDir, "lost.json")); err != nil {
		t.Fatal(err)
	}
	var taken []string
	desk.worker.Reply = func(task string, action json.RawMessage) error {
		taken = append(taken, task+" "+string(action))
		if strings.Contains(string(action), "MySQL") {
			return errors.New("select one of the CEO's supplied choices")
		}
		return nil
	}
	for _, reply := range []struct{ task, id, action string }{
		{"task", "answer-1", `{"text":"MySQL"}`},
		{"task", "answer-2", `{"text":"Postgres"}`},
		{"lost", "answer-3", `{"text":"Postgres"}`},
	} {
		if err := f.board.Reply(reply.task, reply.id, json.RawMessage(reply.action)); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	desk.beat(t)
	desk.beat(t)

	// Assert
	if want := []string{`task {"text":"MySQL"}`, `task {"text":"Postgres"}`}; !slices.Equal(taken, want) {
		t.Errorf("the desk took %q, want %q", taken, want)
	}
	replies, err := f.board.Replies()
	if err != nil {
		t.Fatal(err)
	}
	said := map[string]string{}
	for _, reply := range replies {
		said[reply.ID] = reply.Error
	}
	if len(said) != 2 || said["answer-1"] != "select one of the CEO's supplied choices" || said["answer-3"] != "this machine did not start lost for the board" {
		t.Errorf("the board keeps %q, want the refused replies alone, with why", said)
	}
}

// The board keeps a reply only for a task started on a machine, and only as
// many as the machine may hold before it takes them. One the machine
// refused stays, without counting, while its task runs there.
func TestTheBoardKeepsRepliesOnlyForTasksStartedElsewhere(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	f.place(t, "waiting", "desk")
	desk.worker.Reply = func(string, json.RawMessage) error { return errors.New("refused") }
	if err := f.board.Reply("task", "refused", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	desk.beat(t)
	desk.beat(t)

	// Act
	notStarted := f.board.Reply("waiting", "early", json.RawMessage(`{}`))
	refusedAgain := f.board.Reply("task", "refused", json.RawMessage(`{}`))
	tooLarge := f.board.Reply("task", "large", json.RawMessage(`"`+strings.Repeat("x", 20<<10)+`"`))
	var full error
	for i := range mostReplies + 1 {
		if full = f.board.Reply("task", fmt.Sprintf("answer-%d", i), json.RawMessage(`{}`)); full != nil {
			break
		}
	}
	sameAgain := f.board.Reply("task", "answer-0", json.RawMessage(`{}`))
	otherUnderItsID := f.board.Reply("task", "answer-0", json.RawMessage(`{"text":"other"}`))

	// Assert
	if notStarted == nil || !strings.Contains(notStarted.Error(), "no longer runs on a machine") {
		t.Errorf("a reply to a task not started there = %v, want it refused", notStarted)
	}
	if tooLarge == nil || !strings.Contains(tooLarge.Error(), "at most 20 KiB") {
		t.Errorf("a reply over 20 KiB = %v, want it refused", tooLarge)
	}
	if full == nil || !strings.Contains(full.Error(), "has not taken the last 16 replies") {
		t.Errorf("a reply past what the desk may hold = %v, want it refused", full)
	}
	if refusedAgain == nil || refusedAgain.Error() != "desk did not take this answer: refused" {
		t.Errorf("the refused reply again = %v, want it refused with why", refusedAgain)
	}
	if sameAgain != nil || otherUnderItsID == nil || !strings.Contains(otherUnderItsID.Error(), "already used for another reply") {
		t.Errorf("the same reply again = %v and another under its id = %v, want the first kept and the second refused", sameAgain, otherUnderItsID)
	}
	replies, err := f.board.Replies()
	if err != nil || len(replies) != mostReplies+1 || !slices.ContainsFunc(replies, func(reply Reply) bool { return reply.ID == "refused" && reply.Error == "refused" }) {
		t.Errorf("the board keeps %d replies (%v), want %d with the refused one", len(replies), err, mostReplies+1)
	}
}

// A file a write left among the board's replies, whole or half written, is
// no reply: the board still keeps his replies and sends them on.
func TestAFileAWriteLeftAmongTheRepliesIsNoReply(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	var taken []string
	desk.worker.Reply = func(_ string, action json.RawMessage) error {
		taken = append(taken, string(action))
		return nil
	}
	dir := filepath.Join(f.board.Dir, repliesDir)
	writeJSON(t, filepath.Join(dir, ".goblins-tmp-1"), Reply{ID: "stray", Task: "task", Action: json.RawMessage(`{"text":"stray"}`), Machine: "desk"})
	if err := os.WriteFile(filepath.Join(dir, ".goblins-tmp-2"), []byte(`{"id":"half`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	replyErr := f.board.Reply("task", "answer-1", json.RawMessage(`{"text":"Postgres"}`))
	desk.beat(t)
	desk.beat(t)
	replies, err := f.board.Replies()

	// Assert
	if replyErr != nil || err != nil || len(replies) != 0 {
		t.Errorf("the reply = %v, and the board then keeps %+v (%v), want it kept and taken", replyErr, replies, err)
	}
	if want := []string{`{"text":"Postgres"}`}; !slices.Equal(taken, want) {
		t.Errorf("the desk took %q, want %q", taken, want)
	}
}

// His reply with &, < or > in it is the same reply when it comes again: the
// board keeps it once, and once the machine refused it, says why again.
func TestTheSameReplyAgainIsTheSameWhateverItsCharacters(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	desk.worker.Reply = func(string, json.RawMessage) error { return errors.New("select one of the CEO's supplied choices") }
	action := json.RawMessage(`{"text":"Use A & B, not <C>"}`)

	// Act
	first := f.board.Reply("task", "answer-1", action)
	again := f.board.Reply("task", "answer-1", action)
	kept, err := f.board.Replies()
	if err != nil {
		t.Fatal(err)
	}
	desk.beat(t)
	desk.beat(t)
	refusedAgain := f.board.Reply("task", "answer-1", action)

	// Assert
	if first != nil || again != nil || len(kept) != 1 {
		t.Errorf("the reply = %v, again = %v, and the board keeps %d, want it kept once", first, again, len(kept))
	}
	if refusedAgain == nil || refusedAgain.Error() != "desk did not take this answer: select one of the CEO's supplied choices" {
		t.Errorf("the refused reply again = %v, want it refused with the desk's why", refusedAgain)
	}
}

// A reply the machine cannot take for a moment is no refusal: the board
// keeps it as it was and sends it again, and the machine takes it then.
func TestAReplyAMachineCannotTakeForAMomentIsSentAgain(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	var taken []string
	desk.worker.Reply = func(task string, _ json.RawMessage) error {
		taken = append(taken, task)
		if len(taken) == 1 {
			return fmt.Errorf("%w: supervisor persistence failed", ErrNotYet)
		}
		return nil
	}
	if err := f.board.Reply("task", "answer-1", json.RawMessage(`{"text":"Postgres"}`)); err != nil {
		t.Fatal(err)
	}

	// Act
	busyErr := desk.worker.Beat(context.Background())
	desk.beat(t)
	kept, keptErr := f.board.Replies()
	desk.beat(t)
	left, leftErr := f.board.Replies()

	// Assert
	if !errors.Is(busyErr, ErrNotYet) || keptErr != nil || len(kept) != 1 || kept[0].Error != "" {
		t.Errorf("a beat whose reply the desk could not take yet = %v, and the board keeps %+v (%v), want it kept as it was", busyErr, kept, keptErr)
	}
	if leftErr != nil || len(left) != 0 || !slices.Equal(taken, []string{"task", "task"}) {
		t.Errorf("the board keeps %+v (%v) and the desk took %q, want it taken at the next beat", left, leftErr, taken)
	}
}

// A machine that takes no replies refuses each one it is sent, and takes
// none from a board's answer that it cannot check.
func TestAMachineTakesNoReplyItCannotCheck(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	if err := f.board.Reply("task", "answer-1", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	desk.beat(t)
	desk.beat(t)
	var taken []string
	desk.worker.Reply = func(task string, _ json.RawMessage) error {
		taken = append(taken, task)
		return nil
	}
	long := strings.Repeat("x", 129)
	writeJSON(t, filepath.Join(f.board.Dir, repliesDir, replyFile(long)), Reply{ID: long, Task: "task", Action: json.RawMessage(`{}`), Machine: "desk", At: f.clock.now()})

	// Act
	beatErr := desk.worker.Beat(context.Background())
	replies, err := f.board.Replies()

	// Assert
	if err != nil || !slices.ContainsFunc(replies, func(reply Reply) bool {
		return reply.ID == "answer-1" && reply.Error == "this machine takes no replies"
	}) {
		t.Errorf("the board keeps %+v (%v), want the reply refused by a machine that takes none", replies, err)
	}
	if beatErr == nil || !strings.Contains(beatErr.Error(), "which this machine cannot take") || len(taken) != 0 {
		t.Errorf("a beat sent a reply whose id is too long = %v, and took %q, want it refused and none taken", beatErr, taken)
	}
}

// Forgetting a task that ran on a machine since removed takes with it what
// that machine last said of it.
func TestForgettingATaskTakesWhatItsMachineSaidOfIt(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	desk.worker.Report = func(map[string]time.Time) (map[string]Report, error) {
		return map[string]Report{"task": {Task: []byte(`{"phase":"working"}`)}}, nil
	}
	desk.beat(t)
	desk.beat(t)
	if said, _ := f.board.Reported("task"); said == nil {
		t.Fatal("the desk said nothing of the task")
	}
	if err := f.board.Remove("desk"); err != nil {
		t.Fatal(err)
	}

	// Act
	err := f.board.Forget("task")

	// Assert
	if said, readErr := f.board.Reported("task"); err != nil || readErr != nil || said != nil {
		t.Errorf("Forget = %v, and the board keeps %s (%v), want nothing of the task", err, said, readErr)
	}
}

// A machine running more tasks for the board than one beat follows tells
// of each in turn: the board asks first about those it heard of least
// lately.
func TestAMachineRunningMoreTasksThanABeatFollowsTellsOfEachInTurn(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	var ids []string
	for i := range mostFollowing + 1 {
		id := fmt.Sprintf("task-%02d", i)
		ids = append(ids, id)
		f.started(t, desk, id)
	}
	heard := map[string]bool{}
	most := 0
	desk.worker.Report = func(started map[string]time.Time) (map[string]Report, error) {
		most = max(most, len(started))
		reports := map[string]Report{}
		for id := range started {
			heard[id] = true
			reports[id] = Report{Task: []byte(`{"phase":"working"}`)}
		}
		return reports, nil
	}

	// Act
	for range 3 {
		desk.beat(t)
	}

	// Assert
	for _, id := range ids {
		if !heard[id] {
			t.Errorf("the board never asked about %s", id)
		}
	}
	if most > mostFollowing {
		t.Errorf("one beat told of %d tasks, want at most %d", most, mostFollowing)
	}
}

// A machine whose record of one task it took cannot be read still beats
// and tells of the others, and says what it cannot read.
func TestAMachineWithARecordItCannotReadStillTellsOfItsOtherTasks(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "broken")
	f.started(t, desk, "task")
	if err := os.WriteFile(filepath.Join(desk.worker.Dir, tookDir, "broken.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	desk.worker.Report = func(started map[string]time.Time) (map[string]Report, error) {
		reports := map[string]Report{}
		for id := range started {
			reports[id] = Report{Task: []byte(`{"phase":"working"}`)}
		}
		return reports, nil
	}

	// Act
	var errs []error
	for range 2 {
		errs = append(errs, desk.worker.Beat(context.Background()))
	}

	// Assert
	for _, err := range errs {
		if err == nil || !strings.Contains(err.Error(), "record of broken cannot be read") {
			t.Errorf("Beat = %v, want the unreadable record said", err)
		}
	}
	if said, _ := f.board.Reported("task"); string(said) != `{"phase":"working"}` {
		t.Errorf("the board keeps %s of the task, want what the desk said", said)
	}
}

// A machine paired with another board since works for that board alone:
// what it took for the first is neither told to nor answered from the
// second, even under the same name.
func TestAMachinePairedWithAnotherBoardKeepsTheFirstBoardsTasksToItself(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	asked := 0
	desk.worker.Report = func(started map[string]time.Time) (map[string]Report, error) {
		asked += len(started)
		return nil, nil
	}
	var taken []string
	desk.worker.Reply = func(task string, _ json.RawMessage) error {
		taken = append(taken, task)
		return nil
	}
	other := newFleet(t)
	link, err := other.board.NewLink(boardOrigin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Join(context.Background(), desk.worker.Dir, link, machine(deskHost), other.caller); err != nil {
		t.Fatal(err)
	}
	desk.worker.Caller = other.caller
	writeJSON(t, filepath.Join(other.board.Dir, placedDir, "task.json"), f.placed(t, "task"))
	if err := other.board.Reply("task", "answer-1", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}

	// Act
	desk.beat(t)
	desk.beat(t)

	// Assert
	replies, err := other.board.Replies()
	if err != nil || len(replies) != 1 || replies[0].Error != "this machine did not start task for the board" {
		t.Errorf("the other board keeps %+v (%v), want its reply refused", replies, err)
	}
	if asked != 0 || len(taken) != 0 {
		t.Errorf("the desk told of %d tasks and took replies for %q, want neither", asked, taken)
	}
}

// The board keeps whether a machine said a task finished with its row in
// Completed: with no row, the row it keeps is the last one the machine sent
// while the task ran.
func TestTheBoardKeepsWhetherATaskFinishedWithItsRow(t *testing.T) {
	for name, c := range map[string]struct {
		final      []byte
		isFinalRow bool
		kept       string
	}{
		"with its row in Completed": {final: []byte(`{"phase":"done"}`), isFinalRow: true, kept: `{"phase":"done"}`},
		"with no row":               {kept: `{"phase":"working"}`},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := f.pairedHome(t, deskHost, Reading{}, nil)
			f.started(t, desk, "task")
			report := Report{Task: []byte(`{"phase":"working"}`)}
			desk.worker.Report = func(map[string]time.Time) (map[string]Report, error) {
				return map[string]Report{"task": report}, nil
			}
			desk.beat(t)
			report = Report{Task: c.final, IsFinished: true}

			// Act
			desk.beat(t)

			// Assert
			placed := f.placed(t, "task")
			kept, err := f.board.Reported("task")
			if err != nil || placed.State != Finished || placed.HasFinalRow != c.isFinalRow || string(kept) != c.kept {
				t.Errorf("the task is %s with its row in Completed %t, and the board keeps %s (%v); want it finished, %t, keeping %s", placed.State, placed.HasFinalRow, kept, err, c.isFinalRow, c.kept)
			}
		})
	}
}

// A machine whose board heard its beat but that could not say how its
// tasks stand says so in its log, and not that the board did not hear it.
func TestAMachineThatCouldNotSayHowItsTasksStandSaysSo(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.started(t, desk, "task")
	desk.worker.Report = func(map[string]time.Time) (map[string]Report, error) { return nil, errors.New("the snapshot failed") }
	said := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})

	// Act
	go func() {
		defer close(ran)
		desk.worker.Run(ctx, func(line string) {
			select {
			case said <- line:
			default:
			}
		})
	}()
	line := ""
	select {
	case line = <-said:
	case <-time.After(time.Minute):
	}
	cancel()
	<-ran

	// Assert
	if !strings.HasPrefix(line, "link: this machine could not say how its tasks stand: ") || !strings.Contains(line, "the snapshot failed") {
		t.Errorf("the machine said %q, want that it could not say how its tasks stand, and why", line)
	}
}

// A machine whose record of the task it took cannot be read says so once
// in a beat, and starts nothing.
func TestAMachineSaysARecordOfATaskItTookItCannotReadOnce(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := f.pairedHome(t, deskHost, Reading{}, nil)
	f.place(t, "task", "desk")
	desk.beat(t)
	if err := os.MkdirAll(filepath.Join(desk.worker.Dir, tookDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(desk.worker.Dir, tookDir, "task.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	unreadable := json.Unmarshal([]byte("{"), &tookRecord{})

	// Act
	var errs []error
	for range 2 {
		errs = append(errs, desk.worker.Beat(context.Background()))
	}

	// Assert
	if f.placed(t, "task").State != Taken || len(desk.started()) != 0 {
		t.Fatalf("the task is %s and the desk ran %q, want it taken and nothing run", f.placed(t, "task").State, desk.started())
	}
	if said := fmt.Sprint(errs[1]); strings.Count(said, unreadable.Error()) != 1 || !strings.Contains(said, "record of task cannot be read") {
		t.Errorf("the second beat said %q, want the unreadable record said once", said)
	}
}

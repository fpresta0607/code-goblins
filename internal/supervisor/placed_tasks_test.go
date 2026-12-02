package supervisor

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// A task placed on a machine that works for this board shows on the board
// once, saying where it stands there: waiting for its machine, out of
// reach or no longer paired, starting, running or not started, with what
// its start said.
func TestTheBoardShowsEachTaskPlacedOnAnotherMachine(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	if err := os.MkdirAll(h.Data, 0o700); err != nil {
		t.Fatal(err)
	}
	link := &fleetlink.Board{Dir: fleetlink.Dir(h.State)}
	writeFile(t, filepath.Join(link.Dir, "machines", "desk.json"), `{"name":"desk","host":"desk.example.ts.net"}`)
	// waits was queued by a backlog row and a brief before its start sent it
	// to the desk, and both stay.
	writeFile(t, filepath.Join(h.Data, "backlog.md"), "## Queued\n- **waits** - Fix the total (repo: demo)\n")
	writeFile(t, filepath.Join(h.Data, "waits", "brief.md"), plainBrief)
	if err := link.Place(fleetlink.Placement{ID: "waits", Machine: "desk", Project: "demo", Title: "Fix the total"}); err != nil {
		t.Fatal(err)
	}
	for _, placement := range []fleetlink.Placement{{ID: "orphaned", Machine: "laptop", State: fleetlink.Waiting}, {ID: "starting", State: fleetlink.Taken}, {ID: "running", State: fleetlink.Started}, {ID: "refused", State: fleetlink.Failed, Error: `project "demo" is not under the projects root`}} {
		placement.Machine, placement.Project, placement.PlacedAt = cmp.Or(placement.Machine, "desk"), "demo", time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
		data, err := json.Marshal(placement)
		if err != nil {
			t.Fatal(err)
		}
		folder := "placed"
		if placement.State == fleetlink.Waiting {
			folder = "waiting"
		}
		writeFile(t, filepath.Join(link.Dir, folder, placement.ID+".json"), string(data))
	}
	service := &Service{Store: store, Instance: "instance", Options: Options{Link: link}}

	// Act
	snapshot, err := service.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][3]string{
		"waits":    {"waiting", "Waits for desk, which is out of reach", ""},
		"orphaned": {"waiting", "Waits for laptop, which no longer works for this board", ""},
		"starting": {"waiting", "Starting on desk", ""},
		"running":  {"working", "Runs on desk", ""},
		"refused":  {"failed", "Did not start on desk", `project "demo" is not under the projects root`},
	}
	seen := map[string]int{}
	for _, task := range snapshot.Tasks {
		seen[task.ID]++
		if expected, ok := want[task.ID]; ok && (task.Phase != expected[0] || task.Reason != expected[1] || task.StartError != expected[2] || task.Project != "demo" || task.Generation != "") {
			t.Errorf("%s reads %q %q %q in %s, generation %q; want %q", task.ID, task.Phase, task.Reason, task.StartError, task.Project, task.Generation, expected)
		}
	}
	for id := range want {
		if seen[id] != 1 {
			t.Errorf("%s shows %d times on the board, want once", id, seen[id])
		}
	}
}

// A task waiting for a machine that beat within the last three beats goes
// to it at its next call, unless that machine's own start check refused it
// at its last beat, when it waits for room there.
func TestAWaitingTaskSaysWhetherItsMachineHasRoomForIt(t *testing.T) {
	for name, c := range map[string]struct {
		isFull bool
		want   string
	}{
		"room on the desk":    {isFull: false, want: "Goes to desk at its next call"},
		"no room on the desk": {isFull: true, want: "Waits for room on desk"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			link := &fleetlink.Board{Dir: fleetlink.Dir(h.State)}
			writeFile(t, filepath.Join(link.Dir, "machines", "desk.json"), `{"name":"desk","host":"desk.example.ts.net"}`)
			heard, err := json.Marshal(map[string]any{"at": time.Now().UTC(), "goblins": 2, "full": c.isFull})
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(link.Dir, "heard", "desk.json"), string(heard))
			if err := link.Place(fleetlink.Placement{ID: "waits", Machine: "desk", Project: "demo", Title: "Fix the total"}); err != nil {
				t.Fatal(err)
			}
			service := &Service{Store: store, Instance: "instance", Options: Options{Link: link}}

			// Act
			snapshot, err := service.Snapshot()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(snapshot.Tasks, func(task Task) bool { return task.ID == "waits" })
			if i < 0 || snapshot.Tasks[i].Phase != "waiting" || snapshot.Tasks[i].Reason != c.want || snapshot.Tasks[i].Machine != "desk" {
				t.Fatalf("the board shows %+v, want waits waiting with %q", snapshot.Tasks, c.want)
			}
		})
	}
}

// A start of a task whose project runs on another machine goes there, which
// has room of its own, so it waits for none of this PC's: goblins spawn
// runs even with this PC's memory short.
func TestAStartForAnotherMachineWaitsForNoRoomOnThisPC(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{output: "next-task goes to desk"}
	handler, h := startBoardWith(t, Memory{Available: gigabyte, Total: 32 * gigabyte, CommitAvailable: gigabyte, CommitLimit: 48 * gigabyte}, spawner)
	link := &fleetlink.Board{Dir: fleetlink.Dir(h.State)}
	writeFile(t, filepath.Join(link.Dir, "machines", "desk.json"), `{"name":"desk","host":"desk.example.ts.net"}`)
	if err := link.SetRunsOn("code-goblins", "desk"); err != nil {
		t.Fatal(err)
	}
	handler.Service.Options.Link = link
	queueBriefedTask(t, h, "- **next-task** - Ship it", strings.ReplaceAll(plainBrief, "C:\\dev\\code-goblins", filepath.Join(t.TempDir(), "code-goblins")))

	// Act
	response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)
	waitStarted(t, handler, "next-task")

	// Assert
	if calls := spawner.recorded(); response.Code != 202 || len(calls) != 1 || !slices.Equal(calls[0][len(calls[0])-2:], []string{"--machine", "desk"}) {
		t.Fatalf("start = %d %s, goblins spawn ran %q; want it run once, naming the desk", response.Code, response.Body, calls)
	}
}

// The supervisor sends a queued task whose project runs on another machine
// there at once, by itself, while this PC's own memory, above its floor, is
// too short for a start of its own. It names the machine it chose, so
// goblins spawn never chooses again, tells the CEO the task was placed, and
// never starts it again while its row stays queued.
func TestTheSupervisorSendsATaskForAnotherMachineWhileThisPCIsShort(t *testing.T) {
	// Arrange
	var link *fleetlink.Board
	spawner := &spawnRecorder{during: func(args []string) {
		if err := link.Place(fleetlink.Placement{ID: args[1], Machine: args[len(args)-1], Project: "code-goblins"}); err != nil {
			t.Error(err)
		}
	}}
	handler, h := startBoard(t, 4*gigabyte+gigabyte/2, spawner)
	link = &fleetlink.Board{Dir: fleetlink.Dir(h.State)}
	writeFile(t, filepath.Join(link.Dir, "machines", "desk.json"), `{"name":"desk","host":"desk.example.ts.net"}`)
	if err := link.SetRunsOn("code-goblins", "desk"); err != nil {
		t.Fatal(err)
	}
	handler.Service.Options.Link = link
	queueBriefedTask(t, h, "- **next-task** - Ship it (repo: code-goblins)", strings.ReplaceAll(plainBrief, "C:\\dev\\code-goblins", filepath.Join(t.TempDir(), "code-goblins")))

	// Act
	err := handler.Service.checkFleet(t.Context(), time.Now().UTC())
	awaitDispatch(t, handler.Service, spawner, 1)
	againErr := handler.Service.checkFleet(t.Context(), time.Now().UTC())
	calls := awaitDispatch(t, handler.Service, spawner, 1)

	// Assert
	if err != nil || againErr != nil {
		t.Fatal(err, againErr)
	}
	if len(calls) != 1 || calls[0][0] != "spawn" || calls[0][1] != "next-task" || !slices.Equal(calls[0][len(calls[0])-2:], []string{"--machine", "desk"}) {
		t.Fatalf("dispatches = %q, want next-task sent to the desk once, naming it", calls)
	}
	records, _ := wake.Pending(h.State)
	if !slices.ContainsFunc(records, func(record wake.Record) bool {
		return record.Key == "next-task" && strings.HasPrefix(record.Detail, "placed: sent to desk")
	}) {
		t.Errorf("wake records = %+v, want the CEO told next-task was placed on the desk", records)
	}
}

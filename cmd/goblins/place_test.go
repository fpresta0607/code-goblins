package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

const (
	placeBoardHost = "home.tail.example.ts.net"
	placeDeskHost  = "desk.tail.example.ts.net"
)

// isolatedHome is a home of its own for one side of a test: its own
// GOBLINS_HOME while that side runs, with no state override and no projects
// root from the PC, and the project demo with a check to run.
func isolatedHome(t *testing.T) home.Home {
	t.Helper()
	h := testHome(t)
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDemoChecks(t, h, `[["git","status"]]`)
	return h
}

// actAs makes h the home the commands that follow run in.
func actAs(t *testing.T, h home.Home) {
	t.Helper()
	t.Setenv("GOBLINS_HOME", h.Root)
	t.Setenv("GOBLINS_STATE_OVERRIDE", "")
	t.Setenv("GOBLINS_PROJECTS_ROOT", "")
}

// twoHomes is a board home and a desk home, each with its own GOBLINS_HOME
// and its own checkout of demo, paired over the tailnet, once the board's
// goblins spawn sent task to the desk and the desk's own goblins spawn
// started it: what each spawn did, the desk's worker and the board's side
// of the link.
type twoHomes struct {
	board, desk           home.Home
	deskCheckout          string
	boardExit             int
	boardSaid, deskSaid   string
	boardStart, deskStart *spawn.Request
	worker                *fleetlink.Worker
	link                  *fleetlink.Board
}

// startOnDesk runs the owner's word for #3031 between two homes, up to the
// board hearing how the desk's start went.
func startOnDesk(t *testing.T) twoHomes {
	t.Helper()
	asTheCEO(t)
	board, desk := isolatedHome(t), isolatedHome(t)
	boardCheckout := filepath.Join(t.TempDir(), "demo")
	deskRoot := t.TempDir()
	deskCheckout := filepath.Join(deskRoot, "demo")
	if err := os.MkdirAll(filepath.Join(deskCheckout, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	caller := pairDesk(t, board, desk)
	actAs(t, board)
	brief, _ := readyBrief(t, board, boardCheckout)
	if exit := runWithRuntime([]string{"link", "runs-on", boardCheckout, "desk"}, &bytes.Buffer{}, &bytes.Buffer{}, testCommandRuntimeForHome(board)); exit != 0 {
		t.Fatalf("runs-on exit %d", exit)
	}
	boardExit, boardSaid, boardStart := spawnTask(t, board, boardCheckout, brief)
	actAs(t, desk)
	var mu sync.Mutex
	var deskStart *spawn.Request
	deskSaid := &bytes.Buffer{}
	_, worker := homeLink(desk, nil, func(_ context.Context, args []string) (string, error) {
		runtime := testCommandRuntimeForHome(desk)
		runtime.projectsRoot = func() (string, error) { return deskRoot, nil }
		request := captureSpawn(&runtime, "spawned task")
		exit := runWithRuntime(args, deskSaid, deskSaid, runtime)
		mu.Lock()
		defer mu.Unlock()
		if exit == 0 {
			deskStart = request
		}
		return deskSaid.String(), nil
	}, caller)
	// The desk's free memory is this PC's in a test, which may be short, and
	// is not read on every system: here the desk has room.
	worker.Admit = func() (string, error) { return "", nil }
	homes := twoHomes{board: board, desk: desk, deskCheckout: deskCheckout, boardExit: boardExit, boardSaid: boardSaid, boardStart: boardStart, worker: worker, link: &fleetlink.Board{Dir: linkDir(board)}}
	// The desk beats, for at most a minute, until the board hears its
	// start ended: it hears the task waits, takes and starts it, then says
	// how the start went.
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		if err := worker.Beat(context.Background()); err != nil {
			t.Fatal(err)
		}
		if placed, _, _ := homes.link.Placed("task"); placed.State == fleetlink.Started || placed.State == fleetlink.Failed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	homes.deskStart, homes.deskSaid = deskStart, deskSaid.String()
	return homes
}

// The owner's word for #3031: a goblin started from this board runs on the
// other machine. Two homes, each with its own GOBLINS_HOME and its own
// checkout of demo, pair over the tailnet. The board's goblins spawn starts
// nothing on this PC and sends the brief to the desk, whose own goblins
// spawn starts the goblin in the desk's checkout, and the board hears it
// started.
func TestAGoblinStartedFromThisBoardStartsOnTheOtherMachine(t *testing.T) {
	// Arrange and act
	homes := startOnDesk(t)
	board, desk := homes.board, homes.desk

	// Assert
	if homes.boardExit != 0 || homes.boardStart.ID != "" {
		t.Fatalf("the board's spawn exit %d, started %+v here, said %s; want nothing started on this PC", homes.boardExit, homes.boardStart, homes.boardSaid)
	}
	if start := homes.deskStart; start == nil || start.ID != "task" || start.Project != homes.deskCheckout || start.BriefPath != filepath.Join(desk.Data, "task", "brief.md") || start.Harness != "codex" {
		t.Fatalf("the desk started %+v, said %s; want task in its own checkout from its own copy of the brief on codex", start, homes.deskSaid)
	}
	placed, isPlaced, err := homes.link.Placed("task")
	if err != nil || !isPlaced || placed.State != fleetlink.Started || placed.Machine != "desk" {
		t.Errorf("the board says %+v (%v), want the task started on the desk", placed, err)
	}
	if _, err := os.Stat(state.TaskMetaPath(board.State, "task")); !os.IsNotExist(err) {
		t.Errorf("the board's PC holds a record of the task: %v", err)
	}
}

// A serve's own link takes no task placed on its machine while its own
// start check finds no room there: the desk's worker, served as goblins
// serve serves it, beats, finds its memory under the floor its settings
// keep, takes nothing, and the board lists the desk full with the task
// still waiting. Where free memory is not read, as on macOS, which says
// nothing of room, the desk takes the task, and its start says why it did
// not start.
func TestAServedMachineTakesNoTaskWhileItsOwnStartCheckFindsNoRoom(t *testing.T) {
	// Arrange
	asTheCEO(t)
	board, desk := isolatedHome(t), isolatedHome(t)
	writeTestFile(t, filepath.Join(desk.Root, "config", "fleet.json"), `{"memory_floor_gb":1048576}`)
	caller := pairDesk(t, board, desk)
	link := &fleetlink.Board{Dir: linkDir(board)}
	if err := link.Place(fleetlink.Placement{ID: "task", Machine: "desk", Project: "demo", Brief: "# Brief"}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var spawns [][]string
	_, worker := homeLink(desk, nil, func(_ context.Context, args []string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		spawns = append(spawns, args)
		return "goblins spawn: free memory is read only on Windows", errors.New("goblins spawn exited 1")
	}, caller)
	deskRemote := boardRemoteAccess(desk, "http://127.0.0.1:4310")
	deskRemote.Commands = linkTailscale{host: placeDeskHost, peer: placeBoardHost}
	deskHTTP := supervisor.NewHTTP(&supervisor.Service{}, "127.0.0.1:4310", nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	isMemoryRead := goruntime.GOOS == "windows" || goruntime.GOOS == "linux"

	// Act
	serveLink(ctx, deskHTTP.Service, worker, remoteaccess.NewGate(ctx, deskRemote, deskHTTP), func(string) {})
	var placed fleetlink.Placement
	var machines []fleetlink.MachineState
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var err error
		if placed, _, err = link.Placed("task"); err != nil {
			t.Fatal(err)
		}
		if machines, err = link.Machines(); err != nil {
			t.Fatal(err)
		}
		if isMemoryRead && len(machines) == 1 && machines[0].IsFull || !isMemoryRead && placed.State == fleetlink.Failed {
			break
		}
	}
	cancel()

	// Assert
	mu.Lock()
	defer mu.Unlock()
	if isMemoryRead {
		if len(machines) != 1 || !machines[0].IsFull || placed.State != fleetlink.Waiting || len(spawns) != 0 {
			t.Errorf("the board lists %+v and the task is %s, the desk ran %q; want the desk full, the task waiting and nothing run", machines, placed.State, spawns)
		}
		return
	}
	if placed.State != fleetlink.Failed || !strings.Contains(placed.Error, "free memory is read only on Windows") || len(spawns) != 1 || len(machines) != 1 || machines[0].IsFull {
		t.Errorf("the task is %s %q, the desk ran %q and is listed %+v; want it taken once and failed with what its start said, the desk never full", placed.State, placed.Error, spawns, machines)
	}
}

// What the goblin started from this board on the other machine reports
// shows on this board: the desk's own board reads the goblin's record and
// its done report, the desk's served link tells the board at its next beat,
// and the board shows the task with its pull request, as the desk says it
// stands.
func TestWhatTheGoblinOnTheOtherMachineReportsShowsOnThisBoard(t *testing.T) {
	// Arrange
	homes := startOnDesk(t)
	if err := state.WriteTaskMeta(homes.desk.State, state.TaskMeta{ID: "task", Project: homes.deskCheckout, Worktree: homes.deskCheckout, Harness: "codex", Mode: "no-mistakes", Kind: "ship", Backend: "herdr", SpawnGen: "g1", HerdrSession: "desk", HerdrWorkspaceID: "w1", HerdrTabID: "tab1", HerdrPaneID: "p1"}); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendStatus(homes.desk.State, "task", "done: PR https://github.com/example/demo/pull/7"); err != nil {
		t.Fatal(err)
	}
	deskStore, err := supervisor.Open(homes.desk)
	if err != nil {
		t.Fatal(err)
	}
	deskHTTP := supervisor.NewHTTP(&supervisor.Service{Store: deskStore, Instance: "desk"}, "127.0.0.1:4310", nil)
	deskRemote := boardRemoteAccess(homes.desk, "http://127.0.0.1:4310")
	deskRemote.Commands = linkTailscale{host: placeDeskHost, peer: placeBoardHost}
	boardStore, err := supervisor.Open(homes.board)
	if err != nil {
		t.Fatal(err)
	}
	boardSide := &supervisor.Service{Store: boardStore, Instance: "board", Options: supervisor.Options{Link: homes.link}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	// Act
	serveLink(ctx, deskHTTP.Service, homes.worker, remoteaccess.NewGate(ctx, deskRemote, deskHTTP), func(string) {})
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if said, err := homes.link.Reported("task"); err != nil || said != nil {
			break
		}
	}
	cancel()
	snapshot, err := boardSide.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	shown := 0
	for _, task := range snapshot.Tasks {
		if task.ID != "task" {
			continue
		}
		shown++
		if task.Machine != "desk" || task.PR != "https://github.com/example/demo/pull/7" || task.Report != "done" || task.LastReport != "done: PR https://github.com/example/demo/pull/7" || !strings.HasPrefix(task.Reason, "On desk") {
			t.Errorf("the board shows %+v, want the desk's goblin done with its pull request", task)
		}
	}
	if shown != 1 {
		t.Errorf("the board shows the task %d times, want once", shown)
	}
}

// His answer on this board to a card the goblin on the other machine raised
// reaches that machine's own board through its served link: the desk takes
// it at its next beat as his press there, and the board's reply goes.
func TestHisAnswerHereReachesTheOtherMachinesOwnBoard(t *testing.T) {
	// Arrange
	homes := startOnDesk(t)
	if err := state.WriteTaskMeta(homes.desk.State, state.TaskMeta{ID: "task", Project: homes.deskCheckout, Worktree: homes.deskCheckout, Harness: "codex", Mode: "no-mistakes", Kind: "ship", Backend: "herdr", SpawnGen: "g1", HerdrSession: "desk", HerdrWorkspaceID: "w1", HerdrTabID: "tab1", HerdrPaneID: "p1"}); err != nil {
		t.Fatal(err)
	}
	identity, now := strings.Repeat("d", 64), time.Now().UTC()
	plantJSON(t, filepath.Join(homes.desk.State, ".supervisor.json"), map[string]any{"reviews": []supervisor.Review{{ID: "review-task", Identity: identity, Task: "task", Title: "Approve the deploy", State: "open", CreatedAt: now, UpdatedAt: now}}})
	deskStore, err := supervisor.Open(homes.desk)
	if err != nil {
		t.Fatal(err)
	}
	deskHTTP := supervisor.NewHTTP(&supervisor.Service{Store: deskStore, Instance: "desk"}, "127.0.0.1:4310", nil)
	deskRemote := boardRemoteAccess(homes.desk, "http://127.0.0.1:4310")
	deskRemote.Commands = linkTailscale{host: placeDeskHost, peer: placeBoardHost}
	if err := homes.link.Reply("task", "answer-1", json.RawMessage(`{"id":"answer-1","kind":"review_answer","generation":"`+identity+`","review_id":"review-task","text":"Ship it"}`)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	// Act
	serveLink(ctx, deskHTTP.Service, homes.worker, remoteaccess.NewGate(ctx, deskRemote, deskHTTP), func(string) {})
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if replies, err := homes.link.Replies(); err != nil || len(replies) == 0 || replies[0].Error != "" {
			break
		}
	}
	cancel()
	replies, err := homes.link.Replies()

	// Assert
	if err != nil || len(replies) != 0 {
		t.Errorf("the board keeps the replies %+v (%v), want his taken by the desk", replies, err)
	}
	own := deskStore.Snapshot()
	if len(own.Reviews) != 1 || own.Reviews[0].State != "answered" || own.Reviews[0].AnswerID != "answer-1" || !slices.ContainsFunc(own.Actions, func(a supervisor.Action) bool { return a.ID == "answer-1" && a.Status == "queued" }) {
		t.Errorf("the desk's own board holds the reviews %+v and the actions %+v, want his answer queued for its goblin", own.Reviews, own.Actions)
	}
}

// pairDesk pairs the desk's home with the board's over the tailnet, as
// goblins link and goblins join do, and returns the desk's caller.
func pairDesk(t *testing.T, board, desk home.Home) *http.Client {
	t.Helper()
	link := &fleetlink.Board{Dir: linkDir(board), Self: func(context.Context) (remoteaccess.Self, error) {
		return remoteaccess.Self{Host: placeBoardHost, Peers: []string{placeDeskHost}}, nil
	}}
	server := httptest.NewTLSServer(link)
	t.Cleanup(server.Close)
	transport := server.Client().Transport.(*http.Transport).Clone()
	address := server.Listener.Addr().String()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	transport.TLSClientConfig.ServerName = "example.com"
	caller := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	printed, err := link.NewLink("https://" + placeBoardHost + ":4311")
	if err != nil {
		t.Fatal(err)
	}
	self := remoteaccess.Self{Host: placeDeskHost, Peers: []string{placeBoardHost}}
	if _, err := fleetlink.Join(context.Background(), linkDir(desk), printed, self, caller); err != nil {
		t.Fatal(err)
	}
	return caller
}

// A task of a project that runs on a machine out of reach waits for it:
// goblins spawn starts nothing on this PC, says so, and refuses to place
// it twice. Taken back with goblins link cancel and set to run on this PC,
// it starts here.
func TestATaskWaitsForItsMachineAndNeverStartsOnThisPCInstead(t *testing.T) {
	// Arrange
	asTheCEO(t)
	board := isolatedHome(t)
	actAs(t, board)
	checkout := filepath.Join(t.TempDir(), "demo")
	paired(t, board, "desk")
	brief, _ := readyBrief(t, board, checkout)
	runtime := testCommandRuntimeForHome(board)
	if exit := runWithRuntime([]string{"link", "runs-on", checkout, "desk"}, &bytes.Buffer{}, &bytes.Buffer{}, runtime); exit != 0 {
		t.Fatalf("runs-on exit %d", exit)
	}

	// Act
	placeExit, placeSaid, placeStart := spawnTaskSaying(t, board, checkout, brief)
	twiceExit, twiceSaid, twiceStart := spawnTaskSaying(t, board, checkout, brief)
	cancelExit := runWithRuntime([]string{"link", "cancel", "task"}, &bytes.Buffer{}, &bytes.Buffer{}, runtime)
	hereExit := runWithRuntime([]string{"link", "runs-on", checkout, "this-pc"}, &bytes.Buffer{}, &bytes.Buffer{}, runtime)
	localExit, localSaid, localStart := spawnTaskSaying(t, board, checkout, brief)

	// Assert
	if placeExit != 0 || placeStart.ID != "" || !strings.Contains(placeSaid, "never starts on this PC instead") {
		t.Errorf("spawn exit %d, started %+v, said %q; want the task sent to the desk and nothing started here", placeExit, placeStart, placeSaid)
	}
	if twiceExit != 1 || twiceStart.ID != "" || !strings.Contains(twiceSaid, "task waits for desk already") {
		t.Errorf("a second spawn exit %d, started %+v, said %q; want it refused", twiceExit, twiceStart, twiceSaid)
	}
	if cancelExit != 0 || hereExit != 0 || localExit != 0 || localStart.ID != "task" {
		t.Errorf("cancel exit %d, runs-on exit %d, spawn exit %d started %+v said %q; want it started on this PC", cancelExit, hereExit, localExit, localStart, localSaid)
	}
}

// goblins spawn --machine sends a task to the machine it names, whatever
// its project's setting, as the supervisor does once it chose where the
// task goes. A machine never paired is refused, and so is a delivery
// exception for a task that goes to another machine, which approves its
// own.
func TestSpawnSendsATaskToTheMachineItNames(t *testing.T) {
	for name, c := range map[string]struct {
		runsOn  string
		flags   []string
		exit    int
		said    string
		machine string
	}{
		"a paired machine, the project on this PC": {runsOn: "this-pc", flags: []string{"--machine", "desk"}, said: "task goes to desk", machine: "desk"},
		"a machine never paired":                   {runsOn: "this-pc", flags: []string{"--machine", "laptop"}, exit: 1, said: `no machine named "laptop" is paired`},
		"a delivery exception":                     {runsOn: "desk", flags: []string{"--delivery-exception", "the Overlord said so"}, exit: 1, said: "approves its own delivery exceptions"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			asTheCEO(t)
			board := isolatedHome(t)
			actAs(t, board)
			checkout := filepath.Join(t.TempDir(), "demo")
			paired(t, board, "desk")
			brief, _ := readyBrief(t, board, checkout)
			if exit := runWithRuntime([]string{"link", "runs-on", checkout, c.runsOn}, &bytes.Buffer{}, &bytes.Buffer{}, testCommandRuntimeForHome(board)); exit != 0 {
				t.Fatalf("runs-on exit %d", exit)
			}

			// Act
			exit, said, started := spawnTaskSaying(t, board, checkout, brief, c.flags...)

			// Assert
			placed, isPlaced, err := (&fleetlink.Board{Dir: linkDir(board)}).Placed("task")
			if exit != c.exit || started.ID != "" || !strings.Contains(said, c.said) {
				t.Errorf("spawn exit %d, started %+v, said %q; want exit %d, nothing started here, and %q said", exit, started, said, c.exit, c.said)
			}
			if err != nil || isPlaced != (c.machine != "") || placed.Machine != c.machine {
				t.Errorf("placed %t on %q, %v; want on %q", isPlaced, placed.Machine, err, c.machine)
			}
		})
	}
}

// A goblins spawn refused before it sends a task to the machine its
// project runs on leaves what was placed as it was: a task with a record
// on this PC runs here already, so it goes to no other machine, and one
// whose start failed there keeps its failure and what its start said when
// a delivery exception, which that machine approves itself, is refused.
func TestARefusedSpawnPlacesNothingAndKeepsWhatWasPlaced(t *testing.T) {
	const failedStart = `goblins spawn: project "demo" is not under the projects root`
	for name, c := range map[string]struct {
		before func(t *testing.T, board home.Home)
		flags  []string
		said   string
		want   fleetlink.Placement
	}{
		"a task with a record on this PC": {
			before: func(t *testing.T, board home.Home) {
				writeTestFile(t, state.TaskMetaPath(board.State, "task"), "{}")
			},
			said: "task runs on this PC already",
		},
		"a delivery exception for a task whose start failed there": {
			before: func(t *testing.T, board home.Home) {
				data, err := json.Marshal(fleetlink.Placement{ID: "task", Machine: "desk", Project: "demo", PlacedAt: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC), State: fleetlink.Failed, Error: failedStart})
				if err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, filepath.Join(linkDir(board), "placed", "task.json"), string(data))
			},
			flags: []string{"--delivery-exception", "the Overlord said so"},
			said:  "approves its own delivery exceptions",
			want:  fleetlink.Placement{Machine: "desk", State: fleetlink.Failed, Error: failedStart},
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			asTheCEO(t)
			board := isolatedHome(t)
			actAs(t, board)
			checkout := filepath.Join(t.TempDir(), "demo")
			paired(t, board, "desk")
			brief, _ := readyBrief(t, board, checkout)
			if exit := runWithRuntime([]string{"link", "runs-on", checkout, "desk"}, &bytes.Buffer{}, &bytes.Buffer{}, testCommandRuntimeForHome(board)); exit != 0 {
				t.Fatalf("runs-on exit %d", exit)
			}
			c.before(t, board)

			// Act
			exit, said, started := spawnTaskSaying(t, board, checkout, brief, c.flags...)

			// Assert
			placed, _, err := (&fleetlink.Board{Dir: linkDir(board)}).Placed("task")
			if exit != 1 || started.ID != "" || !strings.Contains(said, c.said) {
				t.Errorf("spawn exit %d, started %+v, said %q; want exit 1, nothing started, and %q said", exit, started, said, c.said)
			}
			if err != nil || placed.Machine != c.want.Machine || placed.State != c.want.State || placed.Error != c.want.Error {
				t.Errorf("placed %+v, %v; want %+v", placed, err, c.want)
			}
		})
	}
}

// paired records name as a machine paired with the board home, as goblins
// join leaves it.
func paired(t *testing.T, board home.Home, name string) {
	t.Helper()
	dir := filepath.Join(linkDir(board), "machines")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(fleetlink.Machine{Name: name, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// spawnTaskSaying runs goblins spawn for task as spawnTask does, and
// returns everything it printed.
func spawnTaskSaying(t *testing.T, h home.Home, checkout, brief string, flags ...string) (int, string, *spawn.Request) {
	t.Helper()
	runtime := testCommandRuntimeForHome(h)
	request := captureSpawn(&runtime, "spawned task")
	var said bytes.Buffer
	exit := runSpawn(append([]string{"task", "--project", checkout, "--brief", brief, "--harness", "codex"}, flags...), &said, &said, runtime)
	return exit, said.String(), request
}

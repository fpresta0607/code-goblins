package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/disk"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const gigabyte = 1 << 30

// spawnRecorder stands in for goblins spawn: it records each call, does what
// during does, as goblins writes a task's record before it ends, and answers with
// the outcome the test gives it, after release when release is set.
type spawnRecorder struct {
	mu      sync.Mutex
	calls   [][]string
	output  string
	err     error
	during  func(args []string)
	release chan struct{}
}

func (r *spawnRecorder) spawn(_ context.Context, args []string) (string, error) {
	r.mu.Lock()
	r.calls = append(r.calls, args)
	r.mu.Unlock()
	if r.during != nil {
		r.during(args)
	}
	if r.release != nil {
		<-r.release
	}
	return r.output, r.err
}

func (r *spawnRecorder) recorded() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]string(nil), r.calls...)
}

// startBoard is a board that can start goblins on a machine with available
// physical memory and ample commit.
func startBoard(t *testing.T, available uint64, spawner *spawnRecorder) (*HTTP, home.Home) {
	t.Helper()
	return startBoardWith(t, Memory{Available: available, Total: 32 * gigabyte, CommitAvailable: 40 * gigabyte, CommitLimit: 48 * gigabyte}, spawner)
}

func startBoardWith(t *testing.T, memory Memory, spawner *spawnRecorder) (*HTTP, home.Home) {
	t.Helper()
	handler, h := orderBoard(t)
	handler.Service.Options.Dispatch = &Dispatch{
		Memory:        func() (Memory, error) { return memory, nil },
		Disk:          func() (Disk, error) { return diskWithFree(200 * gigabyte), nil },
		CommitHolders: func() ([]CommitHolder, error) { return nil, nil },
		Spawn:         spawner.spawn,
	}
	return handler, h
}

// diskWithFree is the home's drive with free bytes left, beside the default
// 15 GB floor and 10 GB wake mark.
func diskWithFree(free uint64) Disk {
	return Disk{Reading: disk.Reading{Drive: "C:", Free: free, Total: 500 * gigabyte}, Floor: 15 * gigabyte, Wake: 10 * gigabyte}
}

// Start under the disk floor dispatches nothing, and its refusal names what is
// free and the floor; at the floor exactly it starts.
func TestStartUnderTheDiskFloorWaitsItsTurnAndStartsAtTheFloor(t *testing.T) {
	tests := []struct {
		name      string
		free      uint64
		isWaiting bool
	}{
		{name: "under the floor", free: 14*gigabyte + 900*1024*1024, isWaiting: true},
		{name: "at the floor", free: 15 * gigabyte},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 16*gigabyte, spawner)
			handler.Service.Options.Dispatch.Disk = func() (Disk, error) { return diskWithFree(test.free), nil }
			queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)

			// Act
			response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)
			card := cardOf(t, handler, "next-task")
			if !test.isWaiting {
				waitStarted(t, handler, "next-task")
			}

			// Assert
			if response.Code != 202 {
				t.Fatalf("start=%d %s, want it accepted", response.Code, response.Body)
			}
			if calls := spawner.recorded(); test.isWaiting != (len(calls) == 0) || test.isWaiting && (!card.Asked || !card.Starting) {
				t.Fatalf("goblins ran %v and the card shows %+v, want it waiting its turn %v", calls, card, test.isWaiting)
			}
		})
	}
}

func postStart(handler *HTTP, body, host, origin, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("POST", "http://"+host+"/api/tasks/start", strings.NewReader(body))
	request.Host = host
	request.Header.Set("Content-Type", "application/json")
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	if token != "" {
		request.Header.Set("X-CEO-Token", token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func queueBriefedTask(t *testing.T, h home.Home, row, brief string) {
	t.Helper()
	writeFile(t, filepath.Join(h.Data, "backlog.md"), "## Queued\n"+row+"\n")
	writeFile(t, filepath.Join(h.Data, "next-task", "brief.md"), brief)
}

const plainBrief = "# Brief next-task\n\n## Project\n\nC:\\dev\\code-goblins\n\n## Task\n\nShip it.\n## Acceptance criteria\nThe requested behavior works.\n## Constraints\nChange only the requested behavior.\n## Authentication\ncredentials: none\nmcp: none\n## Delivery\nmode: no-mistakes\nready: true\n"

func TestSnapshotDoesNotWaitForAStartReadingMachineMemory(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 8*gigabyte, &spawnRecorder{})
	queueBriefedTask(t, h, "- **next-task** - Next task (repo: code-goblins)", plainBrief)
	reading, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	handler.Service.Options.Dispatch.Memory = func() (Memory, error) {
		if calls.Add(1) == 1 {
			close(reading)
			<-release
			return Memory{}, errors.New("memory reading failed")
		}
		return Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, nil
	}
	startFinished := make(chan error, 1)
	go func() { startFinished <- handler.Service.startTask("next-task") }()
	<-reading
	end := sync.OnceFunc(func() { close(release) })
	defer end()

	// Act
	finished := make(chan error, 1)
	go func() { _, err := handler.Service.Snapshot(); finished <- err }()

	// Assert
	select {
	case err := <-finished:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Minute):
		t.Error("snapshot waited for a Start's machine read while holding s.starts")
		end()
		if err := <-finished; err != nil {
			t.Error(err)
		}
	}
	end()
	if err := <-startFinished; err != nil {
		t.Errorf("the Start was refused: %v", err)
	}
	if card := cardOf(t, handler, "next-task"); card.Starting || card.Asked || !strings.Contains(card.StartError, "memory reading failed") {
		t.Errorf("card = %+v, want the failed memory reading on it and nothing starting", card)
	}
	if len(handler.Service.changing) != 0 || handler.Service.starting != "" || len(handler.Service.asked) != 0 {
		t.Error("a failed Start kept its reservation")
	}
}

func TestSharedSnapshotStopsShowingAStartRefusedAfterItsMemoryRead(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 8*gigabyte, &spawnRecorder{})
	queueBriefedTask(t, h, "- **next-task** - Next task (repo: code-goblins)", plainBrief)
	service := handler.Service
	reading, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	service.Options.Dispatch.Memory = func() (Memory, error) {
		if calls.Add(1) == 1 {
			close(reading)
			<-release
			return Memory{}, errors.New("memory reading failed")
		}
		return Memory{Available: 8 * gigabyte, CommitAvailable: 8 * gigabyte}, nil
	}
	startFinished := make(chan error, 1)
	go func() { startFinished <- service.startTask("next-task") }()
	<-reading
	during, err := service.SnapshotSince(service.Revision())
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if index := slices.IndexFunc(during.Tasks, func(task Task) bool { return task.ID == "next-task" }); index < 0 || !during.Tasks[index].Starting {
		t.Fatalf("the snapshot built while Start read memory does not show it starting: %+v", during.Tasks)
	}
	if err := <-startFinished; err != nil {
		t.Fatalf("the Start was refused: %v", err)
	}

	// Act
	after, err := service.SnapshotSince(service.Revision())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if index := slices.IndexFunc(after.Tasks, func(task Task) bool { return task.ID == "next-task" }); index < 0 || after.Tasks[index].Starting {
		t.Fatalf("the shared snapshot still shows a refused Start starting: %+v", after.Tasks)
	}
}

// waitStarted waits until the board no longer shows the start in progress. A
// snapshot read while the start writes the wake queue can meet a Windows
// sharing violation, and the board simply reads again, so this does too.
func waitStarted(t *testing.T, handler *HTTP, id string) Task {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		snapshot, err := handler.Service.Snapshot()
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		for _, task := range snapshot.Tasks {
			if task.ID == id && !task.Starting {
				return task
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s still shows Starting", id)
	return Task{}
}

// startRefusal is a refused Start's answer: its reason, and whether its cause
// passes by itself.
type startRefusal struct {
	Error   string `json:"error"`
	Passing bool   `json:"passing"`
}

func decodeRefusal(t *testing.T, response *httptest.ResponseRecorder) startRefusal {
	t.Helper()
	var refusal startRefusal
	if err := json.Unmarshal(response.Body.Bytes(), &refusal); err != nil {
		t.Fatalf("answer %s: %v", response.Body, err)
	}
	return refusal
}

func TestStartRefusesARequestWithoutTheBoardsHostOriginAndToken(t *testing.T) {
	tests := []struct{ name, host, origin, token string }{
		{name: "no token", host: "board.local", origin: "http://board.local"},
		{name: "a stale token", host: "board.local", origin: "http://board.local", token: "stale"},
		{name: "no origin", host: "board.local", token: orderToken},
		{name: "another origin", host: "board.local", origin: "https://evil.invalid", token: orderToken},
		{name: "another host", host: "evil.invalid", origin: "http://evil.invalid", token: orderToken},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 16*gigabyte, spawner)
			queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)

			// Act
			response := postStart(handler, `{"task":"next-task"}`, test.host, test.origin, test.token)

			// Assert
			if response.Code != 403 {
				t.Fatalf("start = %d %s, want 403", response.Code, response.Body)
			}
			if calls := spawner.recorded(); len(calls) != 0 {
				t.Fatalf("a refused request ran goblins spawn %v", calls)
			}
		})
	}
}

func TestStartRefusesWithAClearReason(t *testing.T) {
	tests := []struct {
		name      string
		available uint64
		row       string
		brief     string
		live      bool
		body      string
		want      string
		passing   bool
	}{
		{name: "no brief or project", available: 16 * gigabyte, row: "- **next-task** - Ship it", body: `{"task":"next-task"}`, want: "names no project"},
		{name: "a task that already runs", available: 16 * gigabyte, row: "- **next-task** - Ship it", brief: plainBrief, live: true, body: `{"task":"next-task"}`, want: "already runs"},
		{name: "a task nothing queued", available: 16 * gigabyte, row: "- **other** - Other", body: `{"task":"next-task"}`, want: "is not queued"},
		{name: "a brief that names no project", available: 16 * gigabyte, row: "- **next-task** - Ship it", brief: strings.ReplaceAll(plainBrief, "C:\\dev\\code-goblins", ""), body: `{"task":"next-task"}`, want: "names no project"},
		{name: "a harness goblins spawn does not run", available: 16 * gigabyte, row: "- **next-task** - Ship it (harness: shell)", brief: plainBrief, body: `{"task":"next-task"}`, want: "harness shell"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, test.available, spawner)
			writeFile(t, filepath.Join(h.Data, "backlog.md"), "## Queued\n"+test.row+"\n")
			if test.brief != "" {
				writeFile(t, filepath.Join(h.Data, "next-task", "brief.md"), test.brief)
			}
			if test.live {
				if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "next-task", Project: h.Root, Worktree: h.Root, Harness: "claude", Mode: "no-mistakes", Kind: "ship", Backend: "native", SpawnGen: "s1"}); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			response := postStart(handler, test.body, "board.local", "http://board.local", orderToken)

			// Assert
			refusal := decodeRefusal(t, response)
			if response.Code != 409 || !strings.Contains(refusal.Error, test.want) || refusal.Passing != test.passing {
				t.Fatalf("start = %d %s, want 409 saying %q with passing %v", response.Code, response.Body, test.want, test.passing)
			}
			if calls := spawner.recorded(); len(calls) != 0 {
				t.Fatalf("a refused start ran goblins spawn %v", calls)
			}
		})
	}
}

func TestAStartWaitsItsTurnForFiveGigabytesOfBothMemoryAndCommit(t *testing.T) {
	tests := []struct {
		name              string
		available, commit uint64
	}{
		{name: "memory short", available: 3*gigabyte + gigabyte/2, commit: 40 * gigabyte},
		{name: "commit short", available: 16 * gigabyte, commit: 2*gigabyte + gigabyte/2},
		{name: "commit just under the 5 GB start mark reads under it", available: 16 * gigabyte, commit: 5*gigabyte - gigabyte/40},
		{name: "both short", available: 3*gigabyte + gigabyte/2, commit: 2*gigabyte + gigabyte/2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoardWith(t, Memory{Available: test.available, Total: 32 * gigabyte, CommitAvailable: test.commit, CommitLimit: 48 * gigabyte}, spawner)
			queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)

			// Act
			response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)

			// Assert
			if card := cardOf(t, handler, "next-task"); response.Code != 202 || !card.Asked || !card.Starting {
				t.Fatalf("start = %d %s, card = %+v, want it accepted and waiting its turn", response.Code, response.Body, card)
			}
			if calls := spawner.recorded(); len(calls) != 0 {
				t.Fatalf("a start waiting for memory ran goblins spawn %v", calls)
			}
		})
	}
}

func TestStartRunsWithExactlyFiveGigabytesOfBothMemoryAndCommit(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{output: "spawned next-task harness=claude kind=ship"}
	handler, h := startBoardWith(t, Memory{Available: 5 * gigabyte, Total: 32 * gigabyte, CommitAvailable: 5 * gigabyte, CommitLimit: 48 * gigabyte}, spawner)
	queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)

	// Act
	response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)

	// Assert
	if response.Code != 202 {
		t.Fatalf("start = %d %s, want 202", response.Code, response.Body)
	}
	waitStarted(t, handler, "next-task")
	if calls := spawner.recorded(); len(calls) != 1 {
		t.Fatalf("goblins spawn ran %d times, want once", len(calls))
	}
}

func TestStartRefusesOnABoardThatCannotStartGoblins(t *testing.T) {
	// Arrange
	handler, h := orderBoard(t)
	queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)

	// Act
	response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)

	// Assert
	if response.Code != 409 || !strings.Contains(response.Body.String(), "cannot start goblins") {
		t.Fatalf("start = %d %s, want 409", response.Code, response.Body)
	}
}

func TestStartDispatchesThroughCeoSpawnAndTellsTheCEO(t *testing.T) {
	tests := []struct {
		name  string
		row   string
		brief string
		want  []string
		// approved is the narrower mode the primary CEO's exception approves.
		approved string
	}{
		{
			name:  "automatic routing",
			row:   "- **next-task** - Ship it (repo: code-goblins)",
			brief: plainBrief,
			want:  []string{"spawn", "next-task", "--project", `C:\dev\code-goblins`, "--mode", "no-mistakes"},
		},
		{
			name:     "what the row and the brief name, the row first",
			row:      "- **next-task** - Ship it (repo: code-goblins, harness: codex, model: gpt-6-astra)",
			brief:    strings.ReplaceAll(plainBrief, "mode: no-mistakes", "mode: direct-PR") + "kind: ship\neffort: high\nmodel: ignored-behind-the-row\n",
			want:     []string{"spawn", "next-task", "--project", `C:\dev\code-goblins`, "--harness", "codex", "--model", "gpt-6-astra", "--effort", "high", "--mode", "direct-PR"},
			approved: "direct-PR",
		},
		{
			name:  "the row's repo when the brief names no project",
			row:   "- **next-task** - Ship it (repo: PrecisionDocs-AI)",
			brief: strings.ReplaceAll(plainBrief, "C:\\dev\\code-goblins", ""),
			want:  []string{"spawn", "next-task", "--project", "PrecisionDocs-AI", "--mode", "no-mistakes"},
		},
		{
			name:  "explicit harness only",
			row:   "- **next-task** - Ship it (harness: claude)",
			brief: plainBrief,
			want:  []string{"spawn", "next-task", "--project", `C:\dev\code-goblins`, "--harness", "claude", "--mode", "no-mistakes"},
		},
		{
			name:  "explicit provider model only",
			row:   "- **next-task** - Ship it",
			brief: plainBrief + "model: provider/model-id\n",
			want:  []string{"spawn", "next-task", "--project", `C:\dev\code-goblins`, "--model", "provider/model-id", "--mode", "no-mistakes"},
		},
		{
			name:  "explicit effort only",
			row:   "- **next-task** - Ship it (effort: medium)",
			brief: plainBrief,
			want:  []string{"spawn", "next-task", "--project", `C:\dev\code-goblins`, "--effort", "medium", "--mode", "no-mistakes"},
		},
		{
			name:     "the row's engine over the brief's, and the brief's Delivery mode over the row's",
			row:      "- **next-task** - Ship it (harness: codex, model: gpt-6.1-sol, effort: medium, mode: local-only)",
			brief:    strings.ReplaceAll(plainBrief, "mode: no-mistakes", "mode: direct-PR") + "harness: claude\nmodel: opus\neffort: high\n",
			want:     []string{"spawn", "next-task", "--project", `C:\dev\code-goblins`, "--harness", "codex", "--model", "gpt-6.1-sol", "--effort", "medium", "--mode", "direct-PR"},
			approved: "direct-PR",
		},
		{
			name:  "launch choices in the task text name nothing",
			row:   "- **next-task** - Ship it",
			brief: strings.Replace(plainBrief, "Ship it.\n", "Ship it.\nmode: direct-PR\nharness: codex\nmodel: quoted-model\neffort: low\n", 1),
			want:  []string{"spawn", "next-task", "--project", `C:\dev\code-goblins`, "--mode", "no-mistakes"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{output: "spawned next-task harness=claude kind=ship"}
			handler, h := startBoard(t, 5*gigabyte, spawner)
			queueBriefedTask(t, h, test.row, test.brief)
			if test.approved != "" {
				approveDelivery(t, h, "next-task", `C:\dev\code-goblins`, test.approved)
			}
			if err := fleet.WriteAttention(h, []string{"task-1"}); err != nil {
				t.Fatal(err)
			}

			// Act
			response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)
			waitStarted(t, handler, "next-task")

			// Assert
			if response.Code != 202 {
				t.Fatalf("start = %d %s, want 202", response.Code, response.Body)
			}
			calls := spawner.recorded()
			if len(calls) != 1 {
				t.Fatalf("goblins spawn ran %d times, want once", len(calls))
			}
			brief := filepath.Join(h.Data, "next-task", "brief.md")
			want := append(append([]string{}, test.want[:4]...), append([]string{"--brief", brief}, test.want[4:]...)...)
			want = append(want, "--brief-revision", fmt.Sprintf("brief:%x", sha256.Sum256([]byte(test.brief))))
			if !reflect.DeepEqual(calls[0], want) {
				t.Fatalf("goblins %v, want ceo %v", calls[0], want)
			}
			if order, _ := fleet.ReadAttention(h); !reflect.DeepEqual(order, []string{"next-task", "task-1"}) {
				t.Fatalf("attention order = %v, want the started task on top", order)
			}
			records, err := wake.Pending(h.State)
			if err != nil {
				t.Fatal(err)
			}
			if len(records) != 1 || records[0].Kind != "notify" || records[0].Key != "next-task" || !strings.HasPrefix(records[0].Detail, "started: the Overlord started this from the board") {
				t.Fatalf("wake records = %+v, want one notify telling the CEO", records)
			}
		})
	}
}

func TestQueuedSnapshotShowsOnlyExplicitEngineSettings(t *testing.T) {
	for _, test := range []struct {
		name, row, brief, harness, model, effort string
	}{
		{name: "automatic", row: "- **next-task** - Ship it", brief: plainBrief},
		{name: "partial", row: "- **next-task** - Ship it (effort: high)", brief: plainBrief, effort: "high"},
		{name: "row over brief", row: "- **next-task** - Ship it (harness: codex, model: gpt-6.1-sol)", brief: plainBrief + "\nharness: claude\nmodel: opus\neffort: high\n", harness: "codex", model: "gpt-6.1-sol", effort: "high"},
		{name: "task text names nothing", row: "- **next-task** - Ship it", brief: strings.Replace(plainBrief, "Ship it.\n", "Ship it.\nharness: codex\nmodel: quoted-model\neffort: low\n", 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			handler, h := startBoard(t, 8*gigabyte, &spawnRecorder{})
			queueBriefedTask(t, h, test.row, test.brief)
			// Act
			card := cardOf(t, handler, "next-task")
			// Assert
			if card.Harness != test.harness || card.Model != test.model || card.Effort != test.effort {
				t.Fatalf("queued engine=%s/%s/%s, want %s/%s/%s", card.Harness, card.Model, card.Effort, test.harness, test.model, test.effort)
			}
		})
	}
}

func TestAutomaticStartLeavesUnspecifiedEngineSettingsForRouting(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	queueBriefedTask(t, h, "- **next-task** - Ship it (effort: medium)", plainBrief)
	// Act
	err := handler.Service.checkFleet(t.Context(), time.Now().UTC())
	// Assert
	if err != nil {
		t.Fatal(err)
	}
	calls := awaitDispatch(t, handler.Service, spawner, 1)
	want := []string{"spawn", "next-task", "--project", `C:\dev\code-goblins`, "--brief", filepath.Join(h.Data, "next-task", "brief.md"), "--effort", "medium", "--mode", "no-mistakes"}
	want = append(want, "--brief-revision", fmt.Sprintf("brief:%x", sha256.Sum256([]byte(plainBrief))))
	if !slices.Equal(calls[0], want) {
		t.Fatalf("automatic start=%q, want %q", calls[0], want)
	}
}

func TestStartShowsAFailedSpawnOnTheCardAndTellsTheCEO(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{output: "preparing\nceo spawn: project auth preflight refused: GITHUB_TOKEN is red\n", err: errors.New("exit status 1")}
	handler, h := startBoard(t, 5*gigabyte, spawner)
	queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)

	// Act
	response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)
	task := waitStarted(t, handler, "next-task")

	// Assert
	if response.Code != 202 {
		t.Fatalf("start = %d %s, want 202", response.Code, response.Body)
	}
	if !strings.Contains(task.StartError, "GITHUB_TOKEN is red") || task.Phase != "queued" {
		t.Fatalf("card = %+v, want it still queued with the spawn's reason", task)
	}
	records, _ := wake.Pending(h.State)
	if len(records) != 1 || !strings.HasPrefix(records[0].Detail, "start failed: ") || !strings.Contains(records[0].Detail, "GITHUB_TOKEN is red") {
		t.Fatalf("wake records = %+v, want the CEO told the start failed and why", records)
	}
	if _, blocking := wake.BlockingNotify(records[0]); blocking {
		t.Fatal("a failed start reads as a goblin's blocking question")
	}
}

func TestStartRetryAnswersARevisionFromWhichTheOldFailureIsGone(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{output: "goblins spawn: project auth preflight refused: GITHUB_TOKEN is red\n", err: errors.New("exit status 1")}
	handler, h := startBoard(t, 5*gigabyte, spawner)
	queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)
	postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)
	failed := waitStarted(t, handler, "next-task")
	stale, err := handler.Service.Snapshot()
	if err != nil || failed.StartError == "" {
		t.Fatalf("first start = %+v, %v; want it failed", failed, err)
	}
	spawner.release = make(chan struct{})
	t.Cleanup(func() {
		close(spawner.release)
		waitStarted(t, handler, "next-task")
	})

	// Act
	response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken)
	snapshot, err := handler.Service.Snapshot()

	// Assert
	var accepted struct {
		Revision uint64 `json:"revision"`
	}
	if response.Code != 202 || json.Unmarshal(response.Body.Bytes(), &accepted) != nil {
		t.Fatalf("retry = %d %s, want 202 with its revision", response.Code, response.Body)
	}
	if accepted.Revision <= stale.Revision {
		t.Fatalf("retry revision = %d, want it newer than %d, whose snapshot still shows the old failure", accepted.Revision, stale.Revision)
	}
	if err != nil || snapshot.Revision < accepted.Revision {
		t.Fatalf("snapshot revision = %d, %v; want at least %d", snapshot.Revision, err, accepted.Revision)
	}
	for _, task := range snapshot.Tasks {
		if task.ID == "next-task" && (task.StartError != "" || !task.Starting) {
			t.Fatalf("card = %+v, want it starting without the old failure", task)
		}
	}
}

func TestSnapshotShowsATaskStartingUntilItsSpawnEndsEvenOnceItRuns(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{release: make(chan struct{})}
	handler, h := startBoard(t, 16*gigabyte, spawner)
	queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)
	t.Cleanup(func() {
		close(spawner.release)
		waitStarted(t, handler, "next-task")
	})
	if response := postStart(handler, `{"task":"next-task"}`, "board.local", "http://board.local", orderToken); response.Code != 202 {
		t.Fatalf("start = %d %s, want 202", response.Code, response.Body)
	}
	if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "next-task", Project: h.Root, Worktree: h.Root, Harness: "claude", Mode: "no-mistakes", Kind: "ship", Backend: "native", SpawnGen: "s1"}); err != nil {
		t.Fatal(err)
	}

	// Act
	snapshot, err := handler.Service.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range snapshot.Tasks {
		if task.ID == "next-task" {
			if task.Phase == "queued" || !task.Starting {
				t.Fatalf("card = %+v, want it live and still starting while goblins spawn runs", task)
			}
			return
		}
	}
	t.Fatal("the snapshot does not list next-task")
}

// The Overlord, 2026-10-08: Zane's card read "Not started" with Start while
// the supervisor had already started him. A start the supervisor commits,
// its scheduler's included, reaches the board at once, as Starting and not
// as a click waiting its turn, so the board takes it out of Tasks, before
// goblins spawn writes anything and whatever the scheduler's line says.
func TestAStartTheSupervisorCommitsReachesTheBoardAtOnceAsStarting(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{release: make(chan struct{})}
	handler, h := startBoard(t, 16*gigabyte, spawner)
	queueBriefedTask(t, h, "- **next-task** - Ship it", plainBrief)
	t.Cleanup(func() {
		close(spawner.release)
		waitStarted(t, handler, "next-task")
	})
	before := handler.Service.Revision()

	// Act
	if err := handler.Service.startQueued("next-task", false, ""); err != nil {
		t.Fatal(err)
	}
	published := handler.Service.Revision()
	awaitCalls(t, spawner, 1)

	// Assert
	if published == before {
		t.Fatal("the supervisor started next-task and told the board nothing")
	}
	snapshot, err := handler.Service.SnapshotSince(published)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(snapshot.Tasks, func(task Task) bool { return task.ID == "next-task" })
	if index < 0 || snapshot.Tasks[index].Phase != "queued" || !snapshot.Tasks[index].Starting || snapshot.Tasks[index].Asked {
		t.Fatalf("the published snapshot lists %+v, want next-task queued, starting and not waiting its turn", snapshot.Tasks)
	}
}

func TestSnapshotShowsMemoryCommitAndKernelPoolsAgainstTheFloorAndTheNextStart(t *testing.T) {
	// Arrange
	reading := Memory{Available: 4*gigabyte + gigabyte/10, Total: 32 * gigabyte, CommitAvailable: 20 * gigabyte, CommitLimit: 48 * gigabyte, PagedPool: 15*gigabyte + 6*gigabyte/10, NonpagedPool: 3*gigabyte + gigabyte/5}
	handler, _ := startBoardWith(t, reading, &spawnRecorder{})

	// Act
	snapshot, err := handler.Service.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	want := reading
	want.Floor, want.Next, want.PoolLine = 4*gigabyte, 5*gigabyte, 15*gigabyte/2
	if !reflect.DeepEqual(snapshot.Memory, &want) {
		t.Fatalf("memory = %+v, want %+v", snapshot.Memory, want)
	}
}

// The board's next-start mark is where the costliest start is admitted: a
// home that keeps 6 GB, with codex measured at 2.5 GB and claude at 1.5 GB,
// marks the next start at 8.5 GB.
func TestSnapshotMarksTheNextStartAtTheHomesFloorPlusTheCostliestStart(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 12*gigabyte, &spawnRecorder{})
	writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"memory_floor_gb":6}`)
	for harness, cost := range map[string]float64{"codex": 2.5, "claude": 1.5} {
		if err := writeStartCost(h.State, harness, StartCost{Bytes: gb(cost), Task: "earlier"}); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	snapshot, err := handler.Service.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Memory == nil || snapshot.Memory.Floor != 6*gigabyte || snapshot.Memory.Next != gb(8.5) {
		t.Fatalf("memory = %+v, want the floor at 6 GB and the next start at 8.5 GB", snapshot.Memory)
	}
}

// While the room cannot be read nothing starts, so the board shows no memory
// meter rather than marks of zero that read as enough memory.
func TestSnapshotShowsNoMemoryWhileTheRoomCannotBeRead(t *testing.T) {
	for _, test := range []struct{ name, file, content string }{
		{name: "an unreadable floor", file: filepath.Join("config", "fleet.json"), content: `{"memory_floor_gb":0}`},
		{name: "an unreadable services record", file: filepath.Join("state", "services.json"), content: "{"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			handler, h := startBoard(t, 12*gigabyte, &spawnRecorder{})
			writeFile(t, filepath.Join(h.Root, test.file), test.content)

			// Act
			snapshot, err := handler.Service.Snapshot()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Memory != nil {
				t.Fatalf("memory = %+v, want none shown", snapshot.Memory)
			}
		})
	}
}

// Over the next-start mark the board's memory says why nothing starts by
// itself while a new goblin's session would leave the machine's heavy line
// short of the floor it keeps for its next test run, so the meter does not
// say there is room for the next task (#1926). Behind a run waiting for 6 GB
// on a line of two slots that floor is 8 GB; a line that cannot be read holds
// nothing, as it holds no start.
func TestSnapshotSaysWhyNothingStartsWhileTheHeavyLineKeepsTheMemory(t *testing.T) {
	for _, test := range []struct {
		name      string
		available uint64
		isUnread  bool
		want      string
	}{
		{name: "6 GB free behind a run held for memory", available: 6 * gigabyte, want: "6.0 GB of memory and commit is free; the next test run needs 8.0 GB and a new goblin 1 GB"},
		{name: "the floor and a session free", available: 9 * gigabyte},
		{name: "a line that cannot be read", available: 6 * gigabyte, isUnread: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			handler, _ := startBoard(t, test.available, &spawnRecorder{})
			handler.Service.Options.Dispatch.HeavyLine = MachineHeavyLine
			heavyLine(t, 2, 6*gigabyte)
			if test.isUnread {
				handler.Service.Options.Dispatch.HeavyLine = func(Memory) (LineRoom, error) { return LineRoom{}, errors.New("the line cannot be read") }
			}

			// Act
			snapshot, err := handler.Service.Snapshot()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.Memory == nil || snapshot.Memory.SlotHold != test.want {
				t.Fatalf("memory = %+v, want the slot hold %q", snapshot.Memory, test.want)
			}
		})
	}
}

func TestSnapshotNamesTheTopCommitHoldersOnlyWhileCommitIsTheTighter(t *testing.T) {
	holders := []CommitHolder{{Name: "ChatGPT", Commit: 11 * gigabyte}, {Name: "goblins", Commit: 6 * gigabyte}}
	tests := []struct {
		name              string
		available, commit uint64
		want              []CommitHolder
	}{
		{name: "commit is the tighter", available: 4 * gigabyte, commit: 2 * gigabyte, want: holders},
		{name: "memory is the tighter", available: 3 * gigabyte, commit: 20 * gigabyte},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			handler, _ := startBoardWith(t, Memory{Available: test.available, Total: 32 * gigabyte, CommitAvailable: test.commit, CommitLimit: 48 * gigabyte}, &spawnRecorder{})
			reads := 0
			handler.Service.Options.Dispatch.CommitHolders = func() ([]CommitHolder, error) { reads++; return holders, nil }

			// Act
			snapshot, err := handler.Service.Snapshot()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(snapshot.Memory.Holders, test.want) {
				t.Fatalf("holders = %+v, want %+v", snapshot.Memory.Holders, test.want)
			}
			if test.want == nil && reads != 0 {
				t.Fatalf("read commit holders %d times while memory was the tighter", reads)
			}
		})
	}
}

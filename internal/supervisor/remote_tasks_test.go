package supervisor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// A machine that works for another board tells it how each task it started
// for it stands, as the machine's own board reads it, with its words
// redacted and nothing that names its files, terminals or sessions. Once
// cleanup retired the task, it sends the task's row in Completed and says it
// finished, the first time it is asked.
func TestAMachineReportsItsOwnRowOfEachTaskItStarted(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	service := &Service{Store: store, Instance: "instance"}
	if err := state.AppendStatus(h.State, "task-1", "working: called the forge with token=not-a-real-one"); err != nil {
		t.Fatal(err)
	}

	placed := time.Now().UTC().Add(-time.Minute)

	// Act
	live, liveErr := service.RemoteReports(map[string]time.Time{"task-1": placed})
	if err := os.Remove(state.TaskMetaPath(h.State, "task-1")); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendStatus(h.State, "task-1", "done: PR https://github.com/example/demo/pull/7"); err != nil {
		t.Fatal(err)
	}
	if err := service.refreshHistory(context.Background(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	finished, finishedErr := service.RemoteReports(map[string]time.Time{"task-1": placed})

	// Assert
	if liveErr != nil || finishedErr != nil {
		t.Fatal(liveErr, finishedErr)
	}
	said := string(live["task-1"].Task)
	if len(live) != 1 || live["task-1"].IsFinished || !strings.Contains(said, "[redacted]") || strings.Contains(said, "not-a-real-one") {
		t.Errorf("the live report is %+v, %s; want the task alone, not finished, its token redacted", live, said)
	}
	worktree, err := json.Marshal(filepath.Join(h.Root, "work"))
	if err != nil {
		t.Fatal(err)
	}
	for _, local := range []string{`"p1"`, `"w1"`, `"tab1"`, `"g1"`, string(worktree)} {
		if strings.Contains(said, local) {
			t.Errorf("the report names %s, which is this machine's own: %s", local, said)
		}
	}
	var row remoteTask
	if err := json.Unmarshal(finished["task-1"].Task, &row); err != nil || !finished["task-1"].IsFinished || row.PR != "https://github.com/example/demo/pull/7" || row.Phase != "done" {
		t.Errorf("the finished report is %+v, %+v (%v); want it finished with its pull request", finished["task-1"], row, err)
	}
}

// A machine that finds a task's record gone with no row of this placement
// in Completed says nothing of it until its own Completed was rebuilt
// since, which would have brought the row: then it says the task finished,
// with no row, even when an earlier run of the same name left one. A later
// placement of the same name waits for a rebuild of its own.
func TestAMachineSaysATaskGoneWithNoRowFinishedOnlyOnceItsCompletedWasRebuilt(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	service := &Service{Store: store, Instance: "instance"}
	if err := state.AppendStatus(h.State, "earlier-run", "done: PR https://github.com/example/demo/pull/3"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	started := map[string]time.Time{"gone": now.Add(-time.Minute), "earlier-run": now.Add(time.Hour)}
	rebuild := func() {
		t.Helper()
		if err := service.refreshHistory(context.Background(), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	rebuild()

	// Act
	before, beforeErr := service.RemoteReports(started)
	rebuild()
	after, afterErr := service.RemoteReports(started)
	again, againErr := service.RemoteReports(map[string]time.Time{"gone": now})

	// Assert
	if beforeErr != nil || afterErr != nil || againErr != nil {
		t.Fatal(beforeErr, afterErr, againErr)
	}
	if len(before) != 0 {
		t.Errorf("before a rebuild the machine said %+v, want nothing", before)
	}
	for id := range started {
		if report, isReported := after[id]; !isReported || !report.IsFinished || report.Task != nil {
			t.Errorf("after a rebuild the report of %s is %+v (%t), want it finished with no row", id, report, isReported)
		}
	}
	if len(again) != 0 {
		t.Errorf("of a later placement of gone the machine said %+v at once, want nothing before a rebuild", again)
	}
}

// A machine's report hides a key in every word of the task's row it sends,
// as it does in its reason, activity and last report.
func TestAMachineHidesAKeyInEveryWordOfItsReport(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	service := &Service{Store: store, Instance: "instance"}
	service.buildSnapshot = func() (Snapshot, error) {
		return Snapshot{Tasks: []Task{{
			ID: "task-1", GoblinTitle: "Keeper of token=abc123", Branch: "fix/token=abc123", ClosedIssue: "https://someone:abc123@github.com/example/demo/issues/3",
			Evaluation: Evaluation{Phase: "waiting", WaitingOn: "https://someone:abc123@github.com/example/demo"},
		}}}, nil
	}

	// Act
	reports, err := service.RemoteReports(map[string]time.Time{"task-1": time.Now().UTC()})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var row remoteTask
	if err := json.Unmarshal(reports["task-1"].Task, &row); err != nil {
		t.Fatalf("the report is %+v: %v", reports, err)
	}
	for name, said := range map[string]string{"goblin title": row.GoblinTitle, "branch": row.Branch, "closed issue": row.ClosedIssue, "waiting on": row.WaitingOn} {
		if !strings.Contains(said, "[redacted]") || strings.Contains(said, "abc123") {
			t.Errorf("the report's %s is %q, want its key redacted", name, said)
		}
	}
}

// placedOnDesk is a board home with the desk paired and task placed on it
// as state says, with what the desk last said of it.
func placedOnDesk(t *testing.T, placement fleetlink.Placement, said string) (*Store, home.Home, *fleetlink.Board) {
	t.Helper()
	store, h := testStore(t)
	link := &fleetlink.Board{Dir: fleetlink.Dir(h.State)}
	writeFile(t, filepath.Join(link.Dir, "machines", "desk.json"), `{"name":"desk","host":"desk.example.ts.net"}`)
	placement.ID, placement.Machine, placement.Project, placement.Title = "task", "desk", "demo", "Fix the total"
	data, err := json.Marshal(placement)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(link.Dir, "placed", "task.json"), string(data))
	if said != "" {
		writeFile(t, filepath.Join(link.Dir, "reports", "task.json"), said)
	}
	return store, h, link
}

// The board shows a task that runs on another machine as that machine says
// it stands, checked: a phase, report or link it does not know reads as
// plain work, with no link, and words it cannot read are said.
func TestTheBoardShowsATaskAsItsMachineSaysItStands(t *testing.T) {
	for name, c := range map[string]struct {
		said                      string
		phase, reason, report, pr string
		goblin                    string
	}{
		"a goblin that delivered": {
			said:  `{"phase":"done","reason":"Delivered pull request","report":"done","last_report":"done: PR https://github.com/example/demo/pull/7","pr":"https://github.com/example/demo/pull/7","goblin_name":"Ursa","verified":true}`,
			phase: "done", reason: "On desk: Delivered pull request", report: "done", pr: "https://github.com/example/demo/pull/7", goblin: "Ursa",
		},
		"words the board does not know": {
			said:  `{"phase":"exploding","reason":"Odd","report":"shouting","pr":"javascript:alert(1)"}`,
			phase: "working", reason: "On desk: Odd",
		},
		"words that cannot be read": {
			said:  `{"phase":7}`,
			phase: "working", reason: "Runs on desk, which said what cannot be read",
		},
		"nothing said yet": {phase: "working", reason: "Runs on desk"},
		"a merge it says it saw": {
			said:  `{"phase":"merged","reason":"Merged","merged":true,"closed":true,"pr":"https://github.com/example/demo/pull/7"}`,
			phase: "done", reason: "On desk: Merged", pr: "https://github.com/example/demo/pull/7",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store, _, link := placedOnDesk(t, fleetlink.Placement{State: fleetlink.Started, PlacedAt: time.Now().UTC()}, c.said)
			service := &Service{Store: store, Instance: "instance", Options: Options{Link: link}}

			// Act
			snapshot, err := service.Snapshot()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			var shown []Task
			for _, task := range snapshot.Tasks {
				if task.ID == "task" {
					shown = append(shown, task)
				}
			}
			if len(shown) != 1 {
				t.Fatalf("the board shows the task %d times, want once", len(shown))
			}
			if task := shown[0]; task.Phase != c.phase || !strings.HasPrefix(task.Reason, c.reason) || task.Report != c.report || task.PR != c.pr || task.GoblinName != c.goblin || task.Machine != "desk" || task.Merged || task.Closed {
				t.Errorf("the board shows %q %q, report %q, PR %q, goblin %q on %q, merged %t, closed %t; want %q %q %q %q %q on desk, and its merge GitHub's to say", task.Phase, task.Reason, task.Report, task.PR, task.GoblinName, task.Machine, task.Merged, task.Closed, c.phase, c.reason, c.report, c.pr, c.goblin)
			}
		})
	}
}

// A task that finished on its machine within the week is in Completed, as
// its machine last said, with what GitHub says of its pull request, and no
// longer in progress. One that finished before the week is put away.
func TestATaskThatFinishedOnItsMachineIsInCompleted(t *testing.T) {
	// Arrange
	now := time.Now().UTC()
	store, _, link := placedOnDesk(t, fleetlink.Placement{State: fleetlink.Finished, PlacedAt: now.Add(-2 * time.Hour), FinishedAt: now.Add(-time.Hour), HasFinalRow: true}, `{"phase":"done","reason":"Delivered pull request; task cleaned up","pr":"https://github.com/example/demo/pull/7"}`)
	old := fleetlink.Placement{ID: "old", Machine: "desk", Project: "demo", State: fleetlink.Finished, PlacedAt: now.Add(-9 * 24 * time.Hour), FinishedAt: now.Add(-8 * 24 * time.Hour)}
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(link.Dir, "placed", "old.json"), string(data))
	service := &Service{Store: store, Instance: "instance", Options: Options{Link: link, PullRequestState: func(context.Context, string) (PullRequestInfo, error) {
		return PullRequestInfo{State: "MERGED", Title: "Fix the total"}, nil
	}}}

	// Act
	err = service.refreshHistory(context.Background(), now)
	snapshot, snapshotErr := service.Snapshot()

	// Assert
	if err != nil || snapshotErr != nil {
		t.Fatal(err, snapshotErr)
	}
	seen := map[string]Task{}
	for _, task := range snapshot.Tasks {
		seen[task.ID] = task
	}
	done, isDone := seen["finished:task"]
	if !isDone || !done.Archived || !done.Merged || done.Machine != "desk" || done.PR != "https://github.com/example/demo/pull/7" || done.Reason != "On desk: Delivered pull request; task cleaned up" {
		t.Errorf("Completed shows %+v, want the task done on the desk with its merged pull request", done)
	}
	for _, id := range []string{"task", "old", "finished:old"} {
		if _, isShown := seen[id]; isShown {
			t.Errorf("the board shows %s, want it neither in progress nor in Completed", id)
		}
	}
	if _, err := os.Stat(filepath.Join(link.Dir, "finished", "old.json")); err != nil {
		t.Errorf("old was not put away: %v", err)
	}
}

// A task whose machine said it finished with no row in Completed shows
// there as finished on its machine, with the goblin, report and pull
// request of the last row its machine sent, and none of what that row said
// it was doing then.
func TestATaskThatFinishedOnItsMachineWithNoRowShowsAsFinishedThere(t *testing.T) {
	for name, said := range map[string]string{
		"working": `{"phase":"working","reason":"Writing tests","activity":"running go test","goblin_name":"Ursa","report":"working","last_report":"working: PR https://github.com/example/demo/pull/7 opened","pr":"https://github.com/example/demo/pull/7"}`,
		"waiting": `{"phase":"waiting","reason":"Waits on another task","waiting_on":"task-2","goblin_name":"Ursa","report":"working","last_report":"working: PR https://github.com/example/demo/pull/7 opened","pr":"https://github.com/example/demo/pull/7"}`,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			now := time.Now().UTC()
			store, _, link := placedOnDesk(t, fleetlink.Placement{State: fleetlink.Finished, PlacedAt: now.Add(-2 * time.Hour), FinishedAt: now.Add(-time.Hour)}, said)
			service := &Service{Store: store, Instance: "instance", Options: Options{Link: link}}

			// Act
			err := service.refreshHistory(context.Background(), now)
			snapshot, snapshotErr := service.Snapshot()

			// Assert
			if err != nil || snapshotErr != nil {
				t.Fatal(err, snapshotErr)
			}
			at := slices.IndexFunc(snapshot.Tasks, func(task Task) bool { return task.ID == "finished:task" })
			if at < 0 {
				t.Fatalf("Completed shows no finished:task in %+v", snapshot.Tasks)
			}
			done := snapshot.Tasks[at]
			if done.Phase != "stopped" || done.Reason != "Finished on desk" || done.Activity != "" || done.WaitingOn != "" {
				t.Errorf("Completed shows %q %q, doing %q, waiting on %q; want it stopped, finished on desk, with nothing it did while it ran", done.Phase, done.Reason, done.Activity, done.WaitingOn)
			}
			if done.PR != "https://github.com/example/demo/pull/7" || done.GoblinName != "Ursa" || done.Report != "working" || done.LastReport != "working: PR https://github.com/example/demo/pull/7 opened" || !done.Archived {
				t.Errorf("Completed shows %+v, want the goblin, report and pull request the desk last sent", done)
			}
		})
	}
}

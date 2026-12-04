package supervisor

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// A task at a cloud place shows on the board by its state, where it runs, how
// long it has run and the pull request it opened, and a finished one has no
// row. The row is the one a placed task has: a machine and no controls of its
// own.
func TestTheBoardShowsEachTaskAtACloudPlaceByItsState(t *testing.T) {
	started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	now := started.Add(47*time.Minute + 30*time.Second)
	linked := func(record cloudplace.Record) cloudplace.Record {
		record.Link = "https://github.com/owner/demo/actions/runs/12345"
		return record
	}
	ended := func(record cloudplace.Record) cloudplace.Record {
		record.Ended = now.Add(-time.Minute)
		return record
	}
	pulled := cloudRecord("one", fleetlink.GitHubRunner, cloudplace.StatePullRequest, started)
	pulled.PullRequest = "https://github.com/owner/demo/pull/9"
	for name, c := range map[string]struct {
		record cloudplace.Record
		phase  string
		reason string
	}{
		"starting":              {cloudRecord("one", fleetlink.ClaudeCloud, cloudplace.StateStarting, started), "waiting", "Starting in Claude cloud"},
		"starting with a link":  {linked(cloudRecord("one", fleetlink.GitHubRunner, cloudplace.StateStarting, started)), "waiting", "Starting in GitHub runner (https://github.com/owner/demo/actions/runs/12345)"},
		"working":               {cloudRecord("one", fleetlink.CodexCloud, cloudplace.StateWorking, started), "working", "Runs in Codex cloud, 47 minutes in"},
		"working with a link":   {linked(cloudRecord("one", fleetlink.GitHubRunner, cloudplace.StateWorking, started)), "working", "Runs in GitHub runner, 47 minutes in (https://github.com/owner/demo/actions/runs/12345)"},
		"pull request":          {pulled, "working", "Its pull request is open in GitHub runner: https://github.com/owner/demo/pull/9"},
		"pull request and link": {linked(pulled), "working", "Its pull request is open in GitHub runner: https://github.com/owner/demo/pull/9"},
		"failed":                {ended(linked(cloudRecord("one", fleetlink.CodexCloud, cloudplace.StateFailed, started))), "failed", "Failed in Codex cloud (https://github.com/owner/demo/actions/runs/12345)"},
		"stopped":               {ended(linked(cloudRecord("one", fleetlink.ClaudeCloud, cloudplace.StateStopped, started))), "failed", "Stopped in Claude cloud (https://github.com/owner/demo/actions/runs/12345)"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			record := c.record
			record.Task, record.Title, record.Project, record.Branch = "one", "Fix the total", "demo", "goblins/one"
			if err := cloudplace.Save(h.State, record); err != nil {
				t.Fatal(err)
			}
			service := &Service{Store: store, Instance: "instance"}

			// Act
			tasks, err := service.placedTasks(now)

			// Assert
			if err != nil || len(tasks) != 1 {
				t.Fatalf("placedTasks = %+v, %v; want one row", tasks, err)
			}
			task := tasks[0]
			if task.ID != "one" || task.Title != "Fix the total" || task.Project != "demo" || task.Branch != "goblins/one" || task.Machine != cloudplace.PlaceName(record.Place) || !task.Since.Equal(started) || !task.At.Equal(started) {
				t.Errorf("the row is %+v, want task one titled Fix the total in demo on its branch, at %s since its start", task, cloudplace.PlaceName(record.Place))
			}
			if task.Phase != c.phase || task.Reason != c.reason || task.StartError != "" {
				t.Errorf("the row reads %q %q %q, want %q %q", task.Phase, task.Reason, task.StartError, c.phase, c.reason)
			}
		})
	}
}

// A record that has no title is shown by its task, and one that finished has
// no row, whatever else it holds.
func TestACloudTaskWithNoTitleShowsItsIDAndAFinishedOneShowsNothing(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	for _, record := range []cloudplace.Record{
		cloudRecord("untitled", fleetlink.GitHubRunner, cloudplace.StateWorking, started),
		cloudRecord("done", fleetlink.CodexCloud, cloudplace.StateFinished, started),
	} {
		if err := cloudplace.Save(h.State, record); err != nil {
			t.Fatal(err)
		}
	}
	service := &Service{Store: store, Instance: "instance"}

	// Act
	tasks, err := service.placedTasks(started.Add(time.Minute))

	// Assert
	if err != nil || len(tasks) != 1 || tasks[0].ID != "untitled" || tasks[0].Title != "untitled" {
		t.Errorf("placedTasks = %+v, %v; want the one row, titled by its task", tasks, err)
	}
}

// With no fleetlink board at all, the cloud tasks still show on the board,
// beside the rows of the machines when there is one, sorted by task.
func TestCloudTasksShowOnTheBoardWithOrWithoutMachines(t *testing.T) {
	for name, hasLink := range map[string]bool{"no fleetlink board": false, "a fleetlink board": true} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
			for _, task := range []string{"task-b", "task-a"} {
				record := cloudRecord(task, fleetlink.ClaudeCloud, cloudplace.StatePullRequest, started)
				record.PullRequest = "https://github.com/owner/demo/pull/9"
				if err := cloudplace.Save(h.State, record); err != nil {
					t.Fatal(err)
				}
			}
			service := &Service{Store: store, Instance: "instance"}
			if hasLink {
				link := &fleetlink.Board{Dir: fleetlink.Dir(h.State)}
				writeFile(t, filepath.Join(link.Dir, "machines", "desk.json"), `{"name":"desk","host":"desk.example.ts.net"}`)
				if err := link.Place(fleetlink.Placement{ID: "on-desk", Machine: "desk", Project: "demo", Title: "Fix"}); err != nil {
					t.Fatal(err)
				}
				service.Options.Link = link
			}

			// Act
			snapshot, err := service.Snapshot()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, task := range snapshot.Tasks {
				if task.Machine != "" {
					ids = append(ids, task.ID)
				}
			}
			want := []string{"task-a", "task-b"}
			if hasLink {
				want = []string{"on-desk", "task-a", "task-b"}
			}
			if !slices.Equal(ids, want) {
				t.Errorf("the board shows %v placed elsewhere, want %v", ids, want)
			}
			for _, task := range snapshot.Tasks {
				if task.Machine == "Claude cloud" && (task.Phase != "working" || task.Generation != "") {
					t.Errorf("%s reads %q in generation %q, want working with none", task.ID, task.Phase, task.Generation)
				}
			}
		})
	}
}

// A record that cannot be read takes no other row off the board, a cloud
// task's or a machine's, and the board names the file it could not read.
func TestACorruptCloudRecordLeavesEveryOtherRowOnTheBoardAndIsNamed(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	service := &Service{Store: store, Instance: "instance"}
	link := &fleetlink.Board{Dir: fleetlink.Dir(h.State)}
	writeFile(t, filepath.Join(link.Dir, "machines", "desk.json"), `{"name":"desk","host":"desk.example.ts.net"}`)
	if err := link.Place(fleetlink.Placement{ID: "on-desk", Machine: "desk", Project: "demo", Title: "Fix"}); err != nil {
		t.Fatal(err)
	}
	service.Options.Link = link
	writeFile(t, filepath.Join(cloudplace.Dir(h.State), "bad.json"), "{")

	// Act
	_, errOnlyBad := service.placedTasks(started)
	onlyBad, onlyBadErr := service.Snapshot()
	if err := cloudplace.Save(h.State, cloudRecord("good", fleetlink.GitHubRunner, cloudplace.StateStarting, started)); err != nil {
		t.Fatal(err)
	}
	beside, besideErr := service.Snapshot()

	// Assert
	if errOnlyBad == nil || !strings.Contains(errOnlyBad.Error(), "bad.json") {
		t.Errorf("placedTasks error = %v, want one naming bad.json", errOnlyBad)
	}
	for name, snapshot := range map[string]struct {
		tasks  []Task
		issues []string
		err    error
		want   []string
	}{
		"only the bad record":   {onlyBad.Tasks, onlyBad.Issues, onlyBadErr, []string{"on-desk"}},
		"a good record besides": {beside.Tasks, beside.Issues, besideErr, []string{"on-desk", "good"}},
	} {
		if snapshot.err != nil {
			t.Fatalf("%s: %v", name, snapshot.err)
		}
		for _, id := range snapshot.want {
			if !slices.ContainsFunc(snapshot.tasks, func(task Task) bool { return task.ID == id }) {
				t.Errorf("%s: the board has no row for %s", name, id)
			}
		}
		if !slices.ContainsFunc(snapshot.issues, func(issue string) bool { return strings.Contains(issue, "bad.json") }) {
			t.Errorf("%s: issues %q, want one naming bad.json", name, snapshot.issues)
		}
	}
}

// A working task's run time reads in whole minutes, one minute as one, and a
// start this PC's clock puts in the future as none.
func TestACloudTaskRunTimeReadsInWholeMinutes(t *testing.T) {
	started := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		now  time.Time
		want string
	}{
		"one minute":      {started.Add(time.Minute + 30*time.Second), "Runs in Claude cloud, 1 minute in"},
		"a start ahead":   {started.Add(-3 * time.Minute), "Runs in Claude cloud, 0 minutes in"},
		"several minutes": {started.Add(2 * time.Hour), "Runs in Claude cloud, 120 minutes in"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			if err := cloudplace.Save(h.State, cloudRecord("one", fleetlink.ClaudeCloud, cloudplace.StateWorking, started)); err != nil {
				t.Fatal(err)
			}
			service := &Service{Store: store, Instance: "instance"}

			// Act
			tasks, err := service.placedTasks(c.now)

			// Assert
			if err != nil || len(tasks) != 1 || tasks[0].Reason != c.want {
				t.Errorf("placedTasks = %+v, %v; want the reason %q", tasks, err, c.want)
			}
		})
	}
}

// A task that failed or was stopped leaves the board a day after it ended,
// so ended tasks never pile up on it.
func TestAnEndedCloudTaskLeavesTheBoardADayAfterItEnded(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for task, ago := range map[string]time.Duration{"recent": time.Hour, "old": 48 * time.Hour} {
		record := cloudRecord(task, fleetlink.CodexCloud, cloudplace.StateFailed, now.Add(-ago-time.Hour))
		record.Ended = now.Add(-ago)
		if err := cloudplace.Save(h.State, record); err != nil {
			t.Fatal(err)
		}
	}
	service := &Service{Store: store, Instance: "instance"}

	// Act
	tasks, err := service.placedTasks(now)

	// Assert
	if err != nil || len(tasks) != 1 || tasks[0].ID != "recent" {
		t.Errorf("placedTasks = %+v, %v; want the recent one alone", tasks, err)
	}
}

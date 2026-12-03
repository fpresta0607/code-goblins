package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/layout"
	"github.com/fpresta0607/code-goblins/internal/services"
)

// stubDocker and stubSystem stand in for the two sources that have no test
// double anywhere else in the tree: a test cannot conjure real containers or
// real listening sockets, and one that read the live machine would assert
// whatever happened to be running that day.
type stubDocker struct {
	containers []Container
	volumes    []Volume
	err        error
}

func (s stubDocker) Containers(context.Context) ([]Container, error) { return s.containers, s.err }
func (s stubDocker) Volumes(context.Context) ([]Volume, error)       { return s.volumes, s.err }
func (s stubDocker) Usage(context.Context) (int64, int64, int64, int64, int64, error) {
	return 1, 2, 3, 4, 5, s.err
}

type stubSystem struct {
	listeners []Listener
	machine   Machine
	err       error
}

func (s stubSystem) Listeners(context.Context) ([]Listener, error) { return s.listeners, s.err }
func (s stubSystem) Machine(context.Context) (Machine, error) {
	return s.machine, s.err
}

// collectorHome lays out a CEO home with one live task and one archived one.
func collectorHome(t *testing.T) home.Home {
	t.Helper()
	root := t.TempDir()
	h := home.Home{
		Root:  root,
		State: filepath.Join(root, "state"),
		Data:  filepath.Join(root, "data"),
	}
	if err := os.MkdirAll(filepath.Join(h.State, "archive"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "projects", "siqsermon"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := "backend=herdr\nproject=" + filepath.Join(root, "projects", "siqsermon") +
		"\nworktree=" + filepath.Join(root, "projects", "siqsermon", ".worktrees", "gb-live-task") + "\n"
	if err := os.WriteFile(filepath.Join(h.State, "live-task.meta"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h.State, "archive", "dead-task.20260917T115954Z"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.State, "archive", "dead-task.status.20260917T124916Z"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestCollectReadsTasksArchiveAndCheckouts(t *testing.T) {
	h := collectorHome(t)
	inv, err := Collector{Home: h, Docker: stubDocker{}, System: stubSystem{}}.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(inv.Tasks) != 1 || inv.Tasks[0].ID != "live-task" {
		t.Errorf("tasks = %+v, want the one live record", inv.Tasks)
	}
	if !inv.Retired["dead-task"] {
		t.Errorf("retired = %v, want the archived task recognised", inv.Retired)
	}
	// One archived task, recorded twice (a directory and a status log), is
	// still one task.
	if len(inv.Retired) != 1 {
		t.Errorf("retired = %v, want one id from the two archive entries", inv.Retired)
	}
	var found bool
	for _, checkout := range inv.Checkouts {
		if checkout.Name == "siqsermon" {
			found = true
		}
	}
	if !found {
		t.Errorf("checkouts = %+v, want the clone under projects/", inv.Checkouts)
	}
}

// A source that cannot be read must say so. A section that renders empty
// because Docker was not running reads exactly like a machine with nothing on
// it, which is the answer that says there is room to dispatch.
func TestCollectNamesEverySourceItCouldNotRead(t *testing.T) {
	h := collectorHome(t)
	broken := errors.New("error during connect: Docker Desktop is not running")
	inv, err := Collector{
		Home:   h,
		Docker: stubDocker{err: broken},
		System: stubSystem{err: errors.New("Get-NetTCPConnection failed")},
	}.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect returned an error instead of degrading: %v", err)
	}
	joined := strings.Join(inv.Notes, "\n")
	for _, want := range []string{
		"CONTAINERS UNREADABLE",
		"VOLUMES UNREADABLE",
		"DOCKER USAGE UNREADABLE",
		"SERVERS UNREADABLE",
		"HEADROOM UNREADABLE",
		"Docker Desktop is not running",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes = %q, want one naming %q", joined, want)
		}
	}
	// Every note must say what the reader should do about it rather than
	// only that something failed.
	for _, note := range inv.Notes {
		if !strings.Contains(note, " - ") {
			t.Errorf("note %q gives no remedy", note)
		}
	}
	// The report is still produced.
	if report := Build(h.Root, inv); len(report.Notes) != len(inv.Notes) {
		t.Errorf("report carried %d notes, want all %d", len(report.Notes), len(inv.Notes))
	}
}

// A missing source is not the same as no source. With neither configured the
// report must still say it is blind rather than report an empty machine.
func TestCollectWithNoSourcesStillReportsItIsBlind(t *testing.T) {
	inv, err := Collector{Home: collectorHome(t)}.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	joined := strings.Join(inv.Notes, "\n")
	if !strings.Contains(joined, "CONTAINERS UNREADABLE") || !strings.Contains(joined, "SERVERS UNREADABLE") {
		t.Errorf("notes = %q, want both sources reported missing", joined)
	}
}

// The collector measures the verification store it is given beside the home.
func TestCollectMeasuresTheVerificationStoreItIsGiven(t *testing.T) {
	// Arrange
	store := t.TempDir()
	if err := os.WriteFile(filepath.Join(store, "record.json"), []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	inv, err := Collector{Home: collectorHome(t), VerificationStore: store}.Collect(context.Background())

	// Assert
	if err != nil || inv.Storage.Verification != 10 || inv.Storage.VerificationStore != store {
		t.Errorf("Collect = %v, the store %d bytes at %q; want 10 at %q", err, inv.Storage.Verification, inv.Storage.VerificationStore, store)
	}
}

// A task record the collector could not read must be named like every other
// degraded source. Dropped silently it is indistinguishable from a task that
// never existed, and a live goblin's worktree then reads as one nothing holds.
func TestCollectNamesATaskRecordItCouldNotRead(t *testing.T) {
	h := collectorHome(t)
	path := filepath.Join(h.State, "unreadable-task.meta")
	if err := os.WriteFile(path, []byte("project=C:\\dev\\proj\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer makeUnreadable(t, path)()

	inv, err := Collector{Home: h, Docker: stubDocker{}, System: stubSystem{}}.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect returned an error instead of degrading: %v", err)
	}
	for _, task := range inv.Tasks {
		if task.ID == "unreadable-task" {
			t.Fatalf("tasks = %+v, want the unreadable record absent", inv.Tasks)
		}
	}
	joined := strings.Join(inv.Notes, "\n")
	if !strings.Contains(joined, "TASK RECORDS UNREADABLE") || !strings.Contains(joined, "unreadable-task") {
		t.Errorf("notes = %q, want one naming the record it could not read", joined)
	}
}

// Whether a directory is on disk is the evidence that separates a leftover
// from something the Overlord still wants, so the collector must actually
// look - and must record the answer for both outcomes.
func TestCollectChecksEveryWorkingDirectoryOnDisk(t *testing.T) {
	h := collectorHome(t)
	present := filepath.Join(h.Root, "projects", "siqsermon")
	missing := filepath.Join(h.Root, "projects", "siqsermon", ".worktrees", "gb-gone")
	inv, err := Collector{
		Home:   h,
		Docker: stubDocker{containers: []Container{{Name: "a", WorkDir: present}, {Name: "b", WorkDir: missing}}},
		System: stubSystem{listeners: []Listener{{Port: 3000, WorkDir: missing}}},
	}.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if found, checked := inv.Present[normalize(present)]; !checked || !found {
		t.Errorf("present[%q] = %v/%v, want checked and found", present, found, checked)
	}
	if found, checked := inv.Present[normalize(missing)]; !checked || found {
		t.Errorf("present[%q] = %v/%v, want checked and missing", missing, found, checked)
	}
}

// The stacks goblins services holds for tasks are read from the home's own
// record, so the report names who holds each without asking Docker.
func TestCollectReadsTheLocalServicesTheHomeHolds(t *testing.T) {
	h := collectorHome(t)
	record := services.Record{Stacks: map[string]services.Stack{"PrecisionDocs-AI": {
		Project: "PrecisionDocs-AI", Owned: true, Holders: []services.Hold{{Task: "live-task"}},
	}}}
	if err := services.WriteRecord(h.State, record); err != nil {
		t.Fatal(err)
	}
	inv, err := Collector{Home: h, Docker: stubDocker{}, System: stubSystem{}}.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if got := inv.Services.Stacks["PrecisionDocs-AI"].HolderIDs(); len(got) != 1 || got[0] != "live-task" {
		t.Errorf("services = %+v, want PrecisionDocs-AI held by live-task", inv.Services)
	}
}

// A services record that cannot be read is named like every other blind
// source: read as empty it would say no stack is held while one runs.
func TestCollectNamesAServicesRecordItCouldNotRead(t *testing.T) {
	h := collectorHome(t)
	if err := os.WriteFile(filepath.Join(h.State, services.RecordName), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	inv, err := Collector{Home: h, Docker: stubDocker{}, System: stubSystem{}}.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect returned an error instead of degrading: %v", err)
	}
	joined := strings.Join(inv.Notes, "\n")
	if !strings.Contains(joined, "LOCAL SERVICES UNREADABLE") || !strings.Contains(joined, " - ") {
		t.Errorf("notes = %q, want one naming the services record with a remedy", joined)
	}
}

// The home's last filing pass is read from its record, and a record that
// cannot be read is named rather than shown as a home never filed.
func TestCollectReadsTheHomesLastFilingPass(t *testing.T) {
	cases := []struct {
		name     string
		record   string
		isFiled  bool
		wantNote string
	}{
		{name: "no record yet"},
		{name: "a pass", record: `{"time":"2026-11-12T06:00:00Z","filed":100,"waiting":892}`, isFiled: true},
		{name: "unreadable", record: "{not json", wantNote: "FILING RECORD UNREADABLE"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			h := collectorHome(t)
			if c.record != "" {
				if err := os.WriteFile(filepath.Join(h.State, layout.RecordName), []byte(c.record), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			inv, err := Collector{Home: h, Docker: stubDocker{}, System: stubSystem{}}.Collect(context.Background())

			// Assert
			if err != nil {
				t.Fatalf("Collect: %v", err)
			}
			if c.isFiled != (inv.Filing != nil) || c.isFiled && (inv.Filing.Filed != 100 || inv.Filing.Waiting != 892) {
				t.Errorf("filing = %+v, want filed %v", inv.Filing, c.isFiled)
			}
			if joined := strings.Join(inv.Notes, "\n"); c.wantNote != "" && !strings.Contains(joined, c.wantNote) || c.wantNote == "" && strings.Contains(joined, "FILING") {
				t.Errorf("notes = %q, want %q", joined, c.wantNote)
			}
		})
	}
}

// The Dispatch line reads the figure the scheduler admits by, which the
// collector takes from its injected source, and says why when it has none.
func TestCollectReadsWhatTheNextStartNeedsOrWhyItCouldNot(t *testing.T) {
	cases := []struct {
		name           string
		source         func() (uint64, error)
		wantNeed       int64
		wantUnreadPart string
	}{
		{name: "read", source: func() (uint64, error) { return 6 << 30, nil }, wantNeed: 6 << 30},
		{name: "failed", source: func() (uint64, error) { return 0, errors.New("the memory floor cannot be read") }, wantUnreadPart: "the memory floor cannot be read"},
		{name: "no source", wantUnreadPart: "no source"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Act
			inv, err := Collector{Home: collectorHome(t), Docker: stubDocker{}, System: stubSystem{}, DispatchNeed: c.source}.Collect(context.Background())

			// Assert
			if err != nil {
				t.Fatalf("Collect: %v", err)
			}
			if inv.Machine.DispatchNeed != c.wantNeed {
				t.Errorf("DispatchNeed = %d, want %d", inv.Machine.DispatchNeed, c.wantNeed)
			}
			if unread := inv.Machine.DispatchNeedUnread; c.wantUnreadPart == "" && unread != "" || !strings.Contains(unread, c.wantUnreadPart) {
				t.Errorf("DispatchNeedUnread = %q, want one naming %q", unread, c.wantUnreadPart)
			}
		})
	}
}

// A start reads the less free of the home's drive and its Dev Drive, and a
// Dev Drive that cannot be read, as after a restart leaves it detached,
// refuses every start, so the Dispatch line must not read the home's drive
// alone and call the machine ready (issue #2240).
func TestCollectHoldsTheDispatchWhileTheDevDriveCannotBeRead(t *testing.T) {
	// Arrange
	h := collectorHome(t)
	h.DevDrive = filepath.Join(t.TempDir(), "detached")
	roomy := Machine{MemoryAvailable: 16 << 30, CommitAvailable: 16 << 30}
	collector := Collector{Home: h, Docker: stubDocker{}, System: stubSystem{machine: roomy}, DispatchNeed: func() (uint64, error) { return 5 << 30, nil }}

	// Act
	inv, err := collector.Collect(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if dispatch := inv.Machine.Dispatch(); dispatch.Ready || !strings.Contains(dispatch.Line, "free disk cannot be read") {
		t.Errorf("Dispatch = %+v, want a wait saying free disk cannot be read", dispatch)
	}
	if !slices.ContainsFunc(inv.Notes, func(note string) bool { return strings.HasPrefix(note, "DISK UNREADABLE: ") }) {
		t.Errorf("Notes = %q, want one saying the disk is unreadable", inv.Notes)
	}
}

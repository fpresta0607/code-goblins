package janitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/reap"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// gitIn runs git in dir and returns what it printed. A git that fails says
// what it printed to each stream and its trace2 log, whose last lines tell a
// git that exited on its own from one ended from outside, which prints
// nothing: main's CI once saw only "git [push -q origin HEAD:main]: exit
// status 1".
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "trace2.log")
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(), "GIT_TRACE2="+trace)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		traced, _ := os.ReadFile(trace)
		t.Fatalf("git %v: %v\nstdout:\n%s\nstderr:\n%s\ntrace2:\n%s", args, err, stdout.Bytes(), stderr.Bytes(), traced)
	}
	return strings.TrimSpace(stdout.String())
}

// sweepFixture is a home and a project cloned from a bare origin, as a
// project the fleet works in is.
type sweepFixture struct {
	home    home.Home
	project string
	now     time.Time
}

func newSweepFixture(t *testing.T) *sweepFixture {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	gitIn(t, root, "init", "-q", "--bare", "--initial-branch=main", origin)
	seed := filepath.Join(root, "seed")
	gitIn(t, root, "clone", "-q", origin, seed)
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, seed, "add", ".")
	gitIn(t, seed, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "seed")
	gitIn(t, seed, "push", "-q", "origin", "HEAD:main")
	project := filepath.Join(root, "app")
	gitIn(t, root, "clone", "-q", origin, project)
	gitIn(t, project, "config", "user.email", "t@t")
	gitIn(t, project, "config", "user.name", "t")
	gitIn(t, project, "remote", "set-head", "origin", "--auto")
	homeRoot := filepath.Join(root, "home")
	h := home.Home{Root: homeRoot, State: filepath.Join(homeRoot, "state"), Data: filepath.Join(homeRoot, "data")}
	for _, dir := range []string{h.State, h.Worktrees(), h.Scratch(), h.Bin(), h.Caches()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	markInstalled(t, homeRoot)
	return &sweepFixture{home: h, project: project, now: time.Now()}
}

// markInstalled makes root an installed home, as the fleet's is: only an
// installed home reading its own state sweeps (#3237).
func markInstalled(t *testing.T, root string) {
	t.Helper()
	for _, file := range []string{"AGENTS.md", home.InstalledMarker} {
		if err := os.WriteFile(filepath.Join(root, file), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// worktree makes a worktree of the project under the home, detached at
// origin/main, as a goblin's extra worktree is.
func (f *sweepFixture) worktree(t *testing.T, name string) reap.WorktreeDir {
	t.Helper()
	path := filepath.Join(f.home.Worktrees(), "app", name)
	gitIn(t, f.project, "worktree", "add", "-q", "--detach", path, "origin/main")
	return reap.WorktreeDir{Path: path, Project: f.project, TaskID: name, Registration: reap.RegistrationListed, Created: f.now.Add(-2 * time.Hour)}
}

func (f *sweepFixture) config(inv reap.Inventory) Config {
	return Config{Home: f.home, Commands: execx.OSRunner{}, Settings: fleetconfig.Defaults(), Inventory: inv, Now: f.now, SelfPID: os.Getpid(), Line: freeLine{}}
}

// freeLine stands in for a heavy line that is free, which runs a command as
// it is.
type freeLine struct{}

func (freeLine) Free() error                              { return nil }
func (freeLine) Wrap(_ string, command []string) []string { return command }

// busyLine stands in for a heavy line a run holds.
type busyLine struct{}

func (busyLine) Free() error {
	return errors.New("goblins gate test at 0123abcd (pid 4242) holds the machine's heavy line")
}
func (busyLine) Wrap(_ string, command []string) []string { return command }

// countedLine stands in for a heavy line free for its first free reads and
// held after, which wraps a command in goblins gate turn as the watcher's does.
type countedLine struct{ free int }

func (line *countedLine) Free() error {
	if line.free == 0 {
		return errors.New("goblins verify fast of task t1 (pid 7) holds the machine's heavy line")
	}
	line.free--
	return nil
}

func (line *countedLine) Wrap(who string, command []string) []string {
	return append([]string{"goblins", "gate", "turn", "--as", who, "--wait", "30s", "--"}, command...)
}

func has(items []Item, path string) (Item, bool) {
	for _, item := range items {
		if strings.EqualFold(item.Path, path) {
			return item, true
		}
	}
	return Item{}, false
}

func TestSweepRemovesACleanExtraWorktreeWhoseWorkIsOnTheDefaultBranch(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	merged := f.worktree(t, "gone-task-proof")

	// Act
	record := Sweep(context.Background(), f.config(reap.Inventory{Worktrees: []reap.WorktreeDir{merged}}))

	// Assert
	if _, err := os.Stat(merged.Path); !os.IsNotExist(err) {
		t.Fatalf("the merged worktree survived: %v; kept %+v notes %v", err, record.Kept, record.Notes)
	}
	if item, ok := has(record.Removed, merged.Path); !ok || !strings.Contains(item.Detail, "on the default branch") {
		t.Errorf("removed = %+v, want the worktree named with its work on the default branch", record.Removed)
	}
	if tags := gitIn(t, f.project, "tag", "--list", "archive/*"); tags != "" {
		t.Errorf("work already on main was archived as %s", tags)
	}
	if listed := gitIn(t, f.project, "worktree", "list"); strings.Contains(listed, "gone-task-proof") {
		t.Errorf("the project still registers it:\n%s", listed)
	}
}

// A home whose heavy folders moved to a Dev Drive has orphans in both places:
// new worktrees on the drive and those of tasks made before the move in the
// home's own folder. The janitor returns both, as it does in a home that never
// moved, and takes a finished task's scratch from either.
func TestSweepTidiesBothFoldersOfAHomeOnADevDrive(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	f.home.DevDrive = filepath.Join(t.TempDir(), "CodeGoblins")
	onDrive := f.worktree(t, "gone-task-proof")
	inHome := filepath.Join(f.home.Root, "worktrees", "app", "older-task-proof")
	gitIn(t, f.project, "worktree", "add", "-q", "--detach", inHome, "origin/main")
	beforeMove := reap.WorktreeDir{Path: inHome, Project: f.project, TaskID: "older-task-proof", Registration: reap.RegistrationListed, Created: f.now.Add(-2 * time.Hour)}
	deadScratch := []string{folder(t, filepath.Join(f.home.Scratch(), "gone-task"), true), folder(t, filepath.Join(f.home.Root, "scratch", "older-task"), true)}
	liveScratch := []string{folder(t, filepath.Join(f.home.Scratch(), "live"), true), folder(t, filepath.Join(f.home.Root, "scratch", "live-before"), true)}
	cfg := f.config(reap.Inventory{
		Worktrees: []reap.WorktreeDir{onDrive, beforeMove},
		Tasks:     []reap.Task{{ID: "live", Meta: state.TaskMeta{ID: "live"}}, {ID: "live-before", Meta: state.TaskMeta{ID: "live-before"}}},
		Processes: []reap.Process{selfProcess(t)},
	})
	cfg.TempDir = t.TempDir()

	// Act
	record := Sweep(context.Background(), cfg)

	// Assert
	for _, gone := range append([]string{onDrive.Path, inHome}, deadScratch...) {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s survived: %v; kept %+v notes %v", gone, err, record.Kept, record.Notes)
		}
	}
	for _, kept := range liveScratch {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("a live task's scratch %s was removed: %v", kept, err)
		}
	}
}

// Once a home's caches moved to a Dev Drive, its own package caches are used
// only by goblin terminals started before the move, which took their cache
// variables when they started: the janitor keeps them while one runs, then
// removes them, and never the voice model, which stays in the home. A
// terminal's host is the process with its pid only while that process started
// no later than the host recorded itself, so a host that ended before the move
// whose pid a later process took keeps nothing (issue #1206).
func TestSweepRetiresTheHomesOwnCachesOnceNoTerminalFromBeforeTheMoveRuns(t *testing.T) {
	for name, test := range map[string]struct {
		started time.Duration
		// recorded is when the host recorded itself, when its pid's process
		// started where zero.
		recorded time.Duration
		retired  bool
		isBusy   bool
	}{
		"a terminal started before the move still runs":                  {started: -2 * time.Hour},
		"every terminal started after the move":                          {started: time.Minute, retired: true},
		"a busy heavy line":                                              {started: time.Minute, isBusy: true},
		"a terminal from before the move whose pid a later process took": {started: -30 * time.Minute, recorded: -2 * time.Hour, retired: true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newSweepFixture(t)
			f.home.DevDrive = filepath.Join(t.TempDir(), "CodeGoblins")
			moved := f.now.Add(-time.Hour)
			if err := home.WriteDevDriveConfig(f.home.Root, home.DevDriveConfig{Root: f.home.DevDrive, MovedAt: moved}); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(f.home.Root, "caches")
			goBuild := folder(t, filepath.Join(old, "go-build", "00"), true)
			npm := folder(t, filepath.Join(old, "npm", "_cacache"), true)
			voice := folder(t, filepath.Join(old, "voice", "model"), true)
			terminal := reap.Process{PID: 4242, CommandLine: `"C:\cg\goblins.exe" host --id goblin`, Start: moved.Add(test.started)}
			recorded := terminal.Start
			if test.recorded != 0 {
				recorded = moved.Add(test.recorded)
			}
			writeHostRecord(t, f.home.State, "goblin", terminal.PID, recorded)
			cfg := f.config(reap.Inventory{
				Tasks:     []reap.Task{{ID: "goblin", Meta: state.TaskMeta{ID: "goblin", Backend: "native"}}},
				Processes: []reap.Process{selfProcess(t), terminal},
			})
			cfg.TempDir = t.TempDir()
			if test.isBusy {
				cfg.Line = busyLine{}
			}

			// Act
			record := Sweep(context.Background(), cfg)

			// Assert
			for _, cache := range []string{goBuild, npm} {
				if _, err := os.Stat(cache); os.IsNotExist(err) != test.retired {
					t.Errorf("%s exists = %v, want retired %v; kept %+v removed %+v", cache, err == nil, test.retired, record.Kept, record.Removed)
				}
			}
			if _, err := os.Stat(voice); err != nil {
				t.Errorf("the voice model was removed: %v", err)
			}
			if test.isBusy {
				if item, kept := has(record.Kept, filepath.Join(old, "go-build")); !kept || !strings.Contains(item.Detail, "the machine's heavy line is not free") {
					t.Errorf("kept %+v; want go-build kept while the heavy line is not free", record.Kept)
				}
				return
			}
			if _, kept := has(record.Kept, old); kept == test.retired {
				t.Errorf("kept %+v; want the old caches kept only while goblin's terminal runs", record.Kept)
			}
		})
	}
}

func writeHostRecord(t *testing.T, stateDir, id string, pid int, started time.Time) {
	t.Helper()
	data, err := json.Marshal(host.Record{ID: id, Pipe: `\\.\pipe\ceo-test-` + id, Token: "token", Version: 1, HostPID: pid, Started: started})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stateDir, "hosts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "hosts", id+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A worktree an older build put in a checkout's .worktrees is found through
// the projects root, which every home on the machine shares, so no record of
// this home says it is this fleet's rather than another home's: the janitor
// reports it and leaves it to goblins cleanup and goblins reap, however clean and
// merged it is. A scratch home's janitor must never return a live fleet's
// worktree.
func TestSweepOnlyReportsACleanWorktreeOutsideItsOwnHome(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	path := filepath.Join(f.project, ".worktrees", "gb-another-homes-task")
	gitIn(t, f.project, "worktree", "add", "-q", "--detach", path, "origin/main")
	legacy := reap.WorktreeDir{Path: path, Project: f.project, TaskID: "another-homes-task", Registration: reap.RegistrationListed, Created: f.now.Add(-2 * time.Hour)}

	// Act
	record := Sweep(context.Background(), f.config(reap.Inventory{Worktrees: []reap.WorktreeDir{legacy}}))

	// Assert
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("a worktree outside the home was removed: %v; removed %+v", err, record.Removed)
	}
	if _, ok := has(record.Strays, path); !ok {
		t.Errorf("strays = %+v, want the worktree reported", record.Strays)
	}
}

func TestSweepTagsThenRemovesACleanExtraWorktreeWithWorkOfItsOwn(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	unmerged := f.worktree(t, "gone-task-ci")
	gitIn(t, unmerged.Path, "commit", "-q", "--allow-empty", "-m", "work of its own")
	head := gitIn(t, unmerged.Path, "rev-parse", "HEAD")

	// Act
	record := Sweep(context.Background(), f.config(reap.Inventory{Worktrees: []reap.WorktreeDir{unmerged}}))

	// Assert
	if _, err := os.Stat(unmerged.Path); !os.IsNotExist(err) {
		t.Fatalf("the unmerged worktree survived: %v; kept %+v", err, record.Kept)
	}
	if got := gitIn(t, f.project, "rev-parse", "refs/tags/archive/gone-task-ci^{commit}"); got != head {
		t.Errorf("archive/gone-task-ci = %s, want the worktree's own commit %s", got, head)
	}
	if item, ok := has(record.Removed, unmerged.Path); !ok || !strings.Contains(item.Detail, "archive/gone-task-ci") {
		t.Errorf("removed = %+v, want the worktree named with its archive tag", record.Removed)
	}
}

func TestSweepLeavesAWorktreeWithUncommittedWorkAndReportsIt(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	dirty := f.worktree(t, "gone-task-draft")
	if err := os.WriteFile(filepath.Join(dirty.Path, "draft.txt"), []byte("unsaved"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Act
	record := Sweep(context.Background(), f.config(reap.Inventory{Worktrees: []reap.WorktreeDir{dirty}}))

	// Assert
	if got, err := os.ReadFile(filepath.Join(dirty.Path, "draft.txt")); err != nil || string(got) != "unsaved" {
		t.Fatalf("the uncommitted work = %q, %v; want it untouched", got, err)
	}
	if item, ok := has(record.Kept, dirty.Path); !ok || !strings.Contains(item.Detail, "uncommitted") {
		t.Errorf("kept = %+v, want the worktree reported for its uncommitted work", record.Kept)
	}
	if _, ok := has(record.Strays, dirty.Path); !ok {
		t.Errorf("strays = %+v, want the unrecorded worktree reported", record.Strays)
	}
}

func TestSweepLeavesEveryWorktreeATaskOwns(t *testing.T) {
	// Arrange: one worktree a task recorded as its extra, one made only
	// minutes ago, one a task's name owns though its record does not list it.
	f := newSweepFixture(t)
	recorded := f.worktree(t, "live-proof")
	fresh := f.worktree(t, "just-made")
	fresh.Created = f.now.Add(-time.Minute)
	named := f.worktree(t, "live-extra")
	own := f.worktree(t, "live")
	meta := state.TaskMeta{ID: "live", Window: "native", Worktree: own.Path, Project: f.project, Harness: "claude", Backend: "native", Extras: []string{recorded.Path}}
	if err := state.WriteTaskMeta(f.home.State, meta); err != nil {
		t.Fatal(err)
	}
	inv := reap.Inventory{Tasks: []reap.Task{{ID: "live", Meta: meta}}, Worktrees: []reap.WorktreeDir{recorded, fresh, named, own}}

	// Act
	record := Sweep(context.Background(), f.config(inv))

	// Assert
	for _, dir := range []reap.WorktreeDir{recorded, fresh, named, own} {
		if _, err := os.Stat(dir.Path); err != nil {
			t.Errorf("%s was removed: %v", dir.Path, err)
		}
	}
	if _, ok := has(record.Strays, named.Path); !ok {
		t.Errorf("strays = %+v, want the extra no record names reported", record.Strays)
	}
	for _, dir := range []reap.WorktreeDir{recorded, own} {
		if _, ok := has(record.Strays, dir.Path); ok {
			t.Errorf("%s is recorded, but was reported a stray", dir.Path)
		}
	}
}

// On 2026-12-02 a janitor removed two paused tasks' worktrees and the extra
// worktree one task's record names, after keeping the unlanded work as an
// archive tag (#3237). It swept the fleet's worktree folders but read task
// records that were not the fleet's, so no record it read owned them. A
// janitor that reads another state than its installed home's own sweeps
// nothing: the paused task's worktrees and its scratch folder stay.
func TestSweepLeavesAPausedTasksWorktreesToTheHomeWhoseRecordsOwnThem(t *testing.T) {
	for _, test := range []struct {
		name string
		run  func(fleet home.Home, scratch string) home.Home
	}{
		{name: "a run under the fleet's home with a state of its own", run: func(fleet home.Home, scratch string) home.Home {
			fleet.State = filepath.Join(scratch, "state")
			return fleet
		}},
		{name: "a home that is not installed, on the fleet's heavy folder", run: func(fleet home.Home, scratch string) home.Home {
			return home.Home{Root: scratch, State: filepath.Join(scratch, "state"), Data: filepath.Join(scratch, "data"), DevDrive: fleet.Root}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSweepFixture(t)
			own := f.worktree(t, "paused")
			gitIn(t, own.Path, "commit", "-q", "--allow-empty", "-m", "work of its own")
			extra := f.worktree(t, "paused-before")
			scratch := folder(t, filepath.Join(f.home.Scratch(), "paused"), true)
			cfg := f.config(reap.Inventory{Worktrees: []reap.WorktreeDir{own, extra}, Processes: []reap.Process{selfProcess(t)}})
			cfg.Home = test.run(f.home, t.TempDir())
			if err := os.MkdirAll(cfg.Home.State, 0o755); err != nil {
				t.Fatal(err)
			}

			// Act
			record := Sweep(context.Background(), cfg)

			// Assert
			for _, path := range []string{own.Path, extra.Path, scratch} {
				if _, err := os.Stat(path); err != nil {
					t.Errorf("%s was removed: %v; removed %+v", path, err, record.Removed)
				}
			}
			if tags := gitIn(t, f.project, "tag", "--list", "archive/*"); tags != "" {
				t.Errorf("the paused task's work was archived as %s", tags)
			}
			if !slices.ContainsFunc(record.Notes, func(note string) bool { return strings.Contains(note, "swept nothing") }) || len(record.Strays) != 0 {
				t.Errorf("notes %q, strays %+v, want a sweep that says it swept nothing and reports no stray", record.Notes, record.Strays)
			}
		})
	}
}

// makeOld sets every modification time under path to two days ago.
func makeOld(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-48 * time.Hour)
	if err := filepath.Walk(path, func(p string, _ os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, old, old)
	}); err != nil {
		t.Fatal(err)
	}
}

func folder(t *testing.T, path string, old bool) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if old {
		makeOld(t, path)
	}
	return path
}

func selfProcess(t *testing.T) reap.Process {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return reap.Process{PID: os.Getpid(), CommandLine: `"` + self + `" -test.run=Sweep`}
}

func TestSweepRemovesOldFleetTempFoldersNothingUses(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	temp := t.TempDir()
	leak := folder(t, filepath.Join(temp, "go-build123"), true)
	used := folder(t, filepath.Join(temp, "Test4567890"), true)
	prefix := folder(t, filepath.Join(temp, "Test456789"), true)
	recent := folder(t, filepath.Join(temp, "pd-recent"), false)
	foreign := folder(t, filepath.Join(temp, "his-own-folder"), true)
	deadScratch := folder(t, filepath.Join(f.home.Scratch(), "gone-task"), true)
	liveScratch := folder(t, filepath.Join(f.home.Scratch(), "live"), true)
	cfg := f.config(reap.Inventory{
		Tasks:     []reap.Task{{ID: "live", Meta: state.TaskMeta{ID: "live"}}},
		Processes: []reap.Process{selfProcess(t), {PID: 77, CommandLine: `go test -work ` + used + `\b001`}},
	})
	cfg.TempDir = temp

	// Act
	record := Sweep(context.Background(), cfg)

	// Assert
	for _, gone := range []string{leak, prefix, deadScratch} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s survived: %v; notes %v", gone, err, record.Notes)
		}
	}
	for _, kept := range []string{used, recent, foreign, liveScratch} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s was removed: %v", kept, err)
		}
	}
}

// The process list is the only evidence nothing uses a folder, so a list
// that does not show this process's own command line removes nothing.
func TestSweepRemovesNoTempFolderOnAProcessListItCannotProveRead(t *testing.T) {
	f := newSweepFixture(t)
	temp := t.TempDir()
	leak := folder(t, filepath.Join(temp, "go-build123"), true)
	cfg := f.config(reap.Inventory{Processes: []reap.Process{{PID: 77, CommandLine: "unrelated"}}})
	cfg.TempDir = temp

	record := Sweep(context.Background(), cfg)

	if _, err := os.Stat(leak); err != nil {
		t.Errorf("the leak was removed on an unproven process list: %v", err)
	}
	if !strings.Contains(strings.Join(record.Notes, "\n"), "own command line") {
		t.Errorf("notes = %v, want the unproven list named", record.Notes)
	}
}

func TestSweepReportsWhatAppearsInTheProjectsRoot(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	projects := t.TempDir()
	folder(t, filepath.Join(projects, "his-checkout", ".git"), false)
	folder(t, filepath.Join(projects, "his-notes"), false)
	cfg := f.config(reap.Inventory{})
	cfg.ProjectsRoot = projects

	// Act
	first := Sweep(context.Background(), cfg)
	folder(t, filepath.Join(projects, "cg-vm-20261005"), false)
	folder(t, filepath.Join(projects, "new-checkout", ".git"), false)
	if err := os.WriteFile(filepath.Join(projects, "null"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := Sweep(context.Background(), cfg)
	third := Sweep(context.Background(), cfg)

	// Assert
	if _, ok := has(first.Strays, filepath.Join(projects, "his-notes")); !ok || len(first.Strays) != 1 {
		t.Errorf("first sweep strays = %+v, want his-notes reported once", first.Strays)
	}
	for _, record := range []Record{second, third} {
		if len(record.Strays) != 2 {
			t.Errorf("strays = %+v, want the new folder and the new file, and neither the checkouts nor his-notes again", record.Strays)
		}
		for _, name := range []string{"cg-vm-20261005", "null"} {
			if _, ok := has(record.Strays, filepath.Join(projects, name)); !ok {
				t.Errorf("strays = %+v, want %s", record.Strays, name)
			}
		}
	}
	for _, name := range []string{"cg-vm-20261005", "null", "his-notes"} {
		if _, err := os.Stat(filepath.Join(projects, name)); err != nil {
			t.Errorf("the projects root's %s was touched: %v", name, err)
		}
	}
}

// pruneRunner stands in for each cache tool's own prune: it records the
// command and empties the cache the request's last entry names, as the
// janitor appends it last and the real tool reads the last value of a name.
// It empties nothing outside the test's own caches folder: the environment
// it is handed is the test process's own, and in a goblin's pane that names
// the fleet's live caches.
type pruneRunner struct {
	caches string
	ran    []string
	envs   [][]string
	// isNoTurn has every prune take no turn and run nothing, as goblins gate
	// turn's does when a run takes the line within its wait.
	isNoTurn bool
}

func (r *pruneRunner) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	r.ran = append(r.ran, request.Name+" "+strings.Join(request.Args, " "))
	r.envs = append(r.envs, request.Env)
	if r.isNoTurn {
		return execx.Result{ExitCode: 125, Stderr: []byte("goblins gate turn: this run takes no turn: it took no turn within its wait of 30s\n")}, nil
	}
	if len(request.Env) == 0 {
		return execx.Result{}, nil
	}
	_, dir, _ := strings.Cut(request.Env[len(request.Env)-1], "=")
	if rel, err := filepath.Rel(r.caches, dir); err != nil || !filepath.IsLocal(rel) {
		return execx.Result{}, fmt.Errorf("the stand-in prune was asked to empty %s, outside the test's caches %s", dir, r.caches)
	}
	for _, entry := range mustReadDir(dir) {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return execx.Result{}, err
		}
	}
	return execx.Result{}, nil
}

func mustReadDir(dir string) []os.DirEntry {
	entries, _ := os.ReadDir(dir)
	return entries
}

func TestSweepTrimsTheCachesWithTheLeastRecentlyUsedToolFirst(t *testing.T) {
	// Arrange: uv last used two days ago, Go's build cache now; each holds
	// a megabyte, and the cap is under two megabytes but over one.
	f := newSweepFixture(t)
	for _, name := range []string{"uv", "go-build"} {
		dir := filepath.Join(f.home.Caches(), name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "blob"), make([]byte, 1<<20), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	makeOld(t, filepath.Join(f.home.Caches(), "uv"))
	runner := &pruneRunner{caches: f.home.Caches()}
	cfg := f.config(reap.Inventory{})
	cfg.Commands = runner
	cfg.Settings.CachesCapGB = 1.5 / 1024

	// Act
	record := Sweep(context.Background(), cfg)

	// Assert
	if len(runner.ran) != 1 || runner.ran[0] != "uv cache prune" {
		t.Errorf("prunes run = %v, want uv's alone, the cache used longest ago, which brings the folder under its cap", runner.ran)
	}
	if item, ok := has(record.Removed, filepath.Join(f.home.Caches(), "uv")); !ok || item.Bytes != 1<<20 {
		t.Errorf("removed = %+v, want uv's megabyte", record.Removed)
	}
}

// A cache tool's prune can delete a whole cache, as go clean -cache does, so
// each prune starts only on a free heavy line and runs in a turn of it, taken
// by goblins gate turn with no turn of the sweep's own to ride. A sweep stops at
// a line that is not free, or that it was not given, and says why.
func TestSweepPrunesEachCacheInATurnOfAFreeHeavyLine(t *testing.T) {
	for name, row := range map[string]struct {
		line     HeavyLine
		caches   []string
		isNoTurn bool
		wantRan  []string
		wantNote string
	}{
		"a free line": {
			line:    &countedLine{free: 9},
			caches:  []string{"uv"},
			wantRan: []string{"goblins gate turn --as the janitor, pruning the uv cache --wait 30s -- uv cache prune"},
		},
		"a busy line": {
			line:     busyLine{},
			caches:   []string{"uv"},
			wantNote: "are not trimmed further, as the machine's heavy line is not free: goblins gate test at 0123abcd (pid 4242) holds the machine's heavy line",
		},
		"no line given": {
			caches:   []string{"uv"},
			wantNote: "the sweep was given no heavy line to read",
		},
		"a line taken after the first prune": {
			line:     &countedLine{free: 1},
			caches:   []string{"uv", "go-build"},
			wantRan:  []string{"goblins gate turn --as the janitor, pruning the uv cache --wait 30s -- uv cache prune"},
			wantNote: "not trimmed further, as the machine's heavy line is not free: goblins verify fast of task t1 (pid 7) holds",
		},
		"a prune that took no turn within its wait": {
			line:     &countedLine{free: 9},
			caches:   []string{"uv", "go-build"},
			isNoTurn: true,
			wantRan:  []string{"goblins gate turn --as the janitor, pruning the uv cache --wait 30s -- uv cache prune"},
			wantNote: "are not trimmed further, as a run took the machine's heavy line before the uv cache's prune took its turn",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange: the caches are over their cap, uv used longest ago.
			f := newSweepFixture(t)
			for _, cache := range row.caches {
				dir := filepath.Join(f.home.Caches(), cache)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "blob"), make([]byte, 1<<20), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			makeOld(t, filepath.Join(f.home.Caches(), "uv"))
			t.Setenv("GOBLINS_VERIFY_TURN", "slot-1:4242:1")
			runner := &pruneRunner{caches: f.home.Caches(), isNoTurn: row.isNoTurn}
			cfg := f.config(reap.Inventory{})
			cfg.Commands = runner
			cfg.Settings.CachesCapGB = 0.5 / 1024
			cfg.Line = row.line

			// Act
			record := Sweep(context.Background(), cfg)

			// Assert
			if !slices.Equal(runner.ran, row.wantRan) {
				t.Fatalf("ran = %q, want %q", runner.ran, row.wantRan)
			}
			for _, env := range runner.envs {
				if slices.ContainsFunc(env, func(entry string) bool { return strings.HasPrefix(entry, "GOBLINS_VERIFY_TURN=") }) {
					t.Errorf("a prune was handed the sweep's turn: %v", env)
				}
			}
			if row.wantNote == "" {
				return
			}
			isSaid := false
			for _, note := range record.Notes {
				isSaid = isSaid || strings.Contains(note, row.wantNote)
			}
			if !isSaid {
				t.Errorf("notes = %q; want one that says %q", record.Notes, row.wantNote)
			}
		})
	}
}

// Go's build cache is pruned only whole, which waits for a free heavy line,
// and a busy machine's line is never free: on one home the cache reached
// 52.6 GB while every sweep left it. So over the cap, the sweep first trims
// the cache's entries unused for a day, by Go's own trim rule, which any go
// command applies beside other builds, and needs no turn for it. What is not
// an entry, and an entry used within the day, stays.
func TestSweepTrimsGoBuildEntriesUnusedForADayWhileTheLineIsBusy(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	cache := filepath.Join(f.home.Caches(), "go-build")
	old := f.now.Add(-26 * time.Hour)
	recent := f.now.Add(-2 * time.Hour)
	files := []struct {
		name      string
		when      time.Time
		isTrimmed bool
	}{
		{name: "0a/old-a", when: old, isTrimmed: true},
		{name: "0a/old-d", when: old, isTrimmed: true},
		{name: "ff/oldexe-d/program.exe", when: old, isTrimmed: true},
		{name: "0a/recent-a", when: recent},
		{name: "0a/recent-d", when: recent},
		{name: "0a/notes.txt", when: old},
		{name: "trim.txt", when: old},
		{name: "README", when: old},
	}
	for _, file := range files {
		path := filepath.Join(cache, filepath.FromSlash(file.name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, 1<<10), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, touched := range []string{path, filepath.Dir(path)} {
			if err := os.Chtimes(touched, file.when, file.when); err != nil {
				t.Fatal(err)
			}
		}
	}
	runner := &pruneRunner{caches: f.home.Caches()}
	cfg := f.config(reap.Inventory{})
	cfg.Commands = runner
	cfg.Settings.CachesCapGB = 1.0 / (1 << 20)
	cfg.Line = busyLine{}

	// Act
	record := Sweep(context.Background(), cfg)

	// Assert
	for _, file := range files {
		_, err := os.Stat(filepath.Join(cache, filepath.FromSlash(file.name)))
		if isGone := os.IsNotExist(err); isGone != file.isTrimmed {
			t.Errorf("%s gone = %v, want %v", file.name, isGone, file.isTrimmed)
		}
	}
	if item, ok := has(record.Removed, cache); !ok || item.Bytes != 3<<10 {
		t.Errorf("removed = %+v, want the three entries unused for a day, 3 KB, from %s", record.Removed, cache)
	}
	if len(runner.ran) != 0 {
		t.Errorf("ran %q on a busy line, want no prune", runner.ran)
	}
	isSaid := false
	for _, note := range record.Notes {
		isSaid = isSaid || strings.Contains(note, "not trimmed further, as the machine's heavy line is not free")
	}
	if !isSaid {
		t.Errorf("notes = %q; want one saying why the caches stay over their cap", record.Notes)
	}
}

// The gate's home is outside the home and nobody trimmed it: on one machine it
// held 55 GB, 24.5 on the system drive and 30.3 in the Dev Drive folder a
// move by hand linked it into, and nothing showed it. The sweep measures
// each of its folders, links not followed, and keeps the size in its record,
// since walking it takes minutes, too long for goblins runtime to do.
func TestSweepMeasuresTheGateHomesFolders(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	root := t.TempDir()
	folders := []string{filepath.Join(root, "profile", ".no-mistakes"), filepath.Join(root, "devdrive", "no-mistakes")}
	for i, folder := range folders {
		path := filepath.Join(folder, "worktrees", "repo", "run", "file")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, (i+1)<<10), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := f.config(reap.Inventory{})
	cfg.GateHomes = folders

	// Act
	record := Sweep(context.Background(), cfg)
	unmeasured := Sweep(context.Background(), f.config(reap.Inventory{}))

	// Assert
	if record.Gate == nil || record.Gate.Bytes != 3<<10 || !slices.Equal(record.Gate.Folders, folders) || record.Gate.IsIncomplete {
		t.Errorf("gate = %+v, want 3 KB over %v", record.Gate, folders)
	}
	if unmeasured.Gate != nil {
		t.Errorf("gate = %+v for a sweep given no gate home, want none", unmeasured.Gate)
	}
}

// A home a build before bin set up keeps its build at its root, where its
// updates move the builds they replace aside: the sweep keeps that folder to
// the current build alone, as it keeps bin, and says what it freed there.
func TestSweepKeepsTheBuildsOfAHomeWhoseBuildIsAtItsRoot(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	builds := []struct {
		name, build string
		age         time.Duration
	}{
		{"goblins.exe", "build 4", 0},
		{"goblins.exe.3.update-old", "build 3", time.Hour},
		{"goblins.exe.2.update-old", "build 2", 2 * time.Hour},
		{"goblins.exe.1.update-old", "build 1", 3 * time.Hour},
	}
	for _, b := range builds {
		path := filepath.Join(f.home.Root, b.name)
		if err := os.WriteFile(path, []byte(b.build), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, f.now.Add(-b.age), f.now.Add(-b.age)); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	record := Sweep(context.Background(), f.config(reap.Inventory{}))

	// Assert
	for _, b := range builds {
		_, err := os.Stat(filepath.Join(f.home.Root, b.name))
		if gone := os.IsNotExist(err); gone != (b.build != "build 4") {
			t.Errorf("%s (%s) gone = %v, want every copy moved aside gone and the current build 4 kept", b.name, b.build, gone)
		}
	}
	if item, ok := has(record.Removed, f.home.Root); !ok || item.Bytes != int64(3*len("build 1")) {
		t.Errorf("removed = %+v, want the three copies moved aside from %s", record.Removed, f.home.Root)
	}
}

func TestRecordRoundTripsWithItsStrays(t *testing.T) {
	stateDir := t.TempDir()
	record := Record{Time: time.Now().UTC().Truncate(time.Second), Strays: []Item{{Kind: "worktree", Path: `C:\B`}, {Kind: "worktree", Path: `C:\a`}}, Removed: []Item{{Bytes: 3}, {Bytes: 4}}}
	if err := WriteRecord(stateDir, record); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRecord(stateDir)
	if err != nil || !got.Time.Equal(record.Time) || got.Freed() != 7 || len(got.Strays) != 2 {
		t.Errorf("ReadRecord = %+v, %v (freed %d)", got, err, got.Freed())
	}
}

// Under the clean mark the caches are trimmed to their tight cap, though they
// are under their own: Go's build cache first loses the entries unused for an
// hour rather than a day, which needs no turn of the heavy line, so a busy
// line still frees them. Over the clean mark the caches under their cap are
// left as they are. While a Go build or test runs, or the process list cannot
// say none does, Go's build cache is left out of the tight trim, its entries
// and its prune, since trimming it can break a running build (#2761).
func TestSweepUnderTheCleanMarkTrimsTheCachesToTheTightCap(t *testing.T) {
	goBuild := reap.Process{PID: 5150, Name: "go.exe", CommandLine: `go test ./...`}
	goBuildElsewhere := reap.Process{PID: 5151, Name: "go", CommandLine: `go build ./...`}
	for _, testCase := range []struct {
		name      string
		isTight   bool
		processes func(t *testing.T) []reap.Process
		isTrimmed bool
		wantNote  string
	}{
		{name: "tight", isTight: true, processes: func(t *testing.T) []reap.Process { return []reap.Process{selfProcess(t)} }, isTrimmed: true},
		{name: "not tight", processes: func(t *testing.T) []reap.Process { return []reap.Process{selfProcess(t)} }},
		{name: "tight while a Go build runs", isTight: true, processes: func(t *testing.T) []reap.Process { return []reap.Process{selfProcess(t), goBuild} }, wantNote: "as a Go build or test runs (pid 5150)"},
		{name: "tight while a Go build runs on Linux or macOS", isTight: true, processes: func(t *testing.T) []reap.Process { return []reap.Process{selfProcess(t), goBuildElsewhere} }, wantNote: "as a Go build or test runs (pid 5151)"},
		{name: "tight with a process list not proven read", isTight: true, processes: func(*testing.T) []reap.Process { return nil }, wantNote: "as whether a Go build or test runs, which trimming them can break, could not be read"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange: a megabyte entry Go last marked used three hours ago and a
			// module, under the caches' cap and over their tight cap, on a line free
			// for a prune.
			f := newSweepFixture(t)
			cache := filepath.Join(f.home.Caches(), "go-build")
			entry := filepath.Join(cache, "0a", "unused-a")
			writeFile(t, entry, string(make([]byte, 1<<20)))
			makeAged(t, cache, 3*time.Hour)
			writeFile(t, filepath.Join(f.home.Caches(), "go-mod", "example.com", "module@v1.0.0", "go.mod"), "module example.com/module\n")
			runner := &pruneRunner{caches: f.home.Caches()}
			cfg := f.config(reap.Inventory{Processes: testCase.processes(t)})
			cfg.Commands = runner
			cfg.Settings.CachesCapGB = 2.0 / 1024
			cfg.Settings.CachesTightCapGB = 0.5 / 1024
			cfg.Line = freeLine{}
			cfg.IsTight = testCase.isTight

			// Act
			record := Sweep(context.Background(), cfg)

			// Assert
			_, err := os.Stat(entry)
			if isGone := os.IsNotExist(err); isGone != testCase.isTrimmed {
				t.Fatalf("the entry unused for three hours gone = %v, want %v; removed %+v, notes %q", isGone, testCase.isTrimmed, record.Removed, record.Notes)
			}
			if item, ok := has(record.Removed, cache); testCase.isTrimmed && (!ok || item.Bytes != 1<<20 || !strings.Contains(item.Detail, "unused for an hour")) {
				t.Errorf("removed = %+v, want the megabyte Go left unused for an hour", record.Removed)
			}
			if len(runner.ran) != 0 {
				t.Errorf("ran %q, want no prune", runner.ran)
			}
			if notes := strings.Join(record.Notes, "\n"); testCase.wantNote != "" && !strings.Contains(notes, "Go's build and module caches were left out of the caches' trim, "+testCase.wantNote) {
				t.Errorf("notes = %q, want Go's build and module caches said left out %s", notes, testCase.wantNote)
			}
		})
	}
}

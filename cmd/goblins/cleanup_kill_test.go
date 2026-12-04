package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/lifecycle"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// killedTask is a native task in a home of the test's own whose terminal has
// ended: a project cloned from a bare origin and the task's worktree of it,
// beside a gate root of its own that holds no runs.
func killedTask(t *testing.T) (home.Home, state.TaskMeta) {
	t.Helper()
	t.Setenv("NM_HOME", t.TempDir())
	// git reports the canonical path of a checkout, so the task's paths are
	// built from the canonical temp root, not a short name or a link to it.
	root, err := fsx.Canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = dir
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	origin := filepath.Join(root, "origin.git")
	git(root, "init", "-q", "--bare", "--initial-branch=main", origin)
	project := filepath.Join(root, "app")
	git(root, "clone", "-q", origin, project)
	git(project, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "seed")
	git(project, "push", "-q", "origin", "HEAD:main")
	git(project, "remote", "set-head", "origin", "--auto")
	h := home.Home{Root: filepath.Join(root, "home"), State: filepath.Join(root, "home", "state"), Data: filepath.Join(root, "home", "data")}
	worktree := filepath.Join(h.Worktrees(), "app", "g1")
	for _, dir := range []string{h.State, h.Data, filepath.Dir(worktree)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git(project, "worktree", "add", "-q", "--detach", worktree, "origin/main")
	meta := state.TaskMeta{ID: "g1", Window: "native", Worktree: worktree, Project: project, Harness: "claude", Backend: "native", SpawnGen: "s1", TaskTmp: filepath.Join(h.State, "tasktmp", "g1")}
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	return h, meta
}

// keptMessage is a board message as the supervisor keeps it in a paused
// goblin's resume note.
const keptMessage = "Message from the Overlord, typed on the board: use the staging database"

// pausedWithKeptMessage records meta's goblin paused, with keptMessage kept
// for its resume.
func pausedWithKeptMessage(t *testing.T, h home.Home, meta state.TaskMeta) {
	t.Helper()
	if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: "pause-1", Action: "pause", Phase: "paused", ResumeNote: keptMessage, NoticeSent: true}); err != nil {
		t.Fatal(err)
	}
}

// toldCEO is what task's notify wakes tell the CEO.
func toldCEO(t *testing.T, h home.Home, task string) []string {
	t.Helper()
	pending, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	for _, record := range pending {
		if record.Kind == "notify" && record.Key == task {
			told = append(told, record.Detail)
		}
	}
	return told
}

// A goblins cleanup that retires a paused goblin before its resume runs hands each
// board message kept for that resume to the CEO with its words, and leaves
// none in its record. Before, the messages stayed in the paused record, which
// nothing reads once the task is retired (issue #1317).
func TestACleanupOfAPausedGoblinHandsItsKeptMessagesToTheCEO(t *testing.T) {
	// Arrange
	h, meta := killedTask(t)
	pausedWithKeptMessage(t, h, meta)

	// Act
	output, err := defaultCleanup(t.Context(), h, cleanupRequest{ID: meta.ID}, nil)

	// Assert
	if err != nil {
		t.Fatalf("the cleanup = %q, %v, want the task retired", output, err)
	}
	want := "message not delivered: g1 was retired by a cleanup while it was paused, so the resume the message was kept for never runs, so it is yours to relay or answer. The Overlord wrote: use the staging database"
	if told := toldCEO(t, h, meta.ID); len(told) != 1 || told[0] != want {
		t.Fatalf("the CEO was told %q, want %q once", told, want)
	}
	if record, err := state.ReadLifecycle(h.State, meta.ID); err != nil || record.ResumeNote != "" {
		t.Fatalf("the paused record after the cleanup = %+v, %v; want no message left in its note", record, err)
	}
}

// goblins kill of a paused goblin stops it before the resume its record keeps a
// board message for, so the stop hands the message to the CEO with its words
// before it writes its own record, and the cleanup inside the stop finds
// nothing more to hand on: the CEO is told once (issue #1317).
func TestAKillOfAPausedGoblinHandsItsKeptMessagesToTheCEOOnce(t *testing.T) {
	// Arrange
	h, meta := killedTask(t)
	pausedWithKeptMessage(t, h, meta)
	service := lifecycle.Service{StateDir: h.State, Operations: lifecycle.Operations{
		Stop: func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) { return nil, nil },
		Archive: func(ctx context.Context, meta state.TaskMeta, _ *state.Lifecycle) (lifecycle.Preservation, error) {
			_, err := defaultCleanup(ctx, h, cleanupRequest{ID: meta.ID}, nil)
			return lifecycle.Preservation{}, err
		},
		Notify: func(state.Lifecycle) error { return nil },
		HandOver: func(meta state.TaskMeta, prior state.Lifecycle) (bool, error) {
			return supervisor.HandOverReplacedNote(h.State, meta, prior)
		},
		HandOverEnded: func(meta state.TaskMeta, prior state.Lifecycle, action string) (bool, error) {
			return supervisor.HandOverEndedNote(h.State, meta, prior, action)
		},
	}}

	// Act
	record, err := service.Run(t.Context(), lifecycle.Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "kill-1", Action: "stop", Reason: "Requested by the CEO", IsWatched: true})

	// Assert
	if err != nil || record.Phase != "stopped" {
		t.Fatalf("the kill = phase %q, %v, want the task stopped\nproblems: %s", record.Phase, err, strings.Join(record.Problems, "; "))
	}
	want := "message not delivered: g1 was stopped while it was paused, so the resume the message was kept for never runs, so it is yours to relay or answer. The Overlord wrote: use the staging database"
	if told := toldCEO(t, h, meta.ID); len(told) != 1 || told[0] != want {
		t.Fatalf("the CEO was told %q, want %q once", told, want)
	}
}

// goblins kill stops its goblin and cleans it up in one process: the stop holds
// the task's lifecycle and record locks while its archive step runs the
// cleanup, which holds those same locks against every other command. The
// cleanup takes them as its caller's, and the kill archives the task.
func TestKillStillArchivesThroughItsOwnCleanup(t *testing.T) {
	// Arrange: the stop's own steps, with the production cleanup as its
	// archive step and nothing left running to stop.
	h, meta := killedTask(t)
	var heldDuringArchive []string
	service := lifecycle.Service{StateDir: h.State, Operations: lifecycle.Operations{
		Stop: func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) { return nil, nil },
		Archive: func(ctx context.Context, meta state.TaskMeta, _ *state.Lifecycle) (lifecycle.Preservation, error) {
			for _, name := range []string{state.LifecycleLockName(meta.ID), state.MetadataLockName(meta.ID)} {
				if lock.HeldByNamed(h.State, name, os.Getpid()) {
					heldDuringArchive = append(heldDuringArchive, name)
				}
			}
			_, err := defaultCleanup(ctx, h, cleanupRequest{ID: meta.ID}, nil)
			return lifecycle.Preservation{}, err
		},
		Notify: func(state.Lifecycle) error { return nil },
	}}

	// Act
	record, err := service.Run(context.Background(), lifecycle.Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "kill-1", Action: "stop", Reason: "Requested by the CEO", IsWatched: true})

	// Assert
	if err != nil || record.Phase != "stopped" {
		t.Fatalf("the kill = phase %q, %v, want the task stopped\nproblems: %s", record.Phase, err, strings.Join(record.Problems, "; "))
	}
	if len(heldDuringArchive) != 2 {
		t.Fatalf("the stop held %v while it archived, want the task's lifecycle and record locks, which is what the cleanup must run under", heldDuringArchive)
	}
	if _, err := state.ReadTaskMeta(h.State, meta.ID); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the task record after the kill: %v, want it retired", err)
	}
	if _, err := os.Stat(meta.Worktree); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the worktree after the kill: %v, want it returned", err)
	}
	for _, name := range []string{state.LifecycleLockName(meta.ID), state.MetadataLockName(meta.ID), state.CleanupLockName(meta.ID)} {
		if _, err := lock.ReadNamed(h.State, name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still held after the kill: %v", name, err)
		}
	}
}

// A lifecycle record that cannot be read holds no gate run a pause saved that
// anything can read, so goblins kill takes the run of the task's branch, aborts
// an open one after keeping its commits, writes a fresh record and retires the
// task. Before, the kill refused with the record's read error and the cleanup
// refused for the gate run it could not read, so no command retired the task
// (issue #2263).
func TestKillRetiresATaskWhoseLifecycleRecordCannotBeRead(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Fatal("sqlite3 is needed for the gate fixture")
	}
	for _, tc := range []struct {
		name      string
		isRunOpen bool
	}{
		{name: "with no gate run"},
		{name: "with an open gate run", isRunOpen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange: the task's worktree on its own branch, its lifecycle
			// record overwritten with something that is no record, and for an
			// open run a scratch gate whose run-1 on that branch is running and
			// whose stand-in no-mistakes ends the run it is asked to abort.
			h, meta := killedTask(t)
			git := func(dir string, args ...string) string {
				t.Helper()
				command := exec.Command("git", args...)
				command.Dir = dir
				output, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, output)
				}
				return strings.TrimSpace(string(output))
			}
			git(meta.Worktree, "switch", "-q", "-c", "fix/g1")
			head := git(meta.Worktree, "rev-parse", "HEAD")
			gateRoot := t.TempDir()
			t.Setenv("NM_HOME", gateRoot)
			t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())
			gateDatabase := filepath.Join(gateRoot, "state.sqlite")
			if tc.isRunOpen {
				schema := fmt.Sprintf(`CREATE TABLE repos(id TEXT,working_path TEXT);
CREATE TABLE runs(id TEXT,repo_id TEXT,branch TEXT,status TEXT,head_sha TEXT,last_pushed_sha TEXT,intent TEXT,worktree_dir TEXT,created_at INTEGER,submitted_head_sha TEXT,custody_returned_at INTEGER,review_approved_head_sha TEXT,pr_url TEXT,pr_state TEXT,ci_ready_at INTEGER,terminal_head_verified_at INTEGER);
INSERT INTO repos VALUES('repo-1','%s');
INSERT INTO runs(id,repo_id,branch,status,head_sha,last_pushed_sha,intent,worktree_dir,created_at) VALUES('run-1','repo-1','fix/g1','running','%s','','fix it','',1);`, strings.ReplaceAll(filepath.ToSlash(meta.Project), "'", "''"), head)
				if output, err := exec.Command("sqlite3", gateDatabase, schema).CombinedOutput(); err != nil {
					t.Fatalf("create gate fixture: %v %s", err, output)
				}
				git(meta.Project, "clone", "-q", "--bare", meta.Project, filepath.Join(gateRoot, "repos", "repo-1.git"))
				bin := t.TempDir()
				abort := "@sqlite3 \"%NM_HOME%\\state.sqlite\" \"UPDATE runs SET status='cancelled' WHERE id='%4'\"\r\n"
				if err := os.WriteFile(filepath.Join(bin, "no-mistakes.cmd"), []byte(abort), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			record := state.LifecyclePath(h.State, meta.ID)
			if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(record, []byte("not a lifecycle record"), 0o600); err != nil {
				t.Fatal(err)
			}

			// Act
			stopped, err := defaultTaskLifecycle(t.Context(), h, lifecycle.Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "kill-1", Action: "stop", Reason: "Requested by the CEO", IsWatched: true}, "")

			// Assert
			if err != nil || stopped.Phase != "stopped" {
				t.Fatalf("the kill = phase %q, %v, want the task retired\nproblems: %s", stopped.Phase, err, strings.Join(stopped.Problems, "; "))
			}
			if _, err := state.ReadTaskMeta(h.State, meta.ID); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the task record after the kill: %v, want it retired", err)
			}
			if fresh, err := state.ReadLifecycle(h.State, meta.ID); err != nil || fresh.Phase != "stopped" {
				t.Errorf("the lifecycle record after the kill = %+v, %v; want a fresh stopped record", fresh, err)
			}
			if !slices.ContainsFunc(stopped.Problems, func(problem string) bool { return strings.Contains(problem, "lifecycle record") }) {
				t.Errorf("the kill's problems %q do not say its lifecycle record could not be read", stopped.Problems)
			}
			if !tc.isRunOpen {
				return
			}
			status, err := exec.Command("sqlite3", gateDatabase, "SELECT status FROM runs WHERE id='run-1'").Output()
			if err != nil || strings.TrimSpace(string(status)) != "cancelled" {
				t.Errorf("run-1 after the kill = %q, %v; want it aborted", status, err)
			}
			if !slices.Contains(stopped.Stopped, "validation run run-1") || stopped.GateRun != "run-1" || stopped.GateHead != head {
				t.Errorf("the kill stopped %q with gate run %q at %q, want run-1 aborted at %s", stopped.Stopped, stopped.GateRun, stopped.GateHead, head)
			}
			git(meta.Project, "rev-parse", "--verify", "--quiet", "refs/heads/archive/pause-run-1-"+head)
		})
	}
}

// goblins cleanup reads the issues its task names through the production
// service, refusing while one is open and retiring the task with it kept open
// for a reason the status log records, while goblins kill, which stops work
// unfinished, reads none, so it retires a task whose issues cannot be read.
func TestCleanupChecksTheIssuesItsTaskNamesAndKillDoesNot(t *testing.T) {
	const issue = "acme/widgets#7"
	withOpenIssue := func(t *testing.T) (home.Home, state.TaskMeta) {
		t.Helper()
		h, meta := killedTask(t)
		writeFixtureFile(t, filepath.Join(h.Data, meta.ID, "brief.md"), "# Brief g1\n\n## Task\n\nFix https://github.com/acme/widgets/issues/7.\n")
		return h, meta
	}
	github := githubtest.Client(taskIssuesGitHub{states: map[string]string{issue: "open"}})

	t.Run("goblins cleanup refuses while the issue is open", func(t *testing.T) {
		// Arrange
		h, meta := withOpenIssue(t)

		// Act
		_, err := defaultCleanup(t.Context(), h, cleanupRequest{ID: meta.ID, ShouldCheckIssues: true}, github)

		// Assert
		if err == nil || !strings.Contains(err.Error(), "names the open issue(s) "+issue) {
			t.Fatalf("the cleanup = %v, want a refusal naming %s", err, issue)
		}
		if _, err := state.ReadTaskMeta(h.State, meta.ID); err != nil {
			t.Errorf("the task record after a refused cleanup: %v, want it kept", err)
		}
	})
	t.Run("goblins cleanup refuses while an issue only an added brief section names is open", func(t *testing.T) {
		// Arrange
		h, meta := killedTask(t)
		writeFixtureFile(t, filepath.Join(h.Data, meta.ID, "brief.md"), "# Brief g1\n\n## Task\n\nTidy the docs.\n\n## ADDED 2026-11-19 - the stats page\nIssue: https://github.com/acme/widgets/issues/7.\nThe other task (#185) adds a picker, so leave it.\n")

		// Act
		_, err := defaultCleanup(t.Context(), h, cleanupRequest{ID: meta.ID, ShouldCheckIssues: true}, github)

		// Assert
		if err == nil || !strings.Contains(err.Error(), "names the open issue(s) "+issue) {
			t.Fatalf("the cleanup = %v, want a refusal naming %s", err, issue)
		}
		if strings.Contains(err.Error(), "#185") {
			t.Errorf("the cleanup refusal %v names #185, a bare number in the added section's prose", err)
		}
		if _, err := state.ReadTaskMeta(h.State, meta.ID); err != nil {
			t.Errorf("the task record after a refused cleanup: %v, want it kept", err)
		}
	})
	t.Run("goblins cleanup retires the task with the issue kept open and records why", func(t *testing.T) {
		// Arrange
		h, meta := withOpenIssue(t)
		request := cleanupRequest{ID: meta.ID, ShouldCheckIssues: true, KeepOpen: []string{issue}, KeepReason: "task g2 carries it on"}

		// Act
		output, err := defaultCleanup(t.Context(), h, request, github)

		// Assert
		if err != nil {
			t.Fatalf("the cleanup = %q, %v, want the task retired", output, err)
		}
		status, err := state.TailStatus(h.State, meta.ID, 10)
		if err != nil || !slices.ContainsFunc(status, func(line string) bool {
			_, event := state.SplitStatus(line)
			return event == "issue-kept-open: "+issue+": task g2 carries it on"
		}) {
			t.Errorf("status = %q, %v; want the kept issue recorded with its reason", status, err)
		}
		if _, err := state.ReadTaskMeta(h.State, meta.ID); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the task record after the cleanup: %v, want it retired", err)
		}
	})
	t.Run("goblins kill retires a task whose issues cannot even be read", func(t *testing.T) {
		// Arrange: the brief the record names is a folder, so a kill that read
		// the task's issues would refuse there, before it could ask GitHub
		// anything.
		h, meta := killedTask(t)
		meta.Brief = t.TempDir()
		if err := state.WriteTaskMeta(h.State, meta); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())

		// Act
		record, err := defaultTaskLifecycle(t.Context(), h, lifecycle.Request{ID: meta.ID, Generation: meta.SpawnGen, Operation: "kill-1", Action: "stop", Reason: "Requested by the operator", IsWatched: true}, "")

		// Assert
		if err != nil || record.Phase != "stopped" {
			t.Fatalf("the kill = phase %q, %v, want the task retired\nproblems: %s", record.Phase, err, strings.Join(record.Problems, "; "))
		}
		if _, err := state.ReadTaskMeta(h.State, meta.ID); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the task record after the kill: %v, want it retired", err)
		}
	})
}

// A pause leaves its goblin's gate run running, so goblins cleanup, and the
// sweep's cleanup of a task it found, read the task's gate run before they
// change anything. A run that completed or was cancelled, as a landed or
// killed task's is, lets the task retire, while one still running, or a gate
// whose run cannot be verified, refuses with the task as it was (issue
// #2089). A paused task's run is the one its pause saved, read by its id
// whatever state the worktree is in, --force-archive and an empty folder's
// cleanup included. With no saved run, the run is read by the worktree's
// branch only while the folder is still a Git worktree, so a worktree gone,
// a folder no longer a Git worktree, or one whose .git file names a worktree
// record the project checkout no longer holds, retires its task unread. The
// branch is read beside a saved run too, so a goblin that ran again after its
// saved run ended, as after a resume or a failed pause, is refused while its
// newer run is open, and a saved run the gate no longer holds leaves the
// branch to name the run. While the folder names no branch, that branch is
// the saved run's own, as the kill reads it. A resumed goblin's saved run is read by its id as a
// paused one's is. A gate with no database names no run, as it names none to
// the stop, while a lifecycle record that cannot be read refuses as a gate
// that cannot be read does, naming the record and the kill that retires such a
// task (#2263). Every refusal of an open run names only goblins
// kill, which finds the run whatever state the worktree is in (#2246).
func TestCleanupReadsTheTaskBranchsGateRunBeforeRetiringIt(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Fatal("sqlite3 is needed for the gate fixture")
	}
	callers := []struct {
		name  string
		clean func(ctx context.Context, h home.Home, id string, forceArchive bool) (string, error)
	}{
		{name: "goblins cleanup", clean: func(ctx context.Context, h home.Home, id string, forceArchive bool) (string, error) {
			return defaultCleanup(ctx, h, cleanupRequest{ID: id, ForceArchive: forceArchive}, nil)
		}},
		{name: "goblins reap", clean: func(ctx context.Context, h home.Home, id string, forceArchive bool) (string, error) {
			return reapCleanup(ctx, h, &herdr.Client{Commands: execx.OSRunner{}, Session: herdrSession()}, id, forceArchive)
		}},
	}
	for _, caller := range callers {
		for _, tc := range []struct {
			name, status, head, phase, saved                                                                                          string
			want                                                                                                                      []string
			isForceArchive, isWorktreeGone, isNotAWorktree, isWorktreeRecordGone, isGateUnreadable, isGateMissing, isRecordUnreadable bool
		}{
			{name: "a completed run", status: "completed"},
			{name: "a cancelled run", status: "cancelled"},
			{name: "a run still open", status: "running", want: []string{"goblins kill g1"}},
			{name: "a gate whose run cannot be verified", status: "running", head: "not-a-commit", want: []string{"cannot be read"}},
			{name: "a force archive of a completed run", status: "completed", isForceArchive: true},
			{name: "a force archive of a run still open", status: "running", isForceArchive: true, want: []string{"goblins kill g1"}},
			{name: "a force archive of a gate whose run cannot be verified", status: "running", head: "not-a-commit", isForceArchive: true, want: []string{"cannot be read"}},
			{name: "a force archive of a task whose worktree is gone", status: "running", isForceArchive: true, isWorktreeGone: true},
			{name: "a force archive of a folder no longer a Git worktree", status: "running", isForceArchive: true, isNotAWorktree: true},
			{name: "an empty folder no longer a Git worktree", status: "running", isNotAWorktree: true},
			{name: "a force archive of a folder whose worktree record Git no longer holds", status: "running", isForceArchive: true, isWorktreeRecordGone: true},
			{name: "a paused task whose saved run completed", status: "completed", phase: "paused"},
			{name: "a paused task whose saved run is still open", status: "running", phase: "paused", want: []string{"goblins kill g1"}},
			{name: "a force archive of a paused task whose worktree is gone and whose saved run is open", status: "running", isForceArchive: true, isWorktreeGone: true, phase: "paused", want: []string{"goblins kill g1"}},
			{name: "a force archive of a paused task whose worktree is gone and whose saved run completed", status: "completed", isForceArchive: true, isWorktreeGone: true, phase: "paused"},
			{name: "a force archive of a paused task whose folder is no longer a Git worktree", status: "running", isForceArchive: true, isNotAWorktree: true, phase: "paused", want: []string{"goblins kill g1"}},
			{name: "a paused task whose empty folder is no longer a Git worktree", status: "running", isNotAWorktree: true, phase: "paused", want: []string{"goblins kill g1"}},
			{name: "a force archive of a paused task whose worktree is gone and whose gate cannot be read", isForceArchive: true, isWorktreeGone: true, phase: "paused", isGateUnreadable: true, want: []string{"cannot be read"}},
			{name: "a resumed task whose saved run completed and whose branch's newer run is open", status: "running", phase: "running", saved: "run-0", want: []string{"gate run run-1", "goblins kill g1"}},
			{name: "a failed pause whose saved run completed and whose branch's newer run is open", status: "running", phase: "failed", saved: "run-0", want: []string{"gate run run-1", "goblins kill g1"}},
			{name: "a force archive of a resumed task whose worktree is gone and whose saved run is open", status: "running", isForceArchive: true, isWorktreeGone: true, phase: "running", want: []string{"goblins kill g1"}},
			{name: "a resumed task whose empty folder is no longer a Git worktree and whose saved run is open", status: "running", isNotAWorktree: true, phase: "running", want: []string{"goblins kill g1"}},
			{name: "a paused task whose saved run the gate no longer holds and whose branch's run is open", status: "running", phase: "paused", saved: "run-9", want: []string{"gate run run-1", "goblins kill g1"}},
			{name: "a force archive of a failed pause whose worktree is gone, whose saved run completed and whose branch's newer run is open", status: "running", isForceArchive: true, isWorktreeGone: true, phase: "failed", saved: "run-0", want: []string{"gate run run-1", "goblins kill g1"}},
			{name: "a failed pause whose empty folder is no longer a Git worktree, whose saved run completed and whose branch's newer run is open", status: "running", isNotAWorktree: true, phase: "failed", saved: "run-0", want: []string{"gate run run-1", "goblins kill g1"}},
			{name: "a paused task whose gate holds no database", phase: "paused", isGateMissing: true},
			{name: "a force archive of a task whose lifecycle record cannot be read and whose worktree is gone", status: "running", isForceArchive: true, isWorktreeGone: true, isRecordUnreadable: true, want: []string{"lifecycle record", "goblins kill g1"}},
			{name: "a task whose lifecycle record cannot be read and whose run completed", status: "completed", isRecordUnreadable: true, want: []string{"lifecycle record", "goblins kill g1"}},
			{name: "a task whose lifecycle record cannot be read and whose run is open", status: "running", isRecordUnreadable: true, want: []string{"lifecycle record", "goblins kill g1"}},
		} {
			t.Run(caller.name+" of "+tc.name, func(t *testing.T) {
				// Arrange: the task's worktree on its own branch, whose
				// older completed run-0 and latest run-1 the scratch gate's
				// database holds, and for a paused or resumed task the run its
				// pause saved.
				h, meta := killedTask(t)
				git := func(args ...string) string {
					t.Helper()
					command := exec.Command("git", args...)
					command.Dir = meta.Worktree
					output, err := command.Output()
					if err != nil {
						t.Fatalf("git %v: %v", args, err)
					}
					return strings.TrimSpace(string(output))
				}
				git("switch", "-q", "-c", "fix/g1")
				head := tc.head
				if head == "" {
					head = git("rev-parse", "HEAD")
				}
				gateRoot := t.TempDir()
				t.Setenv("NM_HOME", gateRoot)
				gateDatabase := filepath.Join(gateRoot, "state.sqlite")
				switch {
				case tc.isGateMissing:
				case tc.isGateUnreadable:
					if err := os.WriteFile(gateDatabase, []byte("not a database"), 0o644); err != nil {
						t.Fatal(err)
					}
				default:
					schema := fmt.Sprintf(`CREATE TABLE repos(id TEXT,working_path TEXT);
CREATE TABLE runs(id TEXT,repo_id TEXT,branch TEXT,status TEXT,head_sha TEXT,last_pushed_sha TEXT,intent TEXT,worktree_dir TEXT,created_at INTEGER,submitted_head_sha TEXT,custody_returned_at INTEGER,review_approved_head_sha TEXT,pr_url TEXT,pr_state TEXT,ci_ready_at INTEGER,terminal_head_verified_at INTEGER);
INSERT INTO repos VALUES('repo-1','%s');
INSERT INTO runs(id,repo_id,branch,status,head_sha,last_pushed_sha,intent,worktree_dir,created_at) VALUES('run-0','repo-1','fix/g1','completed','%[3]s','','','',0);
INSERT INTO runs(id,repo_id,branch,status,head_sha,last_pushed_sha,intent,worktree_dir,created_at) VALUES('run-1','repo-1','fix/g1','%[2]s','%[3]s','','','',1);`, strings.ReplaceAll(filepath.ToSlash(meta.Project), "'", "''"), tc.status, head)
					if output, err := exec.Command("sqlite3", gateDatabase, schema).CombinedOutput(); err != nil {
						t.Fatalf("create gate fixture: %v %s", err, output)
					}
				}
				if tc.phase != "" {
					action, saved := "pause", tc.saved
					if tc.phase == "running" {
						action = "resume"
					}
					if saved == "" {
						saved = "run-1"
					}
					if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, RequestGeneration: meta.SpawnGen, Operation: action + "-1", Action: action, Phase: tc.phase, GateRun: saved, NoticeSent: true}); err != nil {
						t.Fatal(err)
					}
				}
				if tc.isRecordUnreadable {
					record := state.LifecyclePath(h.State, meta.ID)
					if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(record, []byte("not a lifecycle record"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				switch {
				case tc.isWorktreeGone:
					if err := os.RemoveAll(meta.Worktree); err != nil {
						t.Fatal(err)
					}
				case tc.isNotAWorktree:
					// The seed commit is empty, so the worktree holds only
					// its .git link, and without it the folder is empty.
					if err := os.Remove(filepath.Join(meta.Worktree, ".git")); err != nil {
						t.Fatal(err)
					}
				case tc.isWorktreeRecordGone:
					// The worktree keeps its .git file, while the record it
					// names under the project checkout's .git/worktrees goes.
					if err := os.RemoveAll(git("rev-parse", "--absolute-git-dir")); err != nil {
						t.Fatal(err)
					}
				}

				// Act
				output, err := caller.clean(t.Context(), h, meta.ID, tc.isForceArchive)

				// Assert
				_, metaErr := state.ReadTaskMeta(h.State, meta.ID)
				if tc.want == nil {
					if err != nil || !errors.Is(metaErr, os.ErrNotExist) {
						t.Fatalf("cleanup = %q, %v, task record %v; want the task retired", output, err, metaErr)
					}
					return
				}
				for _, want := range tc.want {
					if err == nil || !strings.Contains(err.Error(), want) || metaErr != nil {
						t.Fatalf("cleanup = %q, %v, task record %v; want it refused saying %q with the task kept", output, err, metaErr, want)
					}
				}
				if strings.Contains(err.Error(), "no-mistakes axi abort") {
					t.Errorf("cleanup = %v, want the refusal to name only goblins kill", err)
				}
				if _, err := os.Stat(meta.Worktree); !tc.isWorktreeGone && err != nil {
					t.Fatalf("worktree after a refused cleanup: %v, want it kept", err)
				}
			})
		}
	}
}

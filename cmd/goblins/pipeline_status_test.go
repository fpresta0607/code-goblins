package main

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/gatehome"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// A run's state reads from what the gate recorded, by the run or by the
// task's branch, while a command on that run holds the task's pipeline lock:
// it takes no lock and asks no daemon (#3216). A run of a branch none of the
// task's worktrees has checked out is not the task's, and is refused.
func TestPipelineStatusReadsTheRunTheGateRecordedWhileItsLockIsHeld(t *testing.T) {
	for _, test := range []struct {
		name      string
		args      []string
		isRefused bool
	}{
		{"by the run", []string{"--run", "run-2"}, false},
		{"by the task's branch", nil, false},
		{"a run of another task's branch", []string{"--run", "run-3"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			project := t.TempDir()
			worktree := filepath.Join(t.TempDir(), "cg-task")
			if output, err := exec.Command("git", "init", "--quiet", "--initial-branch", "fix/status", worktree).CombinedOutput(); err != nil {
				t.Fatalf("git init: %v %s", err, output)
			}
			if err := os.MkdirAll(h.State, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "cg-task", Project: project, Worktree: worktree}); err != nil {
				t.Fatal(err)
			}
			gateRoot := t.TempDir()
			t.Setenv(gatehome.Variable, gateRoot)
			database, err := sql.Open("sqlite", filepath.Join(gateRoot, "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			moved := time.Now().Add(-90 * time.Second).Unix()
			_, err = database.Exec(`CREATE TABLE repos(id TEXT,working_path TEXT);
CREATE TABLE runs(id TEXT,repo_id TEXT,branch TEXT,status TEXT,head_sha TEXT,last_pushed_sha TEXT,created_at INTEGER,submitted_head_sha TEXT,custody_returned_at INTEGER,review_approved_head_sha TEXT,pr_url TEXT,pr_state TEXT,ci_ready_at INTEGER,terminal_head_verified_at INTEGER);
CREATE TABLE step_results(run_id TEXT,step_name TEXT,step_order INTEGER,status TEXT,findings_json TEXT,started_at INTEGER,round_started_at INTEGER,last_activity_at INTEGER,last_activity TEXT,agent_pid INTEGER);
INSERT INTO runs(id,repo_id,branch,status,head_sha,created_at) VALUES('run-1','repo-1','fix/status','cancelled','aaa',1),('run-2','repo-1','fix/status','running','bbb',2),('run-3','repo-1','fix/other','running','ccc',3);
INSERT INTO step_results VALUES('run-1','review',1,'awaiting_approval','{"findings":[{"id":"older","action":"ask-user"}]}',1,1,1,'',0);
INSERT INTO step_results VALUES('run-2','rebase',0,'completed','{"findings":[{"id":"settled","action":"auto-fix"}]}',1,1,1,'',0);`)
			if err == nil {
				_, err = database.Exec(`INSERT INTO repos VALUES('repo-1',?)`, filepath.ToSlash(project))
			}
			if err == nil {
				_, err = database.Exec(`INSERT INTO step_results VALUES('run-2','review',1,'awaiting_approval',?,?,?,?,'waiting on
a decision',0)`, `{"findings":[{"id":"cache-race","action":"ask-user","severity":"warning","description":"two writers\nrace"},{"id":"a-note","action":"no-op","severity":"info","description":"a note"}]}`, moved, moved, moved)
			}
			if err := errors.Join(err, database.Close()); err != nil {
				t.Fatal(err)
			}
			heldByAnother(t, h.State, state.PipelineLockName("cg-task"))
			var stdout, stderr bytes.Buffer
			started := time.Now()

			// Act
			exit := runWithRuntime(append([]string{"pipeline", "status", "cg-task"}, test.args...), &stdout, &stderr, testCommandRuntimeForHome(h))

			// Assert
			if test.isRefused {
				if exit == 0 || !strings.Contains(stderr.String(), "branch fix/other is checked out in none of task cg-task's worktrees") || stdout.Len() != 0 {
					t.Fatalf("goblins pipeline status of another branch's run exited %d, printed %q and said %q; want it refused", exit, stdout.String(), stderr.String())
				}
				return
			}
			if took := time.Since(started); exit != 0 || took > 2*time.Second {
				t.Fatalf("goblins pipeline status exited %d after %s, want 0 within 2s; stderr: %s", exit, took, stderr.String())
			}
			want := "pipeline run run-2: running at bbb\n" +
				"  rebase: completed, moved "
			if got := stdout.String(); !strings.HasPrefix(got, want) ||
				!strings.Contains(got, "  review: awaiting_approval, moved 1m3") ||
				!strings.Contains(got, "ago: waiting on a decision\n    finding cache-race (ask-user, warning): two writers race\n") ||
				strings.Contains(got, "settled") || strings.Contains(got, "a-note") || strings.Contains(got, "older") {
				t.Fatalf("goblins pipeline status printed\n%s\nwant run-2's steps with the review's open finding on one line, and nothing of a completed step, a no-op or run-1", got)
			}
		})
	}
}

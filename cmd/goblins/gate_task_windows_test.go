package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
)

func TestAGateTaskRejectsUnboundRunAndOwnerEvidence(t *testing.T) {
	for _, name := range []string{"wrong run", "wrong repository", "wrong worktree", "duplicate record", "missing branch", "empty branch", "relative project", "unknown task", "wrong task project", "wrong task worktree", "unreadable task", "unreadable database", "unresolved home"} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			holder, earlier := "cg-example", []string(nil)
			if name == "unreadable task" {
				holder, earlier = "cg-example-child", []string{"cg-example"}
			}
			project, gateRoot, worktree := gateTaskFixture(t, holder, earlier...)
			writeGateSource(t, gateRoot, project, worktree, "feature")
			stateDir := filepath.Join(os.Getenv("GOBLINS_HOME"), "state")
			meta := state.TaskMeta{ID: "cg-example", Project: project, Worktree: filepath.Join(project, ".worktrees", "gb-cg-example")}
			runtime := standIn()
			var sql string
			switch name {
			case "wrong run":
				sql = `UPDATE runs SET id='another-run'`
			case "wrong repository":
				sql = `UPDATE repos SET id='other'; UPDATE runs SET repo_id='other'`
			case "wrong worktree":
				sql = `UPDATE runs SET worktree_dir='C:/different/worktree'`
			case "duplicate record":
				sql = `INSERT INTO runs SELECT * FROM runs`
			case "missing branch":
				sql = `UPDATE runs SET branch='missing'`
			case "empty branch":
				sql = `UPDATE runs SET branch=''`
			case "relative project":
				sql = `UPDATE repos SET working_path='relative-project'`
			case "wrong task project":
				meta.Project = t.TempDir()
			case "wrong task worktree":
				meta.Worktree = t.TempDir()
			case "unresolved home":
				runtime.resolveHome = func() (home.Home, error) { return home.Home{}, errors.New("home unavailable") }
			}
			if sql != "" {
				if output, err := exec.Command("sqlite3", filepath.Join(gateRoot, "state.sqlite"), sql).CombinedOutput(); err != nil {
					t.Fatalf("alter source: %s (%v)", output, err)
				}
			}
			if name == "unreadable database" {
				if err := os.WriteFile(filepath.Join(gateRoot, "state.sqlite"), []byte("not a database"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if name != "unknown task" {
				if err := state.WriteTaskMeta(stateDir, meta); err != nil {
					t.Fatal(err)
				}
			}
			if name == "unreadable task" {
				if err := state.WriteTaskMeta(stateDir, state.TaskMeta{ID: holder, Project: project, Worktree: filepath.Join(project, ".worktrees", "gb-"+holder)}); err != nil {
					t.Fatal(err)
				}
				held, err := holdExclusively(state.TaskMetaPath(stateDir, holder), time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				defer syscall.CloseHandle(held)
			}

			// Act
			task, err := gateTask(worktree, runtime)

			// Assert
			if task != "" || err == nil {
				t.Fatalf("task=%q, err=%v; want unknown ownership with its cause", task, err)
			}
		})
	}
}

// junctionedGateRun is a gate run whose gate home's worktrees\repo is a
// junction to a folder elsewhere, as one moved to a Dev Drive is, with its
// owner cg-example recorded and NM_HOME naming the gate home. It returns the
// run's folder spelled through the junction and spelled at its target, where
// no state database lies two folders up.
func junctionedGateRun(t *testing.T) (throughJunction, atTarget string) {
	t.Helper()
	elsewhere := t.TempDir()
	project, gateRoot, worktree := gateTaskFixtureThrough(t, filepath.Join(elsewhere, "worktrees", "repo"), "cg-example")
	t.Setenv("NM_HOME", gateRoot)
	if err := state.WriteTaskMeta(filepath.Join(os.Getenv("GOBLINS_HOME"), "state"), state.TaskMeta{ID: "cg-example", Project: project, Worktree: filepath.Join(project, ".worktrees", "gb-cg-example")}); err != nil {
		t.Fatal(err)
	}
	writeGateSource(t, gateRoot, project, worktree, "feature")
	return worktree, filepath.Join(elsewhere, "worktrees", "repo", "run")
}

// A junctioned gate run reads its run from the gate home's own state
// database, by either spelling of its folder (#2279).
func TestAGateRunBehindAJunctionNamesItsOwner(t *testing.T) {
	for _, isAtTarget := range []bool{false, true} {
		t.Run(map[bool]string{false: "through the junction", true: "at the junction's target"}[isAtTarget], func(t *testing.T) {
			// Arrange
			worktree, target := junctionedGateRun(t)
			if isAtTarget {
				worktree = target
			}

			// Act
			task, err := gateTask(worktree, standIn())

			// Assert
			if task != "cg-example" || err != nil {
				t.Fatalf("task=%q, err=%v; want cg-example from the gate home's own state database", task, err)
			}
		})
	}
}

// goblins gate test in a junctioned gate run whose folder is spelled at the
// junction's target names its task in its report and its turn (#2279).
func TestGateTestInAJunctionedGateRunNamesItsTask(t *testing.T) {
	// Arrange
	_, target := junctionedGateRun(t)
	t.Chdir(target)
	runtime := standIn()
	var turns bytes.Buffer
	runtime.gateRun = func(command []string, _ string, _ []string, stdout, stderr io.Writer) (int, error) {
		if command[1] == "test" {
			if exit := runGateTurns(&turns, stderr, plenty); exit != 0 {
				t.Errorf("turns exited %d", exit)
			}
		}
		return 0, nil
	}

	// Act
	var stdout, stderr bytes.Buffer
	exit := gateTestWith(runtime, &stdout, &stderr)

	// Assert
	report, _ := lastReport(t)
	if exit != 0 || report.Task != "cg-example" || !strings.Contains(turns.String(), ", task cg-example (pid ") || stderr.Len() != 0 {
		t.Fatalf("exit=%d, task=%q, turns=%q, stderr=%q; want the run named for cg-example", exit, report.Task, turns.String(), stderr.String())
	}
}

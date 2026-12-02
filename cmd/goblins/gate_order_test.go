package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// taskHome gives the test a fleet home whose backlog says backlog, and returns
// its data folder.
func taskHome(t *testing.T, backlog string) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("GOBLINS_HOME", root)
	t.Setenv("GOBLINS_STATE_OVERRIDE", "")
	t.Setenv("NO_MISTAKES_GATE", "")
	data := filepath.Join(root, "data")
	for _, dir := range []string{data, filepath.Join(root, "state")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(data, "backlog.md"), []byte(backlog), 0o644); err != nil {
		t.Fatal(err)
	}
	return data
}

// inLine waits until the runs waiting in slots pass ok, for at most a minute,
// and returns them.
func inLine(t *testing.T, slots, what string, ok func(waiting []verify.Standing) bool) []verify.Standing {
	t.Helper()
	var waiting []verify.Standing
	eventually(t, what, func() bool {
		var err error
		_, waiting, err = verify.Line(slots)
		return err == nil && ok(waiting)
	})
	return waiting
}

// taskGate gives the test a gate run of task cg-example, in a project that
// requires no test environment, under a home whose backlog says backlog. It
// returns the project, the run's managed checkout, where the test now stands,
// and its Test comparison.
func taskGate(t *testing.T, backlog string) (project, managed, comparison string) {
	t.Helper()
	project, gateRoot, worktree := gateTaskFixture(t, "cg-example")
	comparison = writeGateSource(t, gateRoot, project, worktree, "feature")
	t.Setenv("NM_HOME", gateRoot)
	data := taskHome(t, backlog)
	meta := state.TaskMeta{ID: "cg-example", Project: project, Worktree: filepath.Join(project, ".worktrees", "gb-cg-example")}
	if err := state.WriteTaskMeta(filepath.Join(filepath.Dir(data), "state"), meta); err != nil {
		t.Fatal(err)
	}
	return project, worktree, comparison
}

// recordInGate changes the gate's record of its runs with sql.
func recordInGate(t *testing.T, sql string) {
	t.Helper()
	if output, err := exec.Command("sqlite3", filepath.Join(os.Getenv("NM_HOME"), "state.sqlite"), sql).CombinedOutput(); err != nil {
		t.Fatalf("change the gate's record: %s (%v)", output, err)
	}
}

// A gate's Test step stands by its own run's task in either of that run's
// checkouts: a base clone's folder names no task, and the daemon's environment
// can name another goblin's. What became of the checkout's origin or head, or a
// wrapper that gives no comparison, costs it nothing, since a changed local
// origin must never touch a project that requires no test environment. By the
// line's documented order a Test step with no task passes an ops-root one that
// asked first, which a step read as having no task, or as the production defect
// its environment names, never lets it do.
func TestAGateTestStepStandsByItsRunsTaskInEitherCheckout(t *testing.T) {
	const backlog = "## Queued\n\n" +
		"- [ ] cg-example - The run's task (repo: demo) (kind: ship) (priority: " + supervisor.RootPriority + ")\n" +
		"- [ ] cg-inherited - Another goblin's task (repo: demo) (kind: ship) (priority: production-defect)\n"
	for _, location := range []string{"managed", "base clone"} {
		for _, source := range []string{"verified source", "changed project origin", "moved managed head", "no comparison"} {
			t.Run(location+"/"+source, func(t *testing.T) {
				// Arrange
				project, managed, comparison := taskGate(t, backlog)
				if location == "base clone" {
					base := filepath.Join(t.TempDir(), "base")
					if output, err := exec.Command("git", "clone", "--quiet", "--shared", managed, base).CombinedOutput(); err != nil {
						t.Fatalf("clone the run's base: %s (%v)", output, err)
					}
					t.Chdir(base)
				}
				step := []string{"--as", "the run's Test step", "--gate-run", "run", "--test-comparison-sha", comparison}
				switch source {
				case "changed project origin":
					if output, err := exec.Command("git", "-C", project, "remote", "set-url", "origin", "git@example.invalid:renamed/project.git").CombinedOutput(); err != nil {
						t.Fatalf("change the project's origin: %s (%v)", output, err)
					}
				case "moved managed head":
					recordInGate(t, "UPDATE runs SET head_sha='"+strings.Repeat("1", len(comparison))+"'")
				case "no comparison":
					step = step[:4]
				}
				slots := turnLine(t)
				t.Setenv("GOBLINS_TASK_ID", "cg-inherited")
				marks := commandFolder(t)
				lineRun := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Limit: time.Minute, Poll: 10 * time.Millisecond}
				holding := lineRun
				holding.Who = "the holder"
				holder, err := holding.Wait(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				defer holder.Release()
				var stdout, stderr lockedBuffer
				stepEnded := make(chan int, 1)
				go func() {
					stepEnded <- gateTurn(turnRuntime(), &stdout, &stderr, append(step, turnCommand(marks, "step", 0, false)...)...)
				}()
				inLine(t, slots, "the run's Test step waits", func(waiting []verify.Standing) bool { return len(waiting) == 1 })
				noTask := lineRun
				noTask.Who = "a Test step with no task"
				noTask.IsTestStep = true
				passed := make(chan error, 1)
				go func() {
					turn, err := noTask.Wait(context.Background())
					passed <- errors.Join(err, turn.Release())
				}()

				// Act
				waiting := inLine(t, slots, "the Test step with no task stands first", func(waiting []verify.Standing) bool {
					return len(waiting) == 2 && waiting[0].Who == noTask.Who
				})
				if err := holder.Release(); err != nil {
					t.Fatal(err)
				}

				// Assert
				if want := "no task priority goes ahead of task priority " + supervisor.RootPriority; waiting[1].Behind != want {
					t.Errorf("the run's Test step stands behind for %q; want %q", waiting[1].Behind, want)
				}
				if want := ", task cg-example"; !strings.HasSuffix(waiting[1].Who, want) {
					t.Errorf("the run's Test step goes by %q; want a name ending %q", waiting[1].Who, want)
				}
				if err := <-passed; err != nil {
					t.Errorf("the Test step with no task: %v", err)
				}
				select {
				case exit := <-stepEnded:
					if exit != 0 {
						t.Errorf("the run's Test step exited %d; stderr=%q", exit, stderr.String())
					}
				case <-time.After(time.Minute):
					t.Fatalf("the run's Test step had not ended a minute after its turn came; stderr=%q", stderr.String())
				}
			})
		}
	}
}

// A run that names its gate run takes the task that owns the run's recorded
// checkout, whatever folder it stands in. A record that cannot be read gives no
// task, least of all the one the environment names, and a run that names no
// gate run keeps the one its own folder says.
func TestAGateTurnTakesItsTaskFromItsRunsRecord(t *testing.T) {
	for name, test := range map[string]struct {
		runID, record, want string
		isUnread            bool
	}{
		"a folder that is no checkout of the run": {runID: "run", want: "cg-example"},
		"a run the gate does not know":            {runID: "unknown", isUnread: true},
		"a record outside the gate's worktrees":   {runID: "run", record: "UPDATE runs SET worktree_dir='C:/different/worktree'", isUnread: true},
		"no gate run":                             {want: "cg-inherited"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			taskGate(t, "")
			t.Setenv("GOBLINS_TASK_ID", "cg-inherited")
			if test.record != "" {
				recordInGate(t, test.record)
			}

			// Act
			task, err := gateTurnTask(t.Context(), t.TempDir(), test.runID, defaultCommandRuntime())

			// Assert
			if task != test.want || (err != nil) != test.isUnread {
				t.Errorf("task=%q, err=%v; want task %q, unread=%v", task, err, test.want, test.isUnread)
			}
		})
	}
}

// Every command that takes a turn for a task takes its task's priority with
// it: each here is of a priority under a run with no task, so that run passes
// it, and the command still ends once the line reaches it.
func TestEveryTurnOfATaskStandsByItsPriority(t *testing.T) {
	const row = "## Queued\n\n- [ ] %s - A task (repo: demo) (kind: ship) (priority: 2)\n"
	for name, arrange := range map[string]func(t *testing.T) (slots string, run func(stdout, stderr io.Writer) int){
		"goblins gate test": func(t *testing.T) (string, func(stdout, stderr io.Writer) int) {
			t.Chdir(testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"}))
			taskHome(t, strings.Replace(row, "%s", "cg-example", 1))
			t.Setenv(verify.TurnVariable, "")
			t.Setenv("GOBLINS_TASK_ID", "cg-example")
			return filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots"), func(stdout, stderr io.Writer) int { return gateTestWith(standIn(), stdout, stderr) }
		},
		"goblins gate prepush": func(t *testing.T) (string, func(stdout, stderr io.Writer) int) {
			t.Chdir(prepushModule(t))
			taskHome(t, strings.Replace(row, "%s", "cg-example", 1))
			t.Setenv(verify.TurnVariable, "")
			t.Setenv("GOBLINS_TASK_ID", "cg-example")
			runtime := turnRuntime()
			runtime.gateDisk = roomy
			runtime.pushRun = func(context.Context, []string, string, []string, io.Writer, io.Writer) (int, error) { return 0, nil }
			return filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots"), func(stdout, stderr io.Writer) int { return gatePrepushWith(runtime, stdout, stderr) }
		},
		"goblins verify": func(t *testing.T) (string, func(stdout, stderr io.Writer) int) {
			runtime, _ := measuredTask(t, `"verification": {"fast": [["git", "version"]]}`)
			h, err := runtime.resolveHome()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(h.Data, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(strings.Replace(row, "%s", "t1", 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(os.Getenv("GOBLINS_VERIFY_DIR"), "slots"), func(stdout, stderr io.Writer) int {
				return runWithRuntime([]string{"verify", "t1"}, stdout, stderr, runtime)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			slots, run := arrange(t)
			lineRun := verify.Admission{Dir: slots, Available: func() (uint64, error) { return 16 << 30, nil }, Limit: time.Minute, Poll: 10 * time.Millisecond}
			holding := lineRun
			holding.Who = "the holder"
			holder, err := holding.Wait(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Release()
			var stdout, stderr lockedBuffer
			exited := make(chan int, 1)
			go func() { exited <- run(&stdout, &stderr) }()
			inLine(t, slots, "the task's run waits", func(waiting []verify.Standing) bool { return len(waiting) == 1 })
			noTask := lineRun
			noTask.Who = "a run with no task"
			passed := make(chan error, 1)
			go func() {
				turn, err := noTask.Wait(context.Background())
				passed <- errors.Join(err, turn.Release())
			}()

			// Act
			waiting := inLine(t, slots, "the run with no task stands first", func(waiting []verify.Standing) bool {
				return len(waiting) == 2 && waiting[0].Who == noTask.Who
			})
			if err := holder.Release(); err != nil {
				t.Fatal(err)
			}

			// Assert
			if want := "no task priority goes ahead of task priority 2"; waiting[1].Behind != want {
				t.Errorf("the task's run stands behind for %q; want %q", waiting[1].Behind, want)
			}
			if err := <-passed; err != nil {
				t.Errorf("the run with no task: %v", err)
			}
			select {
			case exit := <-exited:
				if exit != 0 {
					t.Errorf("the task's run exited %d; stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
				}
			case <-time.After(time.Minute):
				t.Fatalf("the task's run had not ended a minute after its turn came; stdout=%q stderr=%q", stdout.String(), stderr.String())
			}
		})
	}
}

// A task's priority is what its backlog row says, wherever the row stands.
// What names none leaves the run the place of a run with no task.
func TestTaskPriorityIsWhatTheBacklogRowSays(t *testing.T) {
	const backlog = "## Queued\n\n" +
		"- [ ] cg-queued - A task (repo: demo) (priority: 2)\n" +
		"- [ ] cg-defect - A task (repo: demo) (priority: production-defect)\n" +
		"- [ ] cg-plain - A task (repo: demo)\n" +
		"- [ ] cg-held - A task (repo: demo) (hold-kind: parked) (priority: 3)\n\n" +
		"## Parked\n\n- [ ] cg-parked - A task (repo: demo) (priority: 1)\n"
	for task, want := range map[string]string{"cg-queued": "2", "cg-defect": "production-defect", "cg-plain": "", "cg-held": "3", "cg-parked": "1", "cg-no-row": "", "": ""} {
		t.Run(task, func(t *testing.T) {
			// Arrange
			taskHome(t, backlog)
			var says bytes.Buffer

			// Act
			priority := taskPriority("goblins gate turn", task, &says, defaultCommandRuntime())

			// Assert
			if priority != want || says.Len() != 0 {
				t.Errorf("taskPriority(%q) = %q and said %q; want %q and nothing said", task, priority, says.String(), want)
			}
		})
	}
}

// A run whose priority cannot be read still stands in line, and says so.
func TestTaskPrioritySaysWhenItCannotBeRead(t *testing.T) {
	for name, runtime := range map[string]func(t *testing.T) commandRuntime{
		"an unreadable backlog": func(t *testing.T) commandRuntime {
			data := taskHome(t, "")
			if err := os.Remove(filepath.Join(data, "backlog.md")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(data, "backlog.md"), 0o755); err != nil {
				t.Fatal(err)
			}
			return defaultCommandRuntime()
		},
		"no home": func(*testing.T) commandRuntime {
			runtime := defaultCommandRuntime()
			runtime.resolveHome = func() (home.Home, error) { return home.Home{}, os.ErrNotExist }
			return runtime
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			var says bytes.Buffer

			// Act
			priority := taskPriority("goblins gate turn", "cg-example", &says, runtime(t))

			// Assert
			if priority != "" || !strings.HasPrefix(says.String(), "goblins gate turn: its task's priority cannot be read, so it takes a place in line as a run with no task: ") {
				t.Errorf("taskPriority = %q and said %q; want none, and why under the run's own name", priority, says.String())
			}
		})
	}
}

// A gate's own check, goblins gate lint or goblins gate test run as the gate's
// step in its run's checkout, goes ahead of a goblin's own turn that asked
// before it, as a gate's Test step does: on 2026-12-01 a code-goblins gate's
// Lint step waited over 14 minutes behind two goblins' own turns (#2573). The
// same command that a gate's agent runs there, or a goblin runs in its own
// worktree, keeps its place behind that turn.
func TestAGatesOwnCheckGoesAheadOfAGoblinsOwnTurn(t *testing.T) {
	for _, test := range []struct {
		name      string
		check     string
		agent     string
		isOwn     bool
		wantAhead bool
	}{
		{name: "the gate's lint step", check: "lint", wantAhead: true},
		{name: "the gate's test step", check: "test", wantAhead: true},
		{name: "a gate agent's lint", check: "lint", agent: "1"},
		{name: "a goblin's own lint", check: "lint", isOwn: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			project, _, _ := taskGate(t, "## Queued\n\n- [ ] cg-example - The run's task (repo: demo) (kind: ship)\n")
			if test.isOwn {
				t.Chdir(filepath.Join(project, ".worktrees", "gb-cg-example"))
			}
			slots := turnLine(t)
			t.Setenv(gateAgentVariable, test.agent)
			holder := holdTheTurn(t)
			goblin := verify.Admission{Dir: slots, Floor: 4 << 30, Available: func() (uint64, error) { return 64 << 30, nil }, Who: "a goblin's own turn", Budget: time.Hour, Limit: time.Minute, Poll: 10 * time.Millisecond}
			goblinEnded := make(chan error, 1)
			go func() {
				turn, err := goblin.Wait(context.Background())
				goblinEnded <- errors.Join(err, turn.Release())
			}()
			inLine(t, slots, "the goblin's own turn waits", func(waiting []verify.Standing) bool { return len(waiting) == 1 })
			var stdout, stderr lockedBuffer
			checkEnded := make(chan int, 1)
			go func() {
				checkEnded <- runWithRuntime([]string{"gate", test.check}, &stdout, &stderr, standIn())
			}()

			// Act
			// A card being written stands unnamed for a moment, so the check
			// is in line once its own card, which names its level, is.
			waiting := inLine(t, slots, "the check waits behind the holder", func(waiting []verify.Standing) bool {
				return len(waiting) == 2 && slices.ContainsFunc(waiting, func(run verify.Standing) bool { return strings.Contains(run.Who, " level, in ") })
			})

			// Assert
			if isAhead := waiting[0].Who != goblin.Who; isAhead != test.wantAhead || waiting[0].IsTestStep != test.wantAhead {
				t.Errorf("the line waits as %+v; want the check ahead of the goblin's own turn as a gate's Test step: %t", waiting, test.wantAhead)
			}
			if err := holder.Release(); err != nil {
				t.Fatal(err)
			}
			for _, ended := range []func() bool{
				func() bool { return <-checkEnded == 0 },
				func() bool { return <-goblinEnded == nil },
			} {
				if !ended() {
					t.Errorf("a run in line did not end well: stdout=%s stderr=%s", stdout.String(), stderr.String())
				}
			}
		})
	}
}

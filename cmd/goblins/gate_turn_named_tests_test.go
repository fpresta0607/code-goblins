package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	projectcfg "github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// everyTestInCI is what goblins gate turn says to a goblin whose project's
// CI runs every test.
const everyTestInCI = "goblins gate turn: code-goblins's CI runs every test, its browser suite too, on each pull request, so this run repeats CI: run the named tests of your change, which need no turn, and leave goblins gate test and the browser suite to CI\n"

// ciTask gives the test a home in which task cg-ci of the given mode works
// on the project code-goblins, whose record is record, or which has none
// when record is empty, and names the task in this terminal as its goblin's
// pane does.
func ciTask(t *testing.T, mode, record string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("GOBLINS_HOME", root)
	t.Setenv("GOBLINS_STATE_OVERRIDE", "")
	t.Setenv("GOBLINS_TASK_ID", "cg-ci")
	t.Setenv("NO_MISTAKES_GATE", "")
	checkout := filepath.Join(t.TempDir(), "code-goblins")
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(filepath.Join(root, "state"), state.TaskMeta{ID: "cg-ci", Project: checkout, Worktree: t.TempDir(), Mode: mode}); err != nil {
		t.Fatal(err)
	}
	if record == "" {
		return
	}
	path := projectcfg.Path(filepath.Join(root, "data"), "code-goblins")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A no-mistakes goblin of a project whose CI runs every test is told so once
// as its own run of goblins gate test or a browser suite starts, and that the
// named tests of its change need no turn, and the run goes on as asked. A
// named test, a gate's run, another mode and a project whose record says
// nothing of it are told nothing, and a record that cannot be read is said
// (#3066).
func TestGateTurnTellsAGoblinWhoseProjectsCIRunsEveryTestToRunNamedTests(t *testing.T) {
	const ciRecord = `{"project": "code-goblins", "verification": {"ci_runs_every_test": true}}`
	for _, test := range []struct {
		name    string
		mode    string
		record  string
		gate    string
		command []string
		want    string
	}{
		{name: "goblins gate test", mode: "no-mistakes", record: ciRecord, command: []string{`C:\dev\code-goblins\bin\goblins.exe`, "gate", "test", "--level", "full"}, want: everyTestInCI},
		{name: "the browser suite in a shell", mode: "no-mistakes", record: ciRecord, command: []string{"powershell", "-Command", "cd frontend; npx playwright test"}, want: everyTestInCI},
		{name: "the browser suite's script", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser"}, want: everyTestInCI},
		{name: "a named test", mode: "no-mistakes", record: ciRecord, command: []string{"go", "test", "-run", "TestGateLint", "./cmd/goblins"}},
		{name: "a direct-PR goblin", mode: "direct-PR", record: ciRecord, command: []string{"goblins", "gate", "test"}},
		{name: "a project whose record says nothing of CI", mode: "no-mistakes", record: `{"project": "code-goblins"}`, command: []string{"goblins", "gate", "test"}},
		{name: "a project with no record", mode: "no-mistakes", command: []string{"goblins", "gate", "test"}},
		{name: "under a gate", mode: "no-mistakes", record: ciRecord, gate: "1", command: []string{"goblins", "gate", "test"}},
		{name: "a record that cannot be read", mode: "no-mistakes", record: `{"project": "code-goblins", "verification": {"ci_runs_every_test": "yes"}}`, command: []string{"goblins", "gate", "test"}, want: "goblins gate turn: cannot tell whether the CI of task cg-ci's project runs every test: project manifest: json: cannot unmarshal string into Go struct field "},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			turnLine(t)
			ciTask(t, test.mode, test.record)
			t.Setenv("NO_MISTAKES_GATE", test.gate)
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(turnRuntime(), &stdout, &stderr, append([]string{"--", os.Args[0], gateTurnTestArguments}, test.command...)...)

			// Assert
			if exit != 0 || !strings.Contains(stdout.String(), strconv.Quote(test.command[len(test.command)-1])) {
				t.Errorf("exit = %d, stdout = %q; want 0 after the command ran as asked", exit, stdout.String())
			}
			if test.want == "" && stderr.String() != "" || test.want != "" && strings.Count(stderr.String(), test.want) != 1 {
				t.Errorf("stderr = %q; want %q once", stderr.String(), test.want)
			}
		})
	}
}

// A run started detached is told once, by the goblins gate turn its goblin
// waits on, and not again in the run's log.
func TestGateTurnDetachTellsAGoblinWhoseProjectsCIRunsEveryTestOnce(t *testing.T) {
	// Arrange
	turnLine(t)
	ciTask(t, "no-mistakes", `{"project": "code-goblins", "verification": {"ci_runs_every_test": true}}`)
	log := filepath.Join(t.TempDir(), "run.log")
	runtime := turnRuntime()
	runtime.gateTurnSelf = []string{os.Args[0], gateTurnTestWrapper}
	var stdout, stderr lockedBuffer

	// Act
	exit := gateTurn(runtime, &stdout, &stderr, "--detach", log, "--", os.Args[0], gateTurnTestArguments, "goblins", "gate", "test")

	// Assert
	if exit != 0 || stderr.String() != everyTestInCI {
		t.Fatalf("exit = %d, stderr = %q; want 0 and %q", exit, stderr.String(), everyTestInCI)
	}
	data, err := os.ReadFile(log + ".pid")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("the pid file holds %q: %v", data, err)
	}
	endAtCleanup(t, pid)
	eventually(t, "the detached run says how it ended", func() bool {
		data, _ := os.ReadFile(log)
		return strings.Contains(string(data), "goblins gate turn: the detached run ended with exit 0 after ")
	})
	// The detached run reads neither the task nor the record: a line of either
	// kind, told or unreadable, would say "runs every test".
	if data, _ := os.ReadFile(log); strings.Contains(string(data), "runs every test") {
		t.Errorf("log = %q; want the goblin told only once, by the run it started", data)
	}
}

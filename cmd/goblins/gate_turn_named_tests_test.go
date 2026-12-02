package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	projectcfg "github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// everyTestInCI is what goblins gate turn says to a goblin whose project's
// CI runs every test.
const everyTestInCI = "goblins gate turn: code-goblins's CI runs every test, its browser suite too, on each pull request, so this run repeats CI: run the named tests of your change, which need no turn, and leave goblins gate test and the browser suite to CI\n"

// ciRecord is the record of a project whose CI runs every test.
const ciRecord = `{"project": "code-goblins", "verification": {"ci_runs_every_test": true}}`

// ciTask gives the test a home in which task cg-ci of the given mode works
// on the project code-goblins, whose record is record, or which has none
// when record is empty, and names the task in this terminal as its goblin's
// pane does. With parentMode set, cg-ci is a helper of task cg, of that mode.
func ciTask(t *testing.T, mode, parentMode, record string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("GOBLINS_HOME", root)
	t.Setenv("GOBLINS_STATE_OVERRIDE", "")
	t.Setenv("GOBLINS_TASK_ID", "cg-ci")
	t.Setenv("NO_MISTAKES_GATE", "")
	checkout := filepath.Join(t.TempDir(), "code-goblins")
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	task := state.TaskMeta{ID: "cg-ci", Project: checkout, Worktree: t.TempDir(), Mode: mode}
	if parentMode != "" {
		if err := state.WriteTaskMeta(stateDir, state.TaskMeta{ID: "cg", Project: checkout, Worktree: t.TempDir(), Mode: parentMode}); err != nil {
			t.Fatal(err)
		}
		task.Parent = "cg"
	}
	if err := state.WriteTaskMeta(stateDir, task); err != nil {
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
// as its own run of goblins gate test or a whole browser suite starts, and
// that the named tests of its change need no turn, and the run goes on as
// asked, and so is a helper of such a goblin. A browser suite given only
// options, their values or a redirect is the whole suite. A named test, a
// browser suite given a test file or a -g or --grep filter, a gate's run,
// another mode and a project whose record says nothing of it are told
// nothing, and a record that cannot be read is said to a goblin it could
// have told (#3066).
func TestGateTurnTellsAGoblinWhoseProjectsCIRunsEveryTestToRunNamedTests(t *testing.T) {
	const unreadableRecord = `{"project": "code-goblins", "verification": {"ci_runs_every_test": "yes"}}`
	for _, test := range []struct {
		name       string
		mode       string
		parentMode string
		record     string
		gate       string
		command    []string
		want       string
	}{
		{name: "goblins gate test", mode: "no-mistakes", record: ciRecord, command: []string{`C:\dev\code-goblins\bin\goblins.exe`, "gate", "test", "--level", "full"}, want: everyTestInCI},
		{name: "the browser suite in a shell", mode: "no-mistakes", record: ciRecord, command: []string{"powershell", "-Command", "cd frontend; npx playwright test"}, want: everyTestInCI},
		{name: "the browser suite's script", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser"}, want: everyTestInCI},
		{name: "the browser suite with options before another command", mode: "no-mistakes", record: ciRecord, command: []string{"powershell", "-Command", "npx playwright test --reporter=line; echo done"}, want: everyTestInCI},
		{name: "the browser suite of one project", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "--project", "chromium"}, want: everyTestInCI},
		{name: "the browser suite on one worker", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "--workers", "1"}, want: everyTestInCI},
		{name: "the browser suite with a reporter", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "--reporter", "list"}, want: everyTestInCI},
		{name: "the browser suite with a config file", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "-c", "e2e/playwright.config.ts"}, want: everyTestInCI},
		{name: "the browser suite's script of one project", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser", "--", "--project", "board"}, want: everyTestInCI},
		{name: "the browser suite with its errors redirected", mode: "no-mistakes", record: ciRecord, command: []string{"powershell", "-Command", "npx playwright test 2>&1 | Select-Object -Last 40"}, want: everyTestInCI},
		{name: "a named test", mode: "no-mistakes", record: ciRecord, command: []string{"go", "test", "-run", "TestGateLint", "./cmd/goblins"}},
		{name: "a named browser spec", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "tests/afk.spec.ts"}},
		{name: "a named browser spec after an option", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "--headed", "tests/afk.spec.ts"}},
		{name: "a browser spec named by its file alone", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "afk.spec.ts"}},
		{name: "a named browser spec through the suite's script", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser", "--", "tests/afk.spec.ts"}},
		{name: "a browser suite filtered with -g", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "-g", "the afk card"}},
		{name: "a browser suite filtered with --grep=", mode: "no-mistakes", record: ciRecord, command: []string{"npx", "playwright", "test", "--grep=afk"}},
		{name: "a helper of a no-mistakes goblin", mode: "local-only", parentMode: "no-mistakes", record: ciRecord, command: []string{"goblins", "gate", "test"}, want: everyTestInCI},
		{name: "a helper of a direct-PR goblin", mode: "local-only", parentMode: "direct-PR", record: ciRecord, command: []string{"goblins", "gate", "test"}},
		{name: "a direct-PR goblin", mode: "direct-PR", record: ciRecord, command: []string{"goblins", "gate", "test"}},
		{name: "a project whose record says nothing of CI", mode: "no-mistakes", record: `{"project": "code-goblins"}`, command: []string{"goblins", "gate", "test"}},
		{name: "a project with no record", mode: "no-mistakes", command: []string{"goblins", "gate", "test"}},
		{name: "under a gate", mode: "no-mistakes", record: ciRecord, gate: "1", command: []string{"goblins", "gate", "test"}},
		{name: "a record that cannot be read", mode: "no-mistakes", record: unreadableRecord, command: []string{"goblins", "gate", "test"}, want: "goblins gate turn: cannot tell whether the CI of task cg-ci's project runs every test: project manifest: json: cannot unmarshal string into Go struct field "},
		{name: "a direct-PR goblin whose record cannot be read", mode: "direct-PR", record: unreadableRecord, command: []string{"goblins", "gate", "test"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			turnLine(t)
			ciTask(t, test.mode, test.parentMode, test.record)
			t.Setenv("NO_MISTAKES_GATE", test.gate)
			var stdout, stderr lockedBuffer

			// Act
			exit := gateTurn(turnRuntime(), &stdout, &stderr, append([]string{"--", os.Args[0], gateTurnTestArguments}, test.command...)...)

			// Assert
			var ran []string
			if err := json.Unmarshal([]byte(stdout.String()), &ran); exit != 0 || err != nil || !slices.Equal(ran, test.command) {
				t.Errorf("exit = %d, stdout = %q; want 0 after the command ran as asked", exit, stdout.String())
			}
			if test.want == "" && stderr.String() != "" || test.want != "" && strings.Count(stderr.String(), test.want) != 1 {
				t.Errorf("stderr = %q; want %q once", stderr.String(), test.want)
			}
		})
	}
}

// A gate's Test step runs goblins gate test under --gate-run in the
// environment it inherited from a goblin's pane, which can name the goblin's
// task and lack NO_MISTAKES_GATE, and is told nothing.
func TestGateTurnTellsAGatesRunNothing(t *testing.T) {
	// Arrange
	turnLine(t)
	ciTask(t, "no-mistakes", "", ciRecord)
	t.Setenv("NM_HOME", t.TempDir())
	var stdout, stderr lockedBuffer

	// Act
	gateTurn(turnRuntime(), &stdout, &stderr, "--gate-run", "run", "--test-comparison-sha", "0123456789abcdef0123456789abcdef01234567", "--", os.Args[0], gateTurnTestArguments, "goblins", "gate", "test")

	// Assert
	if strings.Contains(stderr.String(), gateTurnUsage) || strings.Contains(stderr.String(), "runs every test") {
		t.Errorf("stderr = %q; want the gate's run taken as asked and told nothing", stderr.String())
	}
}

// A run started detached is told once, by the goblins gate turn its goblin
// waits on, and not again in the run's log.
func TestGateTurnDetachTellsAGoblinWhoseProjectsCIRunsEveryTestOnce(t *testing.T) {
	// Arrange
	turnLine(t)
	ciTask(t, "no-mistakes", "", ciRecord)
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

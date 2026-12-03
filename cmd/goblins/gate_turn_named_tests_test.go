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

// toldGoblin is what goblins gate turn said besides how long its turn waited,
// which it says whenever a busy machine keeps the turn a second or more.
func toldGoblin(said string) string {
	var told strings.Builder
	for _, line := range strings.SplitAfter(said, "\n") {
		if !strings.HasPrefix(line, "goblins gate turn: took its turn after ") && !strings.HasPrefix(line, "goblins gate turn: waiting for its turn ") {
			told.WriteString(line)
		}
	}
	return told.String()
}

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
// asked, and so is a helper of such a goblin. A browser suite's words are
// read as Playwright reads them (#3129): one given only options, their values
// or a redirect is the whole suite, and one given a test file filter, a -g or
// --grep filter or an option that runs a chosen part runs named tests. A
// named test, a gate's run, another mode and a project whose record says
// nothing of it are told nothing, and a record that cannot be read is said to
// a goblin it could have told (#3066).
func TestGateTurnTellsAGoblinWhoseProjectsCIRunsEveryTestToRunNamedTests(t *testing.T) {
	const unreadableRecord = `{"project": "code-goblins", "verification": {"ci_runs_every_test": "yes"}}`
	playwright := func(words ...string) []string { return append([]string{"npx", "playwright", "test"}, words...) }
	inShell := func(script string) []string { return []string{"powershell", "-Command", script} }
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
		{name: "the browser suite", mode: "no-mistakes", record: ciRecord, command: playwright(), want: everyTestInCI},
		{name: "the browser suite in a shell", mode: "no-mistakes", record: ciRecord, command: inShell("cd frontend; npx playwright test"), want: everyTestInCI},
		{name: "the browser suite's script", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser"}, want: everyTestInCI},
		{name: "--headed", mode: "no-mistakes", record: ciRecord, command: playwright("--headed"), want: everyTestInCI},
		{name: "-x", mode: "no-mistakes", record: ciRecord, command: playwright("-x"), want: everyTestInCI},
		{name: "--reporter list", mode: "no-mistakes", record: ciRecord, command: playwright("--reporter", "list"), want: everyTestInCI},
		{name: "--reporter=list,./tests/gate-cases.ts", mode: "no-mistakes", record: ciRecord, command: playwright("--reporter=list,./tests/gate-cases.ts"), want: everyTestInCI},
		{name: "-c e2e/playwright.config.ts", mode: "no-mistakes", record: ciRecord, command: playwright("-c", "e2e/playwright.config.ts"), want: everyTestInCI},
		{name: "--config=e2e/playwright.config.ts", mode: "no-mistakes", record: ciRecord, command: playwright("--config=e2e/playwright.config.ts"), want: everyTestInCI},
		{name: "--project chromium", mode: "no-mistakes", record: ciRecord, command: playwright("--project", "chromium"), want: everyTestInCI},
		{name: "--project chromium firefox", mode: "no-mistakes", record: ciRecord, command: playwright("--project", "chromium", "firefox"), want: everyTestInCI},
		{name: "--workers 1", mode: "no-mistakes", record: ciRecord, command: playwright("--workers", "1"), want: everyTestInCI},
		{name: "-j 4", mode: "no-mistakes", record: ciRecord, command: playwright("-j", "4"), want: everyTestInCI},
		{name: "-G slow", mode: "no-mistakes", record: ciRecord, command: playwright("-G", "slow"), want: everyTestInCI},
		{name: "--grep-invert slow", mode: "no-mistakes", record: ciRecord, command: playwright("--grep-invert", "slow"), want: everyTestInCI},
		{name: "--add-reporter ./tests/reporter.ts", mode: "no-mistakes", record: ciRecord, command: playwright("--add-reporter", "./tests/reporter.ts"), want: everyTestInCI},
		{name: "--last-failed-file e2e/last.json", mode: "no-mistakes", record: ciRecord, command: playwright("--last-failed-file", "e2e/last.json"), want: everyTestInCI},
		{name: "--shard 1/2", mode: "no-mistakes", record: ciRecord, command: playwright("--shard", "1/2"), want: everyTestInCI},
		{name: "-u all", mode: "no-mistakes", record: ciRecord, command: playwright("-u", "all"), want: everyTestInCI},
		{name: "the suite's script with -- --project board", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser", "--", "--project", "board"}, want: everyTestInCI},
		{name: "2>&1 | Select-Object -Last 40", mode: "no-mistakes", record: ciRecord, command: inShell("npx playwright test 2>&1 | Select-Object -Last 40"), want: everyTestInCI},
		{name: "2>$null", mode: "no-mistakes", record: ciRecord, command: inShell("npx playwright test 2>$null"), want: everyTestInCI},
		{name: "> out.txt", mode: "no-mistakes", record: ciRecord, command: inShell("npx playwright test > out.txt"), want: everyTestInCI},
		{name: "--reporter=line; echo done", mode: "no-mistakes", record: ciRecord, command: inShell("npx playwright test --reporter=line; echo done"), want: everyTestInCI},
		{name: "a line end after the suite", mode: "no-mistakes", record: ciRecord, command: inShell("cd frontend\nnpx playwright test\nWrite-Output done"), want: everyTestInCI},
		{name: "a block around the suite", mode: "no-mistakes", record: ciRecord, command: inShell("try { npx playwright test } finally { Pop-Location }"), want: everyTestInCI},
		{name: "--grep-invert 'slow tests'", mode: "no-mistakes", record: ciRecord, command: inShell("npx playwright test --grep-invert 'slow tests'"), want: everyTestInCI},
		{name: `--grep-invert="slow tests"`, mode: "no-mistakes", record: ciRecord, command: inShell(`npx playwright test --grep-invert="slow tests"`), want: everyTestInCI},
		{name: "-G given two words as one argument", mode: "no-mistakes", record: ciRecord, command: playwright("-G", "slow tests"), want: everyTestInCI},
		{name: "the suite's script with --prefix frontend", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser", "--prefix", "frontend"}, want: everyTestInCI},
		{name: "the suite's script with -w frontend", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser", "-w", "frontend"}, want: everyTestInCI},
		{name: "-xj 4", mode: "no-mistakes", record: ciRecord, command: playwright("-xj", "4"), want: everyTestInCI},
		{name: "-xG slow", mode: "no-mistakes", record: ciRecord, command: playwright("-xG", "slow"), want: everyTestInCI},
		{name: "a named test", mode: "no-mistakes", record: ciRecord, command: []string{"go", "test", "-run", "TestGateLint", "./cmd/goblins"}},
		{name: "tests/afk.spec.ts", mode: "no-mistakes", record: ciRecord, command: playwright("tests/afk.spec.ts")},
		{name: "--headed tests/afk.spec.ts", mode: "no-mistakes", record: ciRecord, command: playwright("--headed", "tests/afk.spec.ts")},
		{name: "--workers 1 tests/afk.spec.ts", mode: "no-mistakes", record: ciRecord, command: playwright("--workers", "1", "tests/afk.spec.ts")},
		{name: "--project chromium --headed tests/afk.spec.ts", mode: "no-mistakes", record: ciRecord, command: playwright("--project", "chromium", "--headed", "tests/afk.spec.ts")},
		{name: "afk.spec.ts", mode: "no-mistakes", record: ciRecord, command: playwright("afk.spec.ts")},
		{name: "afk.spec.jsx", mode: "no-mistakes", record: ciRecord, command: playwright("afk.spec.jsx")},
		{name: "afk.spec.ts:42", mode: "no-mistakes", record: ciRecord, command: playwright("afk.spec.ts:42")},
		{name: "afk.spec.ts:42:5", mode: "no-mistakes", record: ciRecord, command: playwright("afk.spec.ts:42:5")},
		{name: "tests/board", mode: "no-mistakes", record: ciRecord, command: playwright("tests/board")},
		{name: "afk", mode: "no-mistakes", record: ciRecord, command: playwright("afk")},
		{name: "the suite's script with -- tests/afk.spec.ts", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser", "--", "tests/afk.spec.ts"}},
		{name: "tests/afk.spec.ts 2>&1 | Select-Object -Last 40", mode: "no-mistakes", record: ciRecord, command: inShell("npx playwright test tests/afk.spec.ts 2>&1 | Select-Object -Last 40")},
		{name: "-g afk", mode: "no-mistakes", record: ciRecord, command: playwright("-g", "afk")},
		{name: "-gafk", mode: "no-mistakes", record: ciRecord, command: playwright("-gafk")},
		{name: "--grep afk", mode: "no-mistakes", record: ciRecord, command: playwright("--grep", "afk")},
		{name: "--grep=afk", mode: "no-mistakes", record: ciRecord, command: playwright("--grep=afk")},
		{name: "--only-changed", mode: "no-mistakes", record: ciRecord, command: playwright("--only-changed")},
		{name: "--last-failed", mode: "no-mistakes", record: ciRecord, command: playwright("--last-failed")},
		{name: "--test-list tests.txt", mode: "no-mistakes", record: ciRecord, command: playwright("--test-list", "tests.txt")},
		{name: `"tests/my spec.ts"`, mode: "no-mistakes", record: ciRecord, command: inShell(`npx playwright test "tests/my spec.ts"`)},
		{name: "the suite's script with tests/afk.spec.ts", mode: "no-mistakes", record: ciRecord, command: []string{"npm", "run", "test:browser", "tests/afk.spec.ts"}},
		{name: "-xg afk", mode: "no-mistakes", record: ciRecord, command: playwright("-xg", "afk")},
		{name: "--project=chromium firefox", mode: "no-mistakes", record: ciRecord, command: playwright("--project=chromium", "firefox")},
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
			if told := toldGoblin(stderr.String()); test.want == "" && told != "" || test.want != "" && strings.Count(told, test.want) != 1 {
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
	if exit != 0 || toldGoblin(stderr.String()) != everyTestInCI {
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

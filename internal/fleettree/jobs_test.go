package fleettree

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/state"
)

const megabyte = 1 << 20

func jobNames(read harnessProcesses) []string {
	var names []string
	for _, job := range read.jobs {
		names = append(names, job.name())
	}
	return names
}

func TestHarnessJobsCountsOnlyWorkStartedAfterLaunch(t *testing.T) {
	launched := time.Date(2026, 9, 26, 9, 0, 0, 0, time.UTC)
	processes := []Process{
		{PID: 10, ParentPID: 1, Exe: "claude.exe", Started: launched, CPU: time.Hour},
		{PID: 11, ParentPID: 10, Exe: "cmd.exe", Started: launched.Add(13 * time.Second)},
		{PID: 12, ParentPID: 11, Exe: "python.exe", Started: launched.Add(14 * time.Second), CPU: 7 * time.Second},
		{PID: 13, ParentPID: 10, Exe: "bash.exe", Started: launched.Add(20 * time.Minute), CPU: time.Second},
		{PID: 14, ParentPID: 13, Exe: "go.exe", Started: launched.Add(21 * time.Minute), CPU: 40 * time.Second},
		// A process id the harness's own child once had, now reused by a
		// process older than the harness: never its child.
		{PID: 15, ParentPID: 10, Exe: "svchost.exe", Started: launched.Add(-time.Hour), CPU: time.Hour},
	}

	read, _ := readHarness(10, processes, HarnessLaunch)
	if names := jobNames(read); !slices.Equal(names, []string{"bash.exe (pid 13)"}) {
		t.Fatalf("jobs = %v, want only the bash the harness started after launching", names)
	}
	if used := read.jobs[0].cpu(); used != 41*time.Second {
		t.Errorf("processor time = %s, want the job and its child's 41s, not the MCP server's or the harness's own", used)
	}
}

func TestHarnessJobsWalksThroughALaunchShim(t *testing.T) {
	launched := time.Date(2026, 9, 26, 9, 0, 0, 0, time.UTC)
	processes := []Process{
		{PID: 20, ParentPID: 1, Exe: "node.exe", Started: launched},
		{PID: 21, ParentPID: 20, Exe: "codex.exe", Started: launched.Add(time.Second)},
		{PID: 22, ParentPID: 21, Exe: "node.exe", Started: launched.Add(3 * time.Second)},
		{PID: 23, ParentPID: 21, Exe: "powershell.exe", Started: launched.Add(5 * time.Minute), CPU: 2 * time.Second},
	}

	read, _ := readHarness(20, processes, HarnessLaunch)
	if names := jobNames(read); !slices.Equal(names, []string{"powershell.exe (pid 23)"}) || read.harness.PID != 21 {
		t.Errorf("jobs = %v under %d, want the command the codex binary behind its node shim is running", names, read.harness.PID)
	}
}

// PowerShell is a shell, not a harness launcher: whatever it started as it
// opened belongs to it, and is not walked through as though it were the harness.
func TestHarnessJobsDoesNotWalkThroughPowerShell(t *testing.T) {
	launched := time.Date(2026, 9, 26, 9, 0, 0, 0, time.UTC)
	processes := []Process{
		{PID: 30, ParentPID: 1, Exe: "pwsh.exe", Started: launched},
		{PID: 31, ParentPID: 30, Exe: "claude.exe", Started: launched.Add(time.Second)},
		{PID: 32, ParentPID: 31, Exe: "bash.exe", Started: launched.Add(5 * time.Minute), CPU: 2 * time.Second},
	}

	read, _ := readHarness(30, processes, HarnessLaunch)
	if names := jobNames(read); len(names) != 0 {
		t.Errorf("jobs = %v, want none: pwsh is the foreground program and its child started with it", names)
	}
}

// A terminal's custody places each of its processes against the harness its
// program runs, so a caller deciding whether closing the terminal would strand
// work never has to read a launcher's chain out of a process name.
func TestHarnessCustodyTellsALaunchersChainFromItsWork(t *testing.T) {
	launched := time.Date(2026, 9, 26, 9, 0, 0, 0, time.UTC)
	processes := []Process{
		{PID: 40, ParentPID: 1, Exe: "cmd.exe", Started: launched},
		{PID: 41, ParentPID: 40, Exe: "node.exe", Started: launched.Add(time.Second)},
		// The harness an npm .cmd shim and node launcher stand in front of,
		// with the MCP server it starts as it launches.
		{PID: 42, ParentPID: 41, Exe: "codex.exe", Started: launched.Add(2 * time.Second)},
		{PID: 43, ParentPID: 42, Exe: "node.exe", Started: launched.Add(3 * time.Second)},
		// A command the harness started once its turn began.
		{PID: 44, ParentPID: 42, Exe: "bash.exe", Started: launched.Add(20 * time.Minute)},
		{PID: 45, ParentPID: 44, Exe: "go.exe", Started: launched.Add(21 * time.Minute)},
	}

	custody, ok := HarnessCustody(40, []int{40, 41, 42, 43, 44, 45, 99}, processes, HarnessLaunch)
	if !ok {
		t.Fatal("the terminal's program was not placed")
	}
	want := map[int]Custody{40: CustodyHarness, 41: CustodyHarness, 42: CustodyHarness, 43: CustodyHarness, 44: CustodyWork, 45: CustodyWork}
	for pid, kind := range want {
		if custody[pid] != kind {
			t.Errorf("pid %d is %v, want %v", pid, custody[pid], kind)
		}
	}
	// A process of the terminal the read cannot place, such as one whose
	// parent has exited, is left unplaced rather than taken for the harness.
	if kind := custody[99]; kind != CustodyUnplaced {
		t.Errorf("an unplaced process is %v, want %v", kind, CustodyUnplaced)
	}
	if _, placed := HarnessCustody(98, []int{40}, processes, HarnessLaunch); placed {
		t.Error("a program that is not running placed its terminal's processes")
	}
}

// TestMain runs this test binary as a busy child when a test starts it so.
func TestMain(m *testing.M) {
	if os.Getenv("FLEETTREE_BUSY_CHILD") == "1" {
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// The fakes above stand for a process table; this reads the real one, with
// this test process as the harness and a busy child it started as its job.
func TestHarnessJobsReadsTheLiveProcessTable(t *testing.T) {
	// Arrange
	command := exec.Command(os.Args[0])
	command.Env = append(os.Environ(), "FLEETTREE_BUSY_CHILD=1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	})

	// Act
	// The table is read again until the busy child has been charged its
	// first processor time, which a busy machine can hold back for seconds.
	// The child spins for thirty, after which it never can be.
	var read harnessProcesses
	var ok bool
	for spun, isCharged := time.Now().Add(30*time.Second), false; !isCharged && time.Now().Before(spun); time.Sleep(50 * time.Millisecond) {
		processes, err := Processes()
		if err != nil {
			t.Fatal(err)
		}
		read, ok = readHarness(os.Getpid(), processes, 0)
		for _, job := range read.jobs {
			isCharged = isCharged || job.root.PID == command.Process.Pid && job.cpu() >= 100*time.Millisecond
		}
	}

	// Assert
	if !ok || read.harness.PID != os.Getpid() || read.harness.Memory == 0 || read.harness.Started.IsZero() {
		t.Fatalf("this test process as Windows lists it = %+v, %v; want its start and memory", read.harness, ok)
	}
	want := " (pid " + strconv.Itoa(command.Process.Pid) + ")"
	for _, job := range read.jobs {
		if job.root.PID == command.Process.Pid {
			if job.name() != job.root.Exe+want || job.cpu() < 100*time.Millisecond || job.memory() == 0 {
				t.Errorf("busy child = %s, %s, %d bytes; want it named, with its processor time and memory", job.name(), job.cpu(), job.memory())
			}
			return
		}
	}
	t.Fatalf("jobs = %v, want the busy child%s", jobNames(read), want)
}

// goblinProcesses is a Claude goblin's harness with an MCP server it started
// as it launched, a test run, a dev server and a browser it started later,
// and a reused process id that is no child of it.
func goblinProcesses(launched time.Time, testCPU time.Duration) []Process {
	return []Process{
		{PID: 100, ParentPID: 1, Exe: "claude.exe", Created: 1, Started: launched, CPU: time.Hour, Memory: 500 * megabyte},
		{PID: 101, ParentPID: 100, Exe: "node.exe", Created: 2, Started: launched.Add(10 * time.Second), Memory: 80 * megabyte},
		{PID: 102, ParentPID: 100, Exe: "bash.exe", Created: 3, Started: launched.Add(20 * time.Minute), Memory: 5 * megabyte},
		{PID: 103, ParentPID: 102, Exe: "go.exe", Created: 4, Started: launched.Add(20*time.Minute + time.Second), CPU: testCPU, Memory: 300 * megabyte},
		{PID: 104, ParentPID: 103, Exe: "monitor.test.exe", Created: 5, Started: launched.Add(21 * time.Minute), Memory: 200 * megabyte},
		{PID: 105, ParentPID: 100, Exe: "cmd.exe", Created: 6, Started: launched.Add(30 * time.Minute), Memory: 3 * megabyte},
		{PID: 106, ParentPID: 105, Exe: "node.exe", Created: 7, Started: launched.Add(30*time.Minute + time.Second), CPU: 2 * time.Second, Memory: 150 * megabyte},
		{PID: 107, ParentPID: 100, Exe: "chrome.exe", Created: 8, Started: launched.Add(40 * time.Minute), CPU: time.Second, Memory: 400 * megabyte},
		{PID: 108, ParentPID: 100, Exe: "svchost.exe", Created: 9, Started: launched.Add(-time.Hour), Memory: 900 * megabyte},
	}
}

var goblinCommands = map[int]string{
	102: `"C:\Program Files\Git\bin\bash.exe" -c "source snapshot.sh && eval 'go test ./internal/... 2>&1 | tail -5' \< /dev/null"`,
	103: `go test ./internal/...`,
	105: `C:\WINDOWS\system32\cmd.exe /d /s /c "npm run dev"`,
	106: `node node_modules/vite/bin/vite.js --port 5173`,
	107: `chrome.exe --headless=new`,
}

// A process keeps its pid and its start through an exec, and on Linux one
// read between its fork and its exec shows the command line of the program
// it was forked from: its command line is read again once it runs another
// program.
func TestReadReadsAProcesssCommandLineAgainOnceItRunsAnotherProgram(t *testing.T) {
	// Arrange
	launched := at.Add(-time.Hour)
	program := "node"
	commands := map[string]string{"node": "node server.js", "go": "go test ./internal/..."}
	reader := Reader{
		Home: t.TempDir(),
		Processes: func() ([]Process, error) {
			return []Process{
				{PID: 100, ParentPID: 1, Exe: "claude.exe", Created: 1, Started: launched, Memory: 500 * megabyte},
				{PID: 101, ParentPID: 100, Exe: "node.exe", Created: 2, Started: launched.Add(10 * time.Second), Memory: 80 * megabyte},
				{PID: 102, ParentPID: 100, Exe: program, Created: 3, Started: launched.Add(20 * time.Minute), Memory: 300 * megabyte},
			}, nil
		},
		Listeners:   func() (map[int][]int, error) { return nil, nil },
		CommandLine: func(int) (string, error) { return commands[program], nil },
		Now:         func() time.Time { return at },
	}
	goblin := Goblin{Meta: state.TaskMeta{ID: "tree", Harness: "codex"}, HarnessPID: 100}
	if _, err := reader.Read(context.Background(), goblin); err != nil {
		t.Fatal(err)
	}
	program = "go"

	// Act
	tree, err := reader.Read(context.Background(), goblin)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if job := child(t, tree, "process:102:3"); job.Group != GroupTest || job.Label != "Test run" {
		t.Errorf("the process now running go test reads as %+v, want a test run", job)
	}
}

func TestReadGroupsAGoblinsProcessesIntoJobsWithMemory(t *testing.T) {
	// Arrange
	launched := at.Add(-time.Hour)
	testCPU := 30 * time.Second
	now := at
	reader := Reader{
		Home:        t.TempDir(),
		Processes:   func() ([]Process, error) { return goblinProcesses(launched, testCPU), nil },
		Listeners:   func() (map[int][]int, error) { return map[int][]int{106: {5173}}, nil },
		CommandLine: func(pid int) (string, error) { return goblinCommands[pid], nil },
		Now:         func() time.Time { return now },
	}
	goblin := Goblin{Meta: state.TaskMeta{ID: "tree", Harness: "codex"}, HarnessPID: 100}

	// Act: two readings a minute apart, the test run using the processor
	// between them and the dev server not.
	if _, err := reader.Read(context.Background(), goblin); err != nil {
		t.Fatal(err)
	}
	now, testCPU = at.Add(time.Minute), testCPU+5*time.Second
	tree, err := reader.Read(context.Background(), goblin)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	test := child(t, tree, "process:102:3")
	if test.Group != GroupTest || test.Label != "Test run" || test.Memory != 505*megabyte || test.State != Working || test.Detail != "go, monitor.test, 3 processes" {
		t.Errorf("test run = %+v", test)
	}
	server := child(t, tree, "process:105:6")
	if server.Group != GroupDevServer || server.Label != "Dev server :5173" || server.Memory != 153*megabyte || server.State != Waiting {
		t.Errorf("dev server = %+v, want an idle dev server on its port", server)
	}
	if browser := child(t, tree, "process:107:8"); browser.Group != GroupBrowser || browser.Memory != 400*megabyte {
		t.Errorf("browser = %+v", browser)
	}
	if len(tree.Children) != 3 {
		t.Errorf("children = %+v, want three jobs: the MCP server is the harness's, the reused id no one's", tree.Children)
	}
	if tree.Memory != (500+80+5+300+200+3+150+400)*megabyte || tree.OwnMemory != 500*megabyte {
		t.Errorf("memory = %d, own %d; want the harness and everything under it, and the harness alone", tree.Memory, tree.OwnMemory)
	}
	if names, used := tree.Jobs(); !slices.Equal(names, []string{"bash.exe (pid 102)", "cmd.exe (pid 105)", "chrome.exe (pid 107)"}) || used != 35*time.Second+2*time.Second+time.Second {
		t.Errorf("Jobs() = %v, %s; want each job named as a wake names it, with its processor time", names, used)
	}
}

// A run in the machine's heavy line is read by goblins gate turn in its
// command line, its program named bare, by a path Windows quotes, or by one
// Linux quotes as a shell does.
func TestAHeavyRunIsReadHoweverItsProgramIsQuoted(t *testing.T) {
	for _, command := range []string{
		`goblins gate turn -- go test ./...`,
		`"C:\Program Files\goblins\goblins.exe" gate turn -- go test ./...`,
		`'/home/a goblin/.local/bin/goblins' gate turn -- go test ./...`,
	} {
		t.Run(command, func(t *testing.T) {
			// Arrange
			run := job{root: Process{PID: 10}, members: []Process{{PID: 10}}}

			// Act
			isHeavy := run.isHeavyRun(jobFacts{commands: map[int]string{10: command}})

			// Assert
			if !isHeavy {
				t.Errorf("the job running %s is not read as a heavy run", command)
			}
		})
	}
}

func TestClassifyNamesWhatAJobIsDoing(t *testing.T) {
	started := at
	for name, test := range map[string]struct {
		exes     []string
		commands []string
		listens  []int
		group    Group
		label    string
	}{
		"go test":                {[]string{"bash.exe", "go.exe"}, []string{"", "go test ./..."}, nil, GroupTest, "Test run"},
		"a go test binary":       {[]string{"pkg.test.exe"}, []string{""}, []int{51234}, GroupTest, "Test run"},
		"playwright":             {[]string{"cmd.exe", "node.exe", "chrome.exe"}, []string{"", "npx playwright test", ""}, []int{5173}, GroupTest, "Test run"},
		"goblins gate test":      {[]string{"goblins.exe"}, []string{`"C:\home\bin\goblins.exe" gate test --level fast`}, nil, GroupTest, "Test run"},
		"vitest":                 {[]string{"node.exe"}, []string{"node vitest run"}, nil, GroupTest, "Test run"},
		"go build":               {[]string{"go.exe"}, []string{"go build ./cmd/goblins"}, nil, GroupBuild, "Build"},
		"npm run build":          {[]string{"cmd.exe", "node.exe"}, []string{"npm run build", ""}, nil, GroupBuild, "Build"},
		"a dev server":           {[]string{"node.exe"}, []string{"vite"}, []int{5174, 5173}, GroupDevServer, "Dev server :5173"},
		"a browser":              {[]string{"msedge.exe", "msedge.exe"}, []string{"", ""}, nil, GroupBrowser, "Browser"},
		"anything else":          {[]string{"bash.exe", "rg.exe"}, []string{`bash -c "eval 'rg -n '\''needle'\'' .'"`, ""}, nil, GroupOther, "rg -n 'needle' ."},
		"a command line alone":   {[]string{"python.exe"}, []string{"python -I survey.py"}, nil, GroupOther, "python -I survey.py"},
		"a command cmd.exe runs": {[]string{"cmd.exe", "python.exe"}, []string{`C:\WINDOWS\System32\cmd.exe /d /s /c "python -I survey.py"`, ""}, nil, GroupOther, "python -I survey.py"},
		"a program by its path":  {[]string{"python.exe"}, []string{`"C:\Program Files\Python312\python.exe" -I survey.py`}, nil, GroupOther, "python -I survey.py"},
		// Linux names a program by its path, quoted as a shell quotes it.
		"go test by a path Linux quotes":   {[]string{"go"}, []string{`'/home/a goblin/sdk/go/bin/go' test ./...`}, nil, GroupTest, "Test run"},
		"go build by a path Linux quotes":  {[]string{"go"}, []string{`'/opt/my tools/go/bin/go' build ./cmd/goblins`}, nil, GroupBuild, "Build"},
		"a program by its Linux path":      {[]string{"python3"}, []string{`/usr/bin/python3 -I survey.py`}, nil, GroupOther, "python3 -I survey.py"},
		"a program by a path Linux quotes": {[]string{"python3"}, []string{`'/opt/my tools/python3' -I survey.py`}, nil, GroupOther, "python3 -I survey.py"},
		// #1617: a runner's own script, which node runs, reads as the runner.
		"playwright's script beside a server":  {[]string{"node.exe", "node.exe", "node.exe", "chrome.exe"}, []string{"node run-palette.mjs", `node.exe frontend\node_modules\vite\bin\vite.js`, `node.exe frontend\node_modules\@playwright\test\cli.js test --project=mocked-chrome`, "chrome.exe --headless"}, []int{5173}, GroupTest, "Test run"},
		"playwright's script alone":            {[]string{"node.exe", "chrome.exe"}, []string{"node /d/app/node_modules/playwright/cli.js test", ""}, nil, GroupTest, "Test run"},
		"npm's script":                         {[]string{"node.exe"}, []string{`"C:\Program Files\nodejs\node.exe" "C:\Program Files\nodejs\node_modules\npm\bin\npm-cli.js" run test:browser`}, nil, GroupTest, "Test run"},
		"pnpm's script":                        {[]string{"node.exe"}, []string{`node C:\npm\node_modules\pnpm\bin\pnpm.cjs test`}, nil, GroupTest, "Test run"},
		"playwright's script showing a report": {[]string{"node.exe"}, []string{`node node_modules\@playwright\test\cli.js show-report`}, []int{9323}, GroupDevServer, "Dev server :9323"},
		"another script in npm's folder":       {[]string{"node.exe"}, []string{`node C:\npm\node_modules\eslint\bin\eslint.js test`}, nil, GroupOther, `node C:\npm\node_modules\eslint\bin\eslint.js test`},
		// #2042: a builder's own script, which node runs, reads as the builder.
		"npm's script building":           {[]string{"node.exe"}, []string{`"C:\Program Files\nodejs\node.exe" "C:\Program Files\nodejs\node_modules\npm\bin\npm-cli.js" run build`}, nil, GroupBuild, "Build"},
		"pnpm's script building":          {[]string{"node.exe"}, []string{`node C:\npm\node_modules\pnpm\bin\pnpm.cjs build`}, nil, GroupBuild, "Build"},
		"yarn's script building":          {[]string{"node.exe"}, []string{`node C:\npm\node_modules\yarn\bin\yarn.js run build`}, nil, GroupBuild, "Build"},
		"vite's script building":          {[]string{"node.exe", "esbuild.exe"}, []string{`node.exe D:\app\frontend\node_modules\vite\bin\vite.js build`, ""}, nil, GroupBuild, "Build"},
		"vite's script serving":           {[]string{"node.exe"}, []string{`node.exe frontend\node_modules\vite\bin\vite.js`}, []int{5173}, GroupDevServer, "Dev server :5173"},
		"another script in vite's folder": {[]string{"node.exe"}, []string{`node frontend\node_modules\vite\bin\other.js build`}, nil, GroupOther, `node frontend\node_modules\vite\bin\other.js build`},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			var members []Process
			facts := jobFacts{commands: map[int]string{}, listens: map[int][]int{}}
			for i, exe := range test.exes {
				members = append(members, Process{PID: 10 + i, Exe: exe, Started: started})
				facts.commands[10+i] = test.commands[i]
			}
			facts.listens[10] = test.listens

			// Act
			group, label, _ := classify(job{root: members[0], members: members}, facts)

			// Assert
			if group != test.group || label != test.label {
				t.Errorf("classify = %s %q, want %s %q", group, label, test.group, test.label)
			}
		})
	}
}

// Reading one goblin keeps what was read of every other: a job's processor
// use is judged between its own goblin's readings, whatever was read between
// them.
func TestReadKeepsEachGoblinsReadingsApart(t *testing.T) {
	// Arrange
	launched := at.Add(-time.Hour)
	testCPU := 30 * time.Second
	now := at
	other := []Process{
		{PID: 200, ParentPID: 1, Exe: "claude.exe", Created: 20, Started: launched},
		{PID: 201, ParentPID: 200, Exe: "bash.exe", Created: 21, Started: launched.Add(30 * time.Minute), CPU: time.Second},
	}
	reader := Reader{
		Home:        t.TempDir(),
		Processes:   func() ([]Process, error) { return append(goblinProcesses(launched, testCPU), other...), nil },
		Listeners:   func() (map[int][]int, error) { return nil, nil },
		CommandLine: func(pid int) (string, error) { return goblinCommands[pid], nil },
		Now:         func() time.Time { return now },
	}
	first := Goblin{Meta: state.TaskMeta{ID: "first", Harness: "codex"}, HarnessPID: 100}
	second := Goblin{Meta: state.TaskMeta{ID: "second", Harness: "codex"}, HarnessPID: 200}
	if _, err := reader.Read(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Read(context.Background(), second); err != nil {
		t.Fatal(err)
	}

	// Act
	now, testCPU = at.Add(time.Minute), testCPU+5*time.Second
	if _, err := reader.Read(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	tree, err := reader.Read(context.Background(), first)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if test := child(t, tree, "process:102:3"); test.State != Working {
		t.Errorf("test run = %+v, want working: it used a twelfth of a processor since this goblin's last reading", test)
	}
}

// A job's processor use is judged over a minute at least, as the monitor
// judges its own: a burst caught between two reads a second apart is not
// work, and moves neither the job nor the background shell it runs for.
func TestReadJudgesProcessorUseOverAMinute(t *testing.T) {
	// Arrange
	home := t.TempDir()
	launched := at.Add(-time.Hour)
	shellStart := launched.Add(20 * time.Minute)
	goblin, _ := claudeGoblin(t, home,
		call("toolu_S1", "Bash", object{"command": "go test ./internal/... 2>&1 | tail -5", "description": "Run the Go tests", "run_in_background": true}, shellStart.Add(-time.Second)),
		result("toolu_S1", "running", object{"backgroundTaskId": "b1"}, shellStart),
	)
	goblin.HarnessPID = 100
	testCPU, now := 30*time.Second, at
	reader := Reader{
		Home:        home,
		Processes:   func() ([]Process, error) { return goblinProcesses(launched, testCPU), nil },
		Listeners:   func() (map[int][]int, error) { return nil, nil },
		CommandLine: func(pid int) (string, error) { return goblinCommands[pid], nil },
		Now:         func() time.Time { return now },
	}
	first, err := reader.Read(context.Background(), goblin)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	now, testCPU = at.Add(time.Second), testCPU+100*time.Millisecond
	burst, _ := reader.Read(context.Background(), goblin)
	now, testCPU = at.Add(time.Minute), testCPU+5*time.Second
	minute, _ := reader.Read(context.Background(), goblin)

	// Assert
	if shell := child(t, burst, "shell:b1"); !shell.LastActivity.Equal(child(t, first, "shell:b1").LastActivity) || !burst.ActivityAt().Equal(first.ActivityAt()) {
		t.Errorf("a tenth of a second's burst moved the shell to %v and the goblin to %v; want both as first read", shell.LastActivity, burst.ActivityAt())
	}
	if shell := child(t, minute, "shell:b1"); !shell.LastActivity.Equal(at.Add(time.Minute)) {
		t.Errorf("shell after a minute's work = %v, want %v", shell.LastActivity, at.Add(time.Minute))
	}
}

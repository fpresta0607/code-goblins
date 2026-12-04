package lifecycle

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
)

type missingPaneRunner struct{ code string }

func (runner missingPaneRunner) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	if request.Name != "herdr" {
		return execx.Result{}, fmt.Errorf("unexpected command: %s", request.Name)
	}
	if strings.Contains(strings.Join(request.Args, " "), "pane get") {
		return execx.Result{ExitCode: 1, Stdout: []byte(`{"error":{"code":"` + runner.code + `"}}`)}, nil
	}
	return execx.Result{ExitCode: 1, Stderr: []byte("pane process info unavailable")}, nil
}

func TestTaskResourcesContinuesAfterConfirmedLegacyPaneAbsence(t *testing.T) {
	for _, code := range []string{"pane_not_found", "server_unavailable"} {
		t.Run(code, func(t *testing.T) {
			directory := t.TempDir()
			stateDir := filepath.Join(directory, "state")
			meta := state.TaskMeta{ID: "fixture", Backend: "herdr", HerdrSession: "missing-lifecycle-fixture", HerdrPaneID: "w1:p2", Project: directory, Worktree: filepath.Join(directory, ".worktrees", "gb-fixture"), TaskTmp: filepath.Join(stateDir, "tasktmp", "fixture")}
			resources, err := TaskResources(t.Context(), home.Home{Root: filepath.Dir(stateDir), State: stateDir}, meta, "", pipeline.Reader{Root: filepath.Join(directory, "gate"), Commands: missingPaneRunner{code: code}})
			if (err == nil) != (code == "pane_not_found") {
				t.Fatalf("pane evidence=%s resources=%+v error=%v", code, resources, err)
			}
			if len(resources.Hosts) != 0 || len(resources.Directories) < 2 {
				t.Fatalf("missing pane lost detached process directories: %+v", resources)
			}
		})
	}
}

type gateRunRunner struct{ status, worktree string }

func (runner gateRunRunner) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	switch request.Name {
	case "git":
		return execx.Result{Stdout: []byte("gb-fixture\n")}, nil
	case "sqlite3":
		row := fmt.Sprintf(`[{"id":"run-1","repo_id":"repo-1","branch":"gb-fixture","status":%q,"head":"%s","intent":"saved intent","worktree":%q}]`, runner.status, strings.Repeat("a", 40), runner.worktree)
		return execx.Result{Stdout: []byte(row)}, nil
	}
	return execx.Result{}, fmt.Errorf("unexpected command: %s", request.Name)
}

func TestTaskResourcesRetainsIdentityAndSweepsOnlyAnOpenGateRun(t *testing.T) {
	for _, status := range []string{"completed", "failed", "cancelled", "ci_monitor_interrupted", "running"} {
		t.Run(status, func(t *testing.T) {
			directory := t.TempDir()
			stateDir := filepath.Join(directory, "state")
			gateRoot := filepath.Join(directory, "gate")
			if err := os.MkdirAll(gateRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gateRoot, "state.sqlite"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			meta := state.TaskMeta{ID: "fixture", Backend: "native", Project: directory, Worktree: filepath.Join(directory, ".worktrees", "gb-fixture"), TaskTmp: filepath.Join(stateDir, "tasktmp", "fixture")}
			gateWorktree := filepath.Join(gateRoot, "worktrees", "repo-1", "run-1")
			resources, err := TaskResources(t.Context(), home.Home{Root: filepath.Dir(stateDir), State: stateDir}, meta, "", pipeline.Reader{Root: gateRoot, Commands: gateRunRunner{status: status, worktree: gateWorktree}})
			if err != nil {
				t.Fatal(err)
			}
			if resources.Gate.ID != "run-1" || resources.Gate.Status != status {
				t.Fatalf("latest %s run identity was lost: %+v", status, resources.Gate)
			}
			if isSwept := slices.Contains(resources.Directories, gateWorktree); isSwept != (status == "running") {
				t.Fatalf("latest %s run swept=%v: %+v", status, isSwept, resources)
			}
		})
	}
}

// A pause leaves its goblin's open gate run alone, whatever its reason: the
// run is no part of what the pause ends, so nothing sweeps its worktree,
// aborts it or records it for a restart, and it runs on for the goblin to
// pick back up. A stop interrupts it, of a goblin paused for memory too.
// While only a memory pause did so, pauses for every other reason ended 29 of
// 147 runs in three days (issue 2089).
func TestAPauseLeavesAnOpenGateRunAlone(t *testing.T) {
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())
	memory := &state.PauseCondition{Reason: "memory", At: time.Now().UTC()}
	for _, testCase := range []struct {
		name, action  string
		pause         *state.PauseCondition
		isInterrupted bool
	}{
		{name: "a pause for memory", action: "pause", pause: memory},
		{name: "a pause by the Overlord", action: "pause", pause: &state.PauseCondition{Reason: "overlord", At: time.Now().UTC()}},
		{name: "a pause for a dependency", action: "pause", pause: &state.PauseCondition{Reason: "dependency", Until: "task:other", At: time.Now().UTC()}},
		{name: "a pause for a question", action: "pause", pause: &state.PauseCondition{Reason: "question", Until: "question-1", At: time.Now().UTC()}},
		{name: "a stop", action: "stop", isInterrupted: true},
		{name: "a stop of a goblin paused for memory", action: "stop", pause: memory, isInterrupted: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			directory := t.TempDir()
			stateDir := filepath.Join(directory, "state")
			gateRoot := filepath.Join(directory, "gate")
			if err := os.MkdirAll(gateRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gateRoot, "state.sqlite"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			meta := state.TaskMeta{ID: "fixture", Backend: "native", Project: directory, Worktree: filepath.Join(directory, ".worktrees", "gb-fixture"), TaskTmp: filepath.Join(stateDir, "tasktmp", "fixture")}
			record := state.Lifecycle{ID: meta.ID, Action: testCase.action, Pause: testCase.pause, Operation: "capture-run", Phase: "pausing"}
			gateWorktree := filepath.Join(gateRoot, "worktrees", "repo-1", "run-1")

			// Act
			resources, _, err := StopTask(t.Context(), home.Home{Root: filepath.Dir(stateDir), State: stateDir}, meta, pipeline.Reader{Root: gateRoot, Commands: gateRunRunner{status: "running", worktree: gateWorktree}}, &record)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if isInterrupted := slices.Contains(resources.Directories, gateWorktree); isInterrupted != testCase.isInterrupted {
				t.Errorf("gate run interrupted = %v, want %v: %+v", isInterrupted, testCase.isInterrupted, resources.Gate)
			}
			saved, err := state.ReadLifecycle(stateDir, meta.ID)
			if err != nil || saved.GateRun != "run-1" || saved.GateIntent != "saved intent" || saved.GateHead != strings.Repeat("a", 40) {
				t.Fatalf("persisted validation identity = %+v, %v", saved, err)
			}
		})
	}
}

func TestStoppingATaskKeepsAnotherTasksGateTestUnderItsGoTemp(t *testing.T) {
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "localappdata"))
	stateDir := filepath.Join(root, "state")
	project := filepath.Join(root, "project")
	meta := state.TaskMeta{ID: "task-a", Project: project, Worktree: filepath.Join(project, ".worktrees", "gb-task-a"), TaskTmp: filepath.Join(stateDir, "tasktmp", "task-a")}
	otherWorktree := filepath.Join(project, ".worktrees", "gb-task-b")
	goTmp, err := state.GoTmpDir(stateDir, meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherTestBinary := filepath.Join(goTmp, "go-build1", "b001", "task-b.test.exe")
	for _, directory := range []string{meta.Worktree, meta.TaskTmp, otherWorktree, filepath.Dir(otherTestBinary)} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	binary, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherTestBinary, binary, 0o755); err != nil {
		t.Fatal(err)
	}
	start := func(executable, directory string) *exec.Cmd {
		child := exec.Command(executable, "-test.run=^TestLifecycleProcessFixture$")
		child.Dir = directory
		child.Env = append(os.Environ(), "GOBLINS_LIFECYCLE_FIXTURE=1")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
		return child
	}
	otherGateTest := start(otherTestBinary, otherWorktree)
	taskProcess := start(os.Args[0], meta.Worktree)
	detachedProcess := startDetachedFixture(t, meta.TaskTmp)
	type processObservation struct {
		process Process
		handle  windows.Handle
		isOwned bool
	}
	var observed []processObservation
	for _, child := range []*exec.Cmd{taskProcess, detachedProcess, otherGateTest} {
		handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(child.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = windows.CloseHandle(handle) })
		var creation, exit, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
			t.Fatal(err)
		}
		observed = append(observed, processObservation{process: Process{PID: child.Process.Pid, Name: filepath.Base(child.Path), Started: time.Unix(0, creation.Nanoseconds())}, handle: handle, isOwned: child != otherGateTest})
	}
	resources, err := TaskResources(t.Context(), home.Home{Root: filepath.Dir(stateDir), State: stateDir}, meta, "", pipeline.Reader{Root: filepath.Join(root, "gate"), Commands: execx.OSRunner{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	stopped, teardown, stopErr := StopResources(ctx, resources)
	for _, observation := range observed {
		var exitCode uint32
		exitErr := windows.GetExitCodeProcess(observation.handle, &exitCode)
		waitResult, waitErr := windows.WaitForSingleObject(observation.handle, 0)
		evidence := fmt.Sprintf("process=%+v exit=%d exitError=%v wait=%d waitError=%v stopped=%v pending=%+v stopError=%v", observation.process, exitCode, exitErr, waitResult, waitErr, stopped, teardown, stopErr)
		t.Log(evidence)
		if exitErr != nil || waitErr != nil {
			t.Errorf("cannot prove process state: %s", evidence)
			continue
		}
		if !observation.isOwned {
			if slices.Contains(stopped, fmt.Sprintf("%s pid %d", observation.process.Name, observation.process.PID)) {
				t.Errorf("another task's gate test was falsely reported stopped: %s", evidence)
			}
			if exitCode != STILL_ACTIVE || waitResult != uint32(windows.WAIT_TIMEOUT) {
				t.Errorf("another task's gate test is not active: %s", evidence)
			}
			continue
		}
		if problem := stoppedProcessProblem(observation.process, exitCode, waitResult, teardown); problem != "" {
			t.Errorf("%s: %s", problem, evidence)
		}
		if !slices.Contains(stopped, fmt.Sprintf("%s pid %d", observation.process.Name, observation.process.PID)) {
			t.Errorf("owned process was not reported stopped: %s", evidence)
		}
	}
	for _, pending := range teardown {
		if !slices.ContainsFunc(observed, func(observation processObservation) bool {
			return observation.isOwned && observation.process.PID == pending.PID
		}) {
			t.Errorf("pending teardown names a process outside the task: pending=%+v observed=%+v stopped=%v", teardown, observed, stopped)
		}
	}
	if stopErr != nil {
		t.Errorf("Stop failed: stopped=%v pending=%+v error=%v", stopped, teardown, stopErr)
	}
}

func stoppedProcessProblem(process Process, exitCode, waitResult uint32, teardown []state.TeardownProcess) string {
	if exitCode == STILL_ACTIVE {
		return "the task's own process is still active"
	}
	hasTeardown := false
	for _, pending := range teardown {
		if pending.PID != process.PID {
			continue
		}
		if !pending.Started.Equal(process.Started) || pending.Name != process.Name {
			return "pending teardown does not match the owned process identity"
		}
		hasTeardown = true
	}
	if waitResult != windows.WAIT_OBJECT_0 && !hasTeardown {
		return "nonactive process with an unsignaled handle has no pending teardown identity"
	}
	return ""
}

func TestStoppedProcessContractRequiresNonactiveStatusAndIdentifiedTeardown(t *testing.T) {
	process := Process{PID: 42, Name: "fixture.exe", Started: time.Unix(100, 0)}
	pending := state.TeardownProcess{PID: process.PID, Started: process.Started, Name: process.Name}
	for _, testCase := range []struct {
		name         string
		exitCode     uint32
		waitResult   uint32
		teardown     []state.TeardownProcess
		shouldReject bool
	}{
		{name: "completed", exitCode: 1, waitResult: windows.WAIT_OBJECT_0},
		{name: "nonactive with identified teardown", exitCode: 1, waitResult: uint32(windows.WAIT_TIMEOUT), teardown: []state.TeardownProcess{pending}},
		{name: "completed after teardown recorded", exitCode: 1, waitResult: windows.WAIT_OBJECT_0, teardown: []state.TeardownProcess{pending}},
		{name: "nonactive with missing teardown", exitCode: 1, waitResult: uint32(windows.WAIT_TIMEOUT), shouldReject: true},
		{name: "wrong teardown birth", exitCode: 1, waitResult: uint32(windows.WAIT_TIMEOUT), teardown: []state.TeardownProcess{{PID: process.PID, Started: process.Started.Add(time.Second), Name: process.Name}}, shouldReject: true},
		{name: "wrong teardown name", exitCode: 1, waitResult: uint32(windows.WAIT_TIMEOUT), teardown: []state.TeardownProcess{{PID: process.PID, Started: process.Started, Name: "other.exe"}}, shouldReject: true},
		{name: "still active with teardown", exitCode: STILL_ACTIVE, waitResult: uint32(windows.WAIT_TIMEOUT), teardown: []state.TeardownProcess{pending}, shouldReject: true},
		{name: "still active without teardown", exitCode: STILL_ACTIVE, waitResult: uint32(windows.WAIT_TIMEOUT), shouldReject: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			problem := stoppedProcessProblem(process, testCase.exitCode, testCase.waitResult, testCase.teardown)
			if (problem != "") != testCase.shouldReject {
				t.Fatalf("stop contract rejection=%v want=%v: process=%+v exit=%d wait=%d pending=%+v problem=%q", problem != "", testCase.shouldReject, process, testCase.exitCode, testCase.waitResult, testCase.teardown, problem)
			}
		})
	}
}

// A task spawned into the home names its worktree, its extra worktrees, of
// its own project or of another, and its scratch folder there, and every one
// of them is a directory its stop covers; a record naming anything else stops
// nothing.
func TestTaskResourcesCoverAHomeTasksWorktreesAndScratch(t *testing.T) {
	root := t.TempDir()
	h := home.Home{Root: root, State: filepath.Join(root, "state")}
	project := filepath.Join(t.TempDir(), "app")
	meta := state.TaskMeta{
		ID: "g1", Backend: "native", Project: project,
		Worktree: filepath.Join(root, "worktrees", "app", "g1"),
		Extras:   []string{filepath.Join(root, "worktrees", "app", "g1-proof"), filepath.Join(root, "worktrees", "tool", "g1-release")},
		Scratch:  filepath.Join(root, "scratch", "g1"),
		TaskTmp:  filepath.Join(h.State, "tasktmp", "g1"),
	}
	gate := pipeline.Reader{Root: filepath.Join(root, "gate"), Commands: execx.OSRunner{}}

	resources, err := TaskResources(t.Context(), h, meta, "", gate)

	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{meta.Worktree, meta.Extras[0], meta.Extras[1], meta.Scratch, meta.TaskTmp} {
		if !slices.Contains(resources.Directories, want) {
			t.Errorf("directories = %v, want %s among them", resources.Directories, want)
		}
	}
	for name, change := range map[string]func(*state.TaskMeta){
		"a worktree outside the home":      func(m *state.TaskMeta) { m.Worktree = filepath.Join(root, "elsewhere", "g1") },
		"an extra of another task":         func(m *state.TaskMeta) { m.Extras = []string{filepath.Join(root, "worktrees", "app", "g2-proof")} },
		"an extra outside the worktrees":   func(m *state.TaskMeta) { m.Extras = []string{filepath.Join(root, "scratch", "g1-proof")} },
		"an extra in no project folder":    func(m *state.TaskMeta) { m.Extras = []string{filepath.Join(root, "worktrees", "g1-proof")} },
		"a scratch folder of another task": func(m *state.TaskMeta) { m.Scratch = filepath.Join(root, "scratch", "g2") },
	} {
		changed := meta
		change(&changed)
		if _, err := TaskResources(t.Context(), h, changed, "", gate); err == nil {
			t.Errorf("%s: TaskResources = nil, want a refusal", name)
		}
	}
}

// A home whose heavy folders moved to a Dev Drive owns a task's folders in
// either place: a task made before the move keeps its worktree and scratch in
// the home, a new one has them on the drive, and an older task's extra made
// after the move lands on the drive. Anything outside both is still refused.
func TestTaskResourcesCoverATasksFoldersInEitherPlaceOfAMovedHome(t *testing.T) {
	root := t.TempDir()
	devDrive := filepath.Join(t.TempDir(), "CodeGoblins")
	h := home.Home{Root: root, State: filepath.Join(root, "state"), DevDrive: devDrive}
	project := filepath.Join(t.TempDir(), "app")
	gate := pipeline.Reader{Root: filepath.Join(root, "gate"), Commands: execx.OSRunner{}}
	for name, meta := range map[string]state.TaskMeta{
		"made on the drive": {
			ID: "g1", Backend: "native", Project: project,
			Worktree: filepath.Join(devDrive, "worktrees", "app", "g1"),
			Extras:   []string{filepath.Join(devDrive, "worktrees", "app", "g1-proof")},
			Scratch:  filepath.Join(devDrive, "scratch", "g1"),
			TaskTmp:  filepath.Join(h.State, "tasktmp", "g1"),
		},
		"made before the move": {
			ID: "g2", Backend: "native", Project: project,
			Worktree: filepath.Join(root, "worktrees", "app", "g2"),
			Extras:   []string{filepath.Join(devDrive, "worktrees", "app", "g2-after-the-move")},
			Scratch:  filepath.Join(root, "scratch", "g2"),
			TaskTmp:  filepath.Join(h.State, "tasktmp", "g2"),
		},
	} {
		resources, err := TaskResources(t.Context(), h, meta, "", gate)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, want := range []string{meta.Worktree, meta.Extras[0], meta.Scratch, meta.TaskTmp} {
			if !slices.Contains(resources.Directories, want) {
				t.Errorf("%s: directories = %v, want %s among them", name, resources.Directories, want)
			}
		}
	}
	outside := state.TaskMeta{ID: "g3", Backend: "native", Project: project, Worktree: filepath.Join(devDrive, "elsewhere", "g3"), TaskTmp: filepath.Join(h.State, "tasktmp", "g3")}
	if _, err := TaskResources(t.Context(), h, outside, "", gate); err == nil {
		t.Error("a worktree on the drive outside its worktrees folder was taken for the task's")
	}
}

// A helper is its parent's: stopping the parent ends what runs in its
// helper's worktree too, whatever the helper's own stop left behind, and
// nothing of any other goblin.
func TestStoppingAParentStopsWhatRunsInItsHelpersWorktree(t *testing.T) {
	t.Setenv("GOBLINS_VERIFY_DIR", t.TempDir())
	// Arrange
	root := t.TempDir()
	h := home.Home{Root: root, State: filepath.Join(root, "state")}
	project := filepath.Join(t.TempDir(), "app")
	goblin := func(id, parent string) state.TaskMeta {
		meta := state.TaskMeta{ID: id, Parent: parent, Window: "native", Harness: "claude", Kind: "ship", Backend: "native", Project: project,
			Worktree: filepath.Join(root, "worktrees", "app", id), TaskTmp: filepath.Join(h.State, "tasktmp", id), Scratch: filepath.Join(root, "scratch", id)}
		for _, directory := range []string{meta.Worktree, meta.TaskTmp, meta.Scratch} {
			if err := os.MkdirAll(directory, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := state.WriteTaskMeta(h.State, meta); err != nil {
			t.Fatal(err)
		}
		return meta
	}
	parent, helper, other := goblin("g1", ""), goblin("g1-h1", "g1"), goblin("g2", "")
	start := func(directory string) (*exec.Cmd, windows.Handle) {
		child := exec.Command(os.Args[0], "-test.run=^TestLifecycleProcessFixture$")
		child.Dir = directory
		child.Env = append(os.Environ(), "GOBLINS_LIFECYCLE_FIXTURE=1")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
		handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(child.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = windows.CloseHandle(handle) })
		return child, handle
	}
	helperProcess, helperHandle := start(helper.Worktree)
	otherProcess, otherHandle := start(other.Worktree)
	gate := pipeline.Reader{Root: filepath.Join(root, "gate"), Commands: execx.OSRunner{}}

	// Act
	resources, err := TaskResources(t.Context(), h, parent, "", gate)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	stopped, _, stopErr := StopResources(ctx, resources)

	// Assert
	for _, want := range []string{helper.Worktree, helper.TaskTmp, helper.Scratch} {
		if !slices.Contains(resources.Directories, want) {
			t.Errorf("directories = %v, want the helper's %s among them", resources.Directories, want)
		}
	}
	if slices.Contains(resources.Directories, other.Worktree) {
		t.Errorf("directories = %v, want none of g2's", resources.Directories)
	}
	if result, _ := windows.WaitForSingleObject(helperHandle, 30000); result != windows.WAIT_OBJECT_0 {
		t.Errorf("the helper's process pid %d still runs after its parent stopped; stopped %v, error %v", helperProcess.Process.Pid, stopped, stopErr)
	}
	if result, _ := windows.WaitForSingleObject(otherHandle, 0); result != uint32(windows.WAIT_TIMEOUT) {
		t.Errorf("g2's process pid %d ended with g1's stop", otherProcess.Process.Pid)
	}
}

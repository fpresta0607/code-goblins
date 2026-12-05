package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/defender"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

type progressGit struct {
	head, pushed string
}

func progressWakeCount(t *testing.T, service *Service) int {
	t.Helper()
	count := 0
	for _, record := range fleetWakeRecords(t, service.Store.Home, "check") {
		if record.Key == "slow-task" && strings.HasPrefix(record.Detail, "progress_stalled:") {
			count++
		}
	}
	return count
}

func (git *progressGit) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	switch strings.Join(request.Args, " ") {
	case "rev-parse HEAD":
		return execx.Result{Stdout: []byte(git.head)}, nil
	case "symbolic-ref -q HEAD":
		return execx.Result{Stdout: []byte("refs/heads/feat/task\n")}, nil
	case "rev-parse --verify -q refs/remotes/origin/feat/task":
		if git.pushed == "" {
			return execx.Result{ExitCode: 1}, nil
		}
		return execx.Result{Stdout: []byte(git.pushed)}, nil
	}
	return execx.Result{}, fmt.Errorf("unexpected progress read: git %s", strings.Join(request.Args, " "))
}

// askedGit answers each git command from answers, by its words, and keeps
// every command it was asked.
type askedGit struct {
	answers map[string]execx.Result
	asked   []string
}

func (git *askedGit) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	command := strings.Join(request.Args, " ")
	git.asked = append(git.asked, command)
	answer, isKnown := git.answers[command]
	if !isKnown {
		return execx.Result{}, fmt.Errorf("unexpected progress read: git %s", command)
	}
	return answer, nil
}

// The progress read asks git for the commit, the branch checked out and the
// ref that branch was pushed to, and never lists every ref: a listing opened
// each loose ref of the repository the worktrees share, 2,923 files on
// 2026-12-02, and while an open on the system drive took tens of
// milliseconds most goblins' progress reads ran out of time together on
// every pass (#3217).
func TestTheProgressReadAsksOnlyForTheBranchAndItsPushedRef(t *testing.T) {
	head, pushed := strings.Repeat("a", 40), strings.Repeat("b", 40)
	commit := execx.Result{Stdout: []byte(head + "\n")}
	onBranch := execx.Result{Stdout: []byte("refs/heads/fix/task\n")}
	none := execx.Result{ExitCode: 1}
	tests := []struct {
		name       string
		answers    map[string]execx.Result
		wantPushed string
		wantAsked  []string
		wantErr    string
	}{
		{
			name:       "a pushed branch",
			answers:    map[string]execx.Result{"rev-parse HEAD": commit, "symbolic-ref -q HEAD": onBranch, "rev-parse --verify -q refs/remotes/origin/fix/task": {Stdout: []byte(pushed + "\n")}},
			wantPushed: pushed,
			wantAsked:  []string{"rev-parse HEAD", "symbolic-ref -q HEAD", "rev-parse --verify -q refs/remotes/origin/fix/task"},
		},
		{
			name:      "a branch never pushed",
			answers:   map[string]execx.Result{"rev-parse HEAD": commit, "symbolic-ref -q HEAD": onBranch, "rev-parse --verify -q refs/remotes/origin/fix/task": none},
			wantAsked: []string{"rev-parse HEAD", "symbolic-ref -q HEAD", "rev-parse --verify -q refs/remotes/origin/fix/task"},
		},
		{
			name:      "a detached HEAD",
			answers:   map[string]execx.Result{"rev-parse HEAD": commit, "symbolic-ref -q HEAD": none},
			wantAsked: []string{"rev-parse HEAD", "symbolic-ref -q HEAD"},
		},
		{
			name:      "a branch git cannot read",
			answers:   map[string]execx.Result{"rev-parse HEAD": commit, "symbolic-ref -q HEAD": {ExitCode: 128, Stderr: []byte("fatal: bad HEAD\n")}},
			wantAsked: []string{"rev-parse HEAD", "symbolic-ref -q HEAD"},
			wantErr:   "push progress for progress-task: git symbolic-ref exited 128: fatal: bad HEAD",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			git := &askedGit{answers: test.answers}
			service := &Service{Options: Options{Progress: git}}
			meta := state.TaskMeta{ID: "progress-task", Worktree: t.TempDir()}

			// Act
			gotHead, gotPushed, _, err := service.observeWork(context.Background(), meta, "")

			// Assert
			if !slices.Equal(git.asked, test.wantAsked) {
				t.Errorf("the progress read asked %q, want %q", git.asked, test.wantAsked)
			}
			if test.wantErr != "" {
				if err == nil || err.Error() != test.wantErr {
					t.Fatalf("got error %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil || gotHead != head || gotPushed != test.wantPushed {
				t.Fatalf("read head %q and pushed %q (%v), want %q and %q", gotHead, gotPushed, err, head, test.wantPushed)
			}
		})
	}
}

type stalledGit struct {
	progressGit
	stalledDirectories []string
	mu                 sync.Mutex
	stalledDeadlines   []time.Time
}

func (git *stalledGit) Run(ctx context.Context, request execx.Request) (execx.Result, error) {
	if slices.Contains(git.stalledDirectories, request.Dir) {
		deadline, _ := ctx.Deadline()
		git.mu.Lock()
		git.stalledDeadlines = append(git.stalledDeadlines, deadline)
		git.mu.Unlock()
		<-ctx.Done()
		return execx.Result{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return execx.Result{}, err
	}
	return git.progressGit.Run(ctx, request)
}

func TestProgressWatchMeasuresLaterGoblinsPastAStalledWorktree(t *testing.T) {
	service, h := fleetService(t)
	liveGoblin(t, h, "a-stalled-task", h.Root)
	liveGoblin(t, h, "b-later-task", h.Root)
	failedBefore(t, h, "progress:a-stalled-task", "progress:b-later-task")
	head := strings.Repeat("a", 40)
	service.Options.Progress = &stalledGit{progressGit: progressGit{head: head, pushed: head}, stalledDirectories: []string{filepath.Join(h.Root, ".worktrees", "gb-a-stalled-task")}}

	err := service.checkFleet(t.Context(), time.Now().UTC())

	if err == nil || !strings.Contains(err.Error(), "a-stalled-task") || strings.Contains(err.Error(), "b-later-task") {
		t.Fatalf("errors=%v, want only the stalled goblin's", err)
	}
	watched, err := readFleetWakes(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if got := watched.Progress["b-later-task"].Head; got != head {
		t.Fatalf("later goblin head=%q, want it measured past the stalled worktree", got)
	}
}

// One deadline covers every goblin's read in a pass. The goblins it ran out
// on, while at least half the reads finished, are read again on the next
// pass, and are the supervisor's error once the deadline ran out on them
// failingPasses passes in a row.
func TestProgressPassUsesOneDeadlineForAllStalledGoblins(t *testing.T) {
	for _, test := range []struct {
		name            string
		hasFailedBefore bool
	}{
		{"the first pass the deadline ran out", false},
		{"a pass after it kept running out", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, h := fleetService(t)
			var stalledDirectories []string
			for _, id := range []string{"a-stalled", "b-stalled"} {
				liveGoblin(t, h, id, h.Root)
				stalledDirectories = append(stalledDirectories, filepath.Join(h.Root, ".worktrees", "gb-"+id))
			}
			if test.hasFailedBefore {
				failedBefore(t, h, "progress:a-stalled", "progress:b-stalled")
			}
			liveGoblin(t, h, "d-healthy", h.Root)
			head := strings.Repeat("a", 40)
			git := &stalledGit{progressGit: progressGit{head: head, pushed: head}, stalledDirectories: stalledDirectories}
			service.Options.Progress = git

			err := service.checkFleet(t.Context(), time.Now().UTC())

			if isError := errors.Is(err, context.DeadlineExceeded); isError != test.hasFailedBefore {
				t.Fatalf("progress errors=%v, want the stalled probes' deadline an error %t", err, test.hasFailedBefore)
			}
			git.mu.Lock()
			deadlines := slices.Clone(git.stalledDeadlines)
			git.mu.Unlock()
			if len(deadlines) == 0 || slices.ContainsFunc(deadlines, func(deadline time.Time) bool { return !deadline.Equal(deadlines[0]) }) {
				t.Fatalf("the stalled goblins' reads ran to the deadlines %v, want one deadline, the pass's single %s budget, for them all", deadlines, PROGRESS_PASS_TIMEOUT)
			}
			watched, err := readFleetWakes(h.State)
			if err != nil {
				t.Fatal(err)
			}
			if got := watched.Progress["d-healthy"].Head; got != head {
				t.Fatalf("healthy goblin head=%q, want progress recorded within the same pass", got)
			}
		})
	}
}

func TestProgressWatchReportsOnceAndResetsOnRealProgress(t *testing.T) {
	for _, source := range []string{"commit", "push", "gate", "report"} {
		t.Run(source, func(t *testing.T) {
			service, h := fleetService(t)
			liveGoblin(t, h, "slow-task", h.Root)
			git := &progressGit{head: strings.Repeat("a", 40), pushed: strings.Repeat("a", 40)}
			service.Options.Progress = git
			now := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
			writeFile(t, filepath.Join(h.State, "slow-task.status"), now.Format(time.RFC3339)+" working: Implementing recovery\n")
			for _, elapsed := range []time.Duration{0, 19 * time.Minute, 20 * time.Minute, 21 * time.Minute} {
				if err := service.checkFleet(t.Context(), now.Add(elapsed)); err != nil {
					t.Fatal(err)
				}
				wakes := progressWakeCount(t, service)
				want := 0
				if elapsed >= 20*time.Minute {
					want = 1
				}
				if wakes != want {
					t.Fatalf("at %s progress wakes=%d, want %d", elapsed, wakes, want)
				}
			}
			switch source {
			case "commit":
				git.head = strings.Repeat("b", 40)
			case "push":
				git.pushed = strings.Repeat("b", 40)
			case "gate":
				service.Store.db.Tasks["slow-task"] = Evaluation{Generation: "s1", GateStep: "test", At: now.Add(22 * time.Minute)}
				if err := service.Store.save(); err != nil {
					t.Fatal(err)
				}
			case "report":
				writeFile(t, filepath.Join(h.State, "slow-task.status"), now.Add(22*time.Minute).Format(time.RFC3339)+" working: Recovery is tested\n")
			}
			if err := service.checkFleet(t.Context(), now.Add(22*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if err := service.checkFleet(t.Context(), now.Add(41*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if got := progressWakeCount(t, service); got != 1 {
				t.Fatalf("timer was not reset by %s: wakes=%d", source, got)
			}
			if err := service.checkFleet(t.Context(), now.Add(42*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if got := progressWakeCount(t, service); got != 2 {
				t.Fatalf("new stall was not reported: wakes=%d", got)
			}
		})
	}
}

// A goblin whose latest report says it waits on something, finished, or
// asked the CEO expects no commit, push or report until that changes, and
// each of those has its own wake: ci_finished, done, its question. Twenty
// quiet minutes after one is nothing new, so progress_stalled stays for a
// goblin that says it is working.
func TestProgressWatchLeavesAGoblinThatSaidItWaitsOrFinished(t *testing.T) {
	for _, report := range []string{
		"waiting on ci: PR 432 is pushed and its one CI run is going",
		"waiting on overlord: his sign-in on the page",
		// The monitor parks these three exactly as it parks blocked, and each
		// carries its own wake, so twenty quiet minutes is nothing new. They
		// drew a stall until reportKind named them.
		"needs-decision: Shall I take the slower route?",
		"checks-passed: the suite is green and it needs his word",
		"checks_passed: the suite is green and it needs his word",

		"done: PR https://github.com/o/r/pull/432",
		"blocked: Shall I fix the folder trust prompt? options: Fix it (Recommended) | Leave it",
	} {
		t.Run(report, func(t *testing.T) {
			// Arrange
			service, h := fleetService(t)
			liveGoblin(t, h, "slow-task", h.Root)
			service.Options.Progress = &progressGit{head: strings.Repeat("a", 40), pushed: strings.Repeat("a", 40)}
			now := time.Date(2026, 10, 7, 15, 0, 0, 0, time.UTC)
			writeFile(t, filepath.Join(h.State, "slow-task.status"), now.Format(time.RFC3339)+" "+report+"\n")

			// Act
			for _, elapsed := range []time.Duration{0, 25 * time.Minute, 50 * time.Minute} {
				if err := service.checkFleet(t.Context(), now.Add(elapsed)); err != nil {
					t.Fatal(err)
				}
			}

			// Assert
			if got := progressWakeCount(t, service); got != 0 {
				t.Fatalf("progress wakes = %d after %q, want none", got, report)
			}
		})
	}
}

func TestProgressWatchDoesNotTreatRepeatedReportsOrPausedWaitsAsWork(t *testing.T) {
	service, h := fleetService(t)
	liveGoblin(t, h, "slow-task", h.Root)
	service.Options.Progress = &progressGit{head: strings.Repeat("a", 40)}
	now := time.Now().UTC().Truncate(time.Second)
	writeFile(t, filepath.Join(h.State, "slow-task.status"), now.Format(time.RFC3339)+" working: Testing\n")
	if err := service.checkFleet(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.State, "slow-task.status"), now.Add(19*time.Minute).Format(time.RFC3339)+" working: Testing\n")
	if err := service.checkFleet(t.Context(), now.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if progressWakeCount(t, service) != 1 {
		t.Fatal("repeated report hid a stall")
	}
	pausedGoblin(t, h, "slow-task", "overlord", "", now.Add(21*time.Minute))
	if err := service.checkFleet(t.Context(), now.Add(45*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if progressWakeCount(t, service) != 1 {
		t.Fatal("intentional pause reported as a stall")
	}
}

// worktreeGit answers each worktree with its own head on feat/task, pushed
// as it is.
type worktreeGit struct{ heads map[string]string }

func (git *worktreeGit) Run(_ context.Context, request execx.Request) (execx.Result, error) {
	if slices.Equal(request.Args, []string{"symbolic-ref", "-q", "HEAD"}) {
		return execx.Result{Stdout: []byte("refs/heads/feat/task\n")}, nil
	}
	return execx.Result{Stdout: []byte(git.heads[request.Dir])}, nil
}

func stallWakes(t *testing.T, service *Service, id string) int {
	t.Helper()
	count := 0
	for _, record := range fleetWakeRecords(t, service.Store.Home, "check") {
		if record.Key == id && strings.HasPrefix(record.Detail, "progress_stalled:") {
			count++
		}
	}
	return count
}

func TestAParentWaitingOnItsHelperProgressesWithItsHelper(t *testing.T) {
	for _, test := range []struct {
		name     string
		awaited  string
		isFolded bool
	}{
		{"its helper", "parent-task-h1", true},
		{"another task", "other-task", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange: a parent that only waits, on its helper or on another
			// task, while the awaited goblin commits.
			service, h := fleetService(t)
			liveGoblin(t, h, "parent-task", h.Root)
			liveGoblin(t, h, "other-task", h.Root)
			helper := state.TaskMeta{ID: "parent-task-h1", Parent: "parent-task", Project: h.Root, Worktree: filepath.Join(h.Root, ".worktrees", "gb-parent-task-h1"), Harness: "claude", Backend: "native", SpawnGen: "s1"}
			if err := state.WriteTaskMeta(h.State, helper); err != nil {
				t.Fatal(err)
			}
			awaited := filepath.Join(h.Root, ".worktrees", "gb-"+test.awaited)
			git := &worktreeGit{heads: map[string]string{
				filepath.Join(h.Root, ".worktrees", "gb-parent-task"): strings.Repeat("a", 40),
				filepath.Join(h.Root, ".worktrees", "gb-other-task"):  strings.Repeat("a", 40),
				helper.Worktree: strings.Repeat("a", 40),
			}}
			service.Options.Progress = git
			now := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
			writeFile(t, filepath.Join(h.State, "parent-task.status"), now.Format(time.RFC3339)+" waiting on "+test.awaited+": merging its work once it is done\n")
			if err := service.checkFleet(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			git.heads[awaited] = strings.Repeat("b", 40)
			if err := service.checkFleet(t.Context(), now.Add(15*time.Minute)); err != nil {
				t.Fatal(err)
			}

			// Act: 25 minutes after the parent's own last progress, 10 after
			// the awaited goblin's commit.
			err := service.checkFleet(t.Context(), now.Add(25*time.Minute))

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			watched, err := readFleetWakes(h.State)
			if err != nil {
				t.Fatal(err)
			}
			progress := watched.Progress["parent-task"]
			if !test.isFolded {
				if stallWakes(t, service, "parent-task") != 1 || !progress.At.Equal(now) {
					t.Fatalf("a wait on a task that is not its helper took that task's progress: wakes=%d progress=%+v", stallWakes(t, service, "parent-task"), progress)
				}
				return
			}
			if got := stallWakes(t, service, "parent-task"); got != 0 {
				t.Fatalf("parent waiting on its committing helper drew %d progress wakes, want none", got)
			}
			if !progress.At.Equal(now.Add(15*time.Minute)) || progress.Source != "commit (helper parent-task-h1)" {
				t.Fatalf("parent progress=%+v, want its helper's commit at %s", progress, now.Add(15*time.Minute))
			}
			// The helper's own stall is reported once, as the helper's.
			if err := service.checkFleet(t.Context(), now.Add(36*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if helperWakes, parentWakes := stallWakes(t, service, "parent-task-h1"), stallWakes(t, service, "parent-task"); helperWakes != 1 || parentWakes != 0 {
				t.Fatalf("a stalled helper drew %d wakes and its waiting parent %d, want 1 and 0", helperWakes, parentWakes)
			}
			// A paused helper is watched by nobody, so its parent's stall is
			// the parent's to report.
			pause := time.Date(2026, 10, 7, 12, 40, 0, 0, time.UTC)
			if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: helper.ID, Generation: helper.SpawnGen, Operation: "pause-helper", Action: "pause", Phase: "paused", Started: pause, Updated: pause, Pause: &state.PauseCondition{Reason: "overlord", At: pause}, Reason: "overlord"}); err != nil {
				t.Fatal(err)
			}
			if err := service.checkFleet(t.Context(), now.Add(45*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if got := stallWakes(t, service, "parent-task"); got != 1 {
				t.Fatalf("parent waiting on a paused helper drew %d progress wakes, want 1", got)
			}
		})
	}
}

// toolCallGoblin is a native Claude goblin inside one long tool call, read a
// minute at a time as the supervisor reads it: its family tree through the
// board's reader, over a harness whose one job is the tool call, and the
// monitor's latest look at its screen. It commits, pushes and reports nothing.
type toolCallGoblin struct {
	service *Service
	home    home.Home
	clock   time.Time
	// toolCPU is the processor time the tool call has used, screen the
	// digest the monitor read of the goblin's screen, and conversation the
	// goblin's own Claude Code transcript.
	toolCPU      time.Duration
	screen       string
	conversation string
	// isAtAPIError says the monitor read its turn as ended on an API error.
	isAtAPIError bool
}

func newToolCallGoblin(t *testing.T, now time.Time) *toolCallGoblin {
	t.Helper()
	service, h := fleetService(t)
	liveGoblin(t, h, "slow-task", h.Root)
	launched := now.Add(-time.Hour)
	data, err := json.Marshal(host.Record{ID: "slow-task", HostPID: os.Getpid(), HostInstance: thisHostInstance(t), ChildPID: 100, ChildStart: launched, Started: launched, Pipe: "fixture", Token: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(h.State, "hosts", "slow-task.json"), string(data))
	userHome := t.TempDir()
	goblin := &toolCallGoblin{service: service, home: h, clock: now, toolCPU: time.Second, screen: "the suite's first lines", conversation: filepath.Join(userHome, ".claude", "projects", "slow-task", "session-1.jsonl")}
	writeFile(t, goblin.conversation, `{"type":"user","timestamp":"`+now.Format(time.RFC3339)+`"}`+"\n")
	if err := os.Chtimes(goblin.conversation, now, now); err != nil {
		t.Fatal(err)
	}
	service.Options.Tree = &fleettree.Reader{
		Home:     userHome,
		Recorded: func(state.TaskMeta) string { return "session-1" },
		Now:      func() time.Time { return goblin.clock },
		Processes: func() ([]fleettree.Process, error) {
			return []fleettree.Process{
				{PID: 100, ParentPID: 1, Exe: "claude.exe", Created: 1, Started: launched},
				{PID: 102, ParentPID: 100, Exe: "bash.exe", Created: 2, Started: launched.Add(20 * time.Minute)},
				{PID: 103, ParentPID: 102, Exe: "node.exe", Created: 3, Started: launched.Add(20*time.Minute + time.Second), CPU: goblin.toolCPU},
			}, nil
		},
		Listeners: func() (map[int][]int, error) { return nil, nil },
		CommandLine: func(pid int) (string, error) {
			return map[int]string{102: `bash -c "npm run test:browser"`, 103: "node --test"}[pid], nil
		},
	}
	service.Options.Progress = &progressGit{head: strings.Repeat("a", 40), pushed: strings.Repeat("a", 40)}
	writeFile(t, filepath.Join(h.State, "slow-task.status"), now.Format(time.RFC3339)+" working: Running the 432-test browser suite\n")
	return goblin
}

// read takes the supervisor's readings at minute: the monitor's look at the
// screen, the board's tree, then the stall check.
func (g *toolCallGoblin) read(t *testing.T, at time.Time) {
	t.Helper()
	g.clock = at
	observation := monitor.Observation{TaskID: "slow-task", Endpoint: (herdr.Target{}).String(), EndpointVerdict: monitor.ProbePresent, Digest: g.screen, OutputDigest: g.screen, LastObserved: at, LastSeen: at, LastProgress: at, Health: monitor.HealthBusy, Reason: monitor.None}
	if g.isAtAPIError {
		observation.Health, observation.Reason, observation.StaleSince, observation.NextEscalation = monitor.HealthStale, monitor.APIError, &at, &at
	}
	if err := monitor.WriteObservation(g.home.State, observation); err != nil {
		t.Fatal(err)
	}
	g.service.readTrees(t.Context())
	if err := g.service.checkFleet(t.Context(), at); err != nil {
		t.Fatal(err)
	}
}

// On 2026-10-08 the CEO drew about 30 progress_stalled wakes in nine hours for
// goblins plainly at work: a 432-test browser suite, a 200-run stress
// acceptance, a speech-model benchmark. A goblin inside one long tool call
// commits, pushes and reports nothing, but it is working while the tool's
// processes use the processor, its screen fills with output, or its
// transcript grows.
func TestEvidenceOfWorkKeepsALongToolCallFromStalling(t *testing.T) {
	for _, test := range []struct {
		evidence string
		work     func(t *testing.T, goblin *toolCallGoblin, at time.Time)
	}{
		{"its own processes", func(_ *testing.T, goblin *toolCallGoblin, _ time.Time) { goblin.toolCPU += 30 * time.Second }},
		{"screen output", func(_ *testing.T, goblin *toolCallGoblin, at time.Time) {
			goblin.screen = "ok " + at.Format("15:04") + " - board renders"
		}},
		{"transcript", func(t *testing.T, goblin *toolCallGoblin, at time.Time) {
			file, err := os.OpenFile(goblin.conversation, os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = fmt.Fprintf(file, "{\"type\":\"user\",\"timestamp\":%q}\n", at.Format(time.RFC3339))
			if err := errors.Join(err, file.Close(), os.Chtimes(goblin.conversation, at, at)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.evidence, func(t *testing.T) {
			// Arrange
			now := time.Date(2026, 10, 8, 1, 30, 0, 0, time.UTC)
			goblin := newToolCallGoblin(t, now)

			// Act: 45 readings a minute apart, the work showing at each.
			for minute := 0; minute <= 45; minute++ {
				at := now.Add(time.Duration(minute) * time.Minute)
				test.work(t, goblin, at)
				goblin.read(t, at)
			}

			// Assert
			if got := progressWakeCount(t, goblin.service); got != 0 {
				t.Fatalf("a long tool call showing %s drew %d progress_stalled wakes, want none", test.evidence, got)
			}
			watched, err := readFleetWakes(goblin.home.State)
			if err != nil {
				t.Fatal(err)
			}
			if progress := watched.Progress["slow-task"]; progress.Source != test.evidence || !progress.At.Equal(now.Add(45*time.Minute)) {
				t.Fatalf("progress = %+v, want %s at the last reading", progress, test.evidence)
			}
		})
	}
}

// On 2026-10-11 the CEO drew two progress_stalled wakes on a goblin whose
// whole test suite was at work: a test binary under the goblin's own
// launcher had used 916 seconds of processor time. Git Bash had cut the suite
// off from the harness, its first processes were Git Bash's own, which carry
// no mark, and the goblin's script had unset the mark for the rest, so only
// the launcher, which runs from the task's own scratch folder, says whose the
// suite is. The suite's processor time is the goblin's progress.
func TestADetachedSuiteUnderTheGoblinsLauncherKeepsItFromStalling(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 11, 2, 28, 0, 0, time.UTC)
	goblin := newToolCallGoblin(t, now)
	launched := now.Add(-time.Hour)
	testCPU := time.Duration(0)
	minute := 0
	reader := goblin.service.Options.Tree
	reader.Processes = func() ([]fleettree.Process, error) {
		processes := []fleettree.Process{
			{PID: 100, ParentPID: 1, Exe: "claude.exe", Created: 1, Started: launched},
			// The background shell the harness still holds, idle.
			{PID: 102, ParentPID: 100, Exe: "bash.exe", Created: 2, Started: launched.Add(20 * time.Minute)},
			// The suite, cut off from it: its script's shells first.
			{PID: 200, ParentPID: 901, Exe: "bash.exe", Created: 20, Started: now},
			{PID: 201, ParentPID: 200, Exe: "bash.exe", Created: 21, Started: now},
		}
		if minute >= 1 {
			processes = append(processes,
				fleettree.Process{PID: 202, ParentPID: 201, Exe: "go.exe", Created: 22, Started: now.Add(time.Minute)},
				fleettree.Process{PID: 203, ParentPID: 202, Exe: "slow-task.exe", Created: 23, Started: now.Add(time.Minute)},
				fleettree.Process{PID: 204, ParentPID: 203, Exe: "branchsync.test.exe", Created: 24, Started: now.Add(time.Minute), CPU: testCPU},
			)
		}
		return processes, nil
	}
	reader.CommandLine = func(pid int) (string, error) {
		return map[int]string{
			102: `bash -c "source snapshot.sh && eval 'bash tools/whole_suite.sh &'"`,
			200: `"C:\Program Files\Git\usr\bin\bash.exe" /c/scratch/slow-task/tools/whole_suite.sh`,
			201: `"C:\Program Files\Git\usr\bin\bash.exe" /c/scratch/slow-task/tools/gotest.sh`,
			202: `"C:\Program Files\Go\bin\go.exe" test -exec C:\scratch\slow-task\tools\launcher\slow-task.exe -p 1 ./internal/branchsync`,
			203: `C:\scratch\slow-task\tools\launcher\slow-task.exe C:\Temp\cgfm\go-build1\b001\branchsync.test.exe`,
			204: `C:\Temp\cgfm\go-build1\b001\branchsync.test.exe -test.timeout=1h`,
		}[pid], nil
	}
	reader.Owner = func(pid int) string { return map[int]string{203: "slow-task"}[pid] }

	// Act: 45 readings a minute apart, the test binary using the processor
	// from the second on, the screen and the transcript still.
	for ; minute <= 45; minute++ {
		at := now.Add(time.Duration(minute) * time.Minute)
		if minute >= 1 {
			testCPU += 20 * time.Second
		}
		goblin.read(t, at)
	}

	// Assert
	if got := progressWakeCount(t, goblin.service); got != 0 {
		t.Fatalf("a suite at work under the goblin's launcher drew %d progress_stalled wakes, want none", got)
	}
	watched, err := readFleetWakes(goblin.home.State)
	if err != nil {
		t.Fatal(err)
	}
	if progress := watched.Progress["slow-task"]; progress.Source != "its own processes" || !progress.At.Equal(now.Add(45*time.Minute)) {
		t.Fatalf("progress = %+v, want its own processes at the last reading", progress)
	}
}

// On 2026-10-23 the CEO drew a progress_stalled wake on a goblin that had
// reported a wait and then left its browser checks to goblins gate turn --detach
// (#1443). Its run of a node script waited in the heavy line as no test or
// build, so it was taken for a command of the goblin's own, neither a wait
// nor its line moving seen. Once admitted, the run's Vite server listened on
// a port, so it was taken for a server left detached and its processor use
// dropped. The run's waiting and its work are the goblin's progress, also
// after it ends; a goblin that then shows nothing still wakes.
func TestADetachedHeavyRunWaitingThenWorkingKeepsItsGoblinFromStalling(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 23, 20, 43, 16, 0, time.UTC)
	goblin := newToolCallGoblin(t, now)
	writeFile(t, filepath.Join(goblin.home.State, "slow-task.status"), now.Format(time.RFC3339)+" waiting on 14340: the final browser run is next in line\n")
	launched := now.Add(-time.Hour)
	joined, moved, admitted, ended := now.Add(-time.Hour), now.Add(15*time.Minute), now.Add(30*time.Minute), now.Add(40*time.Minute)
	browserCPU := time.Duration(0)
	reader := goblin.service.Options.Tree
	reader.Processes = func() ([]fleettree.Process, error) {
		processes := []fleettree.Process{
			{PID: 100, ParentPID: 1, Exe: "claude.exe", Created: 1, Started: launched},
			{PID: 102, ParentPID: 100, Exe: "bash.exe", Created: 2, Started: launched.Add(20 * time.Minute)},
			{PID: 103, ParentPID: 102, Exe: "node.exe", Created: 3, Started: launched.Add(20*time.Minute + time.Second), CPU: time.Second},
		}
		if goblin.clock.Before(ended) {
			processes = append(processes, fleettree.Process{PID: 300, ParentPID: 904, Exe: "goblins.exe", Created: 30, Started: joined})
		}
		if !goblin.clock.Before(admitted) && goblin.clock.Before(ended) {
			processes = append(processes,
				fleettree.Process{PID: 301, ParentPID: 300, Exe: "node.exe", Created: 31, Started: admitted},
				fleettree.Process{PID: 302, ParentPID: 301, Exe: "node.exe", Created: 32, Started: admitted},
				fleettree.Process{PID: 303, ParentPID: 302, Exe: "chrome.exe", Created: 33, Started: admitted, CPU: browserCPU},
			)
		}
		return processes, nil
	}
	reader.Listeners = func() (map[int][]int, error) { return map[int][]int{301: {5174}}, nil }
	reader.CommandLine = func(pid int) (string, error) {
		return map[int]string{
			102: `bash -c "npm run test:browser"`,
			103: "node --test",
			300: `C:\dev\code-goblins\bin\goblins.exe gate turn --detached -- node run-palette.mjs final-validated`,
			301: `node.exe run-palette.mjs final-validated`,
			302: `node.exe frontend\node_modules\@playwright\test\cli.js test --project=mocked-chrome`,
			303: `chrome.exe --headless --remote-debugging-pipe`,
		}[pid], nil
	}
	reader.Owner = func(pid int) string { return map[int]string{300: "slow-task"}[pid] }
	reader.HeavyLine = func() ([]verify.Standing, []verify.Standing, error) {
		if !goblin.clock.Before(admitted) {
			return []verify.Standing{{Who: "run-palette", PID: 300, Since: admitted}}, nil, nil
		}
		holder := now.Add(-30 * time.Minute)
		if !goblin.clock.Before(moved) {
			holder = moved
		}
		return []verify.Standing{{Who: "another goblin's suite", PID: 777, Since: holder}}, []verify.Standing{{Who: "run-palette", PID: 300, Since: joined}}, nil
	}

	// Act: a reading each minute while the run waits in line, works and
	// ends, then nothing new until a minute before the stall interval past
	// its last work.
	quietUntil := ended.Add(-time.Minute).Add(PROGRESS_THRESHOLD)
	for at := now; at.Before(quietUntil); at = at.Add(time.Minute) {
		if !at.Before(admitted) && at.Before(ended) {
			browserCPU += 30 * time.Second
		}
		goblin.read(t, at)
	}
	before := progressWakeCount(t, goblin.service)
	watched, err := readFleetWakes(goblin.home.State)
	if err != nil {
		t.Fatal(err)
	}
	progress := watched.Progress["slow-task"]
	goblin.read(t, quietUntil)

	// Assert
	if before != 0 {
		t.Fatalf("a goblin whose detached run waited, worked and ended drew %d progress_stalled wakes within %s of the run's last work, want none", before, PROGRESS_THRESHOLD)
	}
	if progress.Source != "its own processes" || !progress.At.Equal(ended.Add(-time.Minute)) {
		t.Fatalf("progress = %+v, want its own processes at the run's last reading", progress)
	}
	if got := progressWakeCount(t, goblin.service); got != 1 {
		t.Fatalf("a goblin quiet for %s after its run ended drew %d progress_stalled wakes, want one", PROGRESS_THRESHOLD, got)
	}
}

// readingMemory reads free memory as *free gigabytes, with commit to spare.
func readingMemory(free *float64) *Dispatch {
	return &Dispatch{
		Memory: func() (Memory, error) {
			return Memory{Available: uint64(*free * gigabyte), CommitAvailable: 12 * gigabyte, Total: 32 * gigabyte}, nil
		},
		Spawn: func(context.Context, []string) (string, error) { return "", nil },
	}
}

// On 2026-10-08 the supervisor woke the CEO four times with "progress for
// <task>: context deadline exceeded" for every goblin at once, three of them
// while memory read under the 4 GB floor (1.9 GB free at 13:00Z, 3.9 GB at
// 19:24Z). A read a starved machine slows tells nothing of the goblin or the
// supervisor, so it is no error however many passes it lasts, while one that
// keeps running out of time with memory at the floor still is.
func TestAProgressReadAMemoryLowSlowsIsNoSupervisorError(t *testing.T) {
	for _, test := range []struct {
		name    string
		free    float64
		isError bool
	}{
		{"memory under the floor", 1.9, false},
		{"memory at the floor", 4.5, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, h := fleetService(t)
			liveGoblin(t, h, "starved-task", h.Root)
			failedBefore(t, h, "progress:starved-task")
			head := strings.Repeat("a", 40)
			service.Options.Progress = &stalledGit{progressGit: progressGit{head: head, pushed: head}, stalledDirectories: []string{filepath.Join(h.Root, ".worktrees", "gb-starved-task")}}
			service.Options.Dispatch = readingMemory(&test.free)

			// Act
			err := service.checkFleet(t.Context(), time.Now().UTC())

			// Assert
			if isError := errors.Is(err, context.DeadlineExceeded); isError != test.isError {
				t.Fatalf("errors = %v at %.1f GB free, want the read's deadline an error %t", err, test.free, test.isError)
			}
		})
	}
}

// slowGit is goblins' worktrees whose reads run out of time: every one's
// while isEverySlow says so, and else each one slow names.
type slowGit struct {
	progressGit
	isEverySlow bool
	slow        map[string]bool
}

func (git *slowGit) Run(ctx context.Context, request execx.Request) (execx.Result, error) {
	if git.isEverySlow || git.slow[request.Dir] {
		return execx.Result{}, context.DeadlineExceeded
	}
	return git.progressGit.Run(ctx, request)
}

// progressUnreadWakes are the details of the check wakes raised for passes
// that read no goblin's progress.
func progressUnreadWakes(t *testing.T, h home.Home) []string {
	t.Helper()
	var details []string
	for _, record := range fleetWakeRecords(t, h, "check") {
		if record.Key == "progress" && strings.HasPrefix(record.Detail, "progress_unread:") {
			details = append(details, record.Detail)
		}
	}
	return details
}

// On 2026-11-04 at 01:10Z every goblin's progress read ran out of time in one
// pass while two test runs held the machine, and each became an error of its
// own (#1630). Reads that all ran out together say the machine was slow, not
// any goblin: no goblin's read is an error, even one that failed on the
// passes before, and its run of failed passes waits for a pass that can tell.
func TestAPassWhoseEveryReadRanOutIsNoGoblinsError(t *testing.T) {
	head := strings.Repeat("a", 40)
	for _, test := range []struct {
		name    string
		reading func(worktrees []string) execx.Runner
	}{
		{"reads that came back having run out", func([]string) execx.Runner {
			return &slowGit{progressGit: progressGit{head: head, pushed: head}, isEverySlow: true}
		}},
		{"reads still running at the pass's deadline", func(worktrees []string) execx.Runner {
			return &stalledGit{progressGit: progressGit{head: head, pushed: head}, stalledDirectories: worktrees}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, h := fleetService(t)
			reads := []string{"progress:a-task", "progress:b-task", "progress:c-task"}
			for _, read := range reads {
				liveGoblin(t, h, strings.TrimPrefix(read, "progress:"), h.Root)
			}
			var worktrees []string
			for _, meta := range liveTasks(h.State) {
				worktrees = append(worktrees, meta.Worktree)
			}
			if len(worktrees) <= len(reads) {
				t.Fatalf("live goblins' worktrees = %q, want the board's own goblin beside the three", worktrees)
			}
			failedBefore(t, h, reads...)
			service.Options.Progress = test.reading(worktrees)

			// Act
			err := service.checkFleet(t.Context(), time.Now().UTC())

			// Assert
			if err != nil {
				t.Fatalf("errors = %v, want none for a pass whose every read ran out", err)
			}
			watched, err := readFleetWakes(h.State)
			if err != nil {
				t.Fatal(err)
			}
			for _, read := range reads {
				if watched.Failing[read] != failingPasses-1 {
					t.Errorf("%s failed passes = %d, want the %d before it kept", read, watched.Failing[read], failingPasses-1)
				}
			}
			if wakes := fleetWakeRecords(t, h, "check"); len(wakes) != 0 {
				t.Fatalf("check wakes = %+v, want none after one pass", wakes)
			}
		})
	}
}

// Passes on which every read runs out leave the stall check blind. The CEO
// is told once, when they have lasted as long as a stall takes to tell, and
// told again only after a pass that read a goblin ended them.
func TestPassesThatReadNoGoblinWakeTheCEOOnceTheyLastAStall(t *testing.T) {
	// Arrange
	service, h := fleetService(t)
	for _, id := range []string{"a-task", "b-task", "c-task"} {
		liveGoblin(t, h, id, h.Root)
	}
	head := strings.Repeat("a", 40)
	git := &slowGit{progressGit: progressGit{head: head, pushed: head}}
	service.Options.Progress = git
	start := time.Date(2026, 11, 4, 1, 10, 0, 0, time.UTC)
	var others []state.TaskMeta
	for _, meta := range liveTasks(h.State) {
		if meta.ID != "a-task" {
			others = append(others, meta)
		}
	}

	// A pass runs every minute, from minute from to minute to.
	for _, stretch := range []struct {
		from, to    int
		isEverySlow bool
		isOneRead   bool
		wakes       int
	}{
		{0, 19, true, false, 0}, {20, 21, true, false, 1},
		{22, 22, true, true, 1},
		{23, 43, true, false, 1},
		{44, 44, false, false, 1},
		{45, 64, true, false, 1}, {65, 65, true, false, 2},
	} {
		for minute := stretch.from; minute <= stretch.to; minute++ {
			git.isEverySlow = stretch.isEverySlow
			at := start.Add(time.Duration(minute) * time.Minute)
			for _, meta := range others {
				record := state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-" + meta.ID, Action: "resume", Phase: "running"}
				if stretch.isOneRead {
					record = state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-" + meta.ID, Action: "pause", Phase: "paused", Pause: &state.PauseCondition{Reason: "overlord", At: at}}
				}
				if err := state.WriteLifecycle(h.State, record); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			if err := service.checkFleet(t.Context(), at); err != nil {
				t.Fatalf("at minute %d: %v", minute, err)
			}

			// Assert
			wakes := progressUnreadWakes(t, h)
			if len(wakes) != stretch.wakes {
				t.Fatalf("at minute %d (every read running out: %t, a-task alone read: %t) progress_unread wakes = %d, want %d: %q", minute, stretch.isEverySlow, stretch.isOneRead, len(wakes), stretch.wakes, wakes)
			}
			for _, detail := range wakes {
				if strings.Contains(detail, "-task") || strings.Contains(detail, "task-1") {
					t.Fatalf("wake %q names a goblin, want the machine", detail)
				}
				if !strings.Contains(detail, "goblins gate turns") {
					t.Fatalf("wake %q, want it to name goblins gate turns, which shows the runs holding the machine", detail)
				}
			}
		}
	}
}

// A pass with no goblin to read, every goblin ended or paused, hides no stall,
// so it ends the blind spell: the fleet that comes back is told of its own
// spell once that has lasted as long as a stall takes to tell, whether or not
// the spell before it woke the CEO.
func TestAPassWithNoGoblinToReadEndsTheBlindSpell(t *testing.T) {
	for _, quiet := range []struct {
		name              string
		goQuiet, comeBack func(t *testing.T, h home.Home, at time.Time)
	}{
		{"every goblin ended", func(t *testing.T, h home.Home, _ time.Time) {
			for _, meta := range liveTasks(h.State) {
				if err := os.Remove(state.TaskMetaPath(h.State, meta.ID)); err != nil {
					t.Fatal(err)
				}
			}
		}, func(t *testing.T, h home.Home, _ time.Time) {
			liveGoblin(t, h, "d-task", h.Root)
			liveGoblin(t, h, "e-task", h.Root)
		}},
		{"every goblin paused", func(t *testing.T, h home.Home, at time.Time) {
			for _, meta := range liveTasks(h.State) {
				if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, Operation: "pause-" + meta.ID, Action: "pause", Phase: "paused", Pause: &state.PauseCondition{Reason: "overlord", At: at}}); err != nil {
					t.Fatal(err)
				}
			}
		}, func(t *testing.T, h home.Home, _ time.Time) {
			for _, meta := range liveTasks(h.State) {
				if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: meta.ID, Generation: meta.SpawnGen, Operation: "resume-" + meta.ID, Action: "resume", Phase: "running"}); err != nil {
					t.Fatal(err)
				}
			}
		}},
	} {
		for _, spell := range []struct {
			name   string
			lasted time.Duration
			wakes  int
		}{
			{"a spell that had not woken", 10 * time.Minute, 0},
			{"a spell that had woken", 26 * time.Minute, 1},
		} {
			t.Run(quiet.name+" after "+spell.name, func(t *testing.T) {
				// Arrange: a pass every minute, so no gap in the passes ends
				// the spell.
				service, h := fleetService(t)
				for _, id := range []string{"a-task", "b-task", "c-task"} {
					liveGoblin(t, h, id, h.Root)
				}
				head := strings.Repeat("a", 40)
				service.Options.Progress = &slowGit{progressGit: progressGit{head: head, pushed: head}, isEverySlow: true}
				start := time.Date(2026, 11, 4, 1, 10, 0, 0, time.UTC)
				quietAt, back := start.Add(spell.lasted), start.Add(40*time.Minute)
				pass := func(at time.Time, wakes int) {
					t.Helper()
					if err := service.checkFleet(t.Context(), at); err != nil {
						t.Fatalf("at %s: %v", at.Format("15:04Z"), err)
					}
					if got := progressUnreadWakes(t, h); len(got) != wakes {
						t.Fatalf("at %s progress_unread wakes = %d, want %d: %q", at.Format("15:04Z"), len(got), wakes, got)
					}
				}
				for at := start; at.Before(quietAt); at = at.Add(time.Minute) {
					pass(at, min(spell.wakes, int(at.Sub(start)/PROGRESS_THRESHOLD)))
				}
				quiet.goQuiet(t, h, quietAt)
				for at := quietAt; at.Before(back); at = at.Add(time.Minute) {
					pass(at, spell.wakes)
				}
				quiet.comeBack(t, h, back)

				// Act and assert: the fleet's first pass runs out, and so does
				// every pass for the 20 minutes after it.
				for at := back; at.Before(back.Add(PROGRESS_THRESHOLD)); at = at.Add(time.Minute) {
					pass(at, spell.wakes)
				}
				pass(back.Add(PROGRESS_THRESHOLD), spell.wakes+1)
				if wakes := progressUnreadWakes(t, h); !strings.Contains(wakes[len(wakes)-1], "since 01:50Z") {
					t.Fatalf("wake %q, want the spell that began with the fleet's first pass at 01:50Z", wakes[len(wakes)-1])
				}
			})
		}
	}
}

// A blind spell counts only time the supervisor watched. A supervisor that
// stopped mid-spell, crashed or with the machine asleep, starts a new spell
// at its first pass back: it does not wake the CEO at once for the hours it
// was down, and the spell before, woken or not, keeps no hold on this one.
func TestAGapInThePassesStartsTheBlindSpellAgain(t *testing.T) {
	for _, spell := range []struct {
		name   string
		lasted time.Duration
		wakes  int
	}{
		{"a spell that had not woken", 5 * time.Minute, 0},
		{"a spell that had woken", 20 * time.Minute, 1},
	} {
		t.Run(spell.name, func(t *testing.T) {
			// Arrange
			service, h := fleetService(t)
			for _, id := range []string{"a-task", "b-task", "c-task"} {
				liveGoblin(t, h, id, h.Root)
			}
			head := strings.Repeat("a", 40)
			service.Options.Progress = &slowGit{progressGit: progressGit{head: head, pushed: head}, isEverySlow: true}
			start := time.Date(2026, 11, 3, 18, 0, 0, 0, time.UTC)
			back := time.Date(2026, 11, 4, 8, 0, 0, 0, time.UTC)
			pass := func(at time.Time, wakes int) {
				t.Helper()
				if err := service.checkFleet(t.Context(), at); err != nil {
					t.Fatalf("at %s: %v", at.Format("15:04Z"), err)
				}
				if got := progressUnreadWakes(t, h); len(got) != wakes {
					t.Fatalf("at %s progress_unread wakes = %d, want %d: %q", at.Format("15:04Z"), len(got), wakes, got)
				}
			}
			for at := start; !at.After(start.Add(spell.lasted)); at = at.Add(time.Minute) {
				pass(at, int(at.Sub(start)/PROGRESS_THRESHOLD))
			}

			// Act and assert: the supervisor is back at 08:00Z with every read
			// still running out.
			for at := back; at.Before(back.Add(PROGRESS_THRESHOLD)); at = at.Add(time.Minute) {
				pass(at, spell.wakes)
			}
			pass(back.Add(PROGRESS_THRESHOLD), spell.wakes+1)
			if wakes := progressUnreadWakes(t, h); !strings.Contains(wakes[len(wakes)-1], "for 20 minutes, since 08:00Z") {
				t.Fatalf("wake %q, want the spell that began with the first pass back at 08:00Z", wakes[len(wakes)-1])
			}
		})
	}
}

// A reading that starts as the one before it ended, in the same tick of the
// clock or a few milliseconds before it by a slewed wall clock, is no gap in
// the passes, so the spell goes on and wakes once it lasted a stall. A clock
// stepped back hours is a gap, and starts the spell again.
func TestOnlyAGapOfMinutesEitherWayStartsTheBlindSpellAgain(t *testing.T) {
	at := time.Date(2026, 11, 4, 1, 30, 0, 0, time.UTC)
	for _, test := range []struct {
		name       string
		passEnded  time.Time
		spellSince time.Time
		wakes      int
	}{
		{"the last reading ended as this one started", at, at.Add(-PROGRESS_THRESHOLD), 1},
		{"the last reading ended 5ms after this one started", at.Add(5 * time.Millisecond), at.Add(-PROGRESS_THRESHOLD), 1},
		{"the last reading ended hours after this one started", at.Add(3 * time.Hour), at, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, h := fleetService(t)
			for _, id := range []string{"a-task", "b-task", "c-task"} {
				liveGoblin(t, h, id, h.Root)
			}
			head := strings.Repeat("a", 40)
			service.Options.Progress = &slowGit{progressGit: progressGit{head: head, pushed: head}, isEverySlow: true}
			if err := writeFleetWakes(h.State, fleetWakes{ProgressUnreadSince: at.Add(-PROGRESS_THRESHOLD), ProgressPassAt: test.passEnded}); err != nil {
				t.Fatal(err)
			}

			// Act
			err := service.checkFleet(t.Context(), at)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			watched, err := readFleetWakes(h.State)
			if err != nil {
				t.Fatal(err)
			}
			if !watched.ProgressUnreadSince.Equal(test.spellSince) {
				t.Errorf("blind spell since %s, want %s", watched.ProgressUnreadSince.Format(time.RFC3339Nano), test.spellSince.Format(time.RFC3339Nano))
			}
			wakes := progressUnreadWakes(t, h)
			if len(wakes) != test.wakes {
				t.Fatalf("progress_unread wakes = %d, want %d: %q", len(wakes), test.wakes, wakes)
			}
			if test.wakes > 0 && !strings.Contains(wakes[0], "for 20 minutes, since 01:10Z") {
				t.Errorf("wake %q, want the spell that began at 01:10Z", wakes[0])
			}
		})
	}
}

// A reading's checks after its progress pass are part of the reading: on a
// loaded machine its Defender read can hold it for minutes, and the next
// reading starts as it ends. The gap that starts a blind spell again runs from
// the reading's end, after those checks, to the next reading's start, so no
// check of the reading can open one.
func TestAReadAfterTheProgressPassIsNoGapInThePasses(t *testing.T) {
	// Arrange
	service, h := fleetService(t)
	for _, id := range []string{"a-task", "b-task", "c-task"} {
		liveGoblin(t, h, id, h.Root)
	}
	head := strings.Repeat("a", 40)
	service.Options.Progress = &slowGit{progressGit: progressGit{head: head, pushed: head}, isEverySlow: true}
	at := time.Date(2026, 11, 4, 1, 10, 0, 0, time.UTC)
	if err := writeFleetWakes(h.State, fleetWakes{DefenderSince: at.Add(-time.Hour), Woke: map[string]time.Time{"defender": at.Add(-defenderEvery - time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	var started time.Time
	var readBegan time.Duration
	isRead := false
	service.Options.Defender = func(context.Context, time.Time) (defender.Report, error) {
		readBegan, isRead = time.Since(started), true
		// A tenth of a second stands for the minutes a loaded machine holds it.
		time.Sleep(100 * time.Millisecond)
		return defender.Report{}, nil
	}

	// Act
	started = time.Now()
	err := service.checkFleet(t.Context(), at)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if !isRead {
		t.Fatal("Defender was not read, want its read due in this reading")
	}
	watched, err := readFleetWakes(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if readAt := at.Add(readBegan); !watched.ProgressPassAt.After(readAt) {
		t.Errorf("progress pass at %s, want the reading's end, after its Defender read began at %s", watched.ProgressPassAt.Format(time.RFC3339Nano), readAt.Format(time.RFC3339Nano))
	}
}

// machineClocksAt are a machine's two clocks as a test sets them: the wall
// clock, which runs on while the machine sleeps, and how long it was awake.
type machineClocksAt struct {
	mu    sync.Mutex
	wall  time.Time
	awake time.Duration
}

func (clocks *machineClocksAt) read() (time.Time, time.Duration) {
	clocks.mu.Lock()
	defer clocks.mu.Unlock()
	return clocks.wall, clocks.awake
}

// sleep moves the wall clock on by length, as the machine's sleep does.
func (clocks *machineClocksAt) sleep(length time.Duration) {
	clocks.mu.Lock()
	defer clocks.mu.Unlock()
	clocks.wall = clocks.wall.Add(length)
}

// work moves both clocks on by length, as the machine's slow work does.
func (clocks *machineClocksAt) work(length time.Duration) {
	clocks.mu.Lock()
	defer clocks.mu.Unlock()
	clocks.wall = clocks.wall.Add(length)
	clocks.awake += length
}

// pausingGit is a progress read that runs out of time, the first of which
// takes pause inside it.
type pausingGit struct {
	slowGit
	once  sync.Once
	pause func()
}

func (git *pausingGit) Run(ctx context.Context, request execx.Request) (execx.Result, error) {
	git.once.Do(git.pause)
	return git.slowGit.Run(ctx, request)
}

// A machine that sleeps inside a reading, in its progress probe, was not
// watched while it slept, as one that sleeps between readings was not: on
// waking, the next reading starts the blind spell again. Go's monotonic clock
// on Windows counts the sleep, which stamped the reading's end after the wake
// and woke the CEO at once with a spell spanning the night (#2053). A reading
// whose work is only slow, minutes on a loaded machine, was watched
// throughout, so the spell goes on through it and wakes once it lasted a
// stall.
func TestASleepInsideAReadingStartsTheBlindSpellAgain(t *testing.T) {
	spellSince := time.Date(2026, 11, 3, 18, 0, 0, 0, time.UTC)
	at := spellSince.Add(5 * time.Minute)
	for _, test := range []struct {
		name       string
		pause      func(clocks *machineClocksAt)
		next       time.Time
		spellSince time.Time
		wakes      int
	}{
		{"the machine slept 14 hours in the reading's progress probe", func(clocks *machineClocksAt) { clocks.sleep(14 * time.Hour) }, at.Add(14 * time.Hour), at.Add(14 * time.Hour), 0},
		{"the reading's work took 15 minutes on a loaded machine", func(clocks *machineClocksAt) { clocks.work(15 * time.Minute) }, at.Add(15 * time.Minute), spellSince, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange: every read has run out since 18:00Z, and the reading
			// before ended as this one starts.
			service, h := fleetService(t)
			for _, id := range []string{"a-task", "b-task", "c-task"} {
				liveGoblin(t, h, id, h.Root)
			}
			clocks := &machineClocksAt{wall: at, awake: time.Hour}
			service.Options.Clocks = clocks.read
			head := strings.Repeat("a", 40)
			service.Options.Progress = &pausingGit{slowGit: slowGit{progressGit: progressGit{head: head, pushed: head}, isEverySlow: true}, pause: func() { test.pause(clocks) }}
			if err := writeFleetWakes(h.State, fleetWakes{ProgressUnreadSince: spellSince, ProgressPassAt: at}); err != nil {
				t.Fatal(err)
			}
			if err := service.checkFleet(t.Context(), at); err != nil {
				t.Fatal(err)
			}

			// Act: the next reading starts as the paused one ends, with every
			// read still running out.
			err := service.checkFleet(t.Context(), test.next)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			watched, err := readFleetWakes(h.State)
			if err != nil {
				t.Fatal(err)
			}
			if !watched.ProgressUnreadSince.Equal(test.spellSince) {
				t.Errorf("blind spell since %s, want %s", watched.ProgressUnreadSince.Format(time.RFC3339), test.spellSince.Format(time.RFC3339))
			}
			wakes := progressUnreadWakes(t, h)
			if len(wakes) != test.wakes {
				t.Fatalf("progress_unread wakes = %d, want %d: %q", len(wakes), test.wakes, wakes)
			}
			if test.wakes > 0 && !strings.Contains(wakes[0], "for 20 minutes, since 18:00Z") {
				t.Errorf("wake %q, want the spell that began at 18:00Z", wakes[0])
			}
		})
	}
}

// A pass the supervisor's own stop cut short, its reads ended with the
// supervisor, read neither the machine nor any goblin: it starts no blind
// spell and adds to no goblin's run of failed passes.
func TestAPassTheSupervisorsStopCutShortTellsNothing(t *testing.T) {
	// Arrange
	service, h := fleetService(t)
	reads := []string{"progress:a-task", "progress:b-task", "progress:c-task"}
	for _, read := range reads {
		liveGoblin(t, h, strings.TrimPrefix(read, "progress:"), h.Root)
	}
	var worktrees []string
	for _, meta := range liveTasks(h.State) {
		worktrees = append(worktrees, meta.Worktree)
	}
	failedBefore(t, h, reads...)
	head := strings.Repeat("a", 40)
	service.Options.Progress = &stalledGit{progressGit: progressGit{head: head, pushed: head}, stalledDirectories: worktrees}
	stopping, stop := context.WithCancel(t.Context())
	stop()
	at := time.Date(2026, 11, 4, 1, 10, 0, 0, time.UTC)

	// Act
	_ = service.checkFleet(stopping, at)

	// Assert
	watched, err := readFleetWakes(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if watched.ProgressPassAt.Before(at) {
		t.Errorf("progress pass ended at %s, want the pass from %s to have run", watched.ProgressPassAt, at)
	}
	if !watched.ProgressUnreadSince.IsZero() {
		t.Errorf("blind spell since %s, want none from a pass the stop cut short", watched.ProgressUnreadSince)
	}
	for _, read := range reads {
		if watched.Failing[read] != failingPasses-1 {
			t.Errorf("%s failed passes = %d, want the %d before it kept", read, watched.Failing[read], failingPasses-1)
		}
	}
}

// A goblin whose read keeps running out of time while the others are read in
// the same pass is the goblin's own failure, and wakes the CEO naming it once
// it failed failingPasses passes in a row. A pass whose every read ran out
// between them tells nothing of it and does not end that run.
func TestAGoblinWhoseReadKeepsRunningOutWhileOthersAreReadWakesTheCEO(t *testing.T) {
	// Arrange
	handler, h := startBoard(t, 8*gigabyte, &spawnRecorder{})
	service := handler.Service
	service.work, service.subscribers = make(chan struct{}, 1), map[chan struct{}]struct{}{}
	for _, id := range []string{"a-slow-task", "b-task", "c-task"} {
		liveGoblin(t, h, id, h.Root)
	}
	head := strings.Repeat("a", 40)
	git := &slowGit{progressGit: progressGit{head: head, pushed: head}, slow: map[string]bool{filepath.Join(h.Root, ".worktrees", "gb-a-slow-task"): true}}
	service.Options.Progress = git
	start := time.Now().UTC().Truncate(time.Minute)

	for pass, step := range []struct {
		isEverySlow bool
		wakes       int
	}{{false, 0}, {true, 0}, {false, 0}, {false, 1}} {
		git.isEverySlow = step.isEverySlow

		// Act
		_ = service.checkFleet(t.Context(), start.Add(time.Duration(pass)*time.Minute))
		service.cycle(t.Context(), true)

		// Assert
		var wakes []string
		for _, detail := range supervisorErrorWakes(t, service) {
			if strings.Contains(detail, "progress for") {
				wakes = append(wakes, detail)
			}
		}
		if len(wakes) != step.wakes {
			t.Fatalf("after pass %d (every read running out: %t) the CEO had %d progress wakes, want %d: %q", pass+1, step.isEverySlow, len(wakes), step.wakes, wakes)
		}
		for _, detail := range wakes {
			if !strings.Contains(detail, "progress for a-slow-task: context deadline exceeded") || strings.Contains(detail, "b-task") || strings.Contains(detail, "c-task") || strings.Contains(detail, "task-1") {
				t.Fatalf("wake %q, want it to name the slow goblin alone", detail)
			}
		}
	}
}

// slowGate is a gate whose every run progress read runs out of time, as the
// gate's own process starts do on a loaded machine.
type slowGate struct{}

func (slowGate) Progress(context.Context, string, string) (pipeline.Progress, error) {
	return pipeline.Progress{}, context.DeadlineExceeded
}

func (slowGate) CanSteer(context.Context, string, string, string) error { return nil }

func (slowGate) CanTypeFreshDetached(context.Context, string) error { return nil }

// A no-mistakes goblin's progress read asks the gate for its run after its two
// git calls, so on a loaded machine those reads run out while a plain
// goblin's finishes (#2039). A pass where most reads ran out says the machine
// was slow: it counts against no goblin and keeps each one's run of failed
// passes. A pass where at least half the reads finished in time still counts
// each read that ran out against its goblin.
func TestAPassWhereMostReadsRanOutIsNoGoblinsError(t *testing.T) {
	head := strings.Repeat("a", 40)
	for _, test := range []struct {
		name                   string
		noMistakes, plain      []string
		isGoblinsError         bool
		isBlindSpellStartedNow bool
	}{
		{"the no-mistakes goblins' reads ran out and a plain goblin's finished", []string{"a-gated"}, []string{"b-plain"}, false, true},
		{"as many reads finished as ran out", []string{"a-gated"}, []string{"b-plain", "c-plain"}, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, h := fleetService(t)
			for _, id := range test.noMistakes {
				meta := state.TaskMeta{ID: id, Project: h.Root, Worktree: filepath.Join(h.Root, ".worktrees", "gb-"+id), Harness: "claude", Mode: "no-mistakes", Backend: "native", SpawnGen: "s1"}
				if err := state.WriteTaskMeta(h.State, meta); err != nil {
					t.Fatal(err)
				}
			}
			for _, id := range test.plain {
				liveGoblin(t, h, id, h.Root)
			}
			var gated []string
			for _, meta := range liveTasks(h.State) {
				if meta.Mode == "no-mistakes" {
					gated = append(gated, "progress:"+meta.ID)
				}
			}
			reads := len(liveTasks(h.State))
			if isMostRanOut := len(gated)*2 > reads; isMostRanOut == test.isGoblinsError {
				t.Fatalf("%d of %d goblins in no-mistakes mode, want most of them %t", len(gated), reads, !test.isGoblinsError)
			}
			failedBefore(t, h, gated...)
			service.Options.Progress = &progressGit{head: head, pushed: head}
			service.Options.Gate = slowGate{}
			at := time.Date(2026, 11, 4, 8, 20, 0, 0, time.UTC)

			// Act
			err := service.checkFleet(t.Context(), at)

			// Assert
			if isError := errors.Is(err, context.DeadlineExceeded); isError != test.isGoblinsError {
				t.Fatalf("errors = %v, want the gated goblins' deadline an error %t", err, test.isGoblinsError)
			}
			for _, read := range gated {
				if isNamed := err != nil && strings.Contains(err.Error(), strings.TrimPrefix(read, "progress:")); isNamed != test.isGoblinsError {
					t.Errorf("errors = %v, want %s named %t", err, read, test.isGoblinsError)
				}
			}
			for _, id := range test.plain {
				if err != nil && strings.Contains(err.Error(), id) {
					t.Errorf("errors = %v, want the plain goblin %s, whose read finished, unnamed", err, id)
				}
			}
			watched, err := readFleetWakes(h.State)
			if err != nil {
				t.Fatal(err)
			}
			for _, read := range gated {
				want := failingPasses - 1
				if test.isGoblinsError {
					want = failingPasses
				}
				if watched.Failing[read] != want {
					t.Errorf("%s failed passes = %d, want %d", read, watched.Failing[read], want)
				}
			}
			for _, id := range test.plain {
				if got := watched.Progress[id].Head; got != head {
					t.Errorf("plain goblin %s head = %q, want it measured within the pass", id, got)
				}
			}
			if isStarted := watched.ProgressUnreadSince.Equal(at); isStarted != test.isBlindSpellStartedNow {
				t.Errorf("blind spell since %s, want it started at this pass %t", watched.ProgressUnreadSince, test.isBlindSpellStartedNow)
			}
		})
	}
}

// A pass where most reads ran out tells nothing of the goblins whose reads ran
// out, but the goblins it did read are still judged: a plain goblin that shows
// nothing new for a stall's length while the no-mistakes goblins' gate reads
// keep running out is still raised.
func TestAPassWhereMostReadsRanOutStillJudgesTheGoblinsItRead(t *testing.T) {
	// Arrange
	service, h := fleetService(t)
	meta := state.TaskMeta{ID: "a-gated", Project: h.Root, Worktree: filepath.Join(h.Root, ".worktrees", "gb-a-gated"), Harness: "claude", Mode: "no-mistakes", Backend: "native", SpawnGen: "s1"}
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	liveGoblin(t, h, "b-plain", h.Root)
	var gated []string
	for _, meta := range liveTasks(h.State) {
		if meta.Mode == "no-mistakes" {
			gated = append(gated, meta.ID)
		}
	}
	if reads := len(liveTasks(h.State)); len(gated)*2 <= reads {
		t.Fatalf("%d of %d goblins in no-mistakes mode, want most of them", len(gated), reads)
	}
	head := strings.Repeat("a", 40)
	service.Options.Progress = &progressGit{head: head, pushed: head}
	service.Options.Gate = slowGate{}
	at := time.Date(2026, 11, 4, 8, 20, 0, 0, time.UTC)

	// Act
	for _, pass := range []time.Time{at, at.Add(PROGRESS_THRESHOLD + time.Minute)} {
		if err := service.checkFleet(t.Context(), pass); err != nil {
			t.Fatalf("pass at %s: %v, want no goblin's error", pass, err)
		}
	}

	// Assert
	if got := stallWakes(t, service, "b-plain"); got != 1 {
		t.Errorf("b-plain progress_stalled wakes = %d, want 1", got)
	}
	for _, id := range gated {
		if got := stallWakes(t, service, id); got != 0 {
			t.Errorf("%s, whose reads ran out, progress_stalled wakes = %d, want none", id, got)
		}
	}
}

// While memory reads under the floor the monitor's look at a screen and the
// board's reading of a family tree go stale as every read slows, and a goblin
// working through it would read as still. A goblin whose evidence went unread
// then is not called stalled: its clock waits for a reading that can see it.
// With memory at the floor an unread goblin still wakes the CEO, naming what
// was not read.
func TestAGoblinWhoseEvidenceAMemoryLowLeftUnreadIsNotCalledStalled(t *testing.T) {
	for _, test := range []struct {
		name  string
		free  float64
		wakes int
	}{
		{"memory under the floor", 1.9, 0},
		{"memory at the floor", 4.5, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			now := time.Date(2026, 10, 8, 14, 44, 0, 0, time.UTC)
			goblin := newToolCallGoblin(t, now)
			free := 8.0
			goblin.service.Options.Dispatch = readingMemory(&free)
			goblin.read(t, now)

			// Act: 30 readings a minute apart that see neither its screen
			// nor its tree.
			free = test.free
			for minute := 1; minute <= 30; minute++ {
				if err := goblin.service.checkFleet(t.Context(), now.Add(time.Duration(minute)*time.Minute)); err != nil {
					t.Fatal(err)
				}
			}

			// Assert
			if got := progressWakeCount(t, goblin.service); got != test.wakes {
				t.Fatalf("%d progress wakes at %.1f GB free with its evidence unread, want %d", got, test.free, test.wakes)
			}
		})
	}
}

// A goblin whose screen, transcript and processes are all still for the
// window has stopped: it wakes once, and again only after evidence of
// progress has come and stopped again.
func TestAWedgedGoblinWithAStillScreenAndAnIdleTreeWakesOnce(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 8, 1, 30, 0, 0, time.UTC)
	goblin := newToolCallGoblin(t, now)
	readUntil := func(from, to int) {
		for minute := from; minute <= to; minute++ {
			goblin.read(t, now.Add(time.Duration(minute)*time.Minute))
		}
	}

	// Act and assert: still for 41 minutes, then output, then still again.
	readUntil(0, 19)
	if got := progressWakeCount(t, goblin.service); got != 0 {
		t.Fatalf("progress wakes = %d inside the window, want none", got)
	}
	readUntil(20, 41)
	if got := progressWakeCount(t, goblin.service); got != 1 {
		t.Fatalf("a still goblin drew %d progress wakes over 41 minutes, want exactly one", got)
	}
	goblin.screen = "the suite printed again"
	readUntil(42, 61)
	if got := progressWakeCount(t, goblin.service); got != 1 {
		t.Fatalf("progress wakes = %d within the window after new output, want still one", got)
	}
	readUntil(62, 62)
	if got := progressWakeCount(t, goblin.service); got != 2 {
		t.Fatalf("progress wakes = %d once the output stopped for the window again, want two", got)
	}
	records := fleetWakeRecords(t, goblin.home, "check")
	detail := records[len(records)-1].Detail
	for _, want := range []string{"progress_stalled: slow-task has shown no", "screen output", "transcript", "its own processes", "last progress: screen output"} {
		if !strings.Contains(detail, want) {
			t.Errorf("wake %q lacks %q", detail, want)
		}
	}
}

// A goblin whose turn ended on an API error draws one wake from the monitor
// that names the error, and the supervisor carries it on once the API answers
// again, so no progress_stalled wake calls it stalled however long the API
// stays down (#2863).
func TestAGoblinWhoseTurnEndedOnAnAPIErrorIsNotCalledStalled(t *testing.T) {
	// Arrange
	now := time.Date(2026, 11, 24, 21, 40, 0, 0, time.UTC)
	goblin := newToolCallGoblin(t, now)
	goblin.isAtAPIError = true

	// Act: still for 41 minutes.
	for minute := 0; minute <= 41; minute++ {
		goblin.read(t, now.Add(time.Duration(minute)*time.Minute))
	}

	// Assert
	if got := progressWakeCount(t, goblin.service); got != 0 {
		t.Errorf("a goblin at an API error drew %d progress_stalled wakes over 41 minutes, want none", got)
	}
}

// waitedGate is a goblin's no-mistakes run as the pipeline's reader gives
// it: the newest run of the branch it is on, or the run with its ID, and the
// time nine in ten rounds of each step take on the machine.
type waitedGate struct {
	branch     string
	run        pipeline.Progress
	steps      []pipeline.StepDetail
	usual      map[string]time.Duration
	usualReads int
}

func (g *waitedGate) Progress(_ context.Context, _, branch string) (pipeline.Progress, error) {
	if branch != g.branch {
		return pipeline.Progress{}, pipeline.ErrNoProgress
	}
	return g.run, nil
}

func (g *waitedGate) Run(_ context.Context, runID string) (pipeline.Progress, error) {
	if runID != g.run.RunID {
		return pipeline.Progress{}, pipeline.ErrNoProgress
	}
	return g.run, nil
}

func (g *waitedGate) StepDetails(context.Context, string) ([]pipeline.StepDetail, error) {
	return g.steps, nil
}

func (g *waitedGate) UsualStepTimes(context.Context) (map[string]time.Duration, error) {
	g.usualReads++
	if g.usual == nil {
		return nil, context.DeadlineExceeded
	}
	return g.usual, nil
}

// newGateGoblin is a toolCallGoblin whose worktree has feat/task checked out
// and whose tree reads gate as its no-mistakes run, and reads what the
// goblin reports it waits on as Start has it read.
func newGateGoblin(t *testing.T, now time.Time, gate *waitedGate) *toolCallGoblin {
	t.Helper()
	goblin := newToolCallGoblin(t, now)
	gitDir := filepath.Join(t.TempDir(), "worktrees", "gb-slow-task")
	writeFile(t, filepath.Join(goblin.home.Root, ".worktrees", "gb-slow-task", ".git"), "gitdir: "+gitDir+"\n")
	writeFile(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/feat/task\n")
	goblin.service.Options.Tree.Gate = gate
	goblin.service.Options.Tree.Awaited = goblin.service.awaited
	return goblin
}

// checkWakes is the details of the check wakes raised for slow-task.
func checkWakes(t *testing.T, goblin *toolCallGoblin) []string {
	t.Helper()
	var details []string
	for _, record := range fleetWakeRecords(t, goblin.home, "check") {
		if record.Key == "slow-task" {
			details = append(details, record.Detail)
		}
	}
	return details
}

// On 2026-10-09 the CEO was woken that Duke (hh-video-gate) had stalled while
// he waited on his no-mistakes run's test step. The step runs in the shared
// daemon, not in his own processes, and its agent wrote ten lines in half an
// hour, so the step's last activity sat still. A goblin whose gate has a step
// running is working for as long as the step runs in its usual time, and so
// is one waiting on a run it names, such as one outside its worktree. A gate
// run that is itself stuck, its step running far past that or parked on an
// answer, is told to the CEO as that, with the run and the step.
func TestAGoblinWaitingOnItsGateIsWorkingUntilTheGateIsStuck(t *testing.T) {
	const runID = "01M4FDZXNS0HTVPE22RFTY8RA5"
	now := time.Date(2026, 10, 9, 5, 51, 0, 0, time.UTC)
	started := func(name, status string) pipeline.StepDetail {
		return pipeline.StepDetail{Name: name, Status: status, StartedAt: now.Unix(), LastActivityAt: now.Unix(), LastActivity: "log: running the suite", AgentPID: 900}
	}
	review := pipeline.StepDetail{Name: "review", Status: "completed", StartedAt: now.Add(-time.Hour).Unix(), LastActivityAt: now.Unix()}
	passed := pipeline.StepDetail{Name: "test", Status: "completed", StartedAt: now.Unix(), LastActivityAt: now.Unix()}
	usual := map[string]time.Duration{"test": time.Hour}
	for _, test := range []struct {
		name string
		// branch is the branch the run is on, and isNamed says the goblin
		// names the run as its wait.
		branch  string
		isNamed bool
		status  string
		steps   []pipeline.StepDetail
		usual   map[string]time.Duration
		// wake starts the one wake 45 still minutes draw, empty for none,
		// and wants is what it names.
		wake  string
		wants []string
	}{
		{"a step running in its usual time", "feat/task", false, "running", []pipeline.StepDetail{review, started("test", "running")}, usual, "", nil},
		{"the named gate run is queued without steps", "feat/other", true, "pending", nil, nil, "", nil},
		{"the named gate run has unstarted steps", "feat/other", true, "pending", []pipeline.StepDetail{{Name: "review", Status: "pending"}}, nil, "", nil},
		{"the named gate run was admitted before its first step", "feat/other", true, "running", nil, nil, "", nil},
		{"the named gate run is between steps", "feat/other", true, "running", []pipeline.StepDetail{review}, nil, "", nil},
		{"a pending run without a report naming it", "feat/task", false, "pending", nil, nil, "progress_stalled: ", nil},
		{"a named run has ended", "feat/other", true, "completed", []pipeline.StepDetail{review}, nil, "progress_stalled: ", nil},
		{"a named run has failed", "feat/other", true, "failed", nil, nil, "progress_stalled: ", nil},
		{"a named run was cancelled", "feat/other", true, "cancelled", nil, nil, "progress_stalled: ", nil},
		{"a named run needs an answer", "feat/other", true, "running", []pipeline.StepDetail{started("review", "awaiting_approval")}, nil, "gate_parked: ", []string{runID, "review step"}},
		{"a named run is parked without its start time", "feat/other", true, "running", []pipeline.StepDetail{{Name: "review", Status: "awaiting_approval"}}, nil, "gate_parked: ", []string{runID, "review step"}},
		{"a named run is fixing without its start time", "feat/other", true, "running", []pipeline.StepDetail{{Name: "review", Status: "fixing"}}, nil, "gate_stuck: ", []string{runID, "no recorded start"}},
		{"a step of a run it names outside its worktree", "feat/other", true, "running", []pipeline.StepDetail{review, started("test", "running")}, usual, "", nil},
		{"a step running far past its usual time", "feat/task", false, "running", []pipeline.StepDetail{review, started("test", "running")}, map[string]time.Duration{"test": 10 * time.Minute}, "gate_stuck: ", []string{runID, "test step", "29 minutes", "10m0s"}},
		{"a run parked on an answer", "feat/task", false, "running", []pipeline.StepDetail{started("review", "awaiting_approval")}, nil, "gate_parked: ", []string{runID, "review step"}},
		{"a goblin truly idle with no gate run", "feat/other", false, "running", []pipeline.StepDetail{review, started("test", "running")}, nil, "progress_stalled: ", nil},
		{"a goblin truly idle after its gate passed", "feat/task", false, "completed", []pipeline.StepDetail{review, passed}, nil, "progress_stalled: ", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			gate := &waitedGate{branch: test.branch, run: pipeline.Progress{RunID: runID, Status: test.status}, steps: test.steps, usual: test.usual}
			goblin := newGateGoblin(t, now, gate)
			if test.isNamed {
				writeFile(t, filepath.Join(goblin.home.State, "slow-task.status"), now.Format(time.RFC3339)+" waiting on "+runID+": its gate run in the shared checkout\n")
			}

			// Act: 45 readings a minute apart, the goblin showing nothing
			// of its own.
			for minute := 0; minute <= 45; minute++ {
				goblin.read(t, now.Add(time.Duration(minute)*time.Minute))
			}

			// Assert
			wakes := checkWakes(t, goblin)
			if test.usual == nil && gate.usualReads != 0 {
				t.Errorf("read historical times %d times for a gate without a round to time", gate.usualReads)
			}
			if test.wake == "" {
				if len(wakes) != 0 {
					t.Fatalf("wakes = %q, want none while the step runs", wakes)
				}
				watched, err := readFleetWakes(goblin.home.State)
				if err != nil {
					t.Fatal(err)
				}
				if progress := watched.Progress["slow-task"]; !strings.Contains(progress.Source, runID) || !progress.At.Equal(now.Add(45*time.Minute)) {
					t.Fatalf("progress = %+v, want the run's step at the last reading", progress)
				}
				return
			}
			if len(wakes) != 1 || !strings.HasPrefix(wakes[0], test.wake) {
				t.Fatalf("wakes = %q, want one starting %q", wakes, test.wake)
			}
			for _, want := range test.wants {
				if !strings.Contains(wakes[0], want) {
					t.Errorf("wake %q lacks %q", wakes[0], want)
				}
			}
			if test.wake != "progress_stalled: " && strings.ContainsAny(wakes[0], ";—") {
				t.Errorf("wake %q holds a semicolon or an em dash", wakes[0])
			}
		})
	}
}

func TestQueuedGateProgressRequiresTheCurrentlyReportedRun(t *testing.T) {
	const runID = "01M4FDZXNS0HTVPE22RFTY8RA5"
	now := time.Date(2026, 10, 9, 5, 51, 0, 0, time.UTC)
	gate := &waitedGate{branch: "feat/task", run: pipeline.Progress{RunID: runID, Status: "pending"}}
	goblin := newGateGoblin(t, now, gate)
	reportPath := state.StatusPath(goblin.home.State, "slow-task")
	report := now.Format(time.RFC3339) + " waiting on " + runID + ": queued\n"
	writeFile(t, reportPath, report)
	goblin.read(t, now)
	goblin.read(t, now.Add(time.Minute))
	if step, ok := goblin.service.trees["slow-task"].Gate(); !ok || step != (fleettree.GateStep{Run: runID}) {
		t.Fatalf("cached gate = %+v, %v, want queued run %s", step, ok, runID)
	}

	changedAt := now.Add(90 * time.Second)
	writeFile(t, reportPath, report+changedAt.Format(time.RFC3339)+" waiting on 01M4FDZXNS0HTVPE22RFTY8RA6: new run\n")
	for _, at := range []time.Time{changedAt, changedAt.Add(30 * time.Second)} {
		if err := goblin.service.checkFleet(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		watched, err := readFleetWakes(goblin.home.State)
		if err != nil {
			t.Fatal(err)
		}
		if progress := watched.Progress["slow-task"]; !progress.At.Equal(changedAt) || progress.Source != "status report" {
			t.Fatalf("progress at %v = %+v, want only the new report at %v", at, progress, changedAt)
		}
	}

	goblin.read(t, now.Add(3*time.Minute))
	tree := goblin.service.trees["slow-task"]
	if slices.ContainsFunc(tree.Children, func(child fleettree.Node) bool { return child.Kind == fleettree.KindGate }) {
		t.Fatalf("tree includes the unstarted branch gate after the wait changed: %+v", tree.Children)
	}
	gate.run.Status = "running"
	gate.steps = []pipeline.StepDetail{{Name: "review", Status: "completed", StartedAt: now.Unix()}}
	goblin.read(t, changedAt.Add(20*time.Minute-time.Second))
	tree = goblin.service.trees["slow-task"]
	if !slices.ContainsFunc(tree.Children, func(child fleettree.Node) bool { return child.ID == "gate:"+runID }) {
		t.Fatalf("tree omitted the branch run between steps: %+v", tree.Children)
	}
	if step, ok := tree.Gate(); ok {
		t.Fatalf("tree credited %+v while the report named a missing run", step)
	}
	if wakes := checkWakes(t, goblin); len(wakes) != 0 {
		t.Fatalf("wakes before twenty quiet minutes = %q, want none", wakes)
	}
	goblin.read(t, changedAt.Add(20*time.Minute))
	if wakes := checkWakes(t, goblin); len(wakes) != 1 || !strings.HasPrefix(wakes[0], "progress_stalled: ") {
		t.Fatalf("wakes after twenty quiet minutes = %q, want one progress_stalled", wakes)
	}
}

func TestSnapshotDoesNotReadProgressOrDurationsBeforeTheCycle(t *testing.T) {
	service, h := fleetService(t)
	liveGoblin(t, h, "progress-task", h.Root)
	service.cycle(t.Context(), false)
	if err := writeFleetWakes(h.State, fleetWakes{
		Progress:  map[string]WorkProgress{"progress-task": {Generation: "s1", At: time.Now().UTC(), Head: strings.Repeat("a", 40)}},
		Durations: []CIDuration{{Repository: "owner/repo", Kind: "ci", Seconds: 780}},
	}); err != nil {
		t.Fatal(err)
	}

	snapshot, err := service.Snapshot()

	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.CIUsual) != 0 {
		t.Fatal("snapshot read durations before the cycle refreshed them")
	}
	for _, task := range snapshot.Tasks {
		if task.Progress != nil {
			t.Fatal("snapshot read progress before the cycle refreshed it")
		}
	}
}

func TestSnapshotRefreshesProgressAndDurationsWhenTheCycleReadsTheirRecord(t *testing.T) {
	service, h := fleetService(t)
	liveGoblin(t, h, "progress-task", h.Root)
	if _, err := service.Snapshot(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		head    string
		seconds int64
	}{
		{strings.Repeat("a", 40), 780},
		{strings.Repeat("b", 40), 630},
	} {
		now := time.Now().UTC()
		watched := fleetWakes{
			Progress:  map[string]WorkProgress{"progress-task": {Generation: "s1", At: now, Head: test.head}},
			Durations: []CIDuration{{Repository: "owner/repo", Kind: "ci", Seconds: test.seconds}},
		}
		if err := writeFleetWakes(h.State, watched); err != nil {
			t.Fatal(err)
		}
		service.cycle(t.Context(), false)

		snapshot, err := service.Snapshot()

		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.CIUsual) != 1 || snapshot.CIUsual[0].Seconds != float64(test.seconds) {
			t.Fatalf("usual CI times=%+v, want the changed record's %d seconds", snapshot.CIUsual, test.seconds)
		}
		index := slices.IndexFunc(snapshot.Tasks, func(task Task) bool { return task.ID == "progress-task" })
		if index < 0 {
			t.Fatal("snapshot lost the progress task")
		}
		task := snapshot.Tasks[index]
		if task.Progress == nil || task.Progress.Head != test.head {
			t.Fatalf("task=%+v, want the changed progress head %s", task, test.head)
		}
	}
}

// On 2026-10-14 the CEO drew progress_stalled wakes for goblins waiting by
// design: a run of theirs waiting 50 minutes in the machine's heavy line, and
// monitors of theirs armed on their pull requests' CI and trains. A goblin
// waiting on what resumes it when it ends (fleettree.Tree.Waits) is stalled
// only once that wait has shown nothing new for the busy budget, and its wake
// then names the wait. A goblin with no such wait stalls as before.
func TestAGoblinWaitingByDesignStallsOnlyPastTheBusyBudget(t *testing.T) {
	for _, test := range []struct {
		name    string
		command string
		stalled time.Duration
		names   string
	}{
		{"a run in the heavy line", `bash -c "goblins.exe gate turn -- npm run test:browser"`, monitor.DefaultBusyTurnMax, `heavy run "`},
		{"a tool call waiting on nothing", `bash -c "npm run test:browser"`, PROGRESS_THRESHOLD, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			now := time.Date(2026, 10, 14, 15, 0, 0, 0, time.UTC)
			goblin := newToolCallGoblin(t, now)
			goblin.service.Options.Tree.CommandLine = func(pid int) (string, error) {
				return map[int]string{102: test.command, 103: "node --test"}[pid], nil
			}

			// Act: a reading each minute, nothing moving, until a minute
			// before the bound and then at it.
			minutes := int(test.stalled / time.Minute)
			for minute := 0; minute < minutes; minute++ {
				goblin.read(t, now.Add(time.Duration(minute)*time.Minute))
			}
			before := progressWakeCount(t, goblin.service)
			goblin.read(t, now.Add(test.stalled))

			// Assert
			if before != 0 {
				t.Fatalf("%d progress_stalled wakes before %s of nothing new, want none", before, test.stalled)
			}
			var details []string
			for _, record := range fleetWakeRecords(t, goblin.service.Store.Home, "check") {
				if record.Key == "slow-task" && strings.HasPrefix(record.Detail, "progress_stalled:") {
					details = append(details, record.Detail)
				}
			}
			if len(details) != 1 || !strings.Contains(details[0], test.names) {
				t.Fatalf("progress_stalled wakes after %s of nothing new = %q, want one naming %q", test.stalled, details, test.names)
			}
		})
	}
}

// A bare number is no evidence of a run. A task ID may be numeric, and a
// malformed or unknown target proves nothing, so none of them may hold the
// stall check off: a wait on a task is judged by the goblin's own progress. A
// real run wait is recorded as a pause, and a pause already keeps the stall
// check off. Issue recorded from the dependency-wait false alarms of
// 2026-10-24.
func TestABareTargetIsNoEvidenceOfAwaitedWork(t *testing.T) {
	for _, c := range []struct {
		report string
		stalls bool
	}{
		{report: "waiting on 123: its work must land first", stalls: true},
		{report: "waiting on 99999999999: its work must land first", stalls: true},
		{report: "waiting on : no target at all", stalls: true},
		{report: "waiting on other-task: its work must land first", stalls: true},
		{report: "waiting on ci: the hosted run is going", stalls: false},
		{report: "waiting on deploy: the release is rolling out", stalls: false},
		{report: "waiting on gate-daemon: its gate start found the daemon busy", stalls: false},
		{report: "waiting on docker: the engine is starting", stalls: false},
	} {
		t.Run(c.report, func(t *testing.T) {
			// Arrange
			service, h := fleetService(t)
			liveGoblin(t, h, "slow-task", h.Root)
			service.Options.Progress = &progressGit{head: strings.Repeat("a", 40), pushed: strings.Repeat("a", 40)}
			now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
			writeFile(t, filepath.Join(h.State, "slow-task.status"), now.Format(time.RFC3339)+" "+c.report+string(rune(10)))

			// Act
			for _, elapsed := range []time.Duration{0, 25 * time.Minute} {
				if err := service.checkFleet(t.Context(), now.Add(elapsed)); err != nil {
					t.Fatal(err)
				}
			}

			// Assert
			wakes := stallWakes(t, service, "slow-task")
			if c.stalls && wakes == 0 {
				t.Fatalf("%q drew no stall, want one", c.report)
			}
			if !c.stalls && wakes != 0 {
				t.Fatalf("%q drew %d stalls, want none", c.report, wakes)
			}
		})
	}
}

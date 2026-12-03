package spawn

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/lifecycle"
	"github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/sandbox"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/worktree"
)

// switchGit answers a switch's git reads of the task's worktree, its status,
// branch and history, and hands every other command to the fixture's runner.
type switchGit struct {
	next   execx.Runner
	status string
	branch string
	log    string
}

func (g *switchGit) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	if req.Name == "git" {
		switch {
		case slices.Equal(req.Args, []string{"worktree", "list", "--porcelain"}):
			return execx.Result{Stdout: []byte("worktree " + req.Dir + "\n")}, nil
		case len(req.Args) > 0 && req.Args[0] == "status":
			return execx.Result{Stdout: []byte(g.status)}, nil
		case len(req.Args) > 1 && req.Args[0] == "rev-parse" && req.Args[1] == "--abbrev-ref":
			return execx.Result{Stdout: []byte(g.branch + "\n")}, nil
		case len(req.Args) > 0 && req.Args[0] == "rev-parse":
			return execx.Result{Stdout: []byte("abc1234def\n")}, nil
		case len(req.Args) > 0 && req.Args[0] == "log":
			return execx.Result{Stdout: []byte(g.log)}, nil
		}
	}
	return g.next.Run(ctx, req)
}

// switchFixture is task-7, a native codex goblin spawned earlier whose
// terminal has since ended, ready to be switched: its record is what spawn
// published, so a switch starts its new harness at once, with nothing to stop.
type switchFixture struct {
	*nativeFixture
	git  *switchGit
	meta state.TaskMeta
}

func newSwitchFixture(t *testing.T, control harness.Control) *switchFixture {
	t.Helper()
	return newSwitchFixtureOf(t, harness.Codex, control)
}

// newSwitchFixtureOf is newSwitchFixture for a goblin of kind: the fake
// harness on PATH stands in for kind, and the task runs it with control.
func newSwitchFixtureOf(t *testing.T, kind harness.Kind, control harness.Control) *switchFixture {
	t.Helper()
	f := newQuickFixtureOf(t, kind)
	closeCurrentTerminal(t, f)
	git := &switchGit{next: f.runner, branch: "gb/task-7", log: "abc1234 first commit\ndef5678 second commit"}
	f.service.Commands = git
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{kind: nativeAdapter{kind: kind, control: control, specs: &f.fixture.specs}}}
	meta := state.TaskMeta{
		ID:             "task-7",
		Window:         "native",
		EndpointTaskID: "task-7",
		Worktree:       f.worktree,
		Project:        f.project,
		Harness:        string(kind),
		Kind:           "ship",
		Mode:           "no-mistakes",
		Yolo:           "on",
		TaskTmp:        makeDir(t, filepath.Join(f.stateDir, "tasktmp", "task-7")),
		Brief:          f.brief,
		Model:          "default",
		Effort:         "default",
		Backend:        "native",
		SpawnGen:       "s1",
	}
	if err := state.WriteTaskMeta(f.stateDir, meta); err != nil {
		t.Fatal(err)
	}
	return &switchFixture{nativeFixture: f, git: git, meta: meta}
}

// keepTranscripts points the user's home at one of the test's own and writes
// there the transcript harness kind keeps of each session, so a relaunch
// finds each conversation on disk and resumes it (#3024).
func keepTranscripts(t *testing.T, kind harness.Kind, sessions ...string) {
	t.Helper()
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	for _, session := range sessions {
		path := filepath.Join(profile, ".claude", "projects", "kept", session+".jsonl")
		switch kind {
		case harness.Codex:
			path = filepath.Join(profile, ".codex", "sessions", "2026", "12", "01", "rollout-2026-12-01T06-00-00-"+session+".jsonl")
		case harness.Pi:
			path = filepath.Join(profile, ".pi", "agent", "sessions", "--kept--", "2026-12-01T06-00-00-000Z_"+session+".jsonl")
		}
		makeDir(t, filepath.Dir(path))
		writeFile(t, path, `{"type":"user"}`+"\n")
	}
}

// newRunningGoblin spawns task-7 as a native codex goblin, in a turn that
// never ends, so a switch has a running harness to stop or leave alone. It
// returns the goblin's terminal.
func newRunningGoblin(t *testing.T) (*nativeFixture, host.Record) {
	t.Helper()
	f := newQuickFixture(t)
	f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit"}}}}
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	closeCurrentTerminal(t, f)
	record, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	return f, record
}

// assertLeftRunning fails unless task-7 still runs in the terminal it ran in,
// was never told to exit, and keeps its record as it was.
func assertLeftRunning(t *testing.T, f *nativeFixture, terminal host.Record, before state.TaskMeta) {
	t.Helper()
	current, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil || current.HostPID != terminal.HostPID || !host.Running(current) {
		t.Errorf("the terminal is %+v, %v; want host %d still running", current, err, terminal.HostPID)
	}
	if submitted := submittedLines(t, f, 1); slices.Contains(submitted, "/exit") {
		t.Errorf("submitted = %q, want the harness never told to exit", submitted)
	}
	after, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil || after.Harness != before.Harness || after.Model != before.Model || after.SpawnGen != before.SpawnGen {
		t.Errorf("after the refusal the record is %+v, %v; want it unchanged from %+v", after, err, before)
	}
}

// A switch the harness cannot resume writes a handoff with everything the new
// harness needs, and points the new harness at it before anything else.
func TestSwitchWritesAHandoffAndPointsTheNewHarnessAtIt(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	if err := state.AppendStatus(f.stateDir, f.meta.ID, "progress: wrote the parser"); err != nil {
		t.Fatal(err)
	}

	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if result.Handoff == "" || result.Resumed {
		t.Fatalf("result = %+v, want a handoff and no resume", result)
	}
	note, err := os.ReadFile(result.Handoff)
	if err != nil {
		t.Fatalf("read handoff: %v", err)
	}
	for _, want := range []string{
		f.meta.Brief,                 // the original brief, still the task
		f.worktree,                   // where the work is
		"gb/task-7",                  // the branch it is on
		"abc1234 first commit",       // what is already committed
		"progress: wrote the parser", // what the previous goblin reported
		"None.",                      // the worktree was clean
	} {
		if !strings.Contains(string(note), want) {
			t.Errorf("handoff lacks %q:\n%s", want, note)
		}
	}
	submitted := submittedLines(t, f.nativeFixture, 1)
	if len(submitted) != 1 {
		t.Fatalf("submitted = %q, want the new harness's instruction", submitted)
	}
	instruction := delivered(t, submitted[0])
	if !strings.Contains(instruction, result.Handoff) || !strings.Contains(instruction, "ask it again with goblins notify --blocked") {
		t.Errorf("instruction = %q, want it pointed at the handoff and told to ask a cancelled question again", instruction)
	}
}

func TestSwitchResumesInPlaceWhenOnlyTheModelChanges(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}})
	keepTranscripts(t, harness.Codex, "owned-session-7")

	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9", Generation: f.meta.SpawnGen, ResumeSession: "owned-session-7"})

	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if !result.Resumed || result.Handoff != "" {
		t.Fatalf("result = %+v, want the harness's own resume and no handoff", result)
	}
	if launches := named(f.events(t), "env"); len(launches) != 1 || !strings.HasPrefix(launches[0].Text, "resume owned-session-7 ") || strings.Contains(launches[0].Text, "--last") {
		t.Errorf("launches = %+v, want the resume arguments first", launches)
	}
	after, _ := state.ReadTaskMeta(f.stateDir, f.meta.ID)
	if after.Model != "gpt-9" || after.Harness != f.meta.Harness {
		t.Errorf("meta = harness %q model %q, want the same harness on the new model", after.Harness, after.Model)
	}
}

// A goblin brought back on its own session after a restart, which was never
// paused, is told the note it is brought back with after the instruction a
// resumed session gets.
func TestAResumeInPlaceTellsTheGoblinItsNote(t *testing.T) {
	// Arrange
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}})
	keepTranscripts(t, harness.Codex, "owned-session-7")
	note := "The machine restarted, which ended your terminal; continue where you left off."

	// Act
	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9", Generation: f.meta.SpawnGen, ResumeSession: "owned-session-7", ResumeNote: note})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	submitted := submittedLines(t, f.nativeFixture, 1)
	if !result.Resumed || len(submitted) != 1 {
		t.Fatalf("result = %+v, submitted = %q; want the session resumed and told once", result, submitted)
	}
	if instruction := delivered(t, submitted[0]); !strings.Contains(instruction, "Your session was restarted") || !strings.HasSuffix(strings.TrimSpace(instruction), note) {
		t.Errorf("instruction = %q, want the resumed session's instruction ending with the note", instruction)
	}
}

// A goblin relaunched on another harness, by a handoff to a fresh session or
// on its own session, is told again to follow its frozen delivery selection
// and to leave its ask-user findings to the CEO.
func TestARelaunchKeepsTheFrozenDeliveryRule(t *testing.T) {
	for _, test := range []struct {
		name      string
		control   harness.Control
		isResumed bool
	}{
		{"handoff to a fresh session", harness.Control{StopCommand: "/exit"}, false},
		{"its own session", harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, test.control)
			keepTranscripts(t, harness.Codex, "owned-session-7")
			receipt, hash, err := project.SelectDelivery(project.Manifest{}, "", "", "").Encode()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.meta.TaskTmp, "delivery.json"), []byte(receipt), 0o600); err != nil {
				t.Fatal(err)
			}
			f.meta.DeliveryHash = hash
			if err := state.WriteTaskMeta(f.stateDir, f.meta); err != nil {
				t.Fatal(err)
			}
			request := SwitchRequest{ID: f.meta.ID, Model: "gpt-9"}
			if test.isResumed {
				request.Generation, request.ResumeSession = f.meta.SpawnGen, "owned-session-7"
			}

			// Act
			result, err := f.service.Switch(context.Background(), request)

			// Assert
			if err != nil || result.Resumed != test.isResumed {
				t.Fatalf("result = %+v, %v; want resumed=%t", result, err, test.isResumed)
			}
			submitted := submittedLines(t, f.nativeFixture, 1)
			if len(submitted) != 1 {
				t.Fatalf("submitted = %q, want the relaunched harness's instruction", submitted)
			}
			instruction := delivered(t, submitted[0])
			if !strings.Contains(instruction, "Your delivery mode is no-mistakes, frozen at "+filepath.Join(f.meta.TaskTmp, "delivery.json")) || !strings.Contains(instruction, "never decides its own ask-user finding") {
				t.Errorf("instruction = %q, want the frozen delivery selection and the ask-user rule", instruction)
			}
		})
	}
}

func TestPausedResumeUsesTheSavedSessionInsteadOfTheLatestSession(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}})
	keepTranscripts(t, harness.Codex, "saved-session-42")
	if err := state.WriteLifecycle(f.stateDir, state.Lifecycle{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "resume-1", Action: "resume", Phase: "resuming"}); err != nil {
		t.Fatal(err)
	}

	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, IsResume: true, ResumeSession: "saved-session-42"})

	if err != nil {
		t.Fatal(err)
	}
	launches := named(f.events(t), "env")
	if !result.Resumed || len(launches) != 1 || !strings.HasPrefix(launches[0].Text, "resume saved-session-42 ") || strings.Contains(launches[0].Text, "--last") {
		t.Fatalf("result = %+v, launches = %+v; want the saved session resumed", result, launches)
	}
}

// A goblin keeps the implement worker and the gate role lanes its spawn chose
// across a resume on its own engine, and implements, reviews, verifies and
// fixes on its own model once the CEO changes that engine, as its route lane
// becomes explicit.
func TestARelaunchKeepsTheRoleLanesOnlyOnTheTasksOwnEngine(t *testing.T) {
	recorded := routing.ExecutionLane{Name: "light-codex", Harness: "codex", Model: "gpt-6.1-sol", Effort: "high"}
	for _, test := range []struct {
		name    string
		request SwitchRequest
		want    routing.ExecutionLane
	}{
		{"the resume of its pause", SwitchRequest{IsResume: true, ResumeSession: "saved-session-42"}, recorded},
		{"a switch to another model", SwitchRequest{Model: "gpt-9", ResumeSession: "saved-session-42"}, routing.ExecutionLane{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}})
			f.meta.RouteLane, f.meta.ImplementLane, f.meta.ImplementModel, f.meta.ImplementEffort = "build", recorded.Name, recorded.Model, recorded.Effort
			f.meta.ReviewLane, f.meta.ReviewModel, f.meta.ReviewEffort = "deep", "gpt-6-astra", "xhigh"
			f.meta.VerifyLane, f.meta.VerifyModel, f.meta.VerifyEffort = "verification", "gpt-6-sol", "high"
			f.meta.FixLane, f.meta.FixModel, f.meta.FixEffort = "mechanical", "gpt-6-luna", "medium"
			if err := state.WriteTaskMeta(f.stateDir, f.meta); err != nil {
				t.Fatal(err)
			}
			if err := state.WriteLifecycle(f.stateDir, state.Lifecycle{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "resume-1", Action: "resume", Phase: "resuming"}); err != nil {
				t.Fatal(err)
			}
			request := test.request
			request.ID, request.Generation = f.meta.ID, f.meta.SpawnGen

			// Act
			_, err := f.service.Switch(context.Background(), request)

			// Assert
			if err != nil {
				t.Fatalf("Switch: %v", err)
			}
			if len(f.specs) != 1 || f.specs[0].Implement != test.want {
				t.Fatalf("launches = %+v, want one with implement %+v", f.specs, test.want)
			}
			after, err := state.ReadTaskMeta(f.stateDir, f.meta.ID)
			if err != nil || after.ImplementLane != test.want.Name || after.ImplementModel != test.want.Model || after.ImplementEffort != test.want.Effort {
				t.Errorf("record = %+v, %v; want implement %+v", after, err, test.want)
			}
			roles := []string{after.ReviewLane, after.ReviewModel, after.ReviewEffort, after.VerifyLane, after.VerifyModel, after.VerifyEffort, after.FixLane, after.FixModel, after.FixEffort}
			wantRoles := []string{"deep", "gpt-6-astra", "xhigh", "verification", "gpt-6-sol", "high", "mechanical", "gpt-6-luna", "medium"}
			if test.want == (routing.ExecutionLane{}) {
				wantRoles = make([]string, len(roles))
			}
			if !slices.Equal(roles, wantRoles) {
				t.Errorf("gate role lanes on the record = %q, want %q", roles, wantRoles)
			}
		})
	}
}

// A switch and a resume start the goblin on the model and effort its record
// names, the one record of them, which the board keeps on what the goblin's
// own terminal was told (#2326): a goblin resumed after a model set by hand
// keeps it, and a switch's own model replaces it in the record.
func TestARelaunchStartsOnTheRecordedModelAndEffort(t *testing.T) {
	for name, testCase := range map[string]struct {
		recorded   string
		request    SwitchRequest
		wantModel  string
		wantEffort string
	}{
		"a resume":                   {"gpt-9", SwitchRequest{IsResume: true, ResumeSession: "saved-session-42"}, "gpt-9", "xhigh"},
		"a switch to another model":  {"gpt-9", SwitchRequest{Model: "gpt-10", ResumeSession: "saved-session-42"}, "gpt-10", "xhigh"},
		"a switch to another effort": {"gpt-9", SwitchRequest{Effort: "low", ResumeSession: "saved-session-42"}, "gpt-9", "low"},
		"a resume of a record that names an alias and its context window": {"opus[1m]", SwitchRequest{IsResume: true, ResumeSession: "saved-session-42"}, "opus[1m]", "xhigh"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}})
			f.meta.Model, f.meta.Effort = testCase.recorded, "xhigh"
			if err := state.WriteTaskMeta(f.stateDir, f.meta); err != nil {
				t.Fatal(err)
			}
			if testCase.request.IsResume {
				if err := state.WriteLifecycle(f.stateDir, state.Lifecycle{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "resume-1", Action: "resume", Phase: "resuming"}); err != nil {
					t.Fatal(err)
				}
			}
			testCase.request.ID = f.meta.ID

			// Act
			_, err := f.service.Switch(context.Background(), testCase.request)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if len(f.specs) == 0 {
				t.Fatal("the relaunch built no launch")
			}
			launched := f.specs[len(f.specs)-1]
			recorded, err := state.ReadTaskMeta(f.stateDir, f.meta.ID)
			if err != nil || launched.Model != testCase.wantModel || launched.Effort != testCase.wantEffort || recorded.Model != testCase.wantModel || recorded.Effort != testCase.wantEffort {
				t.Fatalf("launched %s at %s, recorded %s at %s, err=%v; want both %s at %s", launched.Model, launched.Effort, recorded.Model, recorded.Effort, err, testCase.wantModel, testCase.wantEffort)
			}
		})
	}
}

func TestPauseResumeSupersedesTheStopAndPreservesRecovery(t *testing.T) {
	for _, test := range []struct {
		name           string
		isHandoffSaved bool
		session        string
	}{
		{name: "completed handoff", isHandoffSaved: true, session: "saved-session"},
		{name: "interrupted handoff", session: "saved-session"},
		{name: "fresh conversation", isHandoffSaved: true},
		{name: "fresh conversation without handoff"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume"}})
			f.git.status = " M unfinished.go\n"
			unfinished := filepath.Join(f.worktree, "unfinished.go")
			if err := os.WriteFile(unfinished, []byte("unfinished work"), 0600); err != nil {
				t.Fatal(err)
			}
			const recovery = "Pause requested; do not resume until told. Decision 42: keep the existing branch. Verification was interrupted."
			service := lifecycle.Service{StateDir: f.stateDir, PauseWait: time.Millisecond, Operations: lifecycle.Operations{
				Prepare: func(_ context.Context, _ state.TaskMeta, handoff string) error {
					if test.isHandoffSaved {
						return os.WriteFile(handoff, []byte(recovery), 0600)
					}
					return errors.New("handoff interrupted")
				},
				Stop:   func(context.Context, state.TaskMeta, *state.Lifecycle) ([]string, error) { return nil, nil },
				Notify: func(state.Lifecycle) error { return nil },
				Resume: func(ctx context.Context, meta state.TaskMeta, prior *state.Lifecycle) error {
					handoff := ""
					if prior.HandoffSaved {
						handoff = prior.Handoff
					}
					_, err := f.service.Switch(ctx, SwitchRequest{ID: meta.ID, Generation: meta.SpawnGen, ForceDirty: true, IsResume: true, ResumeSession: prior.Session, ResumeHandoff: handoff, ResumeNote: "Decision 42: keep the existing branch."})
					return err
				},
			}}
			paused, err := service.Run(t.Context(), lifecycle.Request{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "memory-pause", Action: "pause", Reason: "memory", Session: test.session})
			if err != nil || paused.Phase != "paused" || paused.HandoffSaved != test.isHandoffSaved {
				t.Fatalf("pause = %+v, %v", paused, err)
			}

			// Act
			resumed, err := service.Run(t.Context(), lifecycle.Request{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "memory-resume", Action: "resume"})

			// Assert
			if err != nil || resumed.Phase != "running" {
				t.Fatalf("resume = %+v, %v", resumed, err)
			}
			submitted := submittedLines(t, f.nativeFixture, 1)
			if len(submitted) != 1 {
				t.Fatalf("submitted %q; want one recovery instruction", submitted)
			}
			// A conversation resumed with its pause handoff unwritten reads
			// the typed line before the instruction it points at, and took a
			// bare pointer as leave to finish that pause (#2149).
			for _, want := range []string{"Resume now.", "supersedes the earlier pause request", "do not write or rename its handoff", "and follow it exactly"} {
				if !strings.Contains(submitted[0], want) {
					t.Errorf("the typed line %q lacks %q", submitted[0], want)
				}
			}
			instruction := delivered(t, submitted[0])
			if instruction == submitted[0] {
				t.Errorf("the typed line %q points at no instruction", submitted[0])
			}
			for _, want := range []string{"Resume now.", "supersedes the earlier pause", "Do not repeat the pause handoff", "Preserve unfinished work", "Check interrupted commands", "Do not ask again for a decision already answered", "Decision 42: keep the existing branch."} {
				if !strings.Contains(instruction, want) {
					t.Errorf("resume instruction lacks %q", want)
				}
			}
			if !strings.HasPrefix(instruction, "Resume now.") {
				t.Error("the current resume must precede the retained context")
			}
			if test.isHandoffSaved {
				if !strings.Contains(instruction, paused.Handoff) {
					t.Error("the resume omitted the saved recovery")
				}
				if data, err := os.ReadFile(paused.Handoff); err != nil || string(data) != recovery {
					t.Fatalf("saved recovery changed: %q, %v", data, err)
				}
			} else if !strings.Contains(instruction, "No completed pause handoff was saved") {
				t.Error("an interrupted handoff needs recovery from the retained task state")
			}
			if data, err := os.ReadFile(unfinished); err != nil || string(data) != "unfinished work" {
				t.Fatalf("unfinished work changed: %q, %v", data, err)
			}
		})
	}
}

// A pi goblin resumes its own conversation as Claude Code and Codex goblins
// do: a switch that changes only its model, and the resume of a paused one,
// start pi on the recorded session with --session, and hand it no written
// handoff. pi 0.85.1 writes a session's file only once its first reply ends
// and exits on a --session it finds no file for, so a session pi has not
// written yet starts pi cold with the handoff instead.
func TestAPiGoblinResumesItsOwnSession(t *testing.T) {
	const session = "01a14650-ac01-7127-9115-4f3a806b967f"
	for _, test := range []struct {
		name             string
		isResume         bool
		isSessionWritten bool
	}{
		{"a switch of its model", false, true},
		{"the resume of its pause", true, true},
		{"a switch before pi wrote its session", false, false},
		{"the resume of a pause before pi wrote its session", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixtureOf(t, harness.Pi, harness.DefaultRegistry().Adapters[harness.Pi].Control())
			profile := t.TempDir()
			t.Setenv("USERPROFILE", profile)
			if test.isSessionWritten {
				sessions := makeDir(t, filepath.Join(profile, ".pi", "agent", "sessions", "--worktree--"))
				writeFile(t, filepath.Join(sessions, "2026-10-16T09-00-00-000Z_"+session+".jsonl"), `{"type":"session","id":"`+session+`"}`+"\n")
			}
			request := SwitchRequest{ID: f.meta.ID, Model: "openrouter/deepseek/deepseek-v4.1-flash", Generation: f.meta.SpawnGen, ResumeSession: session}
			if test.isResume {
				request = SwitchRequest{ID: f.meta.ID, IsResume: true, ResumeSession: session}
				if err := state.WriteLifecycle(f.stateDir, state.Lifecycle{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "resume-1", Action: "resume", Phase: "resuming"}); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			result, err := f.service.Switch(context.Background(), request)

			// Assert
			if err != nil {
				t.Fatalf("Switch: %v", err)
			}
			launches := named(f.events(t), "env")
			if len(launches) != 1 {
				t.Fatalf("launches = %+v, want pi started once", launches)
			}
			isOnSession := strings.HasPrefix(launches[0].Text, "--session "+session+" ")
			if result.Resumed != test.isSessionWritten || isOnSession != test.isSessionWritten || (result.Handoff == "") != test.isSessionWritten {
				t.Fatalf("result = %+v, launch = %q; want pi started on its own session with no handoff only when pi wrote it (%v), else cold with the handoff", result, launches[0].Text, test.isSessionWritten)
			}
		})
	}
}

// A Claude Code or Codex goblin resumes its recorded conversation only while
// the harness still keeps its transcript. Claude Code ends with code 1 on a
// --resume it finds no transcript for, so on 2026-12-01, after a disk cleanup
// emptied .claude\projects, every relaunched goblin died within a second
// (#3024). One whose transcript is gone starts fresh from a handoff instead,
// and its status log and the command's output say so.
func TestAGoblinWhoseConversationIsGoneStartsFromItsHandoff(t *testing.T) {
	const session = "5b0c3a9e-1f2d-4c6b-9a7e-3d2f1c0b9a8e"
	for _, test := range []struct {
		name         string
		kind         harness.Kind
		model        string
		resumePrefix string
		isResume     bool
		isWritten    bool
	}{
		{"claude switch with its transcript", harness.Claude, "claude-opus-5-5", "--resume " + session + " ", false, true},
		{"claude resume with its transcript", harness.Claude, "claude-opus-5-5", "--resume " + session + " ", true, true},
		{"claude switch with its transcript gone", harness.Claude, "claude-opus-5-5", "--resume " + session + " ", false, false},
		{"claude resume with its transcript gone", harness.Claude, "claude-opus-5-5", "--resume " + session + " ", true, false},
		{"codex switch with its transcript", harness.Codex, "gpt-9", "resume " + session + " ", false, true},
		{"codex resume with its transcript", harness.Codex, "gpt-9", "resume " + session + " ", true, true},
		{"codex switch with its transcript gone", harness.Codex, "gpt-9", "resume " + session + " ", false, false},
		{"codex resume with its transcript gone", harness.Codex, "gpt-9", "resume " + session + " ", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixtureOf(t, test.kind, harness.DefaultRegistry().Adapters[test.kind].Control())
			if test.kind == harness.Claude {
				f.userEnv = append(f.userEnv, fakeCodexMode+"=claude-ready")
			}
			profile := t.TempDir()
			t.Setenv("USERPROFILE", profile)
			if test.isWritten {
				transcript := filepath.Join(profile, ".codex", "sessions", "2026", "12", "01", "rollout-2026-12-01T06-00-00-"+session+".jsonl")
				if test.kind == harness.Claude {
					transcript = filepath.Join(profile, ".claude", "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(f.worktree, "-"), session+".jsonl")
				}
				makeDir(t, filepath.Dir(transcript))
				writeFile(t, transcript, `{"type":"user"}`+"\n")
			}
			request := SwitchRequest{ID: f.meta.ID, Model: test.model, Generation: f.meta.SpawnGen, ResumeSession: session}
			if test.isResume {
				request = SwitchRequest{ID: f.meta.ID, IsResume: true, ResumeSession: session}
				if err := state.WriteLifecycle(f.stateDir, state.Lifecycle{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "resume-1", Action: "resume", Phase: "resuming"}); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			result, err := f.service.Switch(t.Context(), request)

			// Assert
			if err != nil {
				t.Fatalf("Switch: %v", err)
			}
			launches := named(f.events(t), "env")
			if len(launches) != 1 {
				t.Fatalf("launches = %+v, want the harness started once", launches)
			}
			isOnSession := strings.HasPrefix(launches[0].Text, test.resumePrefix)
			if result.Resumed != test.isWritten || isOnSession != test.isWritten || (result.Handoff == "") != test.isWritten {
				t.Fatalf("result = %+v, launch = %q; want the harness on its own conversation with no handoff only when its transcript is on disk (%v), else fresh with the handoff", result, launches[0].Text, test.isWritten)
			}
			status, err := os.ReadFile(filepath.Join(f.stateDir, f.meta.ID+".status"))
			if err != nil {
				t.Fatal(err)
			}
			const gone = "was not on disk"
			if test.isWritten {
				if strings.Contains(result.Output, gone) || strings.Contains(string(status), gone) {
					t.Errorf("output %q and status %q say the conversation was gone, but its transcript is on disk", result.Output, status)
				}
				return
			}
			instruction := delivered(t, submittedLines(t, f.nativeFixture, 1)[0])
			if !strings.Contains(instruction, result.Handoff) {
				t.Errorf("instruction %q does not point at the handoff %s", instruction, result.Handoff)
			}
			for name, text := range map[string]string{"output": result.Output, "status log": string(status)} {
				if !strings.Contains(text, session+" "+gone) || !strings.Contains(text, result.Handoff) {
					t.Errorf("the %s %q does not say conversation %s was not on disk and the goblin started from its handoff %s", name, text, session, result.Handoff)
				}
			}
		})
	}
}

func TestSwitchRefusesASessionFromTheReplacedTaskGeneration(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{ResumeArgs: []string{"resume", "--last"}})
	replacement := f.meta
	replacement.SpawnGen = "replacement-generation"
	if err := state.WriteTaskMeta(f.stateDir, replacement); err != nil {
		t.Fatal(err)
	}

	_, err := f.service.Switch(t.Context(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9", Generation: f.meta.SpawnGen, ResumeSession: "previous-session"})

	if err == nil || !strings.Contains(err.Error(), "task session changed") {
		t.Fatalf("Switch=%v, want a generation refusal", err)
	}
	after, readErr := state.ReadTaskMeta(f.stateDir, f.meta.ID)
	if readErr != nil || !reflect.DeepEqual(after, replacement) {
		t.Fatalf("replacement changed after refusal: %+v, %v", after, readErr)
	}
	if _, err := os.Stat(f.record); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a harness launched after stale generation refusal: %v", err)
	}
}

func TestSwitchRefusesADirtyWorktreeUnlessForced(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	f.git.status = " M internal/thing.go\n?? notes.txt\n"

	_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})
	if err == nil || !strings.Contains(err.Error(), "--force-dirty") {
		t.Fatalf("err = %v, want a refusal naming --force-dirty", err)
	}
	// Refusing must change nothing: the task is still what it was.
	after, _ := state.ReadTaskMeta(f.stateDir, f.meta.ID)
	if after.Model != f.meta.Model || after.SpawnGen != f.meta.SpawnGen {
		t.Errorf("a refused switch still mutated metadata: %+v", after)
	}

	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9", ForceDirty: true})
	if err != nil {
		t.Fatalf("forced Switch: %v", err)
	}
	note, err := os.ReadFile(result.Handoff)
	if err != nil {
		t.Fatal(err)
	}
	// The new harness must know the mess is deliberate, or it will "tidy" it.
	if !strings.Contains(string(note), "--force-dirty") || !strings.Contains(string(note), "do not revert or stash it") {
		t.Errorf("handoff does not tell the new harness the dirty state is intentional:\n%s", note)
	}
	if !strings.Contains(string(note), "notes.txt") {
		t.Errorf("handoff omits the uncommitted files:\n%s", note)
	}
}

func TestSwitchRefusesANoOpWhileTheHarnessRuns(t *testing.T) {
	f, terminal := newRunningGoblin(t)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}

	_, err = f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Harness: harness.Kind(before.Harness), Model: before.Model, Effort: before.Effort})

	if err == nil || !strings.Contains(err.Error(), "nothing to switch") {
		t.Fatalf("err = %v, want a refusal to restart a harness for no change", err)
	}
	assertLeftRunning(t, f, terminal, before)
}

// A restart onto a harness update starts the goblin's own harness, model and
// effort again while it runs, on its own conversation: the old harness is
// told to exit, the new one resumes the session it is given, and the record
// keeps every value but the generation.
func TestARestartStartsTheSameHarnessAgainOnItsOwnConversation(t *testing.T) {
	// Arrange
	f, terminal := newRunningGoblin(t)
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}}}}}
	keepTranscripts(t, harness.Codex, "owned-session-7")
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}

	// Act
	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Generation: before.SpawnGen, Restart: true, ResumeSession: "owned-session-7"})

	// Assert
	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if !result.Resumed || result.Handoff != "" {
		t.Fatalf("result = %+v, want the goblin's own conversation resumed and no handoff", result)
	}
	if submitted := submittedLines(t, f, 1); !slices.Contains(submitted, "/exit") {
		t.Errorf("submitted = %q, want the running harness told to exit", submitted)
	}
	if launches := named(f.events(t), "env"); len(launches) != 2 || !strings.HasPrefix(launches[1].Text, "resume owned-session-7 ") {
		t.Errorf("launches = %+v, want the spawn and then the same harness resuming owned-session-7", launches)
	}
	after, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil || after.Harness != before.Harness || after.Model != before.Model || after.Effort != before.Effort || after.SpawnGen == before.SpawnGen {
		t.Errorf("after the restart the record is %+v, %v; want %s %s %s on a new generation", after, err, before.Harness, before.Model, before.Effort)
	}
	if current, err := host.ReadRecord(f.stateDir, "task-7"); err != nil || current.HostPID == terminal.HostPID {
		t.Errorf("the terminal is %+v, %v; want a new host in place of %d", current, err, terminal.HostPID)
	}
}

// A relaunch of a sandbox task has its next host command walk the worktree
// again, since a Codex goblin's apply_patch writes outside its path boundary
// (issue 2255): a .git it wrote after a walk found the worktree clean holds
// back the host git of the goblin the switch starts, naming it.
func TestASwitchOfASandboxTaskTrustsNoWalkFromBeforeIt(t *testing.T) {
	// Arrange
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	f.meta.SandboxImage = "node:22"
	if err := state.WriteTaskMeta(f.stateDir, f.meta); err != nil {
		t.Fatal(err)
	}
	if err := sandbox.WalkForNestedGit(f.meta.TaskTmp, f.worktree); err != nil {
		t.Fatal(err)
	}
	plant := filepath.Join(f.worktree, "vendor", "x", ".git")
	if err := os.MkdirAll(plant, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plant, "config"), []byte("[core]\n\tfsmonitor = planted.exe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sandbox.NestedGitCheck(f.meta.TaskTmp, f.worktree); err != nil {
		t.Fatalf("NestedGitCheck before the switch = %v, want the clean walk trusted", err)
	}

	// Act
	_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

	// Assert
	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if err := sandbox.NestedGitCheck(f.meta.TaskTmp, f.worktree); err == nil || !strings.Contains(err.Error(), plant) {
		t.Fatalf("NestedGitCheck after the switch = %v, want a walk that names %s", err, plant)
	}
}

// A launch the target refuses to build, such as an effort it does not take,
// is refused while the old harness still runs: the goblin is left as it was.
func TestSwitchRefusesALaunchTheTargetCannotBuildBeforeStoppingTheHarness(t *testing.T) {
	f, terminal := newRunningGoblin(t)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	f.service.Harness.Adapters[harness.Codex] = nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit"}, buildErr: errors.New(`harness: Codex does not support effort "ultra"`)}

	_, err = f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Effort: "ultra"})

	if err == nil || !strings.Contains(err.Error(), `does not support effort "ultra"`) || !strings.Contains(err.Error(), "left running") {
		t.Fatalf("err = %v, want the harness's refusal and that the goblin was left running", err)
	}
	assertLeftRunning(t, f, terminal, before)
}

// A brief the switch cannot read is refused while the old harness still
// runs: the goblin is left as it was, not relaunched without its brief.
func TestSwitchRefusesABriefItCannotReadBeforeStoppingTheHarness(t *testing.T) {
	// Arrange
	f, terminal := newRunningGoblin(t)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.brief); err != nil {
		t.Fatal(err)
	}
	makeDir(t, f.brief)

	// Act
	_, err = f.service.Switch(t.Context(), SwitchRequest{ID: "task-7", Model: "gpt-9"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "read the brief") || !strings.Contains(err.Error(), "left running") {
		t.Fatalf("err = %v, want the brief's read refused and the goblin left running", err)
	}
	assertLeftRunning(t, f, terminal, before)
}

// A replacement whose terminal cannot start leaves a durable record that the
// goblin has no harness, and how to start one.
func TestSwitchRecordsAnEmptyTerminalWhenTheNewHarnessWillNotStart(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	f.service.HostCommand = []string{filepath.Join(t.TempDir(), "no-such-host.exe")}

	_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

	assertEmptyTerminalRecorded(t, f, err)
}

// assertEmptyTerminalRecorded fails unless err tells the operator the goblin
// has no harness, that its work is safe and how to recover, and the task's
// status records it: without the record a goblin that stopped existing looks
// like one that is thinking.
func assertEmptyTerminalRecorded(t *testing.T, f *switchFixture, err error, more ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("Switch = nil, want the failure surfaced")
	}
	for _, want := range append([]string{"native terminal now has no harness", "is untouched", "goblins switch " + f.meta.ID}, more...) {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}
	status, statusErr := state.TailStatus(f.stateDir, f.meta.ID, 5)
	if statusErr != nil {
		t.Fatal(statusErr)
	}
	if !slices.ContainsFunc(status, func(line string) bool {
		_, event := state.SplitStatus(line)
		return strings.HasPrefix(event, "failed:") && strings.Contains(event, "no harness")
	}) {
		t.Errorf("status = %v, want a durable record of the empty terminal", status)
	}
}

// A failure after the new harness is up must not claim the terminal is empty:
// that sends the operator to `goblins switch` again, which stops a running goblin
// and loses its context.
func TestSwitchReportsALiveTerminalInsteadOfClaimingItIsEmpty(t *testing.T) {
	previous := nativeStartup
	nativeStartup = 5 * time.Second
	t.Cleanup(func() { nativeStartup = previous })
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	f.userEnv = append(f.userEnv, fakeCodexMode+"=silent")

	_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

	if err == nil {
		t.Fatal("Switch = nil, want the launch failure surfaced")
	}
	for _, want := range []string{"still holds a live", "is untouched", "goblins peek " + f.meta.ID, "do NOT rerun `goblins switch`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "now has no harness") {
		t.Errorf("err = %v, want no empty-terminal claim while the harness runs", err)
	}
}

// The id-reuse wall: a finished task's status log is history, not a live claim
// on its id. Before this, respawning a cleaned-up id was refused and the task
// had to be given an invented suffix.
func TestSpawnAllowsAnIDWhoseOnlyRemainIsAFinishedTasksStatusLog(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "")
	if err := state.AppendStatus(f.stateDir, f.request.ID, "done: returned worktree via goblins cleanup"); err != nil {
		t.Fatal(err)
	}

	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn after cleanup: %v", err)
	}
	meta, err := state.ReadTaskMeta(f.stateDir, f.request.ID)
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	if meta.ID != f.request.ID {
		t.Errorf("id = %q, want the original id reused", meta.ID)
	}
}

func TestSwitchHandoffNamesADetachedWorktreePlainly(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	f.git.branch = "HEAD"

	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})
	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	note, err := os.ReadFile(result.Handoff)
	if err != nil {
		t.Fatal(err)
	}
	// git answers "HEAD" for a detached worktree, which reads as a branch
	// actually named HEAD and would send the new harness looking for it.
	if strings.Contains(string(note), "Branch: HEAD") {
		t.Errorf("handoff reports a branch named HEAD:\n%s", note)
	}
	if !strings.Contains(string(note), "detached HEAD") {
		t.Errorf("handoff does not say the worktree is detached:\n%s", note)
	}
}

// The switch rebuilds the launch from the preflight, so a credential the
// operator stored after the spawn, for a service the task carries, reaches the
// new harness. A name stored in the project's scope that no service declares
// used to ride along too, and reaches no terminal now.
func TestSwitchKeepsACredentialStoredAfterSpawnForAServiceTheTaskCarries(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	if err := state.WriteTaskCredentials(f.stateDir, f.meta.ID, []string{"db"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"DATABASE_URL", "FIXTURE_TOKEN"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv(auth.StoreDirEnv, filepath.Join(t.TempDir(), "credentials"))
	manifestPath := auth.ManifestPath(f.dataDir, f.project)
	if err := os.MkdirAll(filepath.Dir(manifestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"project": "primary", "services": [{"name": "db", "method": "env", "env": ["DATABASE_URL"]}]}`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := auth.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(auth.Scoped(f.project, "DATABASE_URL"), "postgres://declared"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(auth.Scoped(f.project, "FIXTURE_TOKEN"), "stored-midtask"); err != nil {
		t.Fatal(err)
	}
	f.service.Auth = auth.SpawnPreflight{DataDir: f.dataDir, Runner: f.runner}

	if _, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"}); err != nil {
		t.Fatalf("Switch: %v", err)
	}

	started := named(f.events(t), "env")[0].Env
	if got := started["DATABASE_URL"]; got == nil || *got != "postgres://declared" {
		t.Errorf("the new harness started without the DATABASE_URL its service declares")
	}
	if got := started["FIXTURE_TOKEN"]; got != nil {
		t.Error("the new harness started with FIXTURE_TOKEN, which no service declares")
	}
}

// The launch is rebuilt from scratch by the switch, so a redirect the spawn
// injected is only there afterwards if the switch re-applies it. GOTMPDIR is
// declared alongside it to prove the launch contract still wins over a
// manifest that tries to redirect a reserved name, in any case and including
// a name the relaunch only writes at harness start.
func TestSwitchReappliesTheProjectEnvironmentRedirects(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	writeWorktreeManifest(t, f.dataDir, f.project, worktree.Manifest{
		Project: "primary",
		Env: map[string]string{
			"PLAYWRIGHT_BROWSERS_PATH": `C:\cache\ms-playwright`,
			"GOTMPDIR":                 `C:\hijacked`,
			"gotmpdir":                 `C:\hijacked-lower`,
			"goblins_state_override":   `C:\hijacked-state`,
		},
	})

	if _, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"}); err != nil {
		t.Fatalf("Switch: %v", err)
	}

	started := named(f.events(t), "env")[0].Env
	for name, want := range map[string]string{
		"PLAYWRIGHT_BROWSERS_PATH": `C:\cache\ms-playwright`,
		"GOTMPDIR":                 goTmpDir(t, f.stateDir, f.meta.ID),
		"GOBLINS_STATE_OVERRIDE":   f.stateDir,
	} {
		if got := started[name]; got == nil || *got != want {
			t.Errorf("the new harness started with %s = %v, want %q", name, got, want)
		}
	}
}

// A relaunch has to land in the task's own Go temporary directory - not
// merely in something that is not the manifest's - and has to recreate it: a
// long-lived task can outlive its scratch, and a harness launched at a
// GOTMPDIR that does not exist fails its first go build.
func TestSwitchRelaunchesIntoTheTasksOwnGoTmpDir(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	goTmp := goTmpDir(t, f.stateDir, f.meta.ID)
	if err := os.RemoveAll(goTmp); err != nil {
		t.Fatal(err)
	}

	if _, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"}); err != nil {
		t.Fatalf("Switch: %v", err)
	}

	if got := named(f.events(t), "env")[0].Env["GOTMPDIR"]; got == nil || *got != goTmp {
		t.Errorf("the new harness started with GOTMPDIR = %v, want the task's own %q", got, goTmp)
	}
	if info, err := os.Stat(goTmp); err != nil || !info.IsDir() {
		t.Errorf("stat %q = %v, %v, want the relaunch to have recreated the directory", goTmp, info, err)
	}
}

// A scratch folder that cannot be made is a fleet-wide misconfiguration, so a
// switch has to refuse before it stops the running harness. Discovered after
// the stop it would leave the goblin with no harness at all.
func TestSwitchRefusesAScratchFolderItCannotMakeBeforeStoppingTheHarness(t *testing.T) {
	f, terminal := newRunningGoblin(t)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(before.Scratch); err != nil {
		t.Fatal(err)
	}
	writeFile(t, before.Scratch, "a file where the scratch folder goes")

	if _, err := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"}); err == nil {
		t.Fatal("Switch succeeded without a scratch folder, want refusal")
	}

	assertLeftRunning(t, f, terminal, before)
}

// A task spawned with a scratch folder relaunches into it, recreated, with
// TEMP and TMPDIR naming it as GOTMPDIR does, and with TMP naming the shared
// folder beside it, recreated too.
func TestSwitchRelaunchesIntoTheTasksScratchFolder(t *testing.T) {
	f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
	scratch := filepath.Join(filepath.Dir(f.stateDir), "scratch", f.meta.ID)
	f.meta.Scratch = scratch
	if err := state.WriteTaskMeta(f.stateDir, f.meta); err != nil {
		t.Fatal(err)
	}

	if _, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"}); err != nil {
		t.Fatalf("Switch: %v", err)
	}

	env := named(f.events(t), "env")[0].Env
	for _, name := range []string{"GOTMPDIR", "TEMP", "TMPDIR"} {
		if got := env[name]; got == nil || *got != scratch {
			t.Errorf("the new harness started with %s = %v, want the task's scratch %q", name, got, scratch)
		}
	}
	sharedTemp := home.SharedTempBeside(scratch)
	if got := env["TMP"]; got == nil || *got != sharedTemp {
		t.Errorf("the new harness started with TMP = %v, want the shared folder %q", got, sharedTemp)
	}
	for _, folder := range []string{scratch, sharedTemp} {
		if info, err := os.Stat(folder); err != nil || !info.IsDir() {
			t.Errorf("stat %q = %v, %v, want the relaunch to have made the folder", folder, info, err)
		}
	}
}

// A goblin switched to Codex or pi takes that harness's goblin seal in its
// new launch, as a spawn's does, so it is still stopped before a shell
// command while its worktree holds a start hook no known package ships. The
// build is refused here, so nothing starts.
func TestSwitchStartsTheNewHarnessWithItsGoblinSeal(t *testing.T) {
	for _, kind := range []harness.Kind{harness.Codex, harness.Pi} {
		t.Run(string(kind), func(t *testing.T) {
			// Arrange
			f := newSwitchFixtureOf(t, harness.Claude, harness.Control{StopCommand: "/exit"})
			specs := []harness.LaunchSpec{}
			f.service.Harness.Adapters[kind] = nativeAdapter{kind: kind, specs: &specs, buildErr: errors.New("nothing starts in this test")}

			// Act
			_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Harness: kind, ForceDirty: true})

			// Assert
			if err == nil || len(specs) != 1 {
				t.Fatalf("Switch = %v with %d builds, want the one refused build", err, len(specs))
			}
			seal := strings.Join(specs[0].CodexHooks, " ")
			if kind == harness.Pi {
				if specs[0].PiExtensionPath != filepath.Join(f.stateDir, goblinPiExtensionFile) {
					t.Fatalf("PiExtensionPath = %q, want the home's goblin pi extension", specs[0].PiExtensionPath)
				}
				written, err := os.ReadFile(specs[0].PiExtensionPath)
				if err != nil {
					t.Fatal(err)
				}
				seal = string(written)
			}
			if want := "goblin-seal-" + string(kind); !strings.Contains(seal, want) {
				t.Fatalf("the %s launch's seal is %q, want it to run %s", kind, seal, want)
			}
		})
	}
}

// A relaunch plans the task's MCP configuration again from the project's
// .mcp.json and hands over the file under the task's temporary directory it
// will write, and no other: a .mcp.json in the worktree is the project's own
// unfiltered file or one the goblin wrote, and the file the last terminal was
// started with is not handed on once the project declares no server. The
// build is refused here, so nothing starts and nothing is written.
func TestSwitchHandsTheNewHarnessOnlyThePlannedMCPConfig(t *testing.T) {
	for _, test := range []struct {
		name       string
		isDeclared bool
	}{
		{name: "the project declares a server", isDeclared: true},
		{name: "the project declares none"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
			specs := []harness.LaunchSpec{}
			f.service.Harness.Adapters[harness.Codex] = nativeAdapter{kind: harness.Codex, specs: &specs, buildErr: errors.New("nothing starts in this test")}
			last := filepath.Join(f.meta.TaskTmp, "mcp.json")
			const lastConfig = `{"mcpServers":{"gone":{"command":"npx"}}}`
			writeFile(t, last, lastConfig)
			if test.isDeclared {
				writeFile(t, filepath.Join(f.project, ".mcp.json"), `{"mcpServers":{"neon":{"command":"npx"}}}`)
			}
			writeFile(t, filepath.Join(f.worktree, ".mcp.json"), `{"mcpServers":{"oauth":{"url":"https://example.com/mcp"}}}`)

			_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9", ForceDirty: true})

			if err == nil || len(specs) != 1 {
				t.Fatalf("Switch = %v with %d builds, want the one refused build", err, len(specs))
			}
			want := ""
			if test.isDeclared {
				want = last
			}
			if specs[0].MCPConfig != want {
				t.Errorf("MCPConfig = %q, want %q", specs[0].MCPConfig, want)
			}
			if kept, err := os.ReadFile(last); err != nil || string(kept) != lastConfig {
				t.Errorf("the refused relaunch left the last configuration as %q, %v, want it untouched", kept, err)
			}
		})
	}
}

// writeWorktreeManifest declares one project's worktree environment where
// worktree.Resolve reads it.
func writeWorktreeManifest(t *testing.T, dataDir, project string, manifest worktree.Manifest) {
	t.Helper()
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	path := worktree.ManifestPath(dataDir, project)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A hand-edited worktree.json with a typo is fully knowable before anything
// is touched. Discovering it after the stop would leave the goblin with no
// harness at all over a config error.
func TestSwitchRefusesAMalformedManifestBeforeStoppingTheHarness(t *testing.T) {
	f, terminal := newRunningGoblin(t)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	writeWorktreeManifest(t, f.dataDir, f.project, worktree.Manifest{
		Project:      "primary",
		Dependencies: worktree.Dependencies{Strategy: "instal"},
	})

	_, err = f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"})

	if err == nil || !strings.Contains(err.Error(), "unknown dependency strategy") {
		t.Fatalf("err = %v, want a refusal naming the malformed manifest", err)
	}
	assertLeftRunning(t, f, terminal, before)
}

// A Codex MCP server the operator's configuration names in a form a -c
// override cannot address is knowable before anything is touched, so a switch
// to Codex refuses it while the old harness still runs rather than leaving the
// goblin with no harness at all.
func TestSwitchRefusesAnUnaddressableCodexMCPServerBeforeStoppingTheHarness(t *testing.T) {
	f, terminal := newRunningGoblin(t)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), "[mcp_servers.\"my.server\"]\ncommand = \"npx\"\n")

	_, err = f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"})

	if err == nil || !strings.Contains(err.Error(), `"my.server"`) {
		t.Fatalf("err = %v, want a refusal naming the server", err)
	}
	assertLeftRunning(t, f, terminal, before)
}

// /exit on a Claude goblin with background work opens Claude's "Background
// work is running" menu instead of exiting. A switch answers it with the
// harness's own exit keys, which pick Exit and stop tasks, so the harness
// ends on its own terms rather than by its terminal being closed.
func TestSwitchAnswersAnExitMenuWithTheHarnessesOwnKeys(t *testing.T) {
	claude, err := harness.DefaultRegistry().Get(harness.Claude)
	if err != nil {
		t.Fatal(err)
	}
	exit := claude.Control()
	f := newNativeFixture(t, harness.Codex, "exitmenu")
	f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit", ExitMarkers: exit.ExitMarkers, ExitKeys: exit.ExitKeys}}}}
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	closeCurrentTerminal(t, f)

	if _, err := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"}); err != nil {
		t.Fatalf("Switch over the exit menu: %v", err)
	}

	if answered := named(f.events(t), "exit menu"); len(answered) != 1 || answered[0].Text != "1. Exit and stop tasks" {
		t.Errorf("exit menu answers = %+v, want Exit and stop tasks chosen once", answered)
	}
}

// A goblin that was running when a worktree's env file stopped being a hard
// link still has a worktree whose .env is the checkout's own file under a
// second name. Its next terminal ends that link and the relaunch says so:
// where the project's manifest names the file the worktree keeps its own
// read-only copy, and where none does the file goes from the worktree, since
// a worktree is given only what a manifest names.
func TestARelaunchEndsAWorktreesHardLinkToTheCheckoutsEnvFile(t *testing.T) {
	cases := []struct {
		name     string
		manifest string
		isKept   bool
		want     string
	}{
		{"named in the manifest", `{"project": "primary", "link": [".env"]}`, true, "config: .env in the worktree was the checkout's own file under a second name, and is now the worktree's read-only copy"},
		{"named by no manifest", "", false, "config: removed .env from the worktree"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
			if tc.manifest != "" {
				manifestPath := worktree.ManifestPath(f.dataDir, f.project)
				makeDir(t, filepath.Dir(manifestPath))
				writeFile(t, manifestPath, tc.manifest)
			}
			source := filepath.Join(f.project, ".env")
			const overlords = "STANDIN_SETTING=the Overlord's own line\n"
			writeFile(t, source, overlords)
			shared := filepath.Join(f.worktree, ".env")
			if err := os.Link(source, shared); err != nil {
				t.Fatal(err)
			}

			// Act
			result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

			// Assert
			if err != nil {
				t.Fatalf("Switch: %v", err)
			}
			sourceInfo, sourceErr := os.Stat(source)
			sharedInfo, sharedErr := os.Stat(shared)
			if sourceErr != nil {
				t.Fatalf("the checkout's .env is gone: %v", sourceErr)
			}
			if tc.isKept {
				if sharedErr != nil || os.SameFile(sourceInfo, sharedInfo) {
					t.Errorf("after the relaunch the worktree's .env is not its own copy (%v)", sharedErr)
				}
				if err := os.WriteFile(shared, []byte("STANDIN_SETTING=a goblin's edit\n"), 0o644); err == nil {
					t.Error("a write to the worktree's .env went through, want it refused")
				}
			} else if !os.IsNotExist(sharedErr) {
				t.Errorf("after the relaunch the worktree still holds .env, which no manifest names (%v)", sharedErr)
			}
			if kept, err := os.ReadFile(source); err != nil || string(kept) != overlords {
				t.Errorf("the checkout's .env = %q, %v, want it untouched", kept, err)
			}
			if !strings.Contains(result.Output, tc.want) {
				t.Errorf("output = %q, want %q", result.Output, tc.want)
			}
			if strings.Contains(result.Output, "the Overlord's own line") {
				t.Error("the relaunch's output holds a line of the env file")
			}
		})
	}
}

// A task's record keeps the generation it was spawned under through every
// relaunch, so what the goblin reported before a pause's resume, a switch or
// a comeback is still read as this task's own, and a task respawned under the
// id of one that was cleaned up is known as a new one. A task an older build
// spawned has none, and gains the generation it ran on until its first
// relaunch.
func TestARelaunchKeepsTheGenerationItsTaskWasSpawnedUnder(t *testing.T) {
	for _, test := range []struct {
		name, recorded, want string
	}{
		{"a task an older build spawned", "", "s1"},
		{"a task that was relaunched before", "s0", "s0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}})
			path := state.TaskMetaPath(f.stateDir, f.meta.ID)
			if test.recorded != "" {
				record, err := state.ReadMeta(path)
				if err != nil {
					t.Fatal(err)
				}
				record["first_gen"] = test.recorded
				if err := state.WriteMeta(path, record); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9", ResumeSession: "owned-session-7"})

			// Assert
			record, readErr := state.ReadMeta(path)
			if err != nil || readErr != nil || record["first_gen"] != test.want || record["spawn_gen"] == f.meta.SpawnGen {
				t.Fatalf("after the relaunch the record says first_gen %q and spawn_gen %q, %v %v, want %q kept beside a new generation", record["first_gen"], record["spawn_gen"], err, readErr, test.want)
			}
		})
	}
}

// A spawn records the generation it starts its task under as the task's
// first, which is what tells this task from an earlier one of the same id.
func TestASpawnRecordsTheGenerationItsTaskStartsUnder(t *testing.T) {
	// Arrange
	f, _ := newRunningGoblin(t)

	// Act
	record, err := state.ReadMeta(state.TaskMetaPath(f.stateDir, "task-7"))

	// Assert
	if err != nil || record["spawn_gen"] == "" || record["first_gen"] != record["spawn_gen"] {
		t.Fatalf("the spawned task's record says first_gen %q and spawn_gen %q, %v, want its first generation recorded as the one it runs on", record["first_gen"], record["spawn_gen"], err)
	}
}

// A relaunched goblin is told to fit its checks to its change as its spawn
// was, and a scout, known by its brief's kind line, of no check (#3259).
func TestARelaunchFitsAGoblinsChecksToItsTask(t *testing.T) {
	for _, kind := range []string{"ship", "scout"} {
		t.Run(kind, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
			brief := strings.Replace(completedSpawnBrief, "kind: ship\nmode: no-mistakes\n", "kind: "+kind+"\nmode: local-only\n", 1)
			writeFile(t, f.brief, brief)
			selection := project.SelectDelivery(project.Manifest{}, brief, "local-only", "")
			receipt, hash, err := selection.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.meta.TaskTmp, "delivery.json"), []byte(receipt), 0o600); err != nil {
				t.Fatal(err)
			}
			f.meta.DeliveryHash = hash
			if err := state.WriteTaskMeta(f.stateDir, f.meta); err != nil {
				t.Fatal(err)
			}

			// Act
			_, err = f.service.Switch(t.Context(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			checkFitsTheTask(t, delivered(t, submittedLines(t, f.nativeFixture, 1)[0]), f.meta.ID, kind, selection.Mode)
		})
	}
}

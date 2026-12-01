package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// goblins switch changes a goblin's harness, model or effort and needs one of
// them; it moves nothing out of Herdr any more, so --native is refused.
func TestRunSwitchNeedsAHarnessModelOrEffort(t *testing.T) {
	for name, test := range map[string]struct {
		args    []string
		exit    int
		refusal string
	}{
		"a model":                          {[]string{"--model", "gpt-5"}, 0, ""},
		"no options":                       {nil, 2, "one of --harness, --model, --effort, --account, --restart or --terminal is required"},
		"an account for a codex goblin":    {[]string{"--account", "two"}, 2, "--account names a Claude account, and the goblin would not run on Claude"},
		"terminal with an account":         {[]string{"--terminal", "--account", "two"}, 2, "--terminal keeps the goblin's own harness, model and effort"},
		"a restart with an account":        {[]string{"--restart", "--account", "two"}, 2, "--restart keeps the goblin's own harness, model and effort"},
		"--native":                         {[]string{"--native"}, 2, "-native"},
		"a restart with values":            {[]string{"--restart", "--model", "gpt-5"}, 2, "--restart keeps the goblin's own harness, model and effort"},
		"renamed alone":                    {[]string{"--renamed"}, 2, "--renamed goes with --restart"},
		"terminal with a model":            {[]string{"--terminal", "--model", "gpt-5"}, 2, "--terminal keeps the goblin's own harness, model and effort"},
		"terminal and restart":             {[]string{"--terminal", "--restart"}, 2, "--terminal keeps the goblin's own harness, model and effort"},
		"terminal renamed":                 {[]string{"--terminal", "--renamed"}, 2, "--renamed goes with --restart, not --terminal"},
		"after an API error alone":         {[]string{"--after-api-error"}, 2, "--after-api-error goes with --restart, not --renamed or --terminal"},
		"after an API error, renamed":      {[]string{"--restart", "--renamed", "--after-api-error"}, 2, "--after-api-error goes with --restart, not --renamed or --terminal"},
		"after an API error in a terminal": {[]string{"--terminal", "--after-api-error"}, 2, "--after-api-error goes with --restart, not --renamed or --terminal"},
	} {
		t.Run(name, func(t *testing.T) {
			h := testHome(t)
			if err := os.MkdirAll(h.State, 0o755); err != nil {
				t.Fatal(err)
			}
			deps := testCommandRuntimeForHome(h)
			if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "g4", Harness: "codex", SpawnGen: "g1"}); err != nil {
				t.Fatal(err)
			}
			var got *spawn.SwitchRequest
			deps.switchTask = func(_ context.Context, _ home.Home, request spawn.SwitchRequest) (spawn.SwitchResult, error) {
				got = &request
				return spawn.SwitchResult{Output: "switched g4"}, nil
			}
			deps.speedHint = func(context.Context, string) string { return "" }

			var stdout, stderr bytes.Buffer
			exit := runWithRuntime(append([]string{"switch", "g4"}, test.args...), &stdout, &stderr, deps)

			if exit != test.exit {
				t.Fatalf("exit = %d, want %d; stderr=%s", exit, test.exit, stderr.String())
			}
			switch {
			case test.exit != 0 && (got != nil || !strings.Contains(stderr.String(), test.refusal)):
				t.Errorf("request = %+v, stderr = %q; want refused saying %q", got, stderr.String(), test.refusal)
			case test.exit == 0 && (got == nil || got.ID != "g4" || got.Model != "gpt-5"):
				t.Errorf("request = %+v, want g4 switched to gpt-5", got)
			}
		})
	}
}

func TestRunSwitchSelectsOnlyTheTasksOwnGenerationSession(t *testing.T) {
	for _, testCase := range []struct {
		name                string
		link                string
		harness             string
		targetHarness       string
		account             string
		targetAccount       string
		isMissingGeneration bool
		wantSession         string
	}{
		{name: "owned codex", link: "owned", harness: "codex", wantSession: "owned-session"},
		{name: "owned claude", link: "owned", harness: "claude", wantSession: "owned-session"},
		{name: "foreign latest only", link: "missing", harness: "codex"},
		{name: "foreign task link", link: "foreign-same-generation", harness: "codex"},
		{name: "stale generation", link: "stale", harness: "codex"},
		{name: "different harness", link: "different-harness", harness: "codex"},
		{name: "CEO session", link: "ceo", harness: "codex"},
		{name: "missing generation", link: "owned", harness: "codex", isMissingGeneration: true},
		{name: "different target harness", link: "owned", harness: "codex", targetHarness: "claude"},
		{name: "claude moved to another account goes on from a handoff", link: "owned", harness: "claude", account: "one", targetAccount: "two"},
		{name: "claude kept on its own account", link: "owned", harness: "claude", account: "one", targetAccount: "one", wantSession: "owned-session"},
		{name: "claude on its own account by default", link: "owned", harness: "claude", account: "one", wantSession: "owned-session"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			h := testHome(t)
			if err := os.MkdirAll(h.State, 0o755); err != nil {
				t.Fatal(err)
			}
			meta := state.TaskMeta{ID: "task-7", Harness: testCase.harness, Backend: "native", SpawnGen: "s1", Account: testCase.account}
			if testCase.isMissingGeneration {
				meta.SpawnGen = ""
			}
			other := state.TaskMeta{ID: "task-8", Harness: testCase.harness, Backend: "native", SpawnGen: "s2"}
			for _, task := range []state.TaskMeta{meta, other} {
				if err := state.WriteTaskMeta(h.State, task); err != nil {
					t.Fatal(err)
				}
			}
			database := supervisor.Database{
				TaskSessions: map[string]string{meta.ID: testCase.link, other.ID: "foreign"},
				Sessions: map[string]supervisor.Session{
					"owned":                   {NativeID: "owned-session", TaskID: meta.ID, Generation: meta.SpawnGen, Harness: meta.Harness, Role: "goblin", Phase: "ended"},
					"foreign":                 {NativeID: "foreign-latest-session", TaskID: other.ID, Generation: other.SpawnGen, Harness: other.Harness, Role: "goblin", Phase: "ended"},
					"foreign-same-generation": {NativeID: "foreign-latest-session", TaskID: other.ID, Generation: meta.SpawnGen, Harness: other.Harness, Role: "goblin", Phase: "ended"},
					"stale":                   {NativeID: "stale-session", TaskID: meta.ID, Generation: "previous-generation", Harness: meta.Harness, Role: "goblin"},
					"different-harness":       {NativeID: "other-harness-session", TaskID: meta.ID, Generation: meta.SpawnGen, Harness: "claude", Role: "goblin"},
					"ceo":                     {NativeID: "ceo-session", TaskID: meta.ID, Generation: meta.SpawnGen, Harness: meta.Harness, Role: "ceo"},
				},
			}
			data, err := json.Marshal(database)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.State, ".supervisor.json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
			deps := testCommandRuntimeForHome(h)
			var received spawn.SwitchRequest
			deps.switchTask = func(_ context.Context, _ home.Home, request spawn.SwitchRequest) (spawn.SwitchResult, error) {
				received = request
				return spawn.SwitchResult{Output: "switched task-7"}, nil
			}
			deps.speedHint = func(context.Context, string) string { return "" }
			var stdout, stderr bytes.Buffer

			args := []string{"switch", meta.ID, "--effort", "xhigh"}
			if testCase.targetHarness != "" {
				args = append(args, "--harness", testCase.targetHarness)
			}
			if testCase.targetAccount != "" {
				args = append(args, "--account", testCase.targetAccount)
			}
			exit := runWithRuntime(args, &stdout, &stderr, deps)

			if exit != 0 || received.ID != meta.ID || received.Generation != meta.SpawnGen || received.ResumeSession != testCase.wantSession || received.IsResume || received.Account != testCase.targetAccount {
				t.Fatalf("exit=%d request=%+v stderr=%s, want only owned session %q of generation %s", exit, received, stderr.String(), testCase.wantSession, meta.SpawnGen)
			}
		})
	}
}

func TestRunSwitchRefusesUnreadableSessionOwnershipBeforeLaunching(t *testing.T) {
	h := testHome(t)
	if err := os.MkdirAll(h.State, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "task-7", Harness: "codex", SpawnGen: "s1"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.State, ".supervisor.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	deps := testCommandRuntimeForHome(h)
	isCalled := false
	deps.switchTask = func(context.Context, home.Home, spawn.SwitchRequest) (spawn.SwitchResult, error) {
		isCalled = true
		return spawn.SwitchResult{}, nil
	}
	deps.speedHint = func(context.Context, string) string { return "" }
	var stdout, stderr bytes.Buffer

	exit := runWithRuntime([]string{"switch", "task-7", "--effort", "xhigh"}, &stdout, &stderr, deps)

	if exit != 1 || isCalled || !strings.Contains(stderr.String(), "session ownership") {
		t.Fatalf("exit=%d called=%v stderr=%s, want refusal before switching", exit, isCalled, stderr.String())
	}
}

func TestRunSwitchRenamedRestartsTheGoblinTellingItTheNewNames(t *testing.T) {
	// Arrange
	h := testHome(t)
	if err := os.MkdirAll(h.State, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "g4", Harness: "codex", SpawnGen: "s1"}); err != nil {
		t.Fatal(err)
	}
	deps := testCommandRuntimeForHome(h)
	var got spawn.SwitchRequest
	deps.switchTask = func(_ context.Context, _ home.Home, request spawn.SwitchRequest) (spawn.SwitchResult, error) {
		got = request
		return spawn.SwitchResult{Output: "restarted g4"}, nil
	}
	deps.speedHint = func(context.Context, string) string { return "" }
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"switch", "g4", "--generation", "s1", "--restart", "--renamed"}, &stdout, &stderr, deps)

	// Assert
	if exit != 0 || !got.Restart || got.ResumeNote != renamedNote || !strings.Contains(got.ResumeNote, "command is now goblins and its settings begin GOBLINS_") {
		t.Fatalf("renamed restart = %d, %+v: %s", exit, got, stderr.String())
	}
}

// The supervisor restarts a goblin whose terminal took no typing once its
// turn ended on an API error with --after-api-error, which tells the goblin
// the supervisor restarted it, not the Overlord, and why (#2863).
func TestRunSwitchAfterAPIErrorRestartsTheGoblinTellingItWhoAndWhy(t *testing.T) {
	// Arrange
	h := testHome(t)
	if err := os.MkdirAll(h.State, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "g4", Harness: "claude", SpawnGen: "s1"}); err != nil {
		t.Fatal(err)
	}
	deps := testCommandRuntimeForHome(h)
	var got spawn.SwitchRequest
	deps.switchTask = func(_ context.Context, _ home.Home, request spawn.SwitchRequest) (spawn.SwitchResult, error) {
		got = request
		return spawn.SwitchResult{Output: "restarted g4"}, nil
	}
	deps.speedHint = func(context.Context, string) string { return "" }
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"switch", "g4", "--generation", "s1", "--restart", "--after-api-error"}, &stdout, &stderr, deps)

	// Assert
	if exit != 0 || !got.Restart || got.InTerminal || got.Generation != "s1" || !strings.Contains(got.ResumeNote, "The supervisor restarted you") || !strings.Contains(got.ResumeNote, "API error") || strings.Contains(got.ResumeNote, "Overlord") {
		t.Fatalf("restart after an API error = %d, %+v: %s", exit, got, stderr.String())
	}
}

// --terminal takes a goblin on stream-json pipes over: it restarts the
// goblin on its own conversation in a terminal, and tells it so.
func TestRunSwitchTerminalRestartsTheGoblinOnItsConversationInATerminal(t *testing.T) {
	// Arrange
	h := testHome(t)
	if err := os.MkdirAll(h.State, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "g4", Harness: "claude", SpawnGen: "s1"}); err != nil {
		t.Fatal(err)
	}
	deps := testCommandRuntimeForHome(h)
	var got spawn.SwitchRequest
	deps.switchTask = func(_ context.Context, _ home.Home, request spawn.SwitchRequest) (spawn.SwitchResult, error) {
		got = request
		return spawn.SwitchResult{Output: "restarted g4"}, nil
	}
	deps.speedHint = func(context.Context, string) string { return "" }
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"switch", "g4", "--generation", "s1", "--terminal"}, &stdout, &stderr, deps)

	// Assert
	if exit != 0 || !got.Restart || !got.InTerminal || got.Harness != "" || got.Generation != "s1" || !strings.Contains(got.ResumeNote, "took you over in a terminal") {
		t.Fatalf("terminal restart = %d, %+v: %s", exit, got, stderr.String())
	}
}

func TestRunSwitchBindsABoardRequestToTheSelectedGeneration(t *testing.T) {
	h := testHome(t)
	if err := os.MkdirAll(h.State, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "g4", Harness: "codex", SpawnGen: "s1"}); err != nil {
		t.Fatal(err)
	}
	deps := testCommandRuntimeForHome(h)
	var got spawn.SwitchRequest
	deps.switchTask = func(_ context.Context, _ home.Home, request spawn.SwitchRequest) (spawn.SwitchResult, error) {
		got = request
		return spawn.SwitchResult{Output: "switched g4"}, nil
	}
	deps.speedHint = func(context.Context, string) string { return "" }
	var stdout, stderr bytes.Buffer

	exit := runWithRuntime([]string{"switch", "g4", "--generation", "s1", "--harness", "codex", "--model", "gpt-6.1-sol", "--effort", "high", "--force-dirty"}, &stdout, &stderr, deps)

	if exit != 0 || got.Generation != "s1" || !got.ForceDirty {
		t.Fatalf("generation-bound switch = %d, %+v: %s", exit, got, stderr.String())
	}
}

// A handed-off goblin's branch is the cloud session's to build on, so goblins
// switch, which relaunches a paused goblin outside its lifecycle, refuses it
// as a plain resume is refused; a pause whose handoff was only the fallback,
// a helper paused with its parent and an earlier session's pause are not
// handed off.
func TestRunSwitchRefusesAHandedOffGoblin(t *testing.T) {
	handoff := &state.PauseCondition{Reason: "handoff", At: time.Now().UTC()}
	for _, test := range []struct {
		name      string
		record    state.Lifecycle
		isRefused bool
	}{
		{name: "handed off", record: state.Lifecycle{Generation: "g1", Phase: "paused", Pause: handoff, Operation: "handoff-1", HandoffSaved: true}, isRefused: true},
		{name: "only the fallback handoff", record: state.Lifecycle{Generation: "g1", Phase: "paused", Pause: handoff, Operation: "handoff-1", HandoffSaved: true, HandoffFallback: true}},
		{name: "no handoff saved", record: state.Lifecycle{Generation: "g1", Phase: "paused", Pause: handoff, Operation: "handoff-1"}},
		{name: "a helper paused with its parent", record: state.Lifecycle{Generation: "g1", Phase: "paused", Pause: handoff, Operation: state.HelperOperation("handoff-1", "g4"), HandoffSaved: true}},
		{name: "an earlier session's handoff pause", record: state.Lifecycle{Generation: "g0", Phase: "paused", Pause: handoff, Operation: "handoff-1", HandoffSaved: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			if err := os.MkdirAll(h.State, 0o755); err != nil {
				t.Fatal(err)
			}
			deps := testCommandRuntimeForHome(h)
			if err := state.WriteTaskMeta(h.State, state.TaskMeta{ID: "g4", Harness: "codex", SpawnGen: "g1"}); err != nil {
				t.Fatal(err)
			}
			test.record.ID, test.record.Action = "g4", "pause"
			if err := state.WriteLifecycle(h.State, test.record); err != nil {
				t.Fatal(err)
			}
			isSwitched := false
			deps.switchTask = func(context.Context, home.Home, spawn.SwitchRequest) (spawn.SwitchResult, error) {
				isSwitched = true
				return spawn.SwitchResult{Output: "switched g4"}, nil
			}
			deps.speedHint = func(context.Context, string) string { return "" }
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"switch", "g4", "--restart"}, &stdout, &stderr, deps)

			// Assert
			if test.isRefused {
				if exit != 1 || isSwitched || !strings.Contains(stderr.String(), "goblins handoff return") {
					t.Fatalf("exit %d, switched %v, stderr %q; want it refused naming goblins handoff return", exit, isSwitched, stderr.String())
				}
				return
			}
			if exit != 0 || !isSwitched {
				t.Fatalf("exit %d, switched %v, stderr %q; want it switched", exit, isSwitched, stderr.String())
			}
		})
	}
}

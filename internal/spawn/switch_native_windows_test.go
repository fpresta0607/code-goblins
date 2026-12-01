package spawn

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/lifecycle"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/proc/proctest"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// A native goblin switches in place, where switch once refused every task
// that did not run in Herdr: its harness exits on its own command, a new one
// starts in a new terminal under the same id with the new model and a
// handoff, and the task's generation moves on.
func TestANativeGoblinSwitchesInPlace(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "turns")
	f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit"}}}}
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	closeCurrentTerminal(t, f)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	first, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	awaitComposer(t, f)

	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"})

	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	after, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	if after.Model != "gpt-9" || after.SpawnGen == before.SpawnGen || after.Backend != "native" {
		t.Errorf("after the switch the task is model %q generation %q backend %q; want gpt-9, a new generation and still native", after.Model, after.SpawnGen, after.Backend)
	}
	second, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil || second.HostPID == first.HostPID || !host.Running(second) {
		t.Errorf("the terminal after the switch is %+v, %v; want a new running host under the same id", second, err)
	}
	if !ended(first.HostPID, first.Started) {
		t.Errorf("the first terminal's host pid %d still runs beside its replacement", first.HostPID)
	}
	submitted := submittedLines(t, f, 3)
	if len(submitted) < 3 || submitted[1] != "/exit" || !strings.Contains(delivered(t, submitted[2]), result.Handoff) || result.Handoff == "" {
		t.Errorf("submitted = %q with handoff %q; want the instruction, /exit, then the new harness pointed at the handoff", submitted, result.Handoff)
	}
	if launches := len(named(f.events(t), "env")); launches != 2 {
		t.Errorf("the harness started %d times, want twice", launches)
	}
}

// containedSwitch marks the copy of this test binary that switches a native
// goblin from inside a job that forbids breaking away.
const containedSwitch = "SPAWN_TEST_CONTAINED_SWITCH"

// A switch whose new terminal could not leave the job of the process that
// ran goblins names it in the switch's output, as a spawn does, since that
// terminal ends when the job closes. The switch runs in a copy of this test
// binary, put in such a job before it starts.
func TestAContainedNativeSwitchIsReported(t *testing.T) {
	notice := containedNotice(host.Record{ID: "task-7", Contained: true})
	if os.Getenv(containedSwitch) != "" {
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			t.Fatalf("read: %v", err)
		}
		f := newNativeFixture(t, harness.Codex, "turns")
		f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
		f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit"}}}}
		if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		closeCurrentTerminal(t, f)
		awaitComposer(t, f)
		result, err := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"})
		if err != nil {
			t.Fatalf("Switch: %v", err)
		}
		fmt.Println(result.Output)
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if err := proc.SetJobInformation(job, windows.JobObjectExtendedLimitInformation, unsafe.Pointer(&limits), unsafe.Sizeof(limits)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(job) })
	var output bytes.Buffer
	switcher := exec.Command(os.Args[0], "-test.run=^TestAContainedNativeSwitchIsReported$", "-test.count=1")
	switcher.Env = append(os.Environ(), containedSwitch+"=1")
	switcher.Stdout, switcher.Stderr = &output, &output
	input, err := switcher.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := switcher.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = input.Close()
		_ = switcher.Wait()
	})
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(switcher.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		t.Fatal(err)
	}

	_, _ = input.Write([]byte("go\n"))
	_ = input.Close()
	err = switcher.Wait()

	if err != nil || !strings.Contains(output.String(), notice) {
		t.Errorf("the contained switch ended with %v and said:\n%s\nwant its output to carry %q", err, output.String(), notice)
	}
}

// A native goblin whose harness ignores its own exit command has its
// terminal closed, which ends it and everything it started, before the new
// harness starts: two never run side by side.
func TestANativeSwitchClosesAHarnessThatWillNotExit(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "turns")
	f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/stay"}}}}
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	closeCurrentTerminal(t, f)
	first, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	awaitComposer(t, f)

	_, err = f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"})

	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if !ended(first.HostPID, first.Started) {
		t.Errorf("the first terminal's host pid %d still runs", first.HostPID)
	}
	if second, err := host.ReadRecord(f.stateDir, "task-7"); err != nil || second.HostPID == first.HostPID {
		t.Errorf("the terminal after the switch is %+v, %v; want a new host", second, err)
	}
	if submitted := submittedLines(t, f, 2); !slices.Contains(submitted, "/stay") {
		t.Errorf("submitted = %q, want the ignored exit command tried first", submitted)
	}
}

// A relaunch ends what the last harness left running outside its terminal,
// once that terminal has ended and before the next harness starts. Closing
// the terminal ends what its job holds, and everything Git Bash starts has
// left the job, so until 2026-10-09 a switched goblin's dev server ran on
// beside a harness that could no longer reach it, holding its port. The
// sweep runs while no terminal runs for the task: afterwards the next
// harness would be the task's own by the same folders and proofs. One that
// fails does not leave the goblin with no harness.
func TestANativeSwitchEndsWhatTheLastHarnessLeftBeforeTheNextStarts(t *testing.T) {
	for _, test := range []struct {
		name     string
		sweepErr error
		want     string
	}{
		{name: "a server left running", want: "\nended 1 process(es) the last harness left running: node.exe pid 4242"},
		{name: "a sweep that ran out of time", sweepErr: context.DeadlineExceeded, want: "\nended 1 process(es) the last harness left running: node.exe pid 4242\nwarning: not everything the last harness left running was ended (context deadline exceeded)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newNativeFixture(t, harness.Codex, "turns")
			f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
			f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit"}}}}
			if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			closeCurrentTerminal(t, f)
			first, err := host.ReadRecord(f.stateDir, "task-7")
			if err != nil {
				t.Fatal(err)
			}
			awaitComposer(t, f)
			var seen []string
			f.service.EndLeft = func(_ context.Context, meta state.TaskMeta) ([]string, error) {
				seen = append(seen, fmt.Sprintf("task %s, its last host ended %t, a terminal runs for it %t, harness starts %d", meta.ID, ended(first.HostPID, first.Started), nativeTerminalRuns(f.stateDir, meta.ID), len(named(f.events(t), "env"))))
				return []string{"node.exe pid 4242"}, test.sweepErr
			}

			// Act
			result, err := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"})

			// Assert
			if err != nil {
				t.Fatalf("Switch: %v", err)
			}
			if want := []string{"task task-7, its last host ended true, a terminal runs for it false, harness starts 1"}; !slices.Equal(seen, want) {
				t.Errorf("the sweep ran as %v, want once, after the last terminal ended and before the next harness started: %v", seen, want)
			}
			if !strings.Contains(result.Output, test.want) {
				t.Errorf("output = %q, want %q in it", result.Output, test.want)
			}
			if second, err := host.ReadRecord(f.stateDir, "task-7"); err != nil || second.HostPID == first.HostPID || !host.Running(second) {
				t.Errorf("the terminal after the switch is %+v, %v; want a new running host under the same id", second, err)
			}
			if launches := len(named(f.events(t), "env")); launches != 2 {
				t.Errorf("the harness started %d times, want twice", launches)
			}
		})
	}
}

// A switch of a native goblin to a harness no native terminal can start is
// refused before anything is stopped or recorded: the goblin keeps its
// terminal, its metadata and its generation.
func TestANativeSwitchToAHarnessWithNoNativeScreensLeavesTheGoblinRunning(t *testing.T) {
	const unscreened = harness.Kind("unscreened")
	f := newNativeFixture(t, harness.Codex, "turns")
	f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{
		harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit"}},
		unscreened:    nativeAdapter{kind: unscreened, control: harness.Control{StopCommand: "/quit"}},
	}}
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	closeCurrentTerminal(t, f)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	first, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	awaitComposer(t, f)

	_, err = f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Harness: unscreened})

	if err == nil || !strings.Contains(err.Error(), "unscreened cannot run in a native terminal") || !strings.Contains(err.Error(), "left running") {
		t.Fatalf("Switch err = %v, want a refusal naming the harness and that the goblin was left running", err)
	}
	after, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	if after.Harness != before.Harness || after.Model != before.Model || after.Effort != before.Effort || after.SpawnGen != before.SpawnGen {
		t.Errorf("after the refusal the task is %s/%s/%s generation %q; want %s/%s/%s generation %q", after.Harness, after.Model, after.Effort, after.SpawnGen, before.Harness, before.Model, before.Effort, before.SpawnGen)
	}
	current, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil || current.HostPID != first.HostPID || !host.Running(current) {
		t.Errorf("the terminal after the refusal is %+v, %v; want the first host %d still running", current, err, first.HostPID)
	}
	if submitted := submittedLines(t, f, 1); slices.Contains(submitted, "/exit") {
		t.Errorf("submitted = %q, want no exit command sent", submitted)
	}
}

// A reboot ends every native terminal. Switching a native goblin whose
// terminal has ended, to what it already ran, starts its harness again under
// the same id with the harness's own resume and the resume instruction.
func TestANativeGoblinWhoseTerminalEndedResumesInPlace(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "turns")
	f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}}}}}
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	closeCurrentTerminal(t, f)
	keepTranscripts(t, harness.Codex, "owned-task-7-session")
	first, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Close(f.stateDir, first, nativeCloseWait); err != nil {
		t.Fatal(err)
	}

	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", ResumeSession: "owned-task-7-session"})

	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if !result.Resumed || result.Handoff != "" {
		t.Errorf("result = %+v, want the harness resumed with no handoff", result)
	}
	launches := named(f.events(t), "env")
	if len(launches) != 2 || !strings.HasPrefix(launches[1].Text, "resume owned-task-7-session ") {
		t.Fatalf("launches = %+v, want the second with the harness's resume arguments first", launches)
	}
	if submitted := submittedLines(t, f, 2); !strings.Contains(delivered(t, submitted[len(submitted)-1]), "Your session was restarted") {
		t.Errorf("submitted = %q, want the resumed harness told to continue", submitted)
	}
}

// A restart brings a goblin back on its own conversation once its terminal's
// host has ended: when no process holds the host's pid, and when a later
// process does, one this user may not open included, as a system service's
// conhost.exe that took a host's pid after a restart was (issue #1206). A
// host that runs and does not answer may still run its harness, so the
// restart starts nothing beside it and leaves the task as it was.
func TestARestartBringsBackAGoblinOnlyOnceItsHostHasEnded(t *testing.T) {
	previous := nativeCloseWait
	nativeCloseWait = time.Second
	t.Cleanup(func() { nativeCloseWait = previous })
	// Recorded before it ran, so a process that took its pid since started
	// after the record too.
	exitedRecorded := time.Now().UTC()
	exited := exec.Command(os.Args[0], "-test.run=^$")
	if err := exited.Run(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name          string
		host          func(*testing.T) (pid int, recorded time.Time)
		isBroughtBack bool
	}{
		{"no process holds its host's pid", func(*testing.T) (int, time.Time) { return exited.ProcessState.Pid(), exitedRecorded }, true},
		{"a later process this user may not open holds its host's pid", func(t *testing.T) (int, time.Time) {
			recorded := time.Now().UTC().Add(-time.Second)
			return proctest.StartUnopenable(t, execx.Command(os.Args[0], sleepChild)), recorded
		}, true},
		// Ended before the fixture's own end, which closes the terminal its
		// record names.
		{"its host runs and answers nobody", func(t *testing.T) (int, time.Time) {
			running := exec.Command(os.Args[0], sleepChild)
			if err := running.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = running.Process.Kill()
				_ = running.Wait()
			})
			return running.Process.Pid, time.Now().UTC()
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}})
			pid, recorded := test.host(t)
			keepTranscripts(t, harness.Codex, "owned-session-7")
			record, err := json.Marshal(host.Record{ID: "task-7", Pipe: `\\.\pipe\spawn-test-nobody-serves-this`, Token: "t0ken", Version: host.Version, HostPID: pid, Started: recorded})
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(makeDir(t, filepath.Join(f.stateDir, "hosts")), "task-7.json"), string(record))

			// Act
			result, err := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Generation: f.meta.SpawnGen, Restart: true, ResumeSession: "owned-session-7"})

			// Assert
			var launches []codexEvent
			if _, statErr := os.Stat(f.record); statErr == nil {
				launches = named(f.events(t), "env")
			}
			after, metaErr := state.ReadTaskMeta(f.stateDir, "task-7")
			current, recordErr := host.ReadRecord(f.stateDir, "task-7")
			if !test.isBroughtBack {
				if err == nil || !strings.Contains(err.Error(), "no second harness was started") {
					t.Errorf("Switch = %v, want a refusal saying no second harness was started", err)
				}
				if len(launches) != 0 || metaErr != nil || after.SpawnGen != f.meta.SpawnGen || recordErr != nil || current.HostPID != pid {
					t.Errorf("launches %+v, task generation %q (%v), terminal %+v (%v); want nothing started and the task left on generation %q in host %d", launches, after.SpawnGen, metaErr, current, recordErr, f.meta.SpawnGen, pid)
				}
				return
			}
			if err != nil {
				t.Fatalf("Switch: %v", err)
			}
			if !result.Resumed || len(launches) != 1 || !strings.HasPrefix(launches[0].Text, "resume owned-session-7 ") {
				t.Errorf("result %+v, launches %+v; want the same harness started again on owned-session-7", result, launches)
			}
			if recordErr != nil || current.HostPID == pid || !host.Running(current) {
				t.Errorf("the terminal is %+v, %v; want a new host in place of %d", current, recordErr, pid)
			}
		})
	}
}

func TestBusyResumeRecovery(t *testing.T) {
	for name, test := range map[string]struct {
		isTaken, hasLateDialog bool
	}{
		"queued":                 {false, false},
		"consumed":               {true, false},
		"late retained queued":   {false, true},
		"late retained consumed": {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			isTaken := test.isTaken
			f := newNativeFixture(t, harness.Codex, "resumed-working")
			f.service.Commands = cleanWorktree{f.service.Worktrees.Commands}
			closeCurrentTerminal(t, f)
			if _, err := f.service.Spawn(t.Context(), f.request); err != nil {
				t.Fatal(err)
			}
			first, err := host.ReadRecord(f.stateDir, f.request.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := host.Close(f.stateDir, first, nativeCloseWait); err != nil {
				t.Fatal(err)
			}
			before, err := state.ReadTaskMeta(f.stateDir, f.request.ID)
			if err != nil {
				t.Fatal(err)
			}
			if test.hasLateDialog {
				f.userEnv = append(f.userEnv, fakeCodexMode+"=hooks-before-submit-busy")
			}
			profile := t.TempDir()
			t.Setenv("USERPROFILE", profile)
			const ownedSession = "11111111-aaaa-4bbb-8ccc-000000000001"
			const foreignSession = "22222222-aaaa-4bbb-8ccc-000000000002"
			for session, filed := range map[string]time.Time{ownedSession: time.Now().Add(-7 * 24 * time.Hour), foreignSession: time.Now()} {
				path := filepath.Join(profile, ".codex", "sessions", filed.Format("2006"), filed.Format("01"), filed.Format("02"), "rollout-"+filed.Format("2006-01-02T15-04-05")+"-"+session+".jsonl")
				opening, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{"id": session, "cwd": before.Worktree}})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(opening, '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
				if isTaken == (session == ownedSession) {
					f.userEnv = append(f.userEnv, fakeCodexTranscript+"="+path)
				}
			}
			progress := &monitor.HostProgress{Home: profile}
			f.service.Took = func(ctx context.Context, meta state.TaskMeta, session, instruction string, since time.Time) bool {
				return progress.Took(ctx, monitor.Conversation{Harness: meta.Harness, Session: session, Dir: meta.Worktree, Started: since}, monitor.TextDigest(instruction), since)
			}
			prior := state.Lifecycle{ID: before.ID, Generation: before.SpawnGen, Operation: "pause-proof", Action: "pause", Phase: "paused", Session: ownedSession, Started: time.Now().UTC()}
			if err := state.WriteLifecycle(f.stateDir, prior); err != nil {
				t.Fatal(err)
			}
			previous := nativeStartup
			nativeStartup = time.Minute
			t.Cleanup(func() { nativeStartup = previous })
			controller := lifecycle.Service{StateDir: f.stateDir, Operations: lifecycle.Operations{
				Resume: func(ctx context.Context, meta state.TaskMeta, paused *state.Lifecycle) error {
					_, err := f.service.Switch(ctx, SwitchRequest{ID: meta.ID, Generation: meta.SpawnGen, IsResume: true, ResumeSession: paused.Session})
					return err
				},
				Notify: func(state.Lifecycle) error { return nil },
			}}

			// Act
			result, err := controller.Run(t.Context(), lifecycle.Request{ID: before.ID, Generation: before.SpawnGen, Operation: "resume-proof", Action: "resume"})

			// Assert
			if isTaken {
				if err != nil || result.Phase != "running" || len(result.Problems) != 0 {
					t.Fatalf("resume=%+v, %v; want the recovery receipt to finish the resume", result, err)
				}
			} else if !errors.Is(err, fleet.ErrQueuedForToolCall) || result.Phase != "failed" {
				t.Fatalf("resume=%+v, %v; want queued recovery reported unconfirmed", result, err)
			}
			after, err := state.ReadTaskMeta(f.stateDir, before.ID)
			if err != nil || after.SpawnGen == before.SpawnGen || after.SpawnGen != result.Generation || after.ResumeOperation != result.Operation {
				t.Fatalf("replacement generation does not match successful resume: %+v, %v", after, err)
			}
			launches := named(f.events(t), "env")
			if len(launches) != 2 || !strings.HasPrefix(launches[1].Text, "resume "+ownedSession+" ") {
				t.Fatalf("launches=%+v, want the exact owned conversation", launches)
			}
			if queued := named(f.events(t), "queued into the turn"); len(queued) != 1 || !strings.HasPrefix(delivered(t, queued[0].Text), "Resume now.") {
				t.Fatalf("queued=%+v; want exactly one current recovery instruction", queued)
			}
			if test.hasLateDialog {
				if skips := named(f.events(t), "hooks skipped"); len(skips) != 1 {
					t.Errorf("hook skips = %+v, want one Escape", skips)
				}
			}
			if !nativeTerminalRuns(f.stateDir, before.ID) {
				t.Fatal("the resume stopped the live terminal while its recovery was queued")
			}
			status, err := os.ReadFile(filepath.Join(f.stateDir, before.ID+".status"))
			if err != nil || (strings.Contains(string(status), "failed:") && isTaken) {
				t.Fatalf("unexpected resume status: %s, %v", status, err)
			}
			for _, name := range []string{".spawn.lock", ".lifecycle-" + before.ID + ".lock", state.MetadataLockName(before.ID), switchLockName(before.ID)} {
				if _, err := lock.AcquireExclusiveNamed(f.stateDir, name); err != nil {
					t.Fatalf("resume retained %s: %v", name, err)
				}
				if err := lock.ReleaseExclusiveNamed(f.stateDir, name); err != nil {
					t.Fatal(err)
				}
			}
			_, _ = controller.Run(t.Context(), lifecycle.Request{ID: before.ID, Generation: before.SpawnGen, Operation: "resume-proof", Action: "resume"})
			if queued := named(f.events(t), "queued into the turn"); len(queued) != 1 {
				t.Fatalf("retry replayed the recovery: %+v", queued)
			}
		})
	}
}

func TestTwoEndedNativeCodexTasksDoNotResumeTheForeignLatestSession(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		session string
	}{
		{name: "exact owned session", session: "owned-task-7-session"},
		{name: "no proven owned session"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			owned := newQuickFixture(t)
			owned.service.Commands = cleanWorktree{owned.service.Worktrees.Commands}
			owned.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{ResumeArgs: []string{"resume", "--last"}}}}}
			if _, err := owned.service.Spawn(t.Context(), owned.request); err != nil {
				t.Fatal(err)
			}
			closeCurrentTerminal(t, owned)
			first, err := host.ReadRecord(owned.stateDir, owned.request.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := host.Close(owned.stateDir, first, nativeCloseWait); err != nil {
				t.Fatal(err)
			}
			before, err := state.ReadTaskMeta(owned.stateDir, owned.request.ID)
			if err != nil {
				t.Fatal(err)
			}
			foreign := newQuickFixture(t)
			foreign.stateDir, foreign.service.StateDir = owned.stateDir, owned.stateDir
			foreign.request.ID = "task-8"
			closeTerminalAtEnd(t, foreign.stateDir, foreign.request.ID)
			if _, err := foreign.service.Spawn(t.Context(), foreign.request); err != nil {
				t.Fatal(err)
			}
			latest, err := host.ReadRecord(foreign.stateDir, foreign.request.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := host.Close(foreign.stateDir, latest, nativeCloseWait); err != nil {
				t.Fatal(err)
			}
			otherBefore, err := state.ReadTaskMeta(foreign.stateDir, foreign.request.ID)
			if err != nil || host.Running(first) || host.Running(latest) {
				t.Fatalf("both native tasks must have ended: %v", err)
			}
			// task-8's fixture put the fake its own home holds first on PATH,
			// and task-7's home starts only the one it holds.
			putFirstOnPath(t, filepath.Join(owned.service.HomeRoot, "bin", "codex.exe"))
			keepTranscripts(t, harness.Codex, "owned-task-7-session")

			result, err := owned.service.Switch(t.Context(), SwitchRequest{ID: before.ID, Effort: "xhigh", Generation: before.SpawnGen, ResumeSession: testCase.session})

			if err != nil {
				t.Fatal(err)
			}
			launches := named(owned.events(t), "env")
			if len(launches) != 2 || strings.Contains(launches[1].Text, "--last") || strings.Contains(launches[1].Text, "foreign") {
				t.Fatalf("task-8 is the latest ended native task; task-7 launched %+v, want no latest-session selection", launches)
			}
			if testCase.session != "" {
				if !result.Resumed || result.Handoff != "" || !strings.HasPrefix(launches[1].Text, "resume "+testCase.session+" ") {
					t.Fatalf("result=%+v launch=%s, want the exact owned session", result, launches[1].Text)
				}
			} else {
				if result.Resumed || result.Handoff == "" || strings.HasPrefix(launches[1].Text, "resume ") {
					t.Fatalf("result=%+v launch=%s, want a fresh handoff", result, launches[1].Text)
				}
				submitted := submittedLines(t, owned, 2)
				if !strings.Contains(delivered(t, submitted[len(submitted)-1]), result.Handoff) {
					t.Fatalf("replacement did not receive its handoff: %q", submitted)
				}
			}
			otherAfter, err := state.ReadTaskMeta(foreign.stateDir, foreign.request.ID)
			if err != nil || !reflect.DeepEqual(otherAfter, otherBefore) || result.Meta.SpawnGen == before.SpawnGen {
				t.Fatalf("foreign task changed or replacement did not advance its generation: %v", err)
			}
		})
	}
}

// A native goblin whose terminal has ended resumes in place over its own
// uncommitted work with no --force-dirty, while a switch that changes its
// model on the same dirty worktree is still refused.
func TestAnEndedNativeGoblinResumesOverItsUncommittedWork(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "turns")
	f.service.Commands = dirtyWorktree{f.service.Worktrees.Commands}
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{harness.Codex: nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}}}}}
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	closeCurrentTerminal(t, f)
	keepTranscripts(t, harness.Codex, "owned-task-7-session")
	first, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Close(f.stateDir, first, nativeCloseWait); err != nil {
		t.Fatal(err)
	}

	_, changeErr := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", Model: "gpt-9"})
	result, resumeErr := f.service.Switch(context.Background(), SwitchRequest{ID: "task-7", ResumeSession: "owned-task-7-session"})

	if changeErr == nil || !strings.Contains(changeErr.Error(), "--force-dirty") {
		t.Errorf("model change err = %v, want a refusal naming --force-dirty", changeErr)
	}
	if resumeErr != nil {
		t.Fatalf("resume Switch: %v", resumeErr)
	}
	if !result.Resumed {
		t.Errorf("result = %+v, want the harness resumed", result)
	}
	if launches := named(f.events(t), "env"); len(launches) != 2 {
		t.Errorf("the harness started %d times, want twice: the spawn and the resume only", len(launches))
	}
}

// dirtyWorktree answers a switch's git status as a worktree with an
// uncommitted edit, its other git reads as empty, and hands every other
// command to the fixture's runner.
type dirtyWorktree struct {
	next execx.Runner
}

func (d dirtyWorktree) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	if req.Name != "git" {
		return d.next.Run(ctx, req)
	}
	if len(req.Args) > 0 && req.Args[0] == "status" {
		return execx.Result{Stdout: []byte(" M main.go\n")}, nil
	}
	return execx.Result{}, nil
}

// cleanWorktree answers a switch's git reads as a worktree with nothing
// uncommitted and no history to hand off, and hands every other command to
// the fixture's runner.
type cleanWorktree struct {
	next execx.Runner
}

func (c cleanWorktree) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	if req.Name == "git" {
		return execx.Result{}, nil
	}
	return c.next.Run(ctx, req)
}

// closeCurrentTerminal ends whichever terminal task-7 has when the test ends,
// the one a switch started included, which the fixture does not know about.
func closeCurrentTerminal(t *testing.T, f *nativeFixture) {
	t.Helper()
	t.Cleanup(func() {
		if record, err := host.ReadRecord(f.stateDir, "task-7"); err == nil {
			if err := host.Close(f.stateDir, record, nativeCloseWait); err != nil {
				t.Errorf("close the switched terminal: %v", err)
			}
		}
	})
}

// On 2026-10-20 a goblin auto-resumed on a loaded machine had its
// instruction typed into Claude Code's composer, but the Enter did not submit
// it: the text sat in the composer over an empty row until the resume's
// window ran out, and the resume was recorded failed while the goblin waited
// on a key. A resume reads the composer and presses Enter once more while the
// text still waits there over the empty row the lost Enter left, so the
// goblin resumes; one whose second Enter is lost too fails within the same
// window, having pressed it only once more. A Claude Code that takes its
// Enter seconds late shows the text in its composer as it was until then,
// over no new row, and is pressed no Enter that would reach it after the
// instruction (#1232). One that lost its Enter and shows a list of choices
// under its composer as the window runs out is pressed no Enter into that
// list, and the resume fails (#1873).
func TestAResumeSubmitsOnceMoreOnlyWhenItsFirstEnterWasLost(t *testing.T) {
	for _, test := range []struct {
		mode, wantPhase      string
		wantLost, wantAtList int
	}{
		{mode: "claude-lost-enter", wantPhase: "running", wantLost: 1},
		{mode: "claude-enters-lost", wantPhase: "failed", wantLost: 2},
		{mode: "claude-late-enter", wantPhase: "running", wantLost: 0},
		{mode: "claude-asks", wantPhase: "failed", wantAtList: 1},
	} {
		t.Run(test.mode, func(t *testing.T) {
			// Arrange
			previous := nativeAccepted
			nativeAccepted = 10 * time.Second
			t.Cleanup(func() { nativeAccepted = previous })
			f := newSwitchFixtureOf(t, harness.Claude, harness.Control{})
			f.userEnv = append(f.userEnv, fakeCodexMode+"="+test.mode)
			keepTranscripts(t, harness.Claude, "owned-session")
			paused := state.Lifecycle{ID: f.meta.ID, Generation: f.meta.SpawnGen, RequestGeneration: f.meta.SpawnGen, Operation: "pause-1", Action: "pause", Phase: "paused", Session: "owned-session", Started: time.Now().UTC()}
			if err := state.WriteLifecycle(f.stateDir, paused); err != nil {
				t.Fatal(err)
			}
			controller := lifecycle.Service{StateDir: f.stateDir, Operations: lifecycle.Operations{
				Resume: func(ctx context.Context, meta state.TaskMeta, prior *state.Lifecycle) error {
					_, err := f.service.Switch(ctx, SwitchRequest{ID: meta.ID, Generation: meta.SpawnGen, ForceDirty: true, IsResume: true, ResumeSession: prior.Session})
					return err
				},
				Notify: func(state.Lifecycle) error { return nil },
			}}

			// Act
			result, err := controller.Run(t.Context(), lifecycle.Request{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "resume-1", Action: "resume"})

			// Assert
			if result.Phase != test.wantPhase || (err == nil) != (test.wantPhase == "running") {
				t.Fatalf("resume = %+v, %v; want it %s", result, err, test.wantPhase)
			}
			events := f.events(t)
			if lost := named(events, "enter taken as a new line"); len(lost) != test.wantLost {
				t.Errorf("Enters taken as a new line = %+v, want %d", lost, test.wantLost)
			}
			if atList := named(events, "enter lost to a list of choices"); len(atList) != test.wantAtList {
				t.Errorf("Enters lost to a list of choices = %+v, want %d", atList, test.wantAtList)
			}
			if empty := named(events, "enter on an empty composer"); len(empty) != 0 {
				t.Errorf("Enters on an empty composer = %+v, want none after the instruction", empty)
			}
			submitted := named(events, "submitted")
			if test.wantPhase == "failed" {
				if len(submitted) != 0 || !strings.Contains(err.Error(), "never showed its harness working") {
					t.Errorf("submitted = %+v after %v, want nothing taken and the window's error", submitted, err)
				}
				return
			}
			if len(submitted) != 1 || !strings.Contains(delivered(t, submitted[0].Text), "Your session was restarted") {
				t.Errorf("submitted = %+v, want the resume instruction once", submitted)
			}
		})
	}
}

// On 2026-10-31 a paused Codex goblin's resume typed its instruction into
// Codex's composer and pressed its submit key, which Codex lost: the
// instruction sat unsent, with no turn, until the resume's window ran out,
// and the resume was recorded failed while the goblin waited on one Enter
// (#1873). A resume whose window runs out while its harness's composer holds
// the instruction and nothing else, with no turn, presses the submit key once
// more and gives it a window of its own, so the goblin resumes; one whose
// second key is lost too fails, having pressed it only once more. A Codex
// that takes its submit key seconds late, within the window, is pressed
// nothing more that would reach it after the instruction.
func TestAResumeSubmitsOnceMoreALaunchInstructionItsCodexLeftUnsent(t *testing.T) {
	for _, test := range []struct {
		mode, wantPhase string
		window          time.Duration
		wantLost        int
	}{
		{mode: "lost-enter", window: 5 * time.Second, wantPhase: "running", wantLost: 1},
		{mode: "enters-lost", window: 5 * time.Second, wantPhase: "failed", wantLost: 2},
		{mode: "slow", window: 30 * time.Second, wantPhase: "running", wantLost: 0},
	} {
		t.Run(test.mode, func(t *testing.T) {
			// Arrange
			previous := nativeAccepted
			nativeAccepted = test.window
			t.Cleanup(func() { nativeAccepted = previous })
			f := newSwitchFixtureOf(t, harness.Codex, harness.Control{})
			f.userEnv = append(f.userEnv, fakeCodexMode+"="+test.mode)
			keepTranscripts(t, harness.Codex, "owned-session")
			paused := state.Lifecycle{ID: f.meta.ID, Generation: f.meta.SpawnGen, RequestGeneration: f.meta.SpawnGen, Operation: "pause-1", Action: "pause", Phase: "paused", Session: "owned-session", Started: time.Now().UTC()}
			if err := state.WriteLifecycle(f.stateDir, paused); err != nil {
				t.Fatal(err)
			}
			controller := lifecycle.Service{StateDir: f.stateDir, Operations: lifecycle.Operations{
				Resume: func(ctx context.Context, meta state.TaskMeta, prior *state.Lifecycle) error {
					_, err := f.service.Switch(ctx, SwitchRequest{ID: meta.ID, Generation: meta.SpawnGen, ForceDirty: true, IsResume: true, ResumeSession: prior.Session})
					return err
				},
				Notify: func(state.Lifecycle) error { return nil },
			}}

			// Act
			result, err := controller.Run(t.Context(), lifecycle.Request{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "resume-1", Action: "resume"})

			// Assert
			if result.Phase != test.wantPhase || (err == nil) != (test.wantPhase == "running") {
				t.Fatalf("resume = %+v, %v; want it %s", result, err, test.wantPhase)
			}
			events := f.events(t)
			if lost := named(events, "lost enter"); len(lost) != test.wantLost {
				t.Errorf("submit keys lost = %+v, want %d", lost, test.wantLost)
			}
			if swallowed := named(events, "swallowed enter"); len(swallowed) != 0 {
				t.Errorf("Enters with no End before them = %+v, want none", swallowed)
			}
			submitted := named(events, "submitted")
			if test.wantPhase == "failed" {
				if len(submitted) != 0 || !strings.Contains(err.Error(), "never showed its harness working") {
					t.Errorf("submitted = %+v after %v, want nothing taken and the window's error", submitted, err)
				}
				return
			}
			if len(submitted) != 1 || !strings.Contains(delivered(t, submitted[0].Text), "Your session was restarted") {
				t.Errorf("submitted = %+v, want the resume instruction once", submitted)
			}
		})
	}
}

// A paused goblin's resume is a refusal, which leaves it paused as it was,
// for as long as its relaunch has published no replacement generation, and a
// failed resume from there on. That holds only while a relaunch publishes its
// generation before it starts a terminal and starts none without one, which
// this checks against the relaunch itself: one refused before it stops
// anything, and one whose terminal cannot start.
func TestAResumesRelaunchPublishesItsGenerationBeforeItStartsATerminal(t *testing.T) {
	for _, test := range []struct {
		name      string
		arrange   func(*testing.T, *switchFixture)
		isRefused bool
		wantPhase string
	}{
		{name: "refused before it stops anything", arrange: func(_ *testing.T, f *switchFixture) {
			f.service.Harness.Adapters[harness.Codex] = nativeAdapter{kind: harness.Codex, control: harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}}, buildErr: errors.New(`harness: Codex does not support effort "ultra"`)}
		}, isRefused: true, wantPhase: "paused"},
		{name: "a terminal that cannot start", arrange: func(t *testing.T, f *switchFixture) {
			f.service.HostCommand = []string{filepath.Join(t.TempDir(), "no-such-host.exe")}
		}, wantPhase: "failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"resume", "--last"}})
			at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
			condition, err := state.NewPauseCondition("overlord", "", at)
			if err != nil {
				t.Fatal(err)
			}
			paused := state.Lifecycle{ID: f.meta.ID, Generation: f.meta.SpawnGen, RequestGeneration: f.meta.SpawnGen, Operation: "pause-1", Action: "pause", Phase: "paused", Started: at, Updated: at, Reason: "overlord", Pause: &condition, Session: "owned-session", NoticeSent: true}
			if err := state.WriteLifecycle(f.stateDir, paused); err != nil {
				t.Fatal(err)
			}
			test.arrange(t, f)
			controller := lifecycle.Service{StateDir: f.stateDir, Operations: lifecycle.Operations{
				Resume: func(ctx context.Context, meta state.TaskMeta, prior *state.Lifecycle) error {
					_, err := f.service.Switch(ctx, SwitchRequest{ID: meta.ID, Generation: meta.SpawnGen, ForceDirty: true, IsResume: true, ResumeSession: prior.Session})
					return err
				},
				Notify: func(state.Lifecycle) error { return nil },
			}}

			// Act
			_, resumeErr := controller.Run(t.Context(), lifecycle.Request{ID: f.meta.ID, Generation: f.meta.SpawnGen, Operation: "resume-1", Action: "resume"})

			// Assert
			if resumeErr == nil || strings.Contains(resumeErr.Error(), "resume refused, and the task is left as it was: ") != test.isRefused {
				t.Fatalf("resume = %v, want an error that is a refusal: %v", resumeErr, test.isRefused)
			}
			after, err := state.ReadTaskMeta(f.stateDir, f.meta.ID)
			if err != nil || (after.SpawnGen == f.meta.SpawnGen) != test.isRefused {
				t.Errorf("task generation after the resume = %q, %v, was %q, want it kept only by a refusal", after.SpawnGen, err, f.meta.SpawnGen)
			}
			left, err := state.ReadLifecycle(f.stateDir, f.meta.ID)
			if err != nil || left.Phase != test.wantPhase || test.isRefused && !reflect.DeepEqual(left, paused) {
				t.Errorf("record after the resume = %+v, %v, want it %s, and as it was after a refusal", left, err, test.wantPhase)
			}
			if _, err := os.Stat(f.record); test.isRefused && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a harness launched under a refused resume: %v", err)
			}
		})
	}
}

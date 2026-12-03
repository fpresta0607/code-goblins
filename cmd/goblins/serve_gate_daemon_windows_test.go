package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/gatehome"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/standin"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// fleetGateHome is a home whose fleet's gate has the scratch's home as its
// own, with a daemon running there when isRunning, and a move of that home
// holding its lock when isMoving.
func fleetGateHome(t *testing.T, s gateDaemonScratch, isRunning, isMoving bool) home.Home {
	t.Helper()
	t.Setenv(gatehome.Variable, s.old)
	h := home.Home{State: t.TempDir()}
	if isRunning {
		if err := os.WriteFile(filepath.Join(s.old, "daemon.pid"), []byte(fmt.Sprintf(`{"pid":%d}`, os.Getpid())), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if isMoving {
		held, err := os.OpenFile(filepath.Join(h.State, gateHomeMoveLock), os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { held.Close() })
		if err := windows.LockFileEx(windows.Handle(held.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped)); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// A quit and Restart PC stop a gate daemon that runs with daemon stop
// --force, which stops its runs itself, and no-mistakes' own refusal comes
// back in its words. No daemon running is asked nothing, nor is the daemon
// of a gate's home that moves, which is the move's to stop and start.
func TestStopGateDaemonStopsADaemonThatRunsByForce(t *testing.T) {
	for _, test := range []struct {
		name      string
		isRunning bool
		isMoving  bool
		rules     []standin.Rule
		isStopped bool
		err       string
		calls     []string
	}{
		{name: "a daemon runs", isRunning: true, isStopped: true, calls: []string{"no-mistakes daemon stop --force"}},
		{name: "no daemon runs"},
		{name: "the stop fails", isRunning: true, rules: []standin.Rule{{Args: "daemon stop --force", Stderr: "access denied\r\n", Exit: 1}}, err: "no-mistakes daemon stop --force exited 1: access denied", calls: []string{"no-mistakes daemon stop --force"}},
		{name: "the gate's home moves", isRunning: true, isMoving: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s := newGateDaemonScratch(t)
			s.answers(t, test.rules...)
			h := fleetGateHome(t, s, test.isRunning, test.isMoving)

			// Act
			isStopped, err := stopGateDaemon(context.Background(), h, execx.OSRunner{})

			// Assert
			if isStopped != test.isStopped || (err == nil) != (test.err == "") || (err != nil && !strings.Contains(err.Error(), test.err)) {
				t.Errorf("stop = %v, %v, want %v, %q", isStopped, err, test.isStopped, test.err)
			}
			if calls := s.calls(t); !slices.Equal(calls, test.calls) {
				t.Errorf("no-mistakes calls = %q, want %q", calls, test.calls)
			}
		})
	}
}

// daemonStartRunner answers no-mistakes as a gate daemon whose daemon start
// says each of starts in turn and exits 0 once none is left, and whose
// daemon status answers only once notYet calls of it passed; the first that
// does not removes the pid file cutOff names, as the end of another start
// under way ends the daemon it brought up. It records each no-mistakes call.
type daemonStartRunner struct {
	starts   []execx.Result
	notYet   int
	cutOff   string
	requests []execx.Request
}

func (r *daemonStartRunner) Run(ctx context.Context, request execx.Request) (execx.Result, error) {
	if request.Name != "no-mistakes" {
		return execx.OSRunner{}.Run(ctx, request)
	}
	r.requests = append(r.requests, request)
	switch strings.Join(request.Args, " ") {
	case "daemon start":
		if len(r.starts) == 0 {
			return execx.Result{}, nil
		}
		start := r.starts[0]
		r.starts = r.starts[1:]
		return start, nil
	case "daemon status":
		if r.notYet > 0 {
			r.notYet--
			if r.cutOff != "" {
				if err := os.Remove(r.cutOff); err != nil {
					return execx.Result{}, err
				}
				r.cutOff = ""
			}
			return execx.Result{Stdout: []byte("  ○ daemon not running\r\n")}, nil
		}
		return execx.Result{Stdout: []byte("  ● daemon running (pid 4242)\r\n")}, nil
	}
	return execx.Result{ExitCode: 1, Stderr: []byte("unknown command")}, nil
}

// The comeback starts the gate daemon once and returns when it answers, its
// start given the budget a startup finishes within, where no-mistakes' own
// 45 seconds ended starts partway on 2026-12-02 (#3206). While another start
// under way, as no-mistakes' sign-in task makes one under that budget, holds
// no-mistakes' lock, daemon start refuses at once in one of the three ways
// no-mistakes words it: the comeback waits for that start, and starts the
// daemon itself once it ended without the daemon answering. Any other
// refusal, a daemon of its own start that ends first and a gate's home that
// moves say why at once.
func TestStartGateDaemonStartsTheDaemonOnceAndWaitsUntilItAnswers(t *testing.T) {
	lifecycle := execx.Result{ExitCode: 1, Stderr: []byte("error: daemon startup or maintenance is in progress; refusing lifecycle operation: lock held\r\n")}
	ownership := execx.Result{ExitCode: 1, Stderr: []byte("error: cannot establish absent daemon ownership; refusing start: lock held\r\n")}
	unproven := execx.Result{ExitCode: 1, Stderr: []byte("error: daemon ownership is not proven absent; refusing start\r\n")}
	refused := execx.Result{ExitCode: 1, Stderr: []byte("error: daemon pid 4242 has not confirmed shutdown; refusing start\r\n")}
	for _, test := range []struct {
		name      string
		starts    []execx.Result
		notYet    int
		isRunning bool
		isCutOff  bool
		isMoving  bool
		err       string
		calls     []string
	}{
		{name: "it answers at once", isRunning: true, calls: []string{"daemon start", "daemon status"}},
		{name: "a start under way answers later", starts: []execx.Result{lifecycle}, notYet: 2, isRunning: true, calls: []string{"daemon start", "daemon status", "daemon status", "daemon status"}},
		{name: "a start under way ends before the daemon runs", starts: []execx.Result{lifecycle, ownership, unproven}, notYet: 3, calls: []string{"daemon start", "daemon status", "daemon start", "daemon status", "daemon start", "daemon status", "daemon start", "daemon status"}},
		{name: "a start under way ends its daemon before it answers", starts: []execx.Result{lifecycle}, notYet: 1, isRunning: true, isCutOff: true, calls: []string{"daemon start", "daemon status", "daemon start", "daemon status"}},
		{name: "it ends before it answers", notYet: 9, err: "the gate daemon ended before it answered", calls: []string{"daemon start", "daemon status"}},
		{name: "another refusal ends at once", starts: []execx.Result{refused}, err: "no-mistakes daemon start exited 1: error: daemon pid 4242 has not confirmed shutdown; refusing start", calls: []string{"daemon start"}},
		{name: "the gate's home moves", isRunning: true, isMoving: true, err: "the gate's home is moving"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s := newGateDaemonScratch(t)
			h := fleetGateHome(t, s, test.isRunning, test.isMoving)
			looked := gateDaemonLook
			gateDaemonLook = time.Millisecond
			t.Cleanup(func() { gateDaemonLook = looked })
			runner := &daemonStartRunner{starts: test.starts, notYet: test.notYet}
			if test.isCutOff {
				runner.cutOff = filepath.Join(s.old, "daemon.pid")
			}

			// Act
			err := startGateDaemon(context.Background(), h, runner)

			// Assert
			if (err == nil) != (test.err == "") || (err != nil && !strings.Contains(err.Error(), test.err)) {
				t.Errorf("start = %v, want %q", err, test.err)
			}
			var calls []string
			for _, request := range runner.requests {
				calls = append(calls, strings.Join(request.Args, " "))
				for _, want := range []string{gatehome.Variable + "=" + s.old, "NM_TEST_DAEMON_START_TIMEOUT=15m0s"} {
					if !slices.Contains(request.Env, want) {
						t.Errorf("no-mistakes %s ran without %s", strings.Join(request.Args, " "), want)
					}
				}
			}
			if !slices.Equal(calls, test.calls) {
				t.Errorf("no-mistakes calls = %q, want %q", calls, test.calls)
			}
		})
	}
}

// A real board hands its supervisor the stop and the start of the daemon of
// the gate's home NM_HOME names, as the stand-in no-mistakes first on PATH
// records them: a quit's or Restart PC's stop by force of the daemon that
// runs there, and the comeback's start that waits until it answers. A move
// of the gate's home that the board's own home holds keeps both off it
// (#3206).
func TestServeHandsItsSupervisorTheGateDaemonsStopAndStart(t *testing.T) {
	for _, test := range []struct {
		name      string
		isMoving  bool
		isStopped bool
		err       string
		calls     []string
	}{
		{name: "the gate's home stays", isStopped: true, calls: []string{"no-mistakes daemon stop --force", "no-mistakes daemon start", "no-mistakes daemon status"}},
		{name: "the gate's home moves", isMoving: true, err: "the gate's home is moving"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s := newGateDaemonScratch(t)
			s.answers(t, standin.Rule{Args: "daemon status", Stdout: "  ● daemon running (pid 4242)\r\n"})
			runtime := testCommandRuntimeForHome(fleetGateHome(t, s, true, test.isMoving))
			var started []supervisor.Options
			runtime.startSupervisor = func(_ context.Context, _ home.Home, options supervisor.Options) (*supervisor.Service, error) {
				started = append(started, options)
				return nil, errors.New("stop before serving")
			}
			var stdout, stderr bytes.Buffer
			runServe([]string{"--listen", "127.0.0.1:0"}, &stdout, &stderr, runtime)
			if len(started) != 1 || started[0].StopGateDaemon == nil || started[0].Comeback == nil || started[0].Comeback.GateDaemon == nil {
				t.Fatalf("serve started %d supervisors, want one given the gate daemon's stop and start: %s", len(started), stderr.String())
			}

			// Act
			isStopped, stopErr := started[0].StopGateDaemon(context.Background())
			startErr := started[0].Comeback.GateDaemon(context.Background())

			// Assert
			if isStopped != test.isStopped || stopErr != nil {
				t.Errorf("stop = %v, %v, want %v, nil", isStopped, stopErr, test.isStopped)
			}
			if (startErr == nil) != (test.err == "") || (startErr != nil && !strings.Contains(startErr.Error(), test.err)) {
				t.Errorf("start = %v, want %q", startErr, test.err)
			}
			if calls := s.calls(t); !slices.Equal(calls, test.calls) {
				t.Errorf("no-mistakes calls = %q, want %q", calls, test.calls)
			}
		})
	}
}

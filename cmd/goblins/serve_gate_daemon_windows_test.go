package main

import (
	"context"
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
// says start, and whose daemon status answers only once notYet calls of it
// passed, and records each no-mistakes call.
type daemonStartRunner struct {
	start    execx.Result
	notYet   int
	requests []execx.Request
}

func (r *daemonStartRunner) Run(ctx context.Context, request execx.Request) (execx.Result, error) {
	if request.Name != "no-mistakes" {
		return execx.OSRunner{}.Run(ctx, request)
	}
	r.requests = append(r.requests, request)
	switch strings.Join(request.Args, " ") {
	case "daemon start":
		return r.start, nil
	case "daemon status":
		if r.notYet > 0 {
			r.notYet--
			return execx.Result{Stdout: []byte("  ○ daemon not running\r\n")}, nil
		}
		return execx.Result{Stdout: []byte("  ● daemon running (pid 4242)\r\n")}, nil
	}
	return execx.Result{ExitCode: 1, Stderr: []byte("unknown command")}, nil
}

// The comeback starts the gate daemon once and returns when it answers, its
// start given the budget a startup finishes within, where no-mistakes' own
// 45 seconds ended starts partway on 2026-12-02 (#3206). A start another
// start under way refused waits for that daemon to answer; a daemon that
// ends first, a start that fails and a gate's home that moves say why.
func TestStartGateDaemonStartsTheDaemonOnceAndWaitsUntilItAnswers(t *testing.T) {
	refused := execx.Result{ExitCode: 1, Stderr: []byte("daemon is already starting\r\n")}
	for _, test := range []struct {
		name      string
		start     execx.Result
		notYet    int
		isRunning bool
		isMoving  bool
		err       string
		calls     []string
	}{
		{name: "it answers at once", isRunning: true, calls: []string{"daemon start", "daemon status"}},
		{name: "a start under way answers later", start: refused, notYet: 2, isRunning: true, calls: []string{"daemon start", "daemon status", "daemon status", "daemon status"}},
		{name: "it ends before it answers", notYet: 9, err: "the gate daemon ended before it answered", calls: []string{"daemon start", "daemon status"}},
		{name: "it does not start", start: refused, err: "no-mistakes daemon start exited 1: daemon is already starting", calls: []string{"daemon start"}},
		{name: "the gate's home moves", isRunning: true, isMoving: true, err: "the gate's home is moving"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s := newGateDaemonScratch(t)
			h := fleetGateHome(t, s, test.isRunning, test.isMoving)
			looked := gateDaemonLook
			gateDaemonLook = time.Millisecond
			t.Cleanup(func() { gateDaemonLook = looked })
			runner := &daemonStartRunner{start: test.start, notYet: test.notYet}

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

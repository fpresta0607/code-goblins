package supervisor

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/lock"
)

// A supervisor goblins started in the background has no terminal for Ctrl-C
// to reach, so goblins stop asks it through a request naming its pid. A
// request naming another pid is left over from a supervisor that already
// ended: it is removed and stops nothing.
func TestAStopRequestStopsOnlyTheSupervisorItNames(t *testing.T) {
	_, h := testStore(t)
	s, err := Start(context.Background(), h, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if err := RequestStop(h.State, os.Getpid()+1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
		t.Fatal("a request naming another pid stopped the supervisor")
	case <-time.After(5 * time.Second): // stall-accepted: the supervisor is not meant to stop, so a stall only makes the wait longer.
	}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		_, err := os.Stat(stopRequestPath(h.State))
		if os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the leftover request was kept: %v", err)
		}
	}

	if err := RequestStop(h.State, os.Getpid()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(time.Minute):
		t.Fatal("the supervisor did not stop for a request naming its pid")
	}
	if _, err := os.Stat(stopRequestPath(h.State)); !os.IsNotExist(err) {
		t.Fatalf("the honoured request was kept for the next supervisor: %v", err)
	}
}

// A stop request ends the supervisor within a moment whatever its cycle is
// doing: the request cancels the cycle in progress, which the once-a-minute
// reconcile can hold for minutes, rather than waiting for it to finish and for
// the loop to come round. An update that asked a busy supervisor to stop used
// to wait its whole stop wait and then end it mid-cycle.
func TestAStopRequestEndsTheSupervisorWhileItsCycleIsBusy(t *testing.T) {
	// Arrange: a reconcile that runs until the supervisor's work is cancelled.
	_, h := testStore(t)
	busy := make(chan struct{})
	var once sync.Once
	s, err := Start(context.Background(), h, Options{Reconcile: func(ctx context.Context) error {
		once.Do(func() { close(busy) })
		<-ctx.Done()
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case <-busy:
	case <-time.After(time.Minute):
		t.Fatal("the supervisor never reached its reconcile")
	}

	// Act
	if err := RequestStop(h.State, os.Getpid()); err != nil {
		t.Fatal(err)
	}

	// Assert
	select {
	case <-s.Done():
	case <-time.After(time.Minute):
		t.Fatal("the supervisor still runs a minute after a stop request, with its cycle busy")
	}
}

// A stop request that names a successor, as an update's does, gets the
// watcher lock handed to it as the supervisor ends: the lock is never free
// between the two, so nothing else, a supervisor a goblins starts or the
// CEO's Stop hook, can take it in the moment the supervisor used to let go.
func TestAStopRequestNamingASuccessorHandsItTheWatcherLock(t *testing.T) {
	// Arrange
	_, h := testStore(t)
	s, err := Start(context.Background(), h, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	successor := lastingProgram(30)
	if err := successor.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = successor.Process.Kill(); _ = successor.Wait() })
	request, err := json.Marshal(map[string]int{"pid": os.Getpid(), "successor": successor.Process.Pid})
	if err != nil {
		t.Fatal(err)
	}

	// Act
	if err := os.WriteFile(stopRequestPath(h.State), request, 0o600); err != nil {
		t.Fatal(err)
	}

	// Assert
	select {
	case <-s.Done():
	case <-time.After(time.Minute):
		t.Fatal("the supervisor did not stop for a request naming its pid")
	}
	holder, err := lock.ReadNamed(h.State, watchLock)
	if err != nil || holder.PID != successor.Process.Pid || !holder.Alive() {
		t.Fatalf("the watcher lock names %+v (%v), want it handed to the successor pid %d", holder, err, successor.Process.Pid)
	}
}

// A supervisor that stops leaves its fleet running before it lets the
// watcher lock go, however it stops: goblins stop asks it, an update's
// request names the update as its successor, and Ctrl-C cancels it. A
// supervisor that took the lock first and owned the fleet would otherwise
// have it let go by the one still stopping, and ending that new board in
// Task Manager would end nothing. A supervisor a quit ends leaves nothing, so
// what the quit left ends with it and the next supervisor finds it ended.
func TestAStoppingSupervisorLeavesItsFleetBeforeItLetsTheWatcherLockGo(t *testing.T) {
	for _, c := range []struct {
		name       string
		stop       func(t *testing.T, stateDir string, cancel context.CancelFunc)
		hasQuit    bool
		wantLeaves []bool
	}{
		{name: "goblins stop", stop: func(t *testing.T, stateDir string, _ context.CancelFunc) {
			if err := RequestStop(stateDir, os.Getpid()); err != nil {
				t.Fatal(err)
			}
		}, wantLeaves: []bool{true}},
		{name: "an update's stop naming its successor", stop: func(t *testing.T, stateDir string, _ context.CancelFunc) {
			successor := lastingProgram(30)
			if err := successor.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = successor.Process.Kill(); _ = successor.Wait() })
			if err := RequestStopFor(stateDir, os.Getpid(), successor.Process.Pid); err != nil {
				t.Fatal(err)
			}
		}, wantLeaves: []bool{true}},
		{name: "Ctrl-C", stop: func(_ *testing.T, _ string, cancel context.CancelFunc) { cancel() }, wantLeaves: []bool{true}},
		{name: "a quit that ended the fleet", stop: func(_ *testing.T, _ string, cancel context.CancelFunc) { cancel() }, hasQuit: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			_, h := testStore(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var isLockHeldAtEachLeave []bool
			s, err := Start(ctx, h, Options{LeaveFleet: func() {
				isLockHeldAtEachLeave = append(isLockHeldAtEachLeave, lock.HeldByNamed(h.State, watchLock, os.Getpid()))
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if c.hasQuit {
				s.starts.Lock()
				s.quit = &Quit{State: "ended", At: time.Now().UTC()}
				s.starts.Unlock()
			}

			// Act
			c.stop(t, h.State, cancel)

			// Assert
			select {
			case <-s.Done():
			case <-time.After(time.Minute):
				t.Fatal("the supervisor did not stop")
			}
			if !slices.Equal(isLockHeldAtEachLeave, c.wantLeaves) {
				t.Fatalf("the supervisor left its fleet with the watcher lock held at each leave %v, want %v", isLockHeldAtEachLeave, c.wantLeaves)
			}
		})
	}
}

// A request left from an earlier supervisor can name the pid a new one
// reuses. The new supervisor removes it at start, so it keeps running.
func TestARequestLeftBeforeStartDoesNotStopTheSupervisor(t *testing.T) {
	_, h := testStore(t)
	if err := RequestStop(h.State, os.Getpid()); err != nil {
		t.Fatal(err)
	}

	s, err := Start(context.Background(), h, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	select {
	case <-s.Done():
		t.Fatal("a request left before start stopped the supervisor")
	case <-time.After(5 * time.Second): // stall-accepted: the supervisor is not meant to stop, so a stall only makes the wait longer.
	}
	if _, err := os.Stat(stopRequestPath(h.State)); !os.IsNotExist(err) {
		t.Fatalf("the leftover request was kept: %v", err)
	}
}

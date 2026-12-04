package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// quitLog is what a quit did, in order, as its fakes saw it, and how each
// goblin stood on disk when the end of the fleet began. While heavyHeld is
// open, the end of the heavy line's runs waits on it, and ended closes when
// the supervisor ends.
type quitLog struct {
	mu            sync.Mutex
	events        []string
	atEnd         map[string]string
	hasFleetEnded bool
	heavyHeld     chan struct{}
	ended         chan struct{}
}

func (l *quitLog) add(event string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

func (l *quitLog) recorded() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events)
}

// quitBoard is a board of the Overlord's own on his PC that owns a fleet,
// with 3 GB free until the fleet's end and 19 GB free after it. Its goblins pause writes a goblin's handoff, then its
// pause, and pauses its helpers with it, as the real one does, and a goblin
// named in failing fails to pause. The fleet's end is a fake that records
// how each goblin stood as it began, and says what it ended and left.
func quitBoard(t *testing.T, failing ...string) (*Service, home.Home, *quitLog, *spawnRecorder) {
	t.Helper()
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 3*gigabyte, spawner)
	s := handler.Service
	s.Instance = "test-instance"
	asOverlordsBoard(s)
	log := &quitLog{atEnd: map[string]string{}, ended: make(chan struct{})}
	var end sync.Once
	s.cancel = func() { end.Do(func() { close(log.ended) }) }
	s.Options.Dispatch.Memory = func() (Memory, error) {
		log.mu.Lock()
		defer log.mu.Unlock()
		available := uint64(3 * gigabyte)
		if log.hasFleetEnded {
			available = 19 * gigabyte
		}
		return Memory{Available: available, Total: 32 * gigabyte, CommitAvailable: 40 * gigabyte, CommitLimit: 48 * gigabyte}, nil
	}
	spawner.during = func(args []string) {
		if args[0] != "pause" {
			log.add(strings.Join(args[:2], " "))
			return
		}
		if pending, err := wake.Pending(h.State); err == nil && len(pending) > 0 && pending[0].Key == "quit" && strings.HasPrefix(pending[0].Detail, "The Overlord quit Code Goblins.") {
			log.add("the CEO was told before pausing " + args[1])
		}
		log.add("pause " + args[1])
		until := args[slices.Index(args, "--until")+1]
		if slices.Contains(failing, args[1]) {
			writePause(t, h, args[1], "failed", "quit", until)
			return
		}
		writePause(t, h, args[1], "paused", "quit", until)
		if meta, err := state.ReadTaskMeta(h.State, "helper-goblin"); err == nil && meta.Parent == args[1] {
			writePause(t, h, meta.ID, "paused", "quit", until)
		}
	}
	s.Options.EndHeavyRuns = func() ([]string, error) {
		log.add("end the heavy line's runs")
		if log.heavyHeld != nil {
			<-log.heavyHeld
		}
		return []string{"go test ./... in C:\\work, task first-goblin (pid 4242)"}, nil
	}
	s.Options.Fleet = &Fleet{End: func(context.Context) (FleetEnd, error) {
		log.add("end the fleet")
		log.mu.Lock()
		defer log.mu.Unlock()
		for _, id := range []string{"first-goblin", "second-goblin", "helper-goblin"} {
			record, err := state.ReadLifecycle(h.State, id)
			_, handoffErr := os.Stat(record.Handoff)
			if err == nil && record.Pause != nil {
				log.atEnd[id] = record.Phase + " for " + record.Pause.Reason + " until " + record.Pause.Until + ", handoff saved " + map[bool]string{true: "yes", false: "no"}[record.HandoffSaved && handoffErr == nil]
			}
		}
		log.hasFleetEnded = true
		return FleetEnd{
			Ended: []proc.Entry{{ExeBase: "goblins.exe", PID: 5101}, {ExeBase: "claude.exe", PID: 5102}, {ExeBase: "Goblins.exe", PID: 5103}, {ExeBase: "node.exe", PID: 5104}},
			Left:  []string{"The WSL distribution Ubuntu was left running, since a program outside Code Goblins runs in it too."},
		}, nil
	}}
	return s, h, log, spawner
}

// awaitQuitState waits for the quit to reach want on the board.
func awaitQuitState(t *testing.T, s *Service, want string) Quit {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if view := s.quitView(); view != nil && view.State == want {
			return *view
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the quit = %+v, want it %s", s.quitView(), want)
	return Quit{}
}

// The Overlord, 2026-12-01: "need an immediate easier way to quit goblins
// liek if i quitt in task paen it cakilsl all spun upr stale orld current
// process safely and accurateyl". His Quit tells the CEO first, has every
// working goblin write its handoff and pause until Code Goblins opens
// again, ends the runs in the machine's heavy line, then ends the fleet:
// here a fake, which finds each handoff and each pause already written.
// The quit says what ended and how much memory came back, on the board and
// in the home, and then the supervisor ends. A helper pauses with its
// parent, a goblin already paused is left as it is, and nothing starts or
// resumes by itself while the fleet stops.
func TestQuitSavesEveryGoblinsPlaceThenEndsTheFleetAndSaysWhatCameBack(t *testing.T) {
	// Arrange
	s, h, log, spawner := quitBoard(t)
	now := time.Now().UTC()
	first := hostedGoblin(t, h, "first-goblin", now)
	second := hostedGoblin(t, h, "second-goblin", now)
	helper := hostedGoblin(t, h, "helper-goblin", now)
	helper.Parent = first.ID
	if err := state.WriteTaskMeta(h.State, helper); err != nil {
		t.Fatal(err)
	}
	pausedGoblin(t, h, "paused-goblin", "overlord", "", now.Add(-time.Hour))
	pausedGoblin(t, h, "cleared-goblin", "dependency", "date:"+now.Add(-time.Minute).Format(time.RFC3339), now.Add(-time.Hour))
	log.heavyHeld = make(chan struct{})

	// Act
	code, body := askTheBoard(t, s, "POST", "/api/quit", "{}", nil)
	for deadline := time.Now().Add(30 * time.Second); !slices.Contains(log.recorded(), "end the heavy line's runs") && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	readFleet(t, s, now, 0, 1, 2)
	close(log.heavyHeld)
	quit := awaitQuitState(t, s, "ended")
	select {
	case <-log.ended:
	case <-time.After(30 * time.Second):
		t.Fatal("the supervisor never ended after the quit")
	}

	// Assert
	if code != http.StatusAccepted || strings.TrimSpace(body) != `{"state":"quitting"}` {
		t.Fatalf("POST /api/quit = %d %s, want it accepted", code, body)
	}
	until := s.Started.Format(time.RFC3339Nano)
	calls := spawner.recorded()
	if len(calls) != 2 {
		t.Fatalf("goblins ran %v, want a pause of each working goblin and nothing else", calls)
	}
	for _, meta := range []state.TaskMeta{first, second} {
		want := []string{"pause", meta.ID, "--generation", meta.SpawnGen, "--operation", calls[0][5], "--reason", "quit", "--until", until}
		if !slices.ContainsFunc(calls, func(call []string) bool { return slices.Equal(call, want) }) {
			t.Errorf("goblins ran %v, want %v", calls, want)
		}
	}
	events := log.recorded()
	if !strings.HasPrefix(events[0], "the CEO was told before pausing ") || !slices.Equal(events[len(events)-2:], []string{"end the heavy line's runs", "end the fleet"}) {
		t.Errorf("the quit did %v, want the CEO told, then the pauses, then the heavy line's runs ended, then the fleet", events)
	}
	for _, id := range []string{first.ID, second.ID, helper.ID} {
		if got, want := log.atEnd[id], "paused for quit until "+until+", handoff saved yes"; got != want {
			t.Errorf("as the fleet's end began %s was %q, want %q", id, got, want)
		}
	}
	if record, err := state.ReadLifecycle(h.State, "paused-goblin"); err != nil || record.Pause.Reason != "overlord" {
		t.Errorf("the goblin already paused = %+v, %v, want it left paused by the Overlord", record, err)
	}
	report := "Paused for the quit: first-goblin, helper-goblin, second-goblin. Ended in the machine's heavy line: go test ./... in C:\\work, task first-goblin (pid 4242). Ended 4 processes: 2 goblins.exe, 1 claude.exe and 1 node.exe. The WSL distribution Ubuntu was left running, since a program outside Code Goblins runs in it too. Free memory went from 3.0 GB to 19.0 GB, so 16.0 GB came back. When you open Code Goblins again, each goblin paused for the quit resumes where it stopped."
	if quit.Report != report {
		t.Errorf("the quit = %+v, want it to say\n%s", quit, report)
	}
	if kept, err := ReadQuit(h.State); err != nil || kept.State != "ended" || kept.Report != report || !kept.At.Equal(quit.At) {
		t.Errorf("the home keeps %+v, %v, want the quit as the board shows it", kept, err)
	}
	var kept map[string]json.RawMessage
	data, err := os.ReadFile(quitPath(h.State))
	if err == nil {
		err = json.Unmarshal(data, &kept)
	}
	if keys := slices.Sorted(maps.Keys(kept)); err != nil || !slices.Equal(keys, []string{"at", "report", "state"}) {
		t.Errorf("state/quit.json keeps %v, %v, want the state, its time and the report, which says how much memory came back", keys, err)
	}
	if pending, err := wake.Pending(h.State); err != nil || len(pending) != 1 || pending[0].Key != "quit" || !strings.Contains(pending[0].Detail, "waits for your turn to end, then ends every process the fleet started, your terminal among them") {
		t.Errorf("the CEO's queue = %+v, %v, want it told what the quit does", pending, err)
	}
	if snapshot, err := s.Snapshot(); err != nil || snapshot.Quit == nil || snapshot.Quit.Report != report || !snapshot.Quittable {
		t.Errorf("the board's snapshot = %+v, %v, want what the quit did", snapshot.Quit, err)
	}
}

// A goblin that does not pause does not hold the quit up, since he asked to
// quit now: the fleet ends all the same, the quit says which goblin saved no
// new handoff, and the comeback brings that goblin back on its own session
// and worktree when Code Goblins opens again.
func TestAQuitGoesOnWhenAGoblinDoesNotPause(t *testing.T) {
	// Arrange
	s, h, log, _ := quitBoard(t, "second-goblin")
	now := time.Now().UTC()
	hostedGoblin(t, h, "first-goblin", now)
	hostedGoblin(t, h, "second-goblin", now)

	// Act
	askTheBoard(t, s, "POST", "/api/quit", "{}", nil)
	quit := awaitQuitState(t, s, "ended")

	// Assert
	if !slices.Contains(log.recorded(), "end the fleet") {
		t.Fatalf("the quit did %v, want the fleet ended", log.recorded())
	}
	if !strings.Contains(quit.Report, "Paused for the quit: first-goblin. The quit went on all the same, since not every working goblin paused: second-goblin (failed): each ends without a new handoff, and the comeback brings it back when Code Goblins opens again.") {
		t.Errorf("the quit said %q, want it to name the goblin that did not pause", quit.Report)
	}
	if record, err := state.ReadLifecycle(h.State, "first-goblin"); err != nil || record.Phase != "paused" || record.Pause.Reason != "quit" {
		t.Errorf("first-goblin = %+v, %v, want it paused for the quit", record, err)
	}
}

// A quit asks the gate daemon to stop its own runs after every working goblin
// paused and before the heavy line's runs end, since a gate's Test step runs
// in that line: ended under a running daemon it read as a failed test, and
// the daemon itself was ended by its pid with the fleet (#3206). The quit
// says what came of the ask, and goes on when the daemon does not stop.
func TestAQuitStopsTheGateDaemonBeforeItEndsTheHeavyLinesRuns(t *testing.T) {
	for _, c := range []struct {
		name      string
		isStopped bool
		err       error
		said      string
	}{
		{name: "stopped", isStopped: true, said: "Paused for the quit: first-goblin. The gate daemon stopped its own runs, so each gate run parked at a decision still waits there. Ended in the machine's heavy line:"},
		{name: "none ran", said: "Paused for the quit: first-goblin. Ended in the machine's heavy line:"},
		{name: "refused", err: errors.New("no-mistakes daemon stop --force exited 1: access denied"), said: "Paused for the quit: first-goblin. The gate daemon did not stop when asked: no-mistakes daemon stop --force exited 1: access denied. Ended in the machine's heavy line:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			s, h, log, _ := quitBoard(t)
			hostedGoblin(t, h, "first-goblin", time.Now().UTC())
			s.Options.StopGateDaemon = func(context.Context) (bool, error) {
				log.add("stop the gate daemon")
				return c.isStopped, c.err
			}

			// Act
			askTheBoard(t, s, "POST", "/api/quit", "{}", nil)
			quit := awaitQuitState(t, s, "ended")

			// Assert
			events := log.recorded()
			if want := []string{"pause first-goblin", "stop the gate daemon", "end the heavy line's runs", "end the fleet"}; !slices.Equal(events[1:], want) {
				t.Errorf("the quit did %v, want the CEO told, then %v", events, want)
			}
			if !strings.Contains(quit.Report, c.said) {
				t.Errorf("the quit said %q, want %q", quit.Report, c.said)
			}
		})
	}
}

// A quit waits for the comeback's start of the gate daemon to end before it
// pauses anyone and stops the daemon, so it never stops a daemon still
// starting (#3206).
func TestAQuitWaitsForTheGateDaemonsStartBeforeItStopsTheDaemon(t *testing.T) {
	// Arrange
	s, h, log, _ := quitBoard(t)
	hostedGoblin(t, h, "first-goblin", time.Now().UTC())
	s.Options.StopGateDaemon = func(context.Context) (bool, error) {
		log.add("stop the gate daemon")
		return true, nil
	}
	s.starts.Lock()
	s.isGateComingBack = true
	s.starts.Unlock()

	// Act
	askTheBoard(t, s, "POST", "/api/quit", "{}", nil)
	time.Sleep(time.Second)
	s.starts.Lock()
	log.add("the gate daemon's start ended")
	s.isGateComingBack = false
	s.starts.Unlock()
	awaitQuitState(t, s, "ended")

	// Assert
	if want := []string{"the gate daemon's start ended", "the CEO was told before pausing first-goblin", "pause first-goblin", "stop the gate daemon", "end the heavy line's runs", "end the fleet"}; !slices.Equal(log.recorded(), want) {
		t.Errorf("the quit did %v, want %v", log.recorded(), want)
	}
}

// A press of Quit quits nothing when it is not from a board of the
// Overlord's own, as one through his private board or from a browser an
// agent started, which the CEO is told of, and when the board owns no
// fleet, a quit runs already or the PC restarts.
func TestAPressOfQuitIsRefusedUnlessHisOwnBoardCanQuitNow(t *testing.T) {
	ask := func(t *testing.T, s *Service) (int, string) { return askTheBoard(t, s, "POST", "/api/quit", "{}", nil) }
	for _, c := range []struct {
		name     string
		press    func(t *testing.T, s *Service) (int, string)
		wantCode int
		refusal  string
	}{
		{name: "his private board", press: func(t *testing.T, s *Service) (int, string) {
			return postOnHisPhone(t, throughTheGate(t, s), "/api/quit", "{}", nil)
		}, wantCode: http.StatusForbidden},
		{name: "a browser Claude Code started", press: func(t *testing.T, s *Service) (int, string) {
			s.Options.InspectCaller = func(pid int) ([]proc.Entry, []string, error) {
				started := time.Now().Add(-time.Hour)
				return []proc.Entry{
					{PID: pid, ParentPID: 4242, ExeBase: "msedge.exe", Start: started},
					{PID: 4242, ParentPID: 900, ExeBase: "claude.exe", Start: started.Add(-time.Minute)},
					{PID: 900, ExeBase: "explorer.exe", Start: started.Add(-time.Hour)},
				}, nil, nil
			}
			return ask(t, s)
		}, wantCode: http.StatusForbidden},
		{name: "a board that owns no fleet", press: func(t *testing.T, s *Service) (int, string) {
			s.Options.Fleet = nil
			return ask(t, s)
		}, wantCode: http.StatusConflict, refusal: "This board owns no fleet to quit"},
		{name: "a quit under way", press: func(t *testing.T, s *Service) (int, string) {
			s.quit = &Quit{State: "quitting", At: time.Now().UTC()}
			return ask(t, s)
		}, wantCode: http.StatusConflict, refusal: "Code Goblins is quitting already"},
		{name: "a restart of the PC under way", press: func(t *testing.T, s *Service) (int, string) {
			s.pcRestart = &PCRestart{State: "stopping", At: time.Now().UTC()}
			return ask(t, s)
		}, wantCode: http.StatusConflict, refusal: "The PC is restarting, which ends every program already"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			s, h, log, spawner := quitBoard(t)
			hostedGoblin(t, h, "first-goblin", time.Now().UTC())

			// Act
			code, body := c.press(t, s)

			// Assert
			if code != c.wantCode || !strings.Contains(body, c.refusal) {
				t.Errorf("a press from %s = %d %s, want %d %q", c.name, code, body, c.wantCode, c.refusal)
			}
			if calls := spawner.recorded(); len(calls) != 0 || len(log.recorded()) != 0 {
				t.Errorf("a refused press ran %v and did %v, want nothing", calls, log.recorded())
			}
			pending, err := wake.Pending(h.State)
			if isTold := err == nil && len(pending) == 1 && pending[0].Kind == "review" && pending[0].Key == "quit"; isTold != (c.wantCode == http.StatusForbidden) {
				t.Errorf("the CEO's queue = %+v, %v, want the refusal only for a board not his own", pending, err)
			}
		})
	}
}

// goblins quit asks over the supervisor's pipe, which only his account
// reaches, and which reads the process at its other end: it quits from a
// terminal of the Overlord's own, or from an SSH session signed in as him, as
// the board's Leave reaches a machine of his (#3314), and a terminal a goblin
// runs in, over SSH too, or one that reaches neither, is refused in the
// quit's own words.
func TestGoblinsQuitQuitsOnlyFromATerminalOfTheOverlordsOwn(t *testing.T) {
	for _, c := range []struct {
		name        string
		parent      string
		environment []string
		refusal     string
	}{
		{name: "his own shell", parent: "explorer.exe", environment: []string{"USERNAME=overlord"}},
		{name: "his SSH session", parent: "sshd-session.exe", environment: []string{"USERNAME=overlord", "SSH_CONNECTION=100.64.0.1 50000 100.64.0.2 22"}},
		{name: "his SSH session on an OpenSSH before sshd-session", parent: "sshd.exe", environment: []string{"USERNAME=overlord"}},
		{name: "a goblin's terminal", parent: "explorer.exe", environment: []string{"GOBLINS_ROLE=goblin"}, refusal: "Quitting Code Goblins is the Supreme Overlord's alone, and this command runs in a goblin's terminal: he presses Quit on a board of his own, or runs goblins quit in a terminal of his own"},
		{name: "a goblin's terminal over SSH", parent: "sshd-session.exe", environment: []string{"GOBLINS_ROLE=goblin"}, refusal: "this command runs in a goblin's terminal"},
		{name: "a shell a service started", parent: "services.exe", environment: []string{"USERNAME=overlord"}, refusal: "nothing says this terminal is the Overlord's own"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			s, h, log, _ := quitBoard(t)
			s.Options.InspectCaller = func(pid int) ([]proc.Entry, []string, error) {
				started := time.Now().Add(-time.Hour)
				return []proc.Entry{
					{PID: pid, ParentPID: 4242, ExeBase: "goblins.exe", Start: started},
					{PID: 4242, ParentPID: 900, ExeBase: "powershell.exe", Start: started.Add(-time.Minute)},
					{PID: 900, ExeBase: c.parent, Start: started.Add(-time.Hour)},
				}, c.environment, nil
			}
			runPipe(t, s)

			// Act
			err := RequestQuit(h)

			// Assert
			if c.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), c.refusal) || s.quitView() != nil || len(log.recorded()) != 0 {
					t.Errorf("goblins quit from %s = %v, began %+v doing %v, want it refused as %q", c.name, err, s.quitView(), log.recorded(), c.refusal)
				}
				return
			}
			if err != nil {
				t.Fatalf("goblins quit from %s = %v, want it to quit", c.name, err)
			}
			awaitQuitState(t, s, "ended")
			if !slices.Contains(log.recorded(), "end the fleet") {
				t.Errorf("the quit did %v, want the fleet ended", log.recorded())
			}
		})
	}
}

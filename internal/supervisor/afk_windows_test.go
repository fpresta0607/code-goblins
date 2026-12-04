package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// asOverlordsTerminal makes every pipe client read as a terminal of the
// Overlord's own: his shell, with no agent above it and nothing of the fleet
// in its environment. A test names it because its own process runs under go
// test, and often under a goblin's harness, which the supervisor refuses.
func asOverlordsTerminal(s *Service) {
	s.Options.InspectCaller = func(pid int) ([]proc.Entry, []string, error) {
		started := time.Now().Add(-time.Hour)
		return []proc.Entry{
			{PID: pid, ParentPID: 4242, ExeBase: "goblins.exe", Start: started},
			{PID: 4242, ParentPID: 900, ExeBase: "powershell.exe", Start: started.Add(-time.Minute)},
			{PID: 900, ExeBase: "WindowsTerminal.exe", Start: started.Add(-time.Hour)},
		}, []string{"USERNAME=overlord"}, nil
	}
}

// asGoblinsTerminal makes every pipe client read as a command a goblin runs.
func asGoblinsTerminal(s *Service) {
	asOverlordsTerminal(s)
	clean := s.Options.InspectCaller
	s.Options.InspectCaller = func(pid int) ([]proc.Entry, []string, error) {
		ancestry, env, err := clean(pid)
		return ancestry, append(env, "GOBLINS_ROLE=goblin"), err
	}
}

func askToAnnounce(t *testing.T, s *Service, body string) []string {
	t.Helper()
	request := httptest.NewRequest("POST", "http://board.local/api/announce", strings.NewReader(body))
	request.Header.Set("Origin", "http://board.local")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CEO-Token", s.Instance)
	response := httptest.NewRecorder()
	NewHTTP(s, "board.local", nil).ServeHTTP(response, request)
	var result struct {
		Claimed []string `json:"claimed"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); response.Code != 200 || err != nil {
		t.Fatalf("POST /api/announce = %d %s (%v)", response.Code, response.Body.String(), err)
	}
	return result.Claimed
}

func afkEntries(t *testing.T, stateDir string) []afk.Entry {
	t.Helper()
	entries, unreadable, err := afk.Entries(stateDir, "")
	if err != nil || unreadable != 0 {
		t.Fatalf("the AFK log: %d unreadable lines, %v", unreadable, err)
	}
	return entries
}

// AFK mode is the Overlord's switch. The supervisor reads the process at the
// other end of its pipe, and anything that marks it as an agent's refuses the
// switch: a goblin's or the CEO's terminal, a gate agent, an agent harness
// above it. A process it cannot read is refused too, never taken for his.
func TestOnlyATerminalOfTheOverlordsOwnSwitchesAFKMode(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	primary, _, _, _ := primaryFixture(t, store)
	ceo := proc.Entry{PID: primary.Process.PID, ExeBase: "supervisor.test.exe", Start: primary.Process.Start}
	shell := func(above ...proc.Entry) []proc.Entry {
		return append([]proc.Entry{
			{PID: 7001, ParentPID: 4242, ExeBase: "goblins.exe", Start: ceo.Start.Add(4 * time.Millisecond)},
			{PID: 4242, ParentPID: 900, ExeBase: "powershell.exe", Start: ceo.Start.Add(2 * time.Millisecond)},
		}, above...)
	}
	above := func(exe string) proc.Entry {
		return proc.Entry{PID: 900, ExeBase: exe, Start: ceo.Start.Add(-time.Hour)}
	}
	late := shell(above("WindowsTerminal.exe"))
	late[0].Start = time.Now().Add(time.Hour)
	for _, c := range []struct {
		name     string
		ancestry []proc.Entry
		env      []string
		unread   error
		from     string
		refusal  string
		// hisToMeet marks a refusal the Overlord himself meets in a terminal
		// of his own, which is one short sentence that says what to do.
		hisToMeet bool
	}{
		{name: "his own shell", ancestry: shell(above("WindowsTerminal.exe")), env: []string{"USERNAME=overlord"}, from: "his own terminal (powershell.exe pid 4242)"},
		{name: "a goblin's terminal", ancestry: shell(above("WindowsTerminal.exe")), env: []string{"GOBLINS_ROLE=goblin"}, refusal: "a goblin's terminal"},
		{name: "a gate agent", ancestry: shell(above("WindowsTerminal.exe")), env: []string{"NO_MISTAKES_GATE=1"}, refusal: "a gate agent"},
		{name: "the registered CEO", ancestry: shell(ceo), refusal: "under the registered CEO"},
		{name: "a native terminal of the fleet", ancestry: shell(above("WindowsTerminal.exe")), env: []string{"goblins_host_id=ceo"}, refusal: "native terminal ceo"},
		{name: "a Herdr pane", ancestry: shell(above("WindowsTerminal.exe")), env: []string{"HERDR_PANE_ID=w1:p2"}, refusal: "a Herdr pane"},
		{name: "under Claude Code", ancestry: shell(above("claude.exe")), refusal: "an agent harness (claude.exe pid 900)"},
		{name: "under a harness that runs on node", ancestry: shell(above("node.exe")), refusal: "an agent harness (node.exe pid 900)"},
		{name: "under Codex", ancestry: shell(above("Codex.exe")), refusal: "an agent harness (Codex.exe pid 900)"},
		// Git Bash's timeout replaces its own process, so a command an agent
		// runs under it has a parent that already exited and no harness left
		// among its ancestors; what its harness put in its environment remains.
		{name: "under Claude Code with its parents cut off", ancestry: shell()[:1], env: []string{"CLAUDECODE=1"}, refusal: "an agent harness (its environment carries CLAUDECODE)"},
		{name: "an agent's environment with its parents cut off", ancestry: shell()[:1], env: []string{"AI_AGENT=claude-code"}, refusal: "an agent harness (its environment carries AI_AGENT)"},
		// Git Bash's env cuts the parents the same way and can remove those
		// variables too, so nothing is left that marks the agent. Parents that
		// stop short of the desktop prove nothing, and Git Bash cuts the
		// Overlord's own the same way, so the refusal says what to do.
		{name: "its parents cut off and nothing of a harness in its environment", ancestry: []proc.Entry{
			{PID: 7001, ParentPID: 4242, ExeBase: "goblins.exe", Start: ceo.Start.Add(4 * time.Millisecond)},
			{PID: 4242, ParentPID: 900, ExeBase: "env.exe", Start: ceo.Start.Add(2 * time.Millisecond)},
		}, env: []string{"USERNAME=overlord"}, refusal: "nothing says this terminal is the Overlord's own: run it in PowerShell or cmd, or switch it in the Code Goblins window", hisToMeet: true},
		{name: "shells above it whose parents are cut off", ancestry: shell(above("bash.exe")), env: []string{"USERNAME=overlord"}, refusal: "nothing says this terminal is the Overlord's own", hisToMeet: true},
		{name: "his own shell opened from the desktop", ancestry: shell(above("Explorer.EXE")), env: []string{"USERNAME=overlord"}, from: "his own terminal (powershell.exe pid 4242)"},
		// An SSH session counts as his for a quit alone (#3314).
		{name: "his SSH session", ancestry: shell(above("sshd-session.exe")), env: []string{"USERNAME=overlord"}, refusal: "nothing says this terminal is the Overlord's own", hisToMeet: true},
		// A terminal run as administrator is one the supervisor cannot read, and
		// it is the Overlord himself who meets this refusal, so it says what to do.
		{name: "a process that cannot be read", unread: errors.New("access is denied"), refusal: "this terminal could not be read, as one run as administrator cannot: run it in PowerShell or cmd without administrator rights", hisToMeet: true},
		{name: "a process that is gone", refusal: "this terminal could not be read", hisToMeet: true},
		{name: "a process that started after the request", ancestry: late, refusal: "this terminal could not be read", hisToMeet: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &Service{Store: store, Options: Options{InspectCaller: func(int) ([]proc.Entry, []string, error) { return c.ancestry, c.env, c.unread }}}

			// Act
			from, err := s.overlordsTerminal(7001, time.Now(), askingCommand)

			// Assert
			if c.refusal == "" {
				if err != nil || from != c.from {
					t.Fatalf("overlordsTerminal = %q, %v, want %q accepted", from, err, c.from)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("overlordsTerminal = %q, %v, want it refused as %q", from, err, c.refusal)
			}
			if c.hisToMeet {
				assertOneShortSentence(t, err.Error())
				return
			}
			if !strings.Contains(err.Error(), "he turns it on or off from a terminal or a board of his own, and the registered CEO only at his ask, with his words") {
				t.Errorf("overlordsTerminal = %v, want an agent's refusal to say whose switch it is", err)
			}
		})
	}
}

// assertOneShortSentence fails unless said is a refusal as the Overlord reads
// one: a single short sentence that says what to do, with nothing of how the
// supervisor proves a program his ("no talk of parents, openers or
// processes", 2026-10-09), and neither a semicolon nor an em dash.
func assertOneShortSentence(t *testing.T, said string) {
	t.Helper()
	sentence := strings.TrimSuffix(said, ".")
	if said == "" || len(said) > 220 || strings.Contains(sentence, ". ") {
		t.Errorf("he is told %q, want one short sentence", said)
	}
	for _, word := range []string{"parent", "opener", "process", "ancestr", "pid ", ";", "—"} {
		if strings.Contains(strings.ToLower(said), word) {
			t.Errorf("he is told %q, which says %q, want only what to do", said, word)
		}
	}
}

// His switch over the pipe turns AFK mode on with who, when and the allowance
// read then, and the CEO is told through its wake queue.
func TestTheOverlordsSwitchTurnsAFKModeOnAndTheCEOIsToldInItsQueue(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	holdReading(t, s, 40)
	asOverlordsTerminal(s)
	runPipe(t, s)

	// Act
	err := SwitchAFK(h, true)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	switched, err := afk.Read(h.State)
	if err != nil || !switched.On || switched.From != "his own terminal (powershell.exe pid 4242)" || len(switched.Allowance) != 1 || time.Since(switched.Since) > time.Minute {
		t.Errorf("the switch = %+v, %v, want on just now from his own terminal with the allowance read", switched, err)
	}
	pending, err := wake.Pending(h.State)
	if err != nil || len(pending) != 1 || pending[0].Kind != "review" || pending[0].Key != "afk" || !strings.Contains(pending[0].Detail, "turned AFK mode on") {
		t.Errorf("the CEO's queue = %+v, %v, want one notice that the Overlord turned AFK mode on", pending, err)
	}
	// AFK mode is complete autopilot: the notice holds nothing for him.
	if len(pending) == 1 && (strings.Contains(pending[0].Detail, "held for him") || !strings.Contains(pending[0].Detail, "Answer every decision yourself with your recommendation") || !strings.Contains(pending[0].Detail, "backlog row") || !strings.Contains(pending[0].Detail, "goblins afk log --kind his")) {
		t.Errorf("the notice = %q, want every decision answered by the CEO and a step only he can take as a line with a backlog row, never held for him", pending[0].Detail)
	}
	if entries := afkEntries(t, h.State); len(entries) != 1 || entries[0].Kind != afk.KindOn {
		t.Errorf("the AFK log = %+v, want the line that turned it on", entries)
	}
}

// A goblin's attempt and the CEO's are refused by the process each runs in,
// read from the real process at the other end of the pipe, and change nothing.
func TestAGoblinsOrTheCEOsAttemptToTurnAFKModeOnIsRefusedAndChangesNothing(t *testing.T) {
	for _, c := range []struct {
		name    string
		arrange func(t *testing.T, store *Store)
		refusal string
	}{
		{name: "a goblin", refusal: "a goblin's terminal", arrange: func(t *testing.T, _ *Store) {
			t.Setenv("GOBLINS_ROLE", "goblin")
		}},
		{name: "the registered CEO", refusal: "under the registered CEO", arrange: func(t *testing.T, store *Store) {
			// This test process is the registered CEO, and nothing else marks it.
			primaryFixture(t, store)
			for _, name := range []string{"GOBLINS_ROLE", "NO_MISTAKES_GATE"} {
				t.Setenv(name, "")
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			c.arrange(t, store)
			runPipe(t, &Service{Store: store})

			// Act
			err := SwitchAFK(h, true)

			// Assert
			if err == nil || !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("SwitchAFK = %v, want it refused as %q", err, c.refusal)
			}
			if switched, err := afk.Read(h.State); err != nil || switched.On {
				t.Errorf("the switch = %+v, %v, want it still off", switched, err)
			}
			if entries := afkEntries(t, h.State); len(entries) != 0 {
				t.Errorf("the AFK log = %+v, want nothing", entries)
			}
			if pending, _ := wake.Pending(h.State); len(pending) != 0 {
				t.Errorf("the CEO's queue = %+v, want nothing", pending)
			}
		})
	}
}

// Off is his switch as much as on: an agent that turned it off would bring
// the prompts back while he is away and end the stretch its report covers.
func TestOnlyTheOverlordTurnsAFKModeOff(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	asOverlordsTerminal(s)
	runPipe(t, s)
	if err := SwitchAFK(h, true); err != nil {
		t.Fatal(err)
	}
	asGoblinsTerminal(s)

	// Act
	err := SwitchAFK(h, false)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "a goblin's terminal") {
		t.Fatalf("a goblin turning AFK mode off = %v, want it refused", err)
	}
	if switched, err := afk.Read(h.State); err != nil || !switched.On {
		t.Errorf("the switch = %+v, %v, want it still on", switched, err)
	}
}

// The CEO logs what it decided under the authority over the pipe, where the
// supervisor proves the sender is the registered CEO. Nobody else's line is
// written, and nothing is logged as decided while AFK mode is off.
func TestOnlyTheRegisteredCEOsDecisionIsLoggedAndOnlyWhileAFKModeIsOn(t *testing.T) {
	deploy := afk.Entry{Kind: afk.KindDeploy, What: "acme production", Link: "https://acme.example/health", Evidence: "/health reads 200 with commit abc1234"}

	t.Run("the registered CEO while it is on", func(t *testing.T) {
		// Arrange
		store, h := testStore(t)
		_, _, _, ceo := primaryFixture(t, store)
		servePipe(t, store, ceo)
		if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
			t.Fatal(err)
		}

		// Act
		err := LogAFKDecision(h, deploy)

		// Assert
		entries := afkEntries(t, h.State)
		if err != nil || len(entries) != 2 || entries[1].Kind != afk.KindDeploy || entries[1].What != deploy.What || entries[1].Evidence != deploy.Evidence || entries[1].Link != deploy.Link {
			t.Fatalf("LogAFKDecision = %v, log %+v, want the deploy logged after the switch", err, entries)
		}
	})

	t.Run("the registered CEO while it is off", func(t *testing.T) {
		// Arrange
		store, h := testStore(t)
		_, _, _, ceo := primaryFixture(t, store)
		servePipe(t, store, ceo)

		// Act
		err := LogAFKDecision(h, deploy)

		// Assert
		if err == nil || !strings.Contains(err.Error(), "AFK mode is not on") {
			t.Fatalf("LogAFKDecision while off = %v, want it refused", err)
		}
		if entries := afkEntries(t, h.State); len(entries) != 0 {
			t.Errorf("the AFK log = %+v, want nothing", entries)
		}
	})

	t.Run("a process that is not the registered CEO", func(t *testing.T) {
		// Arrange
		store, h := testStore(t)
		_, _, _, ceo := primaryFixture(t, store)
		servePipe(t, store, ceo)
		if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		// The registration names a process this test does not run under.
		registerElsewhere(t, h.State)

		// Act
		err := LogAFKDecision(h, deploy)

		// Assert
		if err == nil || !strings.Contains(err.Error(), "does not run under the registered CEO") {
			t.Fatalf("LogAFKDecision from outside the CEO = %v, want it refused", err)
		}
		if entries := afkEntries(t, h.State); len(entries) != 1 {
			t.Errorf("the AFK log = %+v, want only the switch", entries)
		}
	})
}

// registerElsewhere rewrites primary.json to name a live process this test
// does not run under, one of its own making that it ends.
func registerElsewhere(t *testing.T, stateDir string) {
	t.Helper()
	standIn := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-Command", "Start-Sleep -Seconds 120")
	standIn.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	if err := standIn.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = standIn.Process.Kill()
		_ = standIn.Wait()
	})
	elsewhere := standIn.Process.Pid
	entries, err := proc.Ancestry(elsewhere, 1)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the stand-in process's start time: %v %v", entries, err)
	}
	data, err := os.ReadFile(filepath.Join(stateDir, "primary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var primary primaryRegistration
	if err := json.Unmarshal(data, &primary); err != nil {
		t.Fatal(err)
	}
	primary.Process.PID, primary.Process.OwnerPID, primary.Process.Start = elsewhere, elsewhere, entries[0].Start
	if data, err = json.Marshal(primary); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "primary.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// While AFK mode is on the board is handed nothing to announce, so it shows
// no alert, sends no Windows notification and never opens the Command Center
// by itself. What it asked about then is not announced once he is back
// either, and what arrives after he is back alerts as usual.
func TestWhileAFKModeIsOnTheBoardIsHandedNothingToAnnounce(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store, Instance: "test-instance"}
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Act
	away := askToAnnounce(t, s, `{"keys":["alert:question:q1","open:question:q1"]}`)
	if _, err := afk.TurnOff(h.State, "the board", time.Now()); err != nil {
		t.Fatal(err)
	}
	back := askToAnnounce(t, s, `{"keys":["alert:question:q1","open:question:q1","alert:question:q2"]}`)

	// Assert
	if len(away) != 0 {
		t.Errorf("claimed while AFK mode was on = %q, want nothing", away)
	}
	if !slices.Equal(back, []string{"alert:question:q2"}) {
		t.Errorf("claimed once he was back = %q, want only the item that arrived since", back)
	}
}

// The board reads a refusal of its question as leave to announce. While AFK
// mode is on, a record that cannot be saved, as on a full disk, still hands
// the board nothing: a state directory that stopped taking writes prompts
// nobody.
func TestWhileAFKModeIsOnABoardWhoseQuestionCannotBeRecordedIsHandedNothing(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store, Instance: "test-instance"}
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	// A directory where the store's file goes makes every save fail.
	if err := os.Remove(store.path()); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.path(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.save(); !errors.Is(err, ErrStorage) {
		t.Fatalf("a save over a directory returned %v, want a storage failure, so this proves nothing", err)
	}

	// Act
	claimed := askToAnnounce(t, s, `{"keys":["alert:question:q1","open:question:q1"]}`)

	// Assert
	if len(claimed) != 0 {
		t.Errorf("claimed while AFK mode is on and nothing can be recorded = %q, want nothing", claimed)
	}
}

// A switch that cannot be read is not taken for on: the board announces as
// usual, so nothing that needs him is hidden by a guess, and the recovery
// cycle says the switch is unreadable.
func TestAnUnreadableSwitchHidesNothingAndIsReported(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store, Instance: "test-instance", subscribers: map[chan struct{}]struct{}{}, work: make(chan struct{}, 1)}
	if err := os.WriteFile(filepath.Join(h.State, "afk.json"), []byte(`{"on": tr`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	claimed := askToAnnounce(t, s, `{"keys":["alert:question:q1"]}`)
	s.cycle(context.Background(), true)

	// Assert
	if !slices.Equal(claimed, []string{"alert:question:q1"}) {
		t.Errorf("claimed = %q, want the item announced as usual", claimed)
	}
	s.mu.Lock()
	reported := s.lastError
	s.mu.Unlock()
	if !strings.Contains(reported, "AFK mode's switch") {
		t.Errorf("the board's error = %q, want the unreadable switch named", reported)
	}
}

// His off always works. A switch that cannot be read is put back to off from
// a terminal of his own, the CEO is told there is no report of that stretch,
// and nothing else changes it: not an agent's off, and not his own on, which
// would guess at what the switch held.
func TestOnlyTheOverlordsOffResetsASwitchThatCannotBeRead(t *testing.T) {
	unreadable := func(t *testing.T, stateDir string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(stateDir, "afk.json"), []byte(`{"on": tr`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("his off resets it", func(t *testing.T) {
		// Arrange
		store, h := testStore(t)
		s := &Service{Store: store}
		asOverlordsTerminal(s)
		runPipe(t, s)
		unreadable(t, h.State)

		// Act
		err := SwitchAFK(h, false)

		// Assert
		if err != nil {
			t.Fatal(err)
		}
		if switched, err := afk.Read(h.State); err != nil || switched.On {
			t.Errorf("the switch = %+v, %v, want it readable again and off", switched, err)
		}
		entries := afkEntries(t, h.State)
		if len(entries) != 1 || entries[0].Kind != afk.KindOff || entries[0].What != "his own terminal (powershell.exe pid 4242)" || !strings.Contains(entries[0].Evidence, "could not be read") {
			t.Errorf("the AFK log = %+v, want the one line of the reset, from his terminal, saying why", entries)
		}
		pending, err := wake.Pending(h.State)
		if err != nil || len(pending) != 1 || pending[0].Key != "afk" || !strings.Contains(pending[0].Detail, "could not be read") || !strings.Contains(pending[0].Detail, "no report") {
			t.Errorf("the CEO's queue = %+v, %v, want it told the switch was reset to off and that there is no report", pending, err)
		}
		if _, found, err := afk.ReadReport(h.State); err != nil || found {
			t.Errorf("ReadReport = %v, %v, want no report of a stretch nobody could read", found, err)
		}
	})

	for name, c := range map[string]struct {
		on      bool
		caller  func(*Service)
		refusal string
	}{
		"a goblin's off is refused": {false, asGoblinsTerminal, "a goblin's terminal"},
		"his on is refused":         {true, asOverlordsTerminal, "only the Overlord resets it, with goblins afk off"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			s := &Service{Store: store}
			c.caller(s)
			runPipe(t, s)
			unreadable(t, h.State)

			// Act
			err := SwitchAFK(h, c.on)

			// Assert
			if err == nil || !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("SwitchAFK = %v, want it refused as %q", err, c.refusal)
			}
			if _, err := afk.Read(h.State); err == nil {
				t.Error("the switch reads again after a refused request, want it left as it was")
			}
			if entries := afkEntries(t, h.State); len(entries) != 0 {
				t.Errorf("the AFK log = %+v, want nothing", entries)
			}
		})
	}
}

func waitingItems(t *testing.T, store *Store) {
	t.Helper()
	now := time.Now().UTC()
	if err := store.acceptQuestion(Question{ID: "drop-legacy-invoices", Identity: strings.Repeat("c", 64), Text: "Migration 0042 drops legacy_invoices. Apply it?", Options: []string{"Apply it", "Keep it held"}, Recommended: "Keep it held", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.acceptReview(Review{ID: "waiting-task-1-7", Identity: strings.Repeat("d", 64), Task: "task-1", Title: "Waiting on you: sign in to Vercel", State: "open", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	readyRun(t, store, strings.Repeat("c", 64), "delete-merged-branches", "powershell", false, now)
}

// An item that waits on the Overlord while AFK mode is on is recorded as held
// for him, once, with what it asks and whose it is, and the board is handed
// nothing to announce for it.
func TestAnItemThatWaitsOnTheOverlordWhileAFKModeIsOnIsHeldOnceAndNotAnnounced(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store, Instance: "test-instance", subscribers: map[chan struct{}]struct{}{}, work: make(chan struct{}, 1)}
	waitingItems(t, store)
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Act
	s.cycle(context.Background(), false)
	s.cycle(context.Background(), false)
	claimed := askToAnnounce(t, s, `{"keys":["alert:question:drop-legacy-invoices","open:question:drop-legacy-invoices","alert:review:waiting-task-1-7","alert:run:delete-merged-branches"]}`)

	// Assert
	if len(claimed) != 0 {
		t.Errorf("claimed while AFK mode is on = %q, want nothing: each item is held for him instead", claimed)
	}
	var held []afk.Entry
	for _, entry := range afkEntries(t, h.State) {
		if entry.Kind == afk.KindHeld {
			held = append(held, entry)
		}
	}
	slices.SortFunc(held, func(a, b afk.Entry) int { return strings.Compare(a.Item, b.Item) })
	if len(held) != 3 {
		t.Fatalf("held = %+v, want the question, the wait and the run item, each once", held)
	}
	if held[0].Item != "question:drop-legacy-invoices" || held[0].What != "Migration 0042 drops legacy_invoices. Apply it?" || held[0].Task != "" || held[0].Recommendation != "Keep it held" {
		t.Errorf("held question = %+v, want the CEO's question with its text and its recommendation", held[0])
	}
	if held[1].Item != "review:waiting-task-1-7" || held[1].What != "Waiting on you: sign in to Vercel" || held[1].Task != "task-1" || held[1].Recommendation != "" {
		t.Errorf("held wait = %+v, want the goblin's wait with its reason and no recommendation", held[1])
	}
	if held[2].Item != "run:delete-merged-branches" || held[2].What != "Run delete-merged-branches" || held[2].Recommendation != "" {
		t.Errorf("held run item = %+v, want the command left for him with its title and no recommendation", held[2])
	}
}

// A goblin's question is the CEO's to answer, never his, as the board's
// Command Center has it: while AFK mode is on it is not held for him, and the
// digest's list of what waits on him leaves it out. The CEO's own question,
// a goblin's wait and a command left for him still wait on him.
func TestAGoblinsQuestionToTheCEOIsNotHeldForTheOverlord(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	waitingItems(t, store)
	store.mu.Lock()
	store.db.Questions = append(store.db.Questions, Question{ID: "notify-task-1-7", Identity: strings.Repeat("e", 64), Text: "Which store should the export use?", Options: []string{"SQLite", "Postgres"}, Status: "pending", Task: "task-1", Generation: "task-1-g1", Seq: 7, CreatedAt: time.Now().UTC()})
	err := store.save()
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Act
	err = s.holdForOverlord(time.Now())
	open, openErr := OpenItems(h.State)

	// Assert
	if err := errors.Join(err, openErr); err != nil {
		t.Fatal(err)
	}
	var held []string
	for _, entry := range afkEntries(t, h.State) {
		if entry.Kind == afk.KindHeld {
			held = append(held, entry.Item)
		}
	}
	slices.Sort(held)
	if want := []string{"question:drop-legacy-invoices", "review:waiting-task-1-7", "run:delete-merged-branches"}; !slices.Equal(held, want) {
		t.Errorf("held = %q, want %q: the goblin's question is the CEO's to answer", held, want)
	}
	if slices.ContainsFunc(open, func(item OpenItem) bool { return item.ID == "notify-task-1-7" }) || len(open) != 3 {
		t.Errorf("open items = %+v, want what waits on him without the goblin's question", open)
	}
}

// What no longer waits on him is not held: an answered question, a closed
// item, a command that already ran.
func TestWhatNoLongerWaitsOnTheOverlordIsNotHeld(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	waitingItems(t, store)
	if err := store.withdrawReview("waiting-task-1-7", "task-1 reported again"); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.db.Questions[0].Status, store.db.Questions[0].AnsweredBy = "succeeded", "overlord"
	store.db.Runs[0].State = "succeeded"
	err := store.save()
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Act
	err = s.holdForOverlord(time.Now())

	// Assert
	if entries := afkEntries(t, h.State); err != nil || len(entries) != 1 {
		t.Fatalf("holdForOverlord = %v, log %+v, want only the switch", err, entries)
	}
}

// A supervisor that restarts mid-stretch holds nothing twice, and a new
// stretch holds again what still waits.
func TestAHeldItemIsHeldOnceForEachStretchAcrossARestart(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	waitingItems(t, store)
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := (&Service{Store: store}).holdForOverlord(time.Now()); err != nil {
		t.Fatal(err)
	}

	// Act
	restarted := &Service{Store: store}
	if err := restarted.holdForOverlord(time.Now()); err != nil {
		t.Fatal(err)
	}
	sameStretch := len(afkEntries(t, h.State))
	if _, err := afk.TurnOff(h.State, "the board", time.Now()); err != nil {
		t.Fatal(err)
	}
	// stall-accepted: the second stretch's switch time, which no wait compares with the clock.
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	// stall-accepted: the time the hold records, which no wait compares with the clock.
	if err := restarted.holdForOverlord(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}

	// Assert
	if sameStretch != 4 {
		t.Errorf("the log after a restart held %d lines, want 4: the switch and each item once", sameStretch)
	}
	if entries := afkEntries(t, h.State); len(entries) != 9 {
		t.Errorf("the log after a second stretch = %d lines, want 9: the first stretch, its end, the second switch and each item again", len(entries))
	}
}

// The CEO's items follow the home's CEO when it is closed and opened again,
// and keep the IDs they were held by: what was held for the Overlord in a
// stretch is not held a second time once it has followed.
func TestAHeldItemThatFollowsAReopenedCEOIsNotHeldAgain(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	waitingItems(t, store)
	if _, _, err := afk.TurnOn(h.State, "the board", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.holdForOverlord(time.Now()); err != nil {
		t.Fatal(err)
	}
	heldBefore := len(afkEntries(t, h.State))

	// Act
	reopened := strings.Repeat("e", 64)
	if err := store.followCEO(reopened); err != nil {
		t.Fatal(err)
	}
	err := s.holdForOverlord(time.Now())

	// Assert
	d := store.Snapshot()
	if d.Questions[0].Identity != reopened || d.Runs[0].Identity != reopened {
		t.Fatalf("the CEO's question and run item did not follow the reopened CEO (%s, %s), so this proves nothing", d.Questions[0].Identity, d.Runs[0].Identity)
	}
	if entries := afkEntries(t, h.State); err != nil || heldBefore != 4 || len(entries) != heldBefore {
		t.Errorf("holdForOverlord = %v with %d lines in the log after the items followed and %d before, want 4 both times: the switch and each item once", err, len(entries), heldBefore)
	}
}

// Turning AFK mode off produces the report of the stretch: what the CEO
// decided with its evidence, what each goblin finished, what is held for him
// and what became of it, and what was spent. The CEO is told to write it into
// its terminal.
func TestTurningAFKModeOffReportsTheStretch(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	holdReading(t, s, 40)
	asOverlordsTerminal(s)
	runPipe(t, s)
	if err := SwitchAFK(h, true); err != nil {
		t.Fatal(err)
	}
	pr := "https://github.com/acme/api/pull/12"
	for _, entry := range []afk.Entry{
		{Kind: afk.KindMerge, What: pr, Evidence: "gate run 41 passed and its test output was read"},
		{Kind: afk.KindMerge, What: pr, Evidence: "gh pr merge exited 0", Outcome: afk.OutcomeMerged},
	} {
		if _, err := afk.Log(h.State, entry, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := state.AppendStatus(h.State, "task-1", "done: PR "+pr); err != nil {
		t.Fatal(err)
	}
	waitingItems(t, store)
	if err := s.holdForOverlord(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendStatus(h.State, "task-1", "working: the invoice export"); err != nil {
		t.Fatal(err)
	}
	if err := store.withdrawReview("waiting-task-1-7", "task-1 reported again: working: the invoice export"); err != nil {
		t.Fatal(err)
	}
	holdReading(t, s, 47)

	// Act
	err := SwitchAFK(h, false)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	report, found, err := afk.ReadReport(h.State)
	if err != nil || !found {
		t.Fatalf("ReadReport = %v, %v, want the report of the stretch", found, err)
	}
	if len(report.Decisions) != 1 || report.Decisions[0].What != pr || report.Decisions[0].Outcome != afk.OutcomeMerged || report.Decisions[0].Evidence != "gate run 41 passed and its test output was read" {
		t.Errorf("decisions = %+v, want the merge word with its evidence and outcome", report.Decisions)
	}
	if len(report.Finished) != 1 || report.Finished[0].Task != "task-1" || report.Finished[0].PR != pr {
		t.Errorf("finished = %+v, want task-1's pull request", report.Finished)
	}
	slices.SortFunc(report.Held, func(a, b afk.Held) int { return strings.Compare(a.Item, b.Item) })
	if len(report.Held) != 3 {
		t.Fatalf("held = %+v, want the question, the wait and the run item", report.Held)
	}
	if question := report.Held[0]; question.Item != "question:drop-legacy-invoices" || !question.Waiting || question.Now != "still waiting on you" {
		t.Errorf("held question = %+v, want it still waiting on him", question)
	}
	if wait := report.Held[1]; wait.Item != "review:waiting-task-1-7" || wait.Waiting || !strings.Contains(wait.Now, "withdrawn: task-1 reported again") || wait.Meanwhile != "working: the invoice export" {
		t.Errorf("held wait = %+v, want it withdrawn, with what its goblin did meanwhile", wait)
	}
	if len(report.Before) != 1 || report.Before[0].PercentUsed != 40 || len(report.After) != 1 || report.After[0].PercentUsed != 47 {
		t.Errorf("allowance = %+v then %+v, want the reading when it turned on and when it turned off", report.Before, report.After)
	}
	if switched, err := afk.Read(h.State); err != nil || switched.On || report.Session != switched.Session {
		t.Errorf("the switch = %+v, %v, want off, and the report of that stretch", switched, err)
	}
	pending, err := wake.Pending(h.State)
	if err != nil || len(pending) != 2 || pending[1].Key != "afk" || !strings.Contains(pending[1].Detail, "turned AFK mode off") || !strings.Contains(pending[1].Detail, "goblins afk report") {
		t.Errorf("the CEO's queue = %+v, %v, want it told AFK mode is off and to write the report", pending, err)
	}
}

// A question the CEO answered while he was away is a decision in the log, not
// something held for him.
func TestAQuestionTheCEOAnsweredIsNotReportedAsHeld(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	asOverlordsTerminal(s)
	runPipe(t, s)
	if err := SwitchAFK(h, true); err != nil {
		t.Fatal(err)
	}
	waitingItems(t, store)
	if err := s.holdForOverlord(time.Now()); err != nil {
		t.Fatal(err)
	}
	answered := time.Now().UTC()
	store.mu.Lock()
	store.db.Questions[0].Status, store.db.Questions[0].AnsweredBy, store.db.Questions[0].AnsweredAt = "succeeded", "ceo", &answered
	err := store.save()
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := afk.Log(h.State, afk.Entry{Kind: afk.KindAnswer, What: "drop-legacy-invoices", Evidence: "asked: Apply it? answered: Keep it held"}, answered); err != nil {
		t.Fatal(err)
	}

	// Act
	err = SwitchAFK(h, false)

	// Assert
	report, _, readErr := afk.ReadReport(h.State)
	if err != nil || readErr != nil {
		t.Fatal(err, readErr)
	}
	if slices.ContainsFunc(report.Held, func(held afk.Held) bool { return held.Item == "question:drop-legacy-invoices" }) || len(report.Held) != 2 {
		t.Errorf("held = %+v, want the wait and the run item, and not the question the CEO answered", report.Held)
	}
}

// The board closes a goblin's question as the CEO's once the CEO acks its
// notify, whether or not it answered. A goblin's question is no longer held
// for the Overlord, but a stretch that began before that may still hold one in
// its log. Only a logged answer is a decision, so such a held question that
// closed that way with nothing logged stays in the report as held, saying so.
func TestAHeldQuestionClosedAsTheCEOsWithNoLoggedDecisionStaysInTheReport(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	meta, record, _, ceo := goblinFixture(t, store)
	s := &Service{Store: store}
	asOverlordsTerminal(s)
	runPipe(t, s)
	if err := SwitchAFK(h, true); err != nil {
		t.Fatal(err)
	}
	asked := surfaced(t, store, meta, record, ceo)
	if err := afk.Hold(h.State, afk.Entry{Item: "question:" + asked.ID, Task: meta.ID, What: asked.Text}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := wake.AckThrough(h.State, record.Seq); err != nil {
		t.Fatal(err)
	}
	if err := store.supersedeQuestions(); err != nil {
		t.Fatal(err)
	}
	if closed := store.Snapshot().Questions[0]; closed.Status != "succeeded" || closed.AnsweredBy != "ceo" {
		t.Fatalf("the question = %+v, want it closed as answered by the CEO", closed)
	}

	// Act
	err := SwitchAFK(h, false)

	// Assert
	report, _, readErr := afk.ReadReport(h.State)
	if err != nil || readErr != nil {
		t.Fatal(err, readErr)
	}
	if len(report.Decisions) != 0 {
		t.Errorf("decisions = %+v, want none: the CEO logged nothing", report.Decisions)
	}
	if len(report.Held) != 1 {
		t.Fatalf("held = %+v, want the goblin's question", report.Held)
	}
	if held := report.Held[0]; held.Item != "question:"+asked.ID || held.Task != meta.ID || held.Waiting || !strings.Contains(held.Now, "closed as answered by the CEO") || !strings.Contains(held.Now, "no decision was logged for it") {
		t.Errorf("held question = %+v, want it not waiting, closed as answered by the CEO with no decision logged", held)
	}
}

// weekReading is quota-axi's reading of claude's week at used percent.
func weekReading(used float64) quota.Report {
	return quota.Report{GeneratedAt: time.Now(), Providers: map[string]quota.Provider{"claude": {Name: "claude", Known: true, Windows: []quota.Window{{ID: "seven_day", Label: "week", PercentUsed: used}}}}}
}

// holdReading gives the supervisor a reading of claude's week at used
// percent, as its own timer takes one.
func holdReading(t *testing.T, s *Service, used float64) {
	t.Helper()
	s.Options.Quota = func(context.Context) (quota.Report, string) { return weekReading(used), "" }
	s.readQuota(t.Context(), 15*time.Second)
}

// A switch reads no allowance of its own: quota-axi took up to 20 seconds of
// every turn of AFK mode, on or off, while his board waited on it. The switch
// takes the reading the supervisor last made on its own timer, so a quota-axi
// that never answers a switch holds up neither turning AFK mode on nor turning
// it off, and the report still sets the reading when it turned on beside the
// reading when it turned off.
func TestTurningAFKModeOnOrOffNeverWaitsOnQuotaAxi(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	answers, never := make(chan quota.Report, 1), make(chan struct{})
	var reads atomic.Int32
	s := &Service{Store: store, Options: Options{Quota: func(context.Context) (quota.Report, string) {
		reads.Add(1)
		select {
		case report := <-answers:
			return report, ""
		case <-never:
			return quota.Report{}, "quota-axi never answered"
		}
	}}}
	asOverlordsTerminal(s)
	runPipe(t, s)
	// Cleanups run last first, so the reader lets go before the pipe stops.
	t.Cleanup(func() { close(never) })
	// A switch that read quota-axi here would count a third read and wait on
	// it past the pipe's deadline, so the switch fails and the count shows it.
	switchAFK := func(on bool) error {
		switched := make(chan error, 1)
		go func() { switched <- SwitchAFK(h, on) }()
		select {
		case err := <-switched:
			return err
		case <-time.After(time.Minute):
			t.Fatalf("turning AFK mode on = %v is still waiting after a minute, on a quota-axi that answers no switch", on)
			return nil
		}
	}

	// Act
	answers <- weekReading(40)
	s.readQuota(t.Context(), 15*time.Second)
	on := switchAFK(true)
	answers <- weekReading(47)
	s.readQuota(t.Context(), 15*time.Second)
	off := switchAFK(false)

	// Assert
	if on != nil || off != nil {
		t.Fatalf("turning AFK mode on = %v and off = %v, want each made while quota-axi answers no switch", on, off)
	}
	if got := reads.Load(); got != 2 {
		t.Errorf("quota-axi was read %d times, want only the supervisor's own 2 reads and none by a switch", got)
	}
	report, found, err := afk.ReadReport(h.State)
	if err != nil || !found {
		t.Fatalf("ReadReport = %v, %v, want the report of the stretch", found, err)
	}
	if len(report.Before) != 1 || report.Before[0].PercentUsed != 40 || len(report.After) != 1 || report.After[0].PercentUsed != 47 {
		t.Errorf("allowance = %+v then %+v, want the supervisor's own readings from before each switch", report.Before, report.After)
	}
}

// Turning AFK mode on again removes the report of the stretch before, from
// disk and from what the supervisor remembers of that stretch, so reports
// never pile up.
func TestTurningAFKModeOnRemovesTheLastReport(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	s := &Service{Store: store}
	asOverlordsTerminal(s)
	runPipe(t, s)
	if err := SwitchAFK(h, true); err != nil {
		t.Fatal(err)
	}
	first, err := afk.Read(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.afkView(store.Snapshot()); err != nil {
		t.Fatal(err)
	}
	if err := SwitchAFK(h, false); err != nil {
		t.Fatal(err)
	}
	if _, found, err := afk.ReadReport(h.State); err != nil || !found {
		t.Fatalf("ReadReport = %v, %v, want the report of the first stretch", found, err)
	}

	// Act
	err = SwitchAFK(h, true)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.State, "afk-report.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the last report on disk: %v, want it removed", err)
	}
	if report, found, err := ReadAFKReport(h); err != nil || found {
		t.Errorf("ReadAFKReport = %+v, %v, %v, want no report while the next stretch is on", report, found, err)
	}
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	for key := range s.reads.reads {
		if strings.Contains(key, first.Session) {
			t.Errorf("the supervisor still remembers %q of the stretch before", strings.ReplaceAll(key, "\x00", " "))
		}
	}
}

// The report reads only the status logs that can hold a pull request a goblin
// finished in the stretch: on 2026-10-08 it opened every log the home and its
// archive held, and turning AFK mode off took 33 to 59 seconds on a copy of
// that home. A log last written before the stretch began, or archived before
// it, holds nothing of it and is never opened. These two say otherwise, which
// only a reader that opens them would see.
func TestTheReportReadsNoStatusLogWrittenBeforeTheStretch(t *testing.T) {
	// Arrange
	_, h := testStore(t)
	since := time.Date(2026, 10, 7, 23, 48, 36, 0, time.UTC)
	ended := since.Add(80 * time.Minute)
	inside := since.Add(time.Hour).Format(time.RFC3339)
	write := func(path, line string, written time.Time) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, written, written); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(h.State, "old-task.status"), inside+" done: PR https://github.com/acme/api/pull/1", since.Add(-time.Hour))
	write(filepath.Join(h.State, "archive", "older-task.status."+since.Add(-time.Minute).Format("20060102T150405Z")), inside+" done: PR https://github.com/acme/api/pull/2", since.Add(-time.Minute))
	write(filepath.Join(h.State, "archive", "oldest-task."+since.Add(-time.Hour).Format("20060102T150405Z"), "oldest-task.status"), inside+" done: PR https://github.com/acme/api/pull/3", since.Add(-time.Hour))
	write(filepath.Join(h.State, "new-task.status"), inside+" done: PR https://github.com/acme/api/pull/4", since.Add(time.Hour))
	write(filepath.Join(h.State, "archive", "gone-task.status."+ended.Add(time.Minute).Format("20060102T150405Z")), inside+" done: PR https://github.com/acme/api/pull/5", since.Add(time.Hour))

	// Act
	finished, err := doneBetween(h.State, since, ended)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var prs []string
	for _, finish := range finished {
		prs = append(prs, finish.Task+" "+finish.PR)
	}
	slices.Sort(prs)
	if want := []string{"gone-task https://github.com/acme/api/pull/5", "new-task https://github.com/acme/api/pull/4"}; !slices.Equal(prs, want) {
		t.Errorf("finished = %q, want only the logs written in the stretch %q", prs, want)
	}
}

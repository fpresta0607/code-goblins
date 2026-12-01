package supervisor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
)

// The Overlord, 2026-12-01: "need an immediate easier way to quit goblins"
// (#3050). The board's Quit and goblins quit end the whole fleet and nothing
// else, as docs/native-board.md#quitting says, and say what ended and how
// much memory came back.

// quitLinger is how long a supervisor that quit keeps serving its board, so
// a board that asked sees what the quit did before the board goes away.
const quitLinger = 3 * time.Second

// fleetEndWait bounds the end of the fleet's processes. What outlives it
// ends with the supervisor, whose end closes the fleet's job.
const fleetEndWait = 2 * time.Minute

// Fleet is the fleet this supervisor owns: every process it starts runs in
// one job that ends when the supervisor ends, however it ends. Without it
// the board cannot quit.
type Fleet struct {
	// End ends every process of the fleet but the supervisor, and says each
	// it ended and, in plain words, what it left running and why.
	End func(ctx context.Context) (FleetEnd, error)
}

// FleetEnd is what the end of a fleet did.
type FleetEnd struct {
	Ended []EndedProcess
	Left  []string
}

// EndedProcess is one process a quit ended, by its program's name and pid.
type EndedProcess struct {
	Name string `json:"name"`
	PID  int    `json:"pid"`
}

// Quit is the quit the board's Quit or goblins quit began, for the board,
// goblins quit and the desktop window: State is quitting while the fleet
// stops and ended once the fleet has, and Report says what the quit did in
// plain words, with how much memory came back. The home keeps the latest in
// state/quit.json, which outlives the supervisor that wrote it.
type Quit struct {
	State      string         `json:"state"`
	At         time.Time      `json:"at"`
	Ended      []EndedProcess `json:"ended,omitempty"`
	FreedBytes int64          `json:"freed_bytes,omitempty"`
	Report     string         `json:"report,omitempty"`
}

func quitPath(stateDir string) string {
	return filepath.Join(stateDir, "quit.json")
}

// ReadQuit reads the home's latest quit.
func ReadQuit(stateDir string) (Quit, error) {
	data, err := fsx.ReadFile(quitPath(stateDir))
	if err != nil {
		return Quit{}, err
	}
	var quit Quit
	if err := json.Unmarshal(data, &quit); err != nil {
		return Quit{}, fmt.Errorf("supervisor: read %s: %w", quitPath(stateDir), err)
	}
	return quit, nil
}

func writeQuit(stateDir string, quit Quit) error {
	data, err := json.Marshal(quit)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(quitPath(stateDir), data)
}

// RequestQuit asks the supervisor to quit Code Goblins for the process that
// calls it, which the supervisor does only once it has proven that process
// runs in a terminal of the Overlord's own. The quit runs on after it
// answers: state/quit.json says how it went.
func RequestQuit(h home.Home) error {
	return sendPipeRequest(h.State, runPipeRequest{Kind: "quit"})
}

// A quit ends every goblin's terminal and the CEO's, so it is the
// Overlord's alone, from a board or a terminal of his own: quittingBoard
// asks for the board's Quit, and quittingCommand for goblins quit.
const (
	quitWhat = "Quitting Code Goblins is the Supreme Overlord's alone"
	quitOnly = ": he presses Quit on a board of his own, or runs goblins quit in a terminal of his own"
)

var (
	quittingBoard   = boardAsker(quitWhat, quitOnly, "Press Quit in the Code Goblins window on this PC.", reopenTheWindow+"press Quit there.")
	quittingCommand = asker{
		what:     quitWhat,
		only:     quitOnly,
		runs:     "this command runs",
		unread:   "Code Goblins did not quit, because this terminal could not be read, as one run as administrator cannot: run it in PowerShell or cmd without administrator rights, or press Quit in the Code Goblins window",
		unproven: "Code Goblins did not quit, because nothing says this terminal is the Overlord's own: run it in PowerShell or cmd, or press Quit in the Code Goblins window",
	}
)

// quitFromBoard serves POST /api/quit, the CEO panel's Quit, whose body is an
// empty object. Only a board of the Overlord's own quits, proven as Restart
// PC's press is.
func (h *HTTP) quitFromBoard(w http.ResponseWriter, r *http.Request) {
	if err := decodeBody(w, r, &struct{}{}, 1<<10); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := h.Service.overlordsBoard(r, h.Host, time.Now(), quittingBoard); err != nil {
		h.refuse(w, http.StatusForbidden, "quit", "A press of Quit on a board was refused", "", err)
		return
	}
	if err := h.Service.beginQuit(); err != nil {
		apiError(w, http.StatusConflict, err.Error())
		return
	}
	respond(w, http.StatusAccepted, struct {
		State string `json:"state"`
	}{"quitting"})
}

// quitFromTerminal quits for goblins quit, sent by the process pid over a
// connection made at connected, once that process is proven to run in a
// terminal of the Overlord's own.
func (s *Service) quitFromTerminal(pid int, connected time.Time) error {
	if _, err := s.overlordsTerminal(pid, connected, quittingCommand); err != nil {
		return err
	}
	return s.beginQuit()
}

// beginQuit starts the quit in the background, and refuses a second while
// one runs, and one while the PC restarts.
func (s *Service) beginQuit() error {
	if s.Options.Fleet == nil || s.Options.Example || s.Options.Dispatch == nil || s.Options.Dispatch.Spawn == nil || s.Options.Dispatch.Memory == nil {
		return errors.New("This board owns no fleet to quit: only the supervisor of Code Goblins on Windows does")
	}
	s.starts.Lock()
	switch {
	case s.quit != nil:
		s.starts.Unlock()
		return errors.New("Code Goblins is quitting already")
	case s.pcRestart != nil && s.pcRestart.State != "stopped":
		s.starts.Unlock()
		return errors.New("The PC is restarting, which ends every program already")
	}
	quit := Quit{State: "quitting", At: time.Now().UTC()}
	s.quit = &quit
	s.starts.Unlock()
	if err := writeQuit(s.Store.Home.State, quit); err != nil {
		s.publish(err)
	}
	s.notify()
	go s.quitFleet(context.Background())
	return nil
}

// HasQuit says a quit ended the fleet, so the supervisor ends without
// letting it go: the next one finds that it ended, and the comeback brings
// the CEO back. A supervisor stopped while a quit runs lets the fleet go, as
// any stop does, and leaves what the quit had not yet ended running.
func (s *Service) HasQuit() bool {
	s.starts.Lock()
	defer s.starts.Unlock()
	return s.quit != nil && s.quit.State == "ended"
}

// quitView is the quit for the board, or nil when none began.
func (s *Service) quitView() *Quit {
	s.starts.Lock()
	defer s.starts.Unlock()
	if s.quit == nil {
		return nil
	}
	view := *s.quit
	return &view
}

// quitFleet stops the fleet for the quit, in order: the CEO is told, a start
// or change under way ends, every working goblin writes its handoff and
// pauses until Code Goblins opens again, the runs in the machine's heavy
// line end, the CEO's turn ends, and every other process of the fleet ends.
// It keeps what it did, and then the supervisor ends.
func (s *Service) quitFleet(ctx context.Context) {
	stateDir := s.Store.Home.State
	before, beforeErr := s.Options.Dispatch.Memory()
	var said []string
	told := "The Overlord quit Code Goblins. The supervisor now pauses every working goblin until Code Goblins opens again, each writing its handoff first, ends the runs in the machine's heavy line, waits for your turn to end, then ends every process the fleet started, your terminal among them. Start, resume and merge nothing meanwhile, and end your turn. When he opens Code Goblins again the comeback brings you back, and the scheduler resumes each goblin paused for the quit, one at a time as memory allows."
	if err := raiseFleetWake(stateDir, "memory", "quit", told); err != nil {
		said = append(said, "The CEO could not be told: "+err.Error()+".")
	}
	if busy := s.awaitQuiet(ctx); busy != "" {
		said = append(said, "The quit did not wait longer for "+busy+", which had not ended after "+restartQuietWait.String()+".")
	}
	goblins, err := s.workingGoblins()
	if err != nil {
		said = append(said, "Not every goblin could be read to see whether it was working: "+err.Error()+".")
	}
	paused, problem := s.pauseFor(goblins, "quit", s.Started)
	said = append(said, paused)
	if problem != "" {
		said = append(said, "The quit went on all the same, since "+problem+": each ends without a new handoff, and the comeback brings it back when Code Goblins opens again.")
	}
	if s.Options.EndHeavyRuns != nil {
		ended, err := s.Options.EndHeavyRuns()
		switch {
		case err != nil:
			said = append(said, "Not every run in the machine's heavy line ended: "+err.Error()+".")
		case len(ended) > 0:
			said = append(said, "Ended in the machine's heavy line: "+strings.Join(ended, ", ")+".")
		}
	}
	if !s.awaitCEOStoppingPoint(ctx) {
		said = append(said, "The CEO's turn had not ended after "+restartCEOWait.String()+".")
	}
	ending, cancel := context.WithTimeout(ctx, fleetEndWait)
	end, err := s.Options.Fleet.End(ending)
	cancel()
	said = append(said, endedSays(end.Ended))
	said = append(said, end.Left...)
	if err != nil {
		said = append(said, "Not every process of the fleet ended: "+err.Error()+". The rest end with the supervisor.")
	}
	after, afterErr := s.Options.Dispatch.Memory()
	quit := Quit{State: "ended", At: time.Now().UTC(), Ended: end.Ended}
	if beforeErr != nil || afterErr != nil {
		said = append(said, "How much memory came back could not be read: "+errors.Join(beforeErr, afterErr).Error()+".")
	} else {
		quit.FreedBytes = int64(after.Available) - int64(before.Available)
		cameBack := fmt.Sprintf("%.1f GB came back", float64(quit.FreedBytes)/float64(1<<30))
		if quit.FreedBytes <= 0 {
			quit.FreedBytes, cameBack = 0, "no memory came back yet"
		}
		said = append(said, fmt.Sprintf("Free memory went from %.1f GB to %.1f GB, so %s.", gigabytes(before.Available), gigabytes(after.Available), cameBack))
	}
	said = append(said, "When you open Code Goblins again, each goblin paused for the quit resumes where it stopped.")
	quit.Report = strings.Join(slices.DeleteFunc(said, func(line string) bool { return line == "" }), " ")
	if err := writeQuit(stateDir, quit); err != nil {
		s.publish(err)
	}
	s.starts.Lock()
	s.quit = &quit
	s.starts.Unlock()
	s.notify()
	select {
	case <-time.After(quitLinger):
	case <-ctx.Done():
	}
	s.cancel()
}

// endedSays names how many processes a quit ended, and of which programs,
// the most first.
func endedSays(ended []EndedProcess) string {
	if len(ended) == 0 {
		return "No other process of the fleet was left to end."
	}
	counts := map[string]int{}
	for _, process := range ended {
		counts[strings.ToLower(process.Name)]++
	}
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), strings.Compare(a, b))
	})
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%d %s", counts[name], name))
	}
	noun := "processes"
	if len(ended) == 1 {
		noun = "process"
	}
	return fmt.Sprintf("Ended %d %s: %s.", len(ended), noun, andList(parts))
}

// reopenedSince says whether this supervisor started after until, when the
// supervisor that quit started: a quit ends that supervisor, so the pause
// has cleared once another runs.
func (s *Service) reopenedSince(until string) (bool, error) {
	quit, err := time.Parse(time.RFC3339, until)
	if err != nil {
		return false, err
	}
	return s.Started.After(quit), nil
}

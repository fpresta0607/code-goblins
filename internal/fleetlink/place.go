package fleetlink

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// A task placed on a machine waits in waitingDir until its machine takes
// it, which moves it into placedDir, where it keeps how its start went.
// runsOnDir holds, for each project that does not run on this PC, where it
// runs.
const (
	waitingDir = "waiting"
	placedDir  = "placed"
	runsOnDir  = "runs-on"
)

// Where a project's tasks run, besides the name of a paired machine. This PC
// is where they run unless said otherwise.
const (
	ThisPC    = "this-pc"
	Automatic = "automatic"
)

// How a placed task stands.
const (
	Waiting = "waiting"
	Taken   = "taken"
	Started = "started"
	Failed  = "failed"
)

// Dir is where a home keeps its link with the owner's other homes: its
// device key, the links it printed, the machines paired with it and the
// tasks it placed on them, or the board it works for.
func Dir(stateDir string) string { return filepath.Join(stateDir, "fleetlink") }

// IsPlaced reports whether task id of the home whose state stateDir holds
// is placed on another machine, or was taken from the board this home works
// for, so it is not this home's own queue's to start.
// It asks only whether a record is there, since the board's queue asks it
// of every queued task each time it reads the queue. A task moving from
// waiting to placed is in one of them, as each is asked in that order.
func IsPlaced(stateDir, id string) (bool, error) {
	for _, folder := range []string{waitingDir, placedDir, tookDir} {
		if _, err := os.Stat(filepath.Join(Dir(stateDir), folder, id+".json")); err == nil || !errors.Is(err, os.ErrNotExist) {
			return err == nil, err
		}
	}
	return false, nil
}

// maxPlacement bounds a placed task as it travels in a beat's answer, its
// brief and choices written as JSON, so an answer stays within maxBody.
const maxPlacement = 256 << 10

// mostWaiting is the most waiting tasks a beat's answer names. With them,
// and the one taken task it carries at a time, it stays within maxBody.
const mostWaiting = 100

// Placement is a task this board places on a machine that works for it,
// with what its goblins spawn was given, and how it stands there.
type Placement struct {
	ID        string    `json:"id"`
	Machine   string    `json:"machine"`
	Project   string    `json:"project"`
	Brief     string    `json:"brief"`
	Title     string    `json:"title,omitempty"`
	Harness   string    `json:"harness,omitempty"`
	Model     string    `json:"model,omitempty"`
	Effort    string    `json:"effort,omitempty"`
	Class     string    `json:"class,omitempty"`
	Mode      string    `json:"mode,omitempty"`
	OverlapOK string    `json:"overlap_ok,omitempty"`
	IsYolo    bool      `json:"yolo,omitempty"`
	PlacedAt  time.Time `json:"placed_at"`
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
}

// Result is how the start of a task a machine took went, empty Error for
// a goblin that started.
type Result struct {
	ID       string    `json:"id"`
	PlacedAt time.Time `json:"placed_at"`
	Error    string    `json:"error,omitempty"`
}

// beatCall is what a home that works for this board sends with each beat:
// how it stands, the waiting task it takes, and how its starts went.
type beatCall struct {
	Reading
	Take    []string `json:"take,omitempty"`
	Results []Result `json:"results,omitempty"`
}

// beatAnswer is what the board answers a beat with: the tasks waiting for
// the machine, and those it took whose start the board has not heard of.
type beatAnswer struct {
	Waiting []string    `json:"waiting"`
	Taken   []Placement `json:"taken"`
}

// RunsOn says where a project's tasks run: ThisPC, Automatic, or a paired
// machine's name.
func (b *Board) RunsOn(project string) (string, error) {
	if !validProject(project) {
		return "", fmt.Errorf("%q is not a project's name", project)
	}
	data, err := fsx.ReadFile(filepath.Join(b.Dir, runsOnDir, project))
	if errors.Is(err, os.ErrNotExist) {
		return ThisPC, nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// SetRunsOn sets where a project's new tasks run. Tasks already placed or
// started stay where they are.
func (b *Board) SetRunsOn(project, where string) error {
	if !validProject(project) {
		return fmt.Errorf("%q is not a project's name", project)
	}
	path := filepath.Join(b.Dir, runsOnDir, project)
	switch where {
	case ThisPC:
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	case Automatic:
	default:
		if _, err := b.machine(where); err != nil {
			return fmt.Errorf("no machine named %q is paired with this board: say this-pc, automatic, or a name goblins link lists", where)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fsx.AtomicWriteFile(path, []byte(where+"\n"))
}

// Where is the machine a new task of project starts on, or "" for this PC,
// which has thisPC bytes of memory free. A project set to a machine starts
// there, in reach or not. Automatic picks the one with the most free memory
// among this PC and the machines in reach.
func (b *Board) Where(project string, thisPC uint64) (string, error) {
	where, err := b.RunsOn(project)
	if err != nil || where == ThisPC {
		return "", err
	}
	if where != Automatic {
		return where, nil
	}
	machines, err := b.Machines()
	if err != nil {
		return "", err
	}
	best, most := "", thisPC
	for _, machine := range machines {
		if machine.State == "connected" && machine.FreeMemory > most {
			best, most = machine.Name, machine.FreeMemory
		}
	}
	return best, nil
}

// Place sends a task to its machine, which takes it at its next beat in
// reach. A task placed already is refused, unless its start failed.
func (b *Board) Place(placement Placement) error {
	if err := state.ValidTaskID(placement.ID); err != nil {
		return err
	}
	if !validProject(placement.Project) {
		return fmt.Errorf("%q is not a project's name", placement.Project)
	}
	if _, err := b.machine(placement.Machine); err != nil {
		return fmt.Errorf("no machine named %q is paired with this board: goblins link lists the machines that are", placement.Machine)
	}
	placement.State, placement.Error = Waiting, ""
	placement.PlacedAt = b.now().UTC()
	data, err := json.Marshal(placement)
	if err != nil {
		return err
	}
	if len(data) > maxPlacement {
		return fmt.Errorf("the brief of %s is over %d KiB as it travels, too large to send to another machine", placement.ID, maxPlacement>>10)
	}
	if err := b.Clear(placement.ID); err != nil {
		return err
	}
	dir := filepath.Join(b.Dir, waitingDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(dir, ".placing-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(data)
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// A link fails where the name is taken, so two spawns of one task
	// place it once.
	if err := os.Link(temporary.Name(), filepath.Join(dir, placement.ID+".json")); errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s waits for its machine already", placement.ID)
	} else if err != nil {
		return err
	}
	return nil
}

// Placed is the task id placed on a machine, if it is.
func (b *Board) Placed(id string) (Placement, bool, error) {
	if state.ValidTaskID(id) != nil {
		return Placement{}, false, nil
	}
	for _, dir := range []string{waitingDir, placedDir} {
		placement, err := b.read(filepath.Join(b.Dir, dir, id+".json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		return placement, err == nil, err
	}
	return Placement{}, false, nil
}

// Placements lists every task placed on a machine.
func (b *Board) Placements() ([]Placement, error) {
	placements := []Placement{}
	for _, dir := range []string{waitingDir, placedDir} {
		entries, err := os.ReadDir(filepath.Join(b.Dir, dir))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			id, isRecord := strings.CutSuffix(entry.Name(), ".json")
			if !isRecord || state.ValidTaskID(id) != nil || strings.HasPrefix(id, ".") {
				continue
			}
			placement, err := b.read(filepath.Join(b.Dir, dir, entry.Name()))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			placements = append(placements, placement)
		}
	}
	return placements, nil
}

// Clear refuses a task placed on a machine already, and takes back one
// whose start failed there, so it can start again, here or elsewhere.
func (b *Board) Clear(id string) error {
	placed, isPlaced, err := b.Placed(id)
	switch {
	case err != nil || !isPlaced:
		return err
	case placed.State == Waiting:
		return fmt.Errorf("%s waits for %s already; goblins link cancel %s takes it back", id, placed.Machine, id)
	case placed.State != Failed:
		return fmt.Errorf("%s took %s already, and started work never moves by itself", placed.Machine, id)
	}
	return b.Forget(id)
}

// Forget takes back a task still waiting for its machine, or one whose
// start failed there, or any task of a machine no longer paired. One its
// machine took stays where it is: started work never moves by itself.
func (b *Board) Forget(id string) error {
	if err := state.ValidTaskID(id); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(b.Dir, waitingDir, id+".json")); err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}
	path := filepath.Join(b.Dir, placedDir, id+".json")
	placement, err := b.read(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%s is not placed on another machine", id)
	case err != nil:
		return err
	case placement.State != Failed:
		if _, err := b.machine(placement.Machine); !errors.Is(err, errNotPaired) {
			return fmt.Errorf("%s took %s already, and started work never moves by itself", placement.Machine, id)
		}
	}
	return os.Remove(path)
}

// take moves a task waiting for machine into its hands, once: the rename
// fails for a task forgotten or taken meanwhile.
func (b *Board) take(machine, id string) {
	if state.ValidTaskID(id) != nil {
		return
	}
	from := filepath.Join(b.Dir, waitingDir, id+".json")
	placement, err := b.read(from)
	if err != nil || placement.Machine != machine {
		return
	}
	if os.MkdirAll(filepath.Join(b.Dir, placedDir), 0o700) != nil {
		return
	}
	_ = os.Rename(from, filepath.Join(b.Dir, placedDir, id+".json"))
}

// settle keeps how the start of a task machine took went.
func (b *Board) settle(machine string, result Result) error {
	if state.ValidTaskID(result.ID) != nil {
		return nil
	}
	path := filepath.Join(b.Dir, placedDir, result.ID+".json")
	placement, err := b.read(path)
	if errors.Is(err, os.ErrNotExist) || err == nil && (placement.Machine != machine || placement.State != Taken || !placement.PlacedAt.Equal(result.PlacedAt)) {
		return nil
	}
	if err != nil {
		return err
	}
	placement.State, placement.Error = Started, ""
	if result.Error != "" {
		placement.State, placement.Error = Failed, bounded(result.Error)
	}
	data, err := json.Marshal(placement)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(path, data)
}

// placedOn is what a beat of machine is answered with.
func (b *Board) placedOn(machine string) (beatAnswer, error) {
	placements, err := b.Placements()
	if err != nil {
		return beatAnswer{}, err
	}
	answer := beatAnswer{Waiting: []string{}, Taken: []Placement{}}
	for _, placement := range placements {
		switch {
		case placement.Machine != machine:
		case placement.State == Waiting:
			answer.Waiting = append(answer.Waiting, placement.ID)
		case placement.State == Taken && len(answer.Taken) == 0:
			answer.Taken = append(answer.Taken, placement)
		}
	}
	slices.Sort(answer.Waiting)
	answer.Waiting = answer.Waiting[:min(len(answer.Waiting), mostWaiting)]
	return answer, nil
}

// read reads a placement, which is taken once it left waitingDir.
func (b *Board) read(path string) (Placement, error) {
	data, err := fsx.ReadFile(path)
	if err != nil {
		return Placement{}, err
	}
	var placement Placement
	if err := json.Unmarshal(data, &placement); err != nil {
		return Placement{}, fmt.Errorf("the placed task %s cannot be read: %w", filepath.Base(path), err)
	}
	if filepath.Base(filepath.Dir(path)) == placedDir && placement.State == Waiting {
		placement.State = Taken
	}
	return placement, nil
}

// validProject reports whether name can be a project's name, the folder
// name of its checkout, which every home looks up under its projects root.
func validProject(name string) bool {
	return name != "" && len(name) <= 100 && name != "." && name != ".." && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, `/\:*?"<>|`)
}

// bounded keeps the end of what a failed start printed, where its reason
// is.
func bounded(text string) string {
	const most = 1000
	text = strings.TrimSpace(text)
	if len(text) > most {
		text = "..." + text[len(text)-most:]
	}
	return text
}

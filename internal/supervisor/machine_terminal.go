package supervisor

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// A terminal on one of the owner's other machines (#3208): the board runs ssh
// to that machine's name on his tailnet in a native terminal it hosts, as it
// hosts a goblin's, so it keeps going when a page reloads and every board he
// opens draws it as text, his phone's too. Only he opens, views or ends one,
// from this PC's own page or his private board, and only on a machine of his
// own that his tailnet lists online and untagged. The board holds no key:
// that machine's SSH, such as the tailnet's own, admits him, or asks him in
// the terminal itself.

// onlyHisBoards is what a request from anywhere else is told.
const onlyHisBoards = "A terminal on another machine opens only on this PC's board or your private board."

// The size a machine's terminal starts at, until its tile sizes it.
const (
	machineCols = 120
	machineRows = 30
)

// machineCloseWait is how long closing a machine's terminal dials a host
// that does not answer at once.
const machineCloseWait = 10 * time.Second

// machineName is a machine's name on his tailnet, the first label of its
// name there, which is all a request names a machine by.
var machineName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// machineTerminalDir is where the board keeps the records of the terminals it
// opened on his other machines, apart from every goblin's.
func machineTerminalDir(stateDir string) string { return filepath.Join(stateDir, "machine-terminals") }

// machineTerminalID is the id of the terminal on the machine named machine.
func machineTerminalID(machine string) string { return "machine-" + machine }

// MachineLauncher opens a terminal on another of his machines, at address on
// his tailnet, recorded in dir under id.
type MachineLauncher interface {
	Open(dir, id, address string) (host.Record, error)
}

// OSMachineLauncher runs this PC's ssh to the machine in a native terminal
// hosted the way a goblin's is, HostCommand being what runs a host
// (goblins.exe host).
type OSMachineLauncher struct {
	HostCommand []string
}

func (o OSMachineLauncher) Open(dir, id, address string) (host.Record, error) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		return host.Record{}, errors.New("This PC has no ssh command to open a terminal on another machine with. Add Windows' OpenSSH Client, then try again.")
	}
	return host.Launch(dir, o.HostCommand, os.Environ(), host.Spec{ID: id, Args: []string{ssh, "-t", address}, Cols: machineCols, Rows: machineRows})
}

// isOffHisBoards reports whether r comes from anywhere but this PC's own
// page or his private board.
func (h *HTTP) isOffHisBoards(r *http.Request) bool {
	return offMachine(r, h.Host) != "" && !remoteaccess.Admitted(r)
}

// hisMachines is his other machines online on his tailnet, untagged, each
// name to its address there. It is empty while this PC's Tailscale is not
// signed in to his tailnet, as the remote access setting lists none then.
func (h *HTTP) hisMachines(ctx context.Context) map[string]string {
	machines := map[string]string{}
	manager := h.Service.Options.RemoteAccess
	if manager == nil {
		return machines
	}
	self, err := manager.Self(ctx)
	if err != nil {
		return machines
	}
	for _, peer := range self.Peers {
		if name, _, _ := strings.Cut(peer, "."); machineName.MatchString(name) {
			machines[name] = peer
		}
	}
	return machines
}

// isMachineTerminalOpen reports whether the board's terminal on machine runs.
func (s *Service) isMachineTerminalOpen(machine string) bool {
	record, err := host.ReadRecord(machineTerminalDir(s.Store.Home.State), machineTerminalID(machine))
	return err == nil && host.Running(record)
}

// machineTerminals lists his other machines a terminal can open on, by name,
// and none to a board but his own.
func (h *HTTP) machineTerminals(w http.ResponseWriter, r *http.Request) {
	machines := []string{}
	if !h.isOffHisBoards(r) {
		machines = slices.Sorted(maps.Keys(h.hisMachines(r.Context())))
	}
	if machines == nil {
		machines = []string{}
	}
	respond(w, http.StatusOK, struct {
		Machines []string `json:"machines"`
	}{machines})
}

// openMachineTerminal opens the board's terminal on the machine a request
// names, or leaves the one already running there as it is.
func (h *HTTP) openMachineTerminal(w http.ResponseWriter, r *http.Request) {
	if h.isOffHisBoards(r) {
		apiError(w, http.StatusForbidden, onlyHisBoards)
		return
	}
	var body struct {
		Machine string `json:"machine"`
	}
	if err := decodeBody(w, r, &body, 4<<10); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	address, isFound := h.hisMachines(r.Context())[body.Machine]
	if !isFound {
		apiError(w, http.StatusNotFound, "No machine of yours named "+body.Machine+" is online on your tailnet.")
		return
	}
	launcher := h.Service.Options.Machines
	if launcher == nil {
		apiError(w, http.StatusConflict, "This board opens no terminals on other machines.")
		return
	}
	h.Service.machineTerminalsMu.Lock()
	defer h.Service.machineTerminalsMu.Unlock()
	if !h.Service.isMachineTerminalOpen(body.Machine) {
		if _, err := launcher.Open(machineTerminalDir(h.Service.Store.Home.State), machineTerminalID(body.Machine), address); err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	respond(w, http.StatusOK, struct{}{})
}

// closeMachineTerminal ends the board's terminal on the machine a request
// names, and the shell it runs there, if it runs.
func (h *HTTP) closeMachineTerminal(w http.ResponseWriter, r *http.Request) {
	if h.isOffHisBoards(r) {
		apiError(w, http.StatusForbidden, onlyHisBoards)
		return
	}
	var body struct {
		Machine string `json:"machine"`
	}
	if err := decodeBody(w, r, &body, 4<<10); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !machineName.MatchString(body.Machine) {
		apiError(w, http.StatusNotFound, "No terminal is open on a machine named "+body.Machine+".")
		return
	}
	dir := machineTerminalDir(h.Service.Store.Home.State)
	h.Service.machineTerminalsMu.Lock()
	defer h.Service.machineTerminalsMu.Unlock()
	record, err := host.ReadRecord(dir, machineTerminalID(body.Machine))
	if errors.Is(err, os.ErrNotExist) {
		respond(w, http.StatusOK, struct{}{})
		return
	}
	if err == nil {
		err = host.Close(dir, record, machineCloseWait)
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respond(w, http.StatusOK, struct{}{})
}

// machineBinding is the view of the board's terminal on machine, which only
// he opens.
func (s *Service) machineBinding(machine string) (nativeBinding, error) {
	if !machineName.MatchString(machine) {
		return nativeBinding{}, terminalEnded("No terminal is open on a machine named " + machine + ".")
	}
	return nativeBinding{id: machineTerminalID(machine), name: machine, dir: machineTerminalDir(s.Store.Home.State), key: "machine:" + machine, ownerOnly: onlyHisBoards, check: func(context.Context) (error, error) {
		if !s.isMachineTerminalOpen(machine) {
			return nil, terminalEnded("The terminal on " + machine + " ended.")
		}
		return nil, nil
	}}, nil
}

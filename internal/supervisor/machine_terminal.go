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
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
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

// ONLY_HIS_BOARDS is what a request from anywhere else is told.
const ONLY_HIS_BOARDS = "A terminal on another machine opens only on this PC's board or your private board."

// The size a machine's terminal starts at, until its tile sizes it.
const (
	MACHINE_COLS = 120
	MACHINE_ROWS = 30
)

// MACHINE_CLOSE_WAIT is how long closing a machine's terminal dials a host
// that does not answer at once.
const MACHINE_CLOSE_WAIT = 10 * time.Second

// MACHINE_LOG_TAIL bounds how much of ssh's log says why a terminal ended.
const MACHINE_LOG_TAIL = 2 << 10

// machineName is a machine's name on his tailnet, the first label of its
// name there, which is all a request names a machine by. It is at most 56
// characters, so the terminal's id fits the 64 a host's id may have.
var machineName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,54}[a-z0-9])?$`)

// machineTerminalDir is where the board keeps the records of the terminals it
// opened on his other machines, apart from every goblin's.
func machineTerminalDir(stateDir string) string { return filepath.Join(stateDir, "machine-terminals") }

// machineTerminalID is the id of the terminal on the machine named machine.
func machineTerminalID(machine string) string { return "machine-" + machine }

// machineSSHLog is where ssh, in the terminal recorded in dir as id, logs
// its own messages, such as why it could not connect.
func machineSSHLog(dir, id string) string { return filepath.Join(dir, id+".ssh.log") }

// MachineLauncher opens a terminal on another of his machines, at address on
// his tailnet, recorded in dir under id.
type MachineLauncher interface {
	Open(dir, id, address string) (host.Record, error)
}

// OSMachineLauncher runs this PC's ssh to the machine in a native terminal
// hosted the way a goblin's is, HostCommand being what runs a host
// (goblins.exe host). ssh logs its own messages to a file of their own, new
// for each terminal, so the terminal's end can say why it ended. ssh asks the
// machine every 15 seconds whether it is still there and ends after 3 asks
// go unanswered, so a terminal on a machine gone from his tailnet ends by
// itself.
type OSMachineLauncher struct {
	HostCommand []string
}

func (o OSMachineLauncher) Open(dir, id, address string) (host.Record, error) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		return host.Record{}, errors.New("This PC has no ssh command to open a terminal on another machine with. Install an OpenSSH client, then try again.")
	}
	log := machineSSHLog(dir, id)
	if err := os.Remove(log); err != nil && !errors.Is(err, os.ErrNotExist) {
		return host.Record{}, err
	}
	return host.Launch(dir, o.HostCommand, os.Environ(), host.Spec{ID: id, Args: []string{ssh, "-E", log, "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", "-t", address}, Cols: MACHINE_COLS, Rows: MACHINE_ROWS})
}

// isOffHisBoards reports whether r comes from anywhere but this PC's own
// page or his private board.
func (h *HTTP) isOffHisBoards(r *http.Request) bool {
	return offMachine(r, h.Host) != "" && !remoteaccess.Admitted(r)
}

// hisMachines is his other machines online on his tailnet, untagged, each
// name to its address there, or why his tailnet could not be read, as while
// this PC's Tailscale is not running or not signed in.
func (h *HTTP) hisMachines(ctx context.Context) (map[string]string, error) {
	machines := map[string]string{}
	manager := h.Service.Options.RemoteAccess
	if manager == nil {
		return machines, nil
	}
	self, err := manager.Self(ctx)
	if err != nil {
		return machines, err
	}
	for _, peer := range self.Peers {
		if name, _, _ := strings.Cut(peer, "."); machineName.MatchString(name) {
			machines[name] = peer
		}
	}
	return machines, nil
}

// machineLock is held while the board opens or ends its terminal on
// machine, so two never start a host for one machine, and one machine slow
// to end holds up no other.
func (s *Service) machineLock(machine string) *sync.Mutex {
	lock, _ := s.machineTerminalLocks.LoadOrStore(machine, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// sshConnectFailure is ssh's message for a machine it could not reach, which
// names the machine's whole address before the cause.
var sshConnectFailure = regexp.MustCompile(`^ssh: connect to host \S+ port \d+: (.+)$`)

// machineEnded is why the board's terminal on machine ended, fit for a
// view's close: the last thing ssh logged there, such as why it could not
// connect, when it logged anything. A view's close holds 123 bytes, so a
// machine ssh could not reach is told by its cause alone, which a long
// address would cut.
func (s *Service) machineEnded(machine string) string {
	ended := "The terminal on " + machine + " ended."
	data, err := fsx.ReadFile(machineSSHLog(machineTerminalDir(s.Store.Home.State), machineTerminalID(machine)))
	if err != nil {
		return ended
	}
	lines := strings.Split(strings.TrimSpace(string(data[max(0, len(data)-MACHINE_LOG_TAIL):])), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		if failure := sshConnectFailure.FindStringSubmatch(last); failure != nil {
			last = "ssh could not connect: " + failure[1]
		}
		return closeReason(ended + " " + last)
	}
	return ended
}

// isMachineTerminalOpen reports whether the board's terminal on machine runs.
func (s *Service) isMachineTerminalOpen(machine string) bool {
	record, err := host.ReadRecord(machineTerminalDir(s.Store.Home.State), machineTerminalID(machine))
	return err == nil && host.Running(record)
}

// machineTerminals lists his other machines a terminal can open on, by name,
// and none to a board but his own, nor while his tailnet cannot be read,
// which opening one says.
func (h *HTTP) machineTerminals(w http.ResponseWriter, r *http.Request) {
	machines := []string{}
	if !h.isOffHisBoards(r) {
		online, _ := h.hisMachines(r.Context())
		machines = slices.Sorted(maps.Keys(online))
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
		apiError(w, http.StatusForbidden, ONLY_HIS_BOARDS)
		return
	}
	var body struct {
		Machine string `json:"machine"`
	}
	if err := decodeBody(w, r, &body, 4<<10); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	online, err := h.hisMachines(r.Context())
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, "Your tailnet could not be read: "+err.Error())
		return
	}
	address, isFound := online[body.Machine]
	if !isFound {
		apiError(w, http.StatusNotFound, "No machine of yours named "+body.Machine+" is online on your tailnet.")
		return
	}
	launcher := h.Service.Options.Machines
	if launcher == nil {
		apiError(w, http.StatusConflict, "This board opens no terminals on other machines.")
		return
	}
	lock := h.Service.machineLock(body.Machine)
	lock.Lock()
	defer lock.Unlock()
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
		apiError(w, http.StatusForbidden, ONLY_HIS_BOARDS)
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
	lock := h.Service.machineLock(body.Machine)
	lock.Lock()
	defer lock.Unlock()
	record, err := host.ReadRecord(dir, machineTerminalID(body.Machine))
	if errors.Is(err, os.ErrNotExist) {
		respond(w, http.StatusOK, struct{}{})
		return
	}
	if err == nil {
		err = host.Close(dir, record, MACHINE_CLOSE_WAIT)
	}
	if err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	respond(w, http.StatusOK, struct{}{})
}

// machineBinding is the view of the board's terminal on machine, which only
// his own boards ask for (nativeTerminal), and which a terminal that is not
// running closes with why it ended.
func (s *Service) machineBinding(machine string) (nativeBinding, error) {
	if !machineName.MatchString(machine) {
		return nativeBinding{}, terminalEnded("No terminal is open on a machine named " + machine + ".")
	}
	if !s.isMachineTerminalOpen(machine) {
		return nativeBinding{}, terminalEnded(s.machineEnded(machine))
	}
	return nativeBinding{id: machineTerminalID(machine), name: machine, dir: machineTerminalDir(s.Store.Home.State), key: "machine:" + machine, check: func(context.Context) (error, error) {
		if !s.isMachineTerminalOpen(machine) {
			return nil, terminalEnded(s.machineEnded(machine))
		}
		return nil, nil
	}, ended: func() string { return s.machineEnded(machine) }}, nil
}

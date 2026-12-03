package supervisor

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// addMachine serves POST /api/link/add, the Devices tab's Add (#3314): it
// adds the machine at the address he typed with this home's goblins link
// add, in a terminal of its own that the tab draws, so he sees each step it
// takes, as a Remote access fix runs. Only the board on this PC adds one,
// since the SSH that reaches the machine is this PC's, while remote access
// is on, since the machine reaches this board through it, for one of his own
// machines on his tailnet, and one machine run at a time. The answer names
// the run.
func (h *HTTP) addMachine(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Address      string `json:"address"`
		IsNewHostKey bool   `json:"new_host_key"`
	}
	if err := decodeBody(w, r, &input, 4096); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	manager := h.Service.Options.RemoteAccess
	switch {
	case offMachine(r, h.Host) != "":
		apiError(w, http.StatusForbidden, "Add it from the board on this PC, whose SSH reaches the machine")
		return
	case manager == nil:
		apiError(w, http.StatusConflict, "Remote access is unavailable on this board")
		return
	case h.Service.Options.Runs == nil:
		apiError(w, http.StatusServiceUnavailable, "This board cannot open a terminal. Run goblins link add instead.")
		return
	case !manager.Status(r.Context()).Ready:
		apiError(w, http.StatusConflict, "Turn remote access on first: the machine reaches this board through it")
		return
	}
	self, err := manager.Self(r.Context())
	if err != nil {
		apiError(w, http.StatusConflict, "This PC's Tailscale is not ready: "+err.Error())
		return
	}
	address, err := fleetlink.ParseAddress(input.Address, self)
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	args := []string{"link", "add", address.String()}
	if input.IsNewHostKey {
		args = append(args, "--new-host-key")
	}
	h.startMachineRun(w, "machine-add", "Add "+address.Name()+" to this board", address.String(), args)
}

// runOnMachine serves POST /api/link/leave and /api/link/restart, Leave and
// Restart on a machine's row in the Devices tab (#3314), as action names: it
// runs this home's goblins link leave or goblins link restart on the machine,
// in a terminal of its own that the row draws. Leave stops Code Goblins
// there, keeps it from starting again and unpairs it. Restart saves the
// running work there for at most a minute and starts Code Goblins there
// again, and the machine stays paired. Only the board on this PC runs one,
// since the SSH that reaches the machine is this PC's, only on a paired
// machine added by its address, which is how the board reaches it, and one
// machine run at a time. Remote access need not be on. The answer names the
// run.
func (h *HTTP) runOnMachine(w http.ResponseWriter, r *http.Request, action string) {
	refusedHere, title, byLink := "Make it leave", "Make %s leave this board", "run goblins leave on %[1]s, then goblins link remove %[1]s here"
	if action == "restart" {
		refusedHere, title, byLink = "Restart it", "Restart Code Goblins on %s", "run goblins restart on %s"
	}
	var input struct {
		Machine string `json:"machine"`
	}
	if err := decodeBody(w, r, &input, 4096); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	switch {
	case offMachine(r, h.Host) != "":
		apiError(w, http.StatusForbidden, refusedHere+" from the board on this PC, whose SSH reaches the machine")
		return
	case h.Service.Options.Runs == nil:
		apiError(w, http.StatusServiceUnavailable, "This board cannot open a terminal. Run goblins link "+action+" instead.")
		return
	}
	machines := []fleetlink.MachineState{}
	if link := h.Service.Options.Link; link != nil {
		var err error
		if machines, err = link.Machines(); err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	at := slices.IndexFunc(machines, func(machine fleetlink.MachineState) bool { return machine.Name == input.Machine })
	switch {
	case at < 0:
		apiError(w, http.StatusNotFound, fmt.Sprintf("No machine named %q is paired with this board", input.Machine))
		return
	case machines[at].Address == "":
		apiError(w, http.StatusConflict, input.Machine+" was paired by a link, so this board has no address to reach it by: "+fmt.Sprintf(byLink, input.Machine))
		return
	}
	h.startMachineRun(w, "machine-"+action, fmt.Sprintf(title, input.Machine), input.Machine, []string{"link", action, input.Machine})
}

// startMachineRun starts a Devices tab run and answers with its id, or
// says why it did not start.
func (h *HTTP) startMachineRun(w http.ResponseWriter, kind, title, machine string, args []string) {
	run, err := h.Service.machineRun(kind, title, machine, args)
	if err != nil {
		apiError(w, http.StatusConflict, err.Error())
		return
	}
	h.Service.notify()
	respond(w, http.StatusOK, struct {
		RunID string `json:"run_id"`
	}{run.ID})
}

// machineRun records a Devices tab run of this home's goblins with args,
// about machine, as an item the board made and starts it at once, his press
// being its Run, as a Remote access fix starts. It runs this program, the
// home's build, under this board's home. One machine run runs at a time.
func (s *Service) machineRun(kind, title, machine string, args []string) (Run, error) {
	s.runRequests.Lock()
	defer s.runRequests.Unlock()
	if slices.ContainsFunc(s.Store.Snapshot().Runs, func(r Run) bool { return r.ForMachine != "" && r.State == "running" }) {
		return Run{}, errors.New("Another machine's run is under way: wait for it to end")
	}
	executable, err := os.Executable()
	if err != nil {
		return Run{}, err
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	words := []string{"&", quote(executable)}
	for _, arg := range args {
		words = append(words, quote(arg))
	}
	home := s.Store.Home
	script := "$ErrorActionPreference = 'Stop'\n$env:GOBLINS_HOME = " + quote(home.Root) + "\n$env:GOBLINS_STATE_OVERRIDE = " + quote(home.State) + "\n" + strings.Join(words, " ") + "\nexit $LASTEXITCODE\n"
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return Run{}, err
	}
	id := kind + "-" + hex.EncodeToString(nonce[:])
	now := time.Now().UTC()
	identity := sha256.Sum256([]byte(kind + "\n" + id + "\n" + strconv.FormatInt(now.UnixNano(), 10)))
	run, err := s.recordBoardRun(Run{ID: id, Identity: hex.EncodeToString(identity[:]), Title: title, Shell: "powershell", Command: script, Cwd: home.Root, State: "ready", CreatedAt: now, ExpiresAt: now.Add(runLifetime), ForMachine: machine})
	if err != nil {
		return Run{}, err
	}
	_, err = s.Store.Queue(Action{ID: "run-" + run.ID, Kind: "run", RunID: run.ID, Generation: run.Identity})
	return run, err
}

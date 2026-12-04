package supervisor

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
// machines on his tailnet, and one at a time. The answer names the run.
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
	run, err := h.Service.machineAddRun(address, input.IsNewHostKey)
	if err != nil {
		apiError(w, http.StatusConflict, err.Error())
		return
	}
	h.Service.notify()
	respond(w, http.StatusOK, struct {
		RunID string `json:"run_id"`
	}{run.ID})
}

// machineAddRun records the add of the machine at address as an item the
// board made and starts it at once, his press being its Run, as a Remote
// access fix starts. It runs this program, the home's build, under this
// board's home, which goblins link add puts on the machine.
func (s *Service) machineAddRun(address fleetlink.Address, isNewHostKey bool) (Run, error) {
	s.runRequests.Lock()
	defer s.runRequests.Unlock()
	if slices.ContainsFunc(s.Store.Snapshot().Runs, func(r Run) bool { return r.MachineAdd != "" && r.State == "running" }) {
		return Run{}, errors.New("A machine is being added already; wait for it to end")
	}
	executable, err := os.Executable()
	if err != nil {
		return Run{}, err
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	add := "& " + quote(executable) + " link add " + quote(address.String())
	if isNewHostKey {
		add += " --new-host-key"
	}
	home := s.Store.Home
	script := "$ErrorActionPreference = 'Stop'\n$env:GOBLINS_HOME = " + quote(home.Root) + "\n$env:GOBLINS_STATE_OVERRIDE = " + quote(home.State) + "\n" + add + "\nexit $LASTEXITCODE\n"
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return Run{}, err
	}
	id := "machine-add-" + hex.EncodeToString(nonce[:])
	now := time.Now().UTC()
	identity := sha256.Sum256([]byte("machine-add\n" + id + "\n" + strconv.FormatInt(now.UnixNano(), 10)))
	run, err := s.recordBoardRun(Run{ID: id, Identity: hex.EncodeToString(identity[:]), Title: "Add " + address.Name() + " to this board", Shell: "powershell", Command: script, Cwd: home.Root, State: "ready", CreatedAt: now, ExpiresAt: now.Add(runLifetime), MachineAdd: address.String()})
	if err != nil {
		return Run{}, err
	}
	_, err = s.Store.Queue(Action{ID: "run-" + run.ID, Kind: "run", RunID: run.ID, Generation: run.Identity})
	return run, err
}

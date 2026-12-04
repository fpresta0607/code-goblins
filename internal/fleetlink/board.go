package fleetlink

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// machinesDir holds one file per machine paired with this board, named by
// the machine's name on the tailnet, and heardDir its last beat, so every
// command on this PC reads how it stands.
const (
	machinesDir = "machines"
	heardDir    = "heard"
)

// reachFor is how long a paired machine counts as connected after its last
// beat: three beats.
const reachFor = 3*beatEvery + 5*time.Second

// clockSkew is how far a call's signing time may be from the board's clock.
const clockSkew = 2 * time.Minute

// maxBody bounds what a call or an answer may carry.
const maxBody = 1 << 20

// The headers that sign a call and an answer.
const (
	machineHeader   = "Goblins-Machine"
	signedAtHeader  = "Goblins-Signed-At"
	signatureHeader = "Goblins-Signature"
)

var (
	errNotOwners = errors.New("this machine is not one of the board owner's own machines online on his tailnet; sign it in to Tailscale with his account, untagged")
	errNotPaired = errors.New("this machine is not paired with the board; run goblins link on the board's PC and goblins join with its link here")
)

// Board is this home's side of its link with the homes that work for it:
// it makes one-use links, pairs a machine that brings one, hears each
// paired machine's beat and hands it the tasks placed on it. Self reads
// this PC on its tailnet.
type Board struct {
	Dir  string
	Self func(ctx context.Context) (remoteaccess.Self, error)
	Now  func() time.Time
	mu   sync.Mutex
}

// heard is a paired machine's last beat.
type heard struct {
	At time.Time `json:"at"`
	Reading
}

// Machine is a home paired to work for this board.
type Machine struct {
	Name    string `json:"name"`
	Key     []byte `json:"key"`
	Address string `json:"address,omitempty"`
}

// Reading is how a home that works for this board stands, which it sends
// with each beat: how many goblins run on it, its free memory, and whether
// its own start check refused the next task waiting for it, which then
// waits for room.
type Reading struct {
	Goblins    int    `json:"goblins"`
	FreeMemory uint64 `json:"free_memory,omitempty"`
	IsFull     bool   `json:"full,omitempty"`
}

// MachineState is how a paired machine stands now: connected, while it beat
// within reachFor, with its last reading, or out_of_reach, and the address
// it was added by, "" for one paired by a link.
type MachineState struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Address string `json:"address,omitempty"`
	Reading
}

type joinCall struct {
	Token string `json:"token"`
	Host  string `json:"host"`
	Key   []byte `json:"key"`
	Proof string `json:"proof"`
}

type joinAnswer struct {
	Name string `json:"name"`
	Host string `json:"host"`
	Key  []byte `json:"key"`
}

func (b *Board) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// ServeHTTP answers a paired home's call, which remoteaccess's gate admits as
// the owner's: join with a link, then each beat signed with its key.
func (b *Board) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "A home calls the board with POST", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "The call is too large", http.StatusRequestEntityTooLarge)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, remoteaccess.LinkPath) {
	case "join":
		b.join(w, r, body)
	case "beat":
		b.beat(w, r, body)
	default:
		http.NotFound(w, r)
	}
}

// join pairs the machine that brings a link this board made, once and
// within LinkLife, and proves it holds the key it names. The owner's
// Tailscale login, which the gate checked, and the link let it in. The name
// it gives must be one of the owner's own machines online on his tailnet:
// that names the machine, but does not prove which one connected.
func (b *Board) join(w http.ResponseWriter, r *http.Request, body []byte) {
	var call joinCall
	if json.Unmarshal(body, &call) != nil || !validName(shortName(call.Host)) || !signedBy(call.Key, call.Proof, "goblins-join", call.Token, call.Host) {
		http.Error(w, "The joining machine did not prove the key it names", http.StatusBadRequest)
		return
	}
	if isReserved(shortName(call.Host)) {
		http.Error(w, fmt.Sprintf("This machine's name, %s, names a place Runs on keeps: rename it on the tailnet first", shortName(call.Host)), http.StatusBadRequest)
		return
	}
	self, err := b.Self(r.Context())
	if err != nil {
		http.Error(w, "The board cannot read its Tailscale: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	if !slices.Contains(self.Peers, call.Host) {
		http.Error(w, errNotOwners.Error(), http.StatusForbidden)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.redeem(call.Token); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	key, err := deviceKey(b.Dir)
	if err == nil {
		err = b.save(Machine{Name: shortName(call.Host), Key: call.Key})
	}
	if err != nil {
		http.Error(w, "The board could not pair it: "+err.Error(), http.StatusInternalServerError)
		return
	}
	answer(w, key, call.Proof, joinAnswer{Name: shortName(self.Host), Host: self.Host, Key: key.Public().(ed25519.PublicKey)})
}

// beat hears how a paired machine stands, hands it the tasks it takes and
// hears how their starts went, and answers with the tasks placed on it.
func (b *Board) beat(w http.ResponseWriter, r *http.Request, body []byte) {
	machine, key, err := b.caller(r, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	var call beatCall
	if json.Unmarshal(body, &call) != nil {
		http.Error(w, "The beat cannot be read", http.StatusBadRequest)
		return
	}
	data, err := json.Marshal(heard{At: b.now().UTC(), Reading: call.Reading})
	if err == nil {
		err = os.MkdirAll(filepath.Join(b.Dir, heardDir), 0o700)
	}
	if err == nil {
		err = fsx.AtomicWriteFile(filepath.Join(b.Dir, heardDir, machine.Name+".json"), data)
	}
	if err != nil {
		http.Error(w, "The board could not keep the beat: "+err.Error(), http.StatusInternalServerError)
		return
	}
	for _, id := range call.Take {
		b.take(machine.Name, id)
	}
	for _, result := range call.Results {
		if err := b.settle(machine.Name, result); err != nil {
			http.Error(w, "The board could not keep how a start went: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	for _, report := range call.Reports {
		if err := b.report(machine.Name, report); err != nil {
			http.Error(w, "The board could not keep how a task stands: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	for _, replied := range call.Replied {
		if err := b.replied(machine.Name, replied); err != nil {
			http.Error(w, "The board could not keep what this machine did with a reply: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}
	placed, err := b.placedOn(machine.Name)
	if err != nil {
		http.Error(w, "The board cannot read the tasks placed on this machine: "+err.Error(), http.StatusInternalServerError)
		return
	}
	answer(w, key, r.Header.Get(signatureHeader), placed)
}

// caller is the paired machine that signed r, with the board's key to
// answer it with.
func (b *Board) caller(r *http.Request, body []byte) (Machine, ed25519.PrivateKey, error) {
	machine, err := b.machine(r.Header.Get(machineHeader))
	if err != nil {
		return Machine{}, nil, err
	}
	at, err := strconv.ParseInt(r.Header.Get(signedAtHeader), 10, 64)
	if err != nil || !signedBy(machine.Key, r.Header.Get(signatureHeader), "goblins-call", r.Method, r.URL.Path, strconv.FormatInt(at, 10), bodyHash(body)) {
		return Machine{}, nil, errNotPaired
	}
	if skew := b.now().Sub(time.Unix(at, 0)); skew > clockSkew || skew < -clockSkew {
		return Machine{}, nil, errors.New("the clocks of this machine and the board differ by more than two minutes; set both to the time from the internet")
	}
	key, err := deviceKey(b.Dir)
	return machine, key, err
}

// answer sends value signed with the board's key for the call whose
// signature asked is, so it answers that call alone.
func answer(w http.ResponseWriter, key ed25519.PrivateKey, asked string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(signatureHeader, sign(key, "goblins-answer", asked, bodyHash(data)))
	_, _ = w.Write(data)
}

func (b *Board) save(machine Machine) error {
	data, err := json.Marshal(machine)
	if err != nil {
		return err
	}
	dir := filepath.Join(b.Dir, machinesDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsx.AtomicWriteFile(filepath.Join(dir, machine.Name+".json"), data)
}

func (b *Board) machine(name string) (Machine, error) {
	if !validName(name) {
		return Machine{}, errNotPaired
	}
	data, err := fsx.ReadFile(filepath.Join(b.Dir, machinesDir, name+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return Machine{}, errNotPaired
	}
	if err != nil {
		return Machine{}, err
	}
	var machine Machine
	if err := json.Unmarshal(data, &machine); err != nil || machine.Name != name {
		return Machine{}, fmt.Errorf("the record of the paired machine %s cannot be read; run goblins link remove %s and pair it again", name, name)
	}
	return machine, nil
}

// Machines lists each paired machine by name and how it stands now.
func (b *Board) Machines() ([]MachineState, error) {
	entries, err := os.ReadDir(filepath.Join(b.Dir, machinesDir))
	if errors.Is(err, os.ErrNotExist) {
		return []MachineState{}, nil
	}
	if err != nil {
		return nil, err
	}
	machines := []MachineState{}
	for _, entry := range entries {
		name, isRecord := strings.CutSuffix(entry.Name(), ".json")
		if !isRecord || !validName(name) {
			continue
		}
		// A record removed since the folder was read is a machine that left.
		// One that cannot be read is listed by its name alone, with no
		// address to reach it by: acting on it says how to pair it again.
		record, err := b.machine(name)
		if errors.Is(err, errNotPaired) {
			continue
		}
		state := MachineState{Name: name, State: "out_of_reach", Address: record.Address}
		data, err := fsx.ReadFile(filepath.Join(b.Dir, heardDir, name+".json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		var last heard
		if err == nil && json.Unmarshal(data, &last) == nil && b.now().Sub(last.At) < reachFor {
			state.State, state.Reading = "connected", last.Reading
		}
		machines = append(machines, state)
	}
	return machines, nil
}

// Remove cuts a paired machine off: the board refuses its next call.
func (b *Board) Remove(name string) error {
	if !validName(name) {
		return fmt.Errorf("no machine named %q is paired with this board", name)
	}
	err := os.Remove(filepath.Join(b.Dir, machinesDir, name+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no machine named %q is paired with this board", name)
	}
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(b.Dir, heardDir, name+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// shortName is a machine's name on its tailnet, the first label of its
// MagicDNS name.
func shortName(host string) string {
	name, _, _ := strings.Cut(host, ".")
	return name
}

// validName reports whether name can be a machine's name on a tailnet, and
// so a file's name in machinesDir.
func validName(name string) bool {
	if name == "" || len(name) > 63 || strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		return false
	}
	for _, r := range name {
		if r != '-' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// Package fleetjob keeps every process the fleet starts in one Windows job
// object for each home, which ends them all when its owner ends without
// letting go of them first: a crash or Task Manager's End task. goblins
// stop and an update let go of them, so the fleet runs on (Owner.Release).
//
// The supervisor owns the fleet (Own): it makes the home's job, joins it and
// holds the only handle to it for as long as it runs, and the job ends every
// process in it when that handle closes. The job forbids breaking away, so
// a process that asks to leave a job inside it, as a goblin's host asks to
// leave the terminal that launched it and the MSYS runtime asks for what Git
// Bash starts, leaves only that inner job and stays in the fleet's. A host
// launched from outside the fleet, as the CEO's from the Overlord's own
// terminal, joins it before it runs (Join). An update holds the job between
// the supervisor it stops and the one it starts (Hold), so an update ends
// nothing.
package fleetjob

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// ErrNoFleet says no fleet runs for the home: no supervisor owns its job.
var ErrNoFleet = errors.New("fleetjob: no fleet runs for this home")

// Name is the name of the job of the home whose state folder is stateDir, in
// this sign-in's namespace, so a scratch home's fleet is never the home's.
func Name(stateDir string) string {
	folder, err := filepath.Abs(stateDir)
	if err != nil {
		folder = stateDir
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(folder))))
	return `Local\goblins-fleet-` + hex.EncodeToString(sum[:16])
}

// Record is what the home keeps of its fleet: whether its owner let it go
// (Owner.Release) before it ended, as a supervisor that stops does. An owner
// that ended without letting it go ended every process in it.
type Record struct {
	IsReleased bool `json:"released"`
}

func recordPath(stateDir string) string {
	return filepath.Join(stateDir, "fleet.json")
}

func readRecord(stateDir string) (Record, error) {
	data, err := fsx.ReadFile(recordPath(stateDir))
	if err != nil {
		return Record{}, err
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return Record{}, err
	}
	return record, nil
}

func writeRecord(stateDir string, record Record) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(recordPath(stateDir), data)
}

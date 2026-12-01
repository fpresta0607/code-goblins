package host

import (
	"errors"

	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// EndOutsideFleet ends each goblin terminal host of the home whose state
// folder is stateDir that runs outside its fleet's job, with every process
// under it, by the host's record, for a quit once the job's own processes
// ended: a host a supervisor stopped before this one left running, in the
// job that supervisor held, which no later fleet can take in, and a host that
// could not join. It returns those it ended (proc.EndTree).
func EndOutsideFleet(stateDir string) ([]proc.Entry, error) {
	ids, err := RecordIDs(stateDir)
	if err != nil {
		return nil, err
	}
	var ended []proc.Entry
	var failed error
	for _, id := range ids {
		record, err := ReadRecord(stateDir, id)
		if err != nil || !Running(record) {
			continue
		}
		if isMember, err := fleetjob.Contains(stateDir, record.HostPID); err == nil && isMember {
			continue
		}
		tree, _, err := proc.ProcessTree(record.HostPID)
		if err != nil || tree[0].Start.After(record.Started) {
			continue
		}
		hostEnded, err := proc.EndTree(tree)
		ended = append(ended, hostEnded...)
		failed = errors.Join(failed, err)
	}
	return ended, failed
}

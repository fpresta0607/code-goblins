package host

import (
	"errors"
	"fmt"
	"os"

	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// OutsideFleet reads each goblin terminal host of the home whose state
// folder is stateDir that runs outside its fleet's job, with every process
// under it, by the host's record, for a quit to end once the job's own
// processes ended (proc.EndTree): a host a supervisor stopped before this one
// left running, in the job that supervisor held, which no later fleet can
// take in, and a host that could not join. It returns each such tree, host
// first, and says in plain words each host it leaves running, since its
// record or its processes could not be read.
func OutsideFleet(stateDir string) ([][]proc.ServiceProcess, []string, error) {
	ids, err := RecordIDs(stateDir)
	if err != nil {
		return nil, nil, err
	}
	var trees [][]proc.ServiceProcess
	var left []string
	for _, id := range ids {
		record, err := ReadRecord(stateDir, id)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			left = append(left, "The goblin host "+id+" may still run, since its record could not be read: "+err.Error()+".")
			continue
		}
		if !Running(record) {
			continue
		}
		if isMember, err := fleetjob.Contains(stateDir, record.HostPID); err == nil && isMember {
			continue
		}
		tree, _, err := proc.ProcessTree(record.HostPID)
		if err != nil {
			if Running(record) {
				left = append(left, fmt.Sprintf("The goblin host %s (pid %d) was left running, since its processes could not be read: %v.", id, record.HostPID, err))
			}
			continue
		}
		if tree[0].Start.After(record.Started) {
			continue
		}
		trees = append(trees, tree)
	}
	return trees, left, nil
}

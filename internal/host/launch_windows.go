package host

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/priority"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// startHost starts the host with a hidden console of its own, so nothing the
// host runs opens a window, in its own process group, one class above the
// work from its start, which the launch waits on, and out of this process's
// job: a host launched in a terminal outlives that terminal. Where the job
// forbids breaking away, the host starts inside it instead and is contained.
// Before it runs it joins the fleet of the home whose state folder is
// stateDir (fleetjob.Join), so it ends with the fleet's owner, the
// supervisor, however that ends. A host the fleet's own processes launch is
// in it already, since leaving a terminal's job leaves it in the fleet's. A
// host launched from a terminal of the Overlord's own, as the CEO's, joins
// it here. A host that cannot join says why in its log and runs all the
// same, outside the fleet, as every host ran before there was one. A run
// item's terminal is launched for the run's own folder, which no fleet is
// named for, so it joins none here and stays in the fleet's job, as every
// host the supervisor launches does.
func startHost(log *os.File, stateDir, name string, args, env []string) (*exec.Cmd, bool, error) {
	start := func(flags uint32) (*exec.Cmd, error) {
		cmd := execx.Command(name, args...)
		cmd.Env = env
		cmd.Stdout, cmd.Stderr = log, log
		cmd.SysProcAttr.CreationFlags |= flags | windows.CREATE_SUSPENDED
		if err := cmd.Start(); err != nil {
			return cmd, err
		}
		if err := fleetjob.Join(stateDir, cmd.Process.Pid, time.Time{}); err != nil && !errors.Is(err, fleetjob.ErrNoFleet) {
			fmt.Fprintf(log, "%s host: pid %d is not in the fleet's job, so it does not end with the supervisor: %v\n", time.Now().UTC().Format(time.RFC3339Nano), cmd.Process.Pid, err)
		}
		if err := proc.Resume(cmd.Process.Pid); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, fmt.Errorf("let the host run: %w", err)
		}
		return cmd, nil
	}
	flags := uint32(windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP) | priority.StartAboveTheWork()
	cmd, err := start(flags | windows.CREATE_BREAKAWAY_FROM_JOB)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return cmd, false, err
	}
	fmt.Fprintf(log, "%s host: cannot break away from the job of the process that launched it (pid %d), so this host runs inside that job and ends when it closes\n", time.Now().UTC().Format(time.RFC3339Nano), os.Getpid())
	cmd, err = start(flags)
	return cmd, true, err
}

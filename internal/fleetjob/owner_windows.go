package fleetjob

import (
	"context"
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/proc"
)

// Owner is the fleet's job as its owner holds it, for as long as the owner
// runs: the end of the owner closes the job, which ends every process in it.
type Owner struct {
	job windows.Handle
	// own is the owner's job inside the fleet's, which lets a process the
	// owner starts break away from it, into the fleet's job alone.
	own      windows.Handle
	stateDir string
	// isAfterEnd is a fleet made after the one before it ended with every
	// process in it.
	isAfterEnd bool
}

// Own makes this process the owner of the fleet of the home whose state
// folder is stateDir: it opens the home's job, or makes it when no fleet
// runs, sets it to end every process in it when its last handle closes and
// to let none break away, joins it, and holds it until this process ends.
// Within it this process runs in a job of its own that lets a process break
// away, so a program it starts that asks to leave the job it was started in,
// as a goblin's host asks, leaves that job alone and stays in the fleet's,
// where a job that forbids leaving would refuse its start. A fleet made here
// says whether the one before it ended with every process in it (IsAfterEnd).
func Own(stateDir string) (*Owner, error) {
	name, err := windows.UTF16PtrFromString(Name(stateDir))
	if err != nil {
		return nil, err
	}
	handle, _, lastErr := procCreateJobObjectW.Call(0, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		return nil, fmt.Errorf("fleetjob: make the fleet's job: %w", lastErr)
	}
	owner := &Owner{job: windows.Handle(handle), stateDir: stateDir}
	isMade := !errors.Is(lastErr, windows.ERROR_ALREADY_EXISTS)
	if err := owner.take(isMade); err != nil {
		// This process may have joined the job before the failure, and the
		// close of the handle it holds must not end it and the fleet.
		err = errors.Join(err, proc.KeepJobOnClose(owner.job))
		windows.CloseHandle(owner.job)
		if owner.own != 0 {
			windows.CloseHandle(owner.own)
		}
		return nil, err
	}
	return owner, nil
}

// take sets the fleet's job's limits, joins it and the owner's own job in
// it, and records the fleet as held. A fleet made here, isMade, follows an
// end of the one before where that one's owner did not let it go.
func (o *Owner) take(isMade bool) error {
	// An update that rolled back to a build with no fleet left the job
	// keeping its processes when it closes (Held.Release), so an owner arms
	// it again.
	if err := arm(o.job); err != nil {
		return err
	}
	if err := join(o.job, windows.CurrentProcess()); err != nil {
		return fmt.Errorf("fleetjob: join the fleet's job: %w", err)
	}
	own, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("fleetjob: make the owner's own job: %w", err)
	}
	o.own = own
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if err := proc.SetJobInformation(own, windows.JobObjectExtendedLimitInformation, unsafe.Pointer(&limits), unsafe.Sizeof(limits)); err != nil {
		return fmt.Errorf("fleetjob: let a process break away from the owner's own job: %w", err)
	}
	if err := windows.AssignProcessToJobObject(own, windows.CurrentProcess()); err != nil {
		return fmt.Errorf("fleetjob: join the owner's own job: %w", err)
	}
	prior, err := readRecord(o.stateDir)
	o.isAfterEnd = isMade && err == nil && !prior.IsReleased
	return writeRecord(o.stateDir, Record{})
}

// IsAfterEnd says whether the fleet before this one ended with every process
// in it, as Task Manager's End task or a crash of its owner ends it, so no
// terminal of it runs. A fleet an update took over, one after a stop that
// let it go, and the first fleet of a home are not.
func (o *Owner) IsAfterEnd() bool { return o.isAfterEnd }

// Members are the live processes in the fleet's job, the owner among them,
// sorted by pid.
func (o *Owner) Members() ([]proc.Entry, error) {
	return proc.JobMembers(o.job)
}

// EndOthers ends every process in the fleet's job but the owner, until none
// is left or ctx ends, and returns those it ended (proc.EndJobBut).
func (o *Owner) EndOthers(ctx context.Context) ([]proc.Entry, error) {
	return proc.EndJobBut(ctx, o.job, os.Getpid())
}

// Release leaves every process in the fleet's job running when the owner
// ends, for a supervisor that stops, as goblins stop and an update stop it:
// the fleet runs on, as before there was a fleet, and the next owner arms
// the job again while an update holds it (Hold).
func (o *Owner) Release() error {
	if err := proc.KeepJobOnClose(o.job); err != nil {
		return err
	}
	return writeRecord(o.stateDir, Record{IsReleased: true})
}

package fleetjob

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/proc"
)

var (
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procCreateJobObjectW = kernel32.NewProc("CreateJobObjectW")
	procOpenJobObjectW   = kernel32.NewProc("OpenJobObjectW")
	procIsProcessInJob   = kernel32.NewProc("IsProcessInJob")
)

// Access rights to a job and to a process that joins one or is asked about.
const (
	jobObjectAssign       = 0x0001
	jobObjectSetLimits    = 0x0002
	jobObjectQuery        = 0x0004
	jobObjectTerminate    = 0x0008
	processJoinAccess     = windows.PROCESS_SET_QUOTA | windows.PROCESS_TERMINATE | windows.PROCESS_QUERY_LIMITED_INFORMATION
	processQueryJobAccess = windows.PROCESS_QUERY_LIMITED_INFORMATION
)

// Join puts process pid, which started at started, in the fleet of the home
// whose state folder is stateDir, and everything it starts after with it. A
// process that started at another time has pid now and stays out. A zero
// started joins the process pid names, for a process the caller holds open,
// which no other can take the pid of. A process in the fleet already stays.
// With no fleet running it returns ErrNoFleet. A process held in a job that
// cannot hold the fleet's, as one a terminal of the Overlord's own keeps
// from breaking away is, cannot join, and the error says so.
func Join(stateDir string, pid int, started time.Time) error {
	job, err := open(stateDir, jobObjectAssign|jobObjectQuery)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	process, err := windows.OpenProcess(processJoinAccess, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("fleetjob: open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(process)
	if !started.IsZero() {
		var creation, exit, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(process, &creation, &exit, &kernel, &user); err != nil {
			return fmt.Errorf("fleetjob: read when process %d started: %w", pid, err)
		}
		if !time.Unix(0, creation.Nanoseconds()).Equal(started) {
			return fmt.Errorf("fleetjob: pid %d names a process that started after the one asked to join", pid)
		}
	}
	if err := join(job, process); err != nil {
		return fmt.Errorf("fleetjob: process %d joins the fleet's job: %w", pid, err)
	}
	return nil
}

// Contains says whether process pid runs in the fleet of the home whose
// state folder is stateDir. With no fleet running it returns ErrNoFleet.
func Contains(stateDir string, pid int) (bool, error) {
	job, err := open(stateDir, jobObjectQuery)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(job)
	process, err := windows.OpenProcess(processQueryJobAccess, false, uint32(pid))
	if err != nil {
		return false, fmt.Errorf("fleetjob: open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(process)
	return isIn(job, process)
}

// Held is the fleet's job held open by a process that does not own the
// fleet, so the job outlives its owner while it is held.
type Held struct {
	job      windows.Handle
	stateDir string
}

// Hold holds the fleet of the home whose state folder is stateDir, for an
// update that stops one supervisor and starts the next: while it is held,
// the end of the supervisor that owns it ends nothing. With no fleet running
// it returns ErrNoFleet.
func Hold(stateDir string) (*Held, error) {
	job, err := open(stateDir, jobObjectAssign|jobObjectSetLimits|jobObjectQuery|jobObjectTerminate)
	if err != nil {
		return nil, err
	}
	return &Held{job: job, stateDir: stateDir}, nil
}

// Release stops the held job from ending its processes when its last handle
// closes, for an update that leaves no supervisor holding it, as one that
// rolls back to a build with no fleet: what runs is left running, as before
// there was a fleet. The next owner arms it again.
func (h *Held) Release() error {
	if err := proc.KeepJobOnClose(h.job); err != nil {
		return err
	}
	return writeRecord(h.stateDir, Record{IsReleased: true})
}

// Arm sets the held job to end its processes when its last handle closes
// again, for an update or a forced stop that released it (Release) and then
// could not end the supervisor, which keeps the fleet.
func (h *Held) Arm() error {
	if err := arm(h.job); err != nil {
		return err
	}
	return writeRecord(h.stateDir, Record{})
}

// Close lets go of the held job. Once no owner holds it either, it ends
// every process in it, unless it was released.
func (h *Held) Close() {
	windows.CloseHandle(h.job)
}

// open opens the home's fleet job with access, or returns ErrNoFleet when
// none runs.
func open(stateDir string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(Name(stateDir))
	if err != nil {
		return 0, err
	}
	handle, _, lastErr := procOpenJobObjectW.Call(uintptr(access), 0, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		if errors.Is(lastErr, windows.ERROR_FILE_NOT_FOUND) {
			return 0, ErrNoFleet
		}
		return 0, fmt.Errorf("fleetjob: open the fleet's job: %w", lastErr)
	}
	return windows.Handle(handle), nil
}

// arm sets job to end every process in it when its last handle closes and
// to let none break away.
func arm(job windows.Handle) error {
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if err := proc.SetJobInformation(job, windows.JobObjectExtendedLimitInformation, unsafe.Pointer(&limits), unsafe.Sizeof(limits)); err != nil {
		return fmt.Errorf("fleetjob: set the fleet's job to end its processes when it closes: %w", err)
	}
	return nil
}

// join puts process in job unless it is in it already.
func join(job, process windows.Handle) error {
	isMember, err := isIn(job, process)
	if err != nil || isMember {
		return err
	}
	return windows.AssignProcessToJobObject(job, process)
}

// isIn says whether process runs in job.
func isIn(job, process windows.Handle) (bool, error) {
	var isMember int32
	if ok, _, err := procIsProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&isMember))); ok == 0 {
		return false, fmt.Errorf("fleetjob: read whether a process runs in the fleet's job: %w", err)
	}
	return isMember != 0, nil
}

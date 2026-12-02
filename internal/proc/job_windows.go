package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/awake"
)

// Access rights, information classes and layouts used to read the job
// objects another process holds open.
const (
	processDupHandle            = 0x0040
	jobObjectQuery              = 0x0004
	jobObjectSetAttributes      = 0x0002
	jobObjectTerminate          = 0x0008
	systemExtendedHandleInfo    = 64
	jobObjectBasicProcessIDList = 3
	statusInfoLengthMismatch    = 0xC0000004
	errorMoreData               = 234
	// stillActive is the exit status of a process that has none yet.
	stillActive = 259
	// handleTableHeader is SYSTEM_HANDLE_INFORMATION_EX's two pointers, and
	// handleEntrySize its SYSTEM_HANDLE_TABLE_ENTRY_INFO_EX on 64-bit Windows:
	// UniqueProcessId at +8, HandleValue at +16 and ObjectTypeIndex at +30.
	handleTableHeader = 16
	handleEntrySize   = 40
	// maxHandleTable bounds the copy of the system handle table.
	maxHandleTable = 256 << 20
)

var (
	ntQuerySystemInformation      = ntdll.NewProc("NtQuerySystemInformation")
	procCreateJobObjectW          = kernel32.NewProc("CreateJobObjectW")
	procQueryInformationJobObject = kernel32.NewProc("QueryInformationJobObject")
	procSetInformationJobObject   = kernel32.NewProc("SetInformationJobObject")
	procIsProcessInJob            = kernel32.NewProc("IsProcessInJob")
)

// QueryJobInformation reads one class of job's information into the size
// bytes at information, and SetJobInformation sets that class from them. A
// job query or set goes through them, never through
// windows.QueryInformationJobObject or windows.SetInformationJobObject, which
// take the buffer as a bare uintptr: a buffer their caller declares stays on
// the stack, and a stack that grows or shrinks on the way to the system call
// moves it, so Windows reads or writes where the buffer had been. A query
// then reads nothing (issue 1060), and a set hands Windows whatever is left
// there (issue 1110). These call through LazyProc.Call, whose pointer
// arguments the compiler keeps on the heap (go:uintptrescapes).
func QueryJobInformation(job windows.Handle, class uint32, information unsafe.Pointer, size uintptr) error {
	if ok, _, err := procQueryInformationJobObject.Call(uintptr(job), uintptr(class), uintptr(information), size, 0); ok == 0 {
		return err
	}
	return nil
}

// SetJobInformation sets one class of job's information from the size bytes
// at information, as QueryJobInformation says.
func SetJobInformation(job windows.Handle, class uint32, information unsafe.Pointer, size uintptr) error {
	if ok, _, err := procSetInformationJobObject.Call(uintptr(job), uintptr(class), uintptr(information), size); ok == 0 {
		return err
	}
	return nil
}

// JobProcesses returns the live processes in the job objects holderPID holds
// open. Windows PowerShell's Start-Process -Wait puts the process it starts
// in a job and waits until the job is empty, and every descendant joins that
// job, even one whose parent has exited, so these are exactly the processes a
// shell blocked in that wait is waiting on. A job holderPID itself runs in is
// not one it waits on, so it is skipped. Entries are sorted by pid.
func JobProcesses(holderPID int) ([]Entry, error) {
	held, err := holdJobs(holderPID, jobObjectQuery)
	if err != nil {
		return nil, err
	}
	defer held.Close()
	return held.Processes()
}

// CustodyJobProcesses refuses a partial listing, since a terminal close can
// terminate a job member even when this process cannot inspect it. It judges
// the one list its members came from. A list taken later also names what
// started since, which is no process it failed to inspect: a terminal's shim
// starts the harness just after the terminal records itself, and that live
// process was refused as one it could not inspect (issue 1644). A process
// that joins after the list is one no read of the job can speak for, as one
// that joins after this returns is.
func CustodyJobProcesses(holderPID int) ([]Entry, error) {
	held, err := holdJobs(holderPID, jobObjectQuery)
	if err != nil {
		return nil, err
	}
	defer held.Close()
	members, unread, unlisted, err := readJobEntries(held.jobs)
	if err != nil {
		return nil, err
	}
	if err := checkCustodyJobListing(unread, unlisted); err != nil {
		return nil, err
	}
	return members, nil
}

func checkCustodyJobListing(unread []uint32, unlisted uint32) error {
	if unlisted != 0 {
		return fmt.Errorf("the terminal job has %d unlisted processes; wait for them to exit", unlisted)
	}
	if len(unread) != 0 {
		return fmt.Errorf("cannot inspect terminal job process %d; wait for it to exit or restore process access", unread[0])
	}
	return nil
}

// HeldJobs are the job objects a process held open, held open by this
// process too. A job lives while a handle to it is open, so its processes
// can still be listed and ended through these once the process that made it
// has ended, when nothing can reach the job through that process any more.
// While they are held, the end of that process is no longer the close of a
// job's last handle, so a job that ends its processes on that close ends
// them at Close instead.
type HeldJobs struct {
	jobs []syscall.Handle
}

// HoldJobs holds every job object holderPID holds open, but a job holderPID
// itself runs in. The caller closes them.
func HoldJobs(holderPID int) (*HeldJobs, error) {
	return holdJobs(holderPID, jobObjectQuery|jobObjectSetAttributes|jobObjectTerminate)
}

func holdJobs(holderPID int, access uint32) (*HeldJobs, error) {
	jobs, err := heldJobs(holderPID, access)
	if err != nil {
		return nil, err
	}
	held := &HeldJobs{}
	for index, job := range jobs {
		ids, _, err := JobProcessIDs(job)
		if err != nil {
			held.Close()
			closeAll(jobs[index:])
			return nil, err
		}
		if slices.Contains(ids, uint32(holderPID)) {
			syscall.CloseHandle(job)
			continue
		}
		held.jobs = append(held.jobs, job)
	}
	return held, nil
}

// Processes returns the live processes in the held jobs, sorted by pid.
func (h *HeldJobs) Processes() ([]Entry, error) {
	return jobEntries(h.jobs)
}

// jobEntries returns the live processes in jobs, sorted by pid: those the
// jobs list, and those Windows still holds in one of them but lists no
// more, as it lists no process that a job nested in one of them is ending
// (JobProcessIDs). Only the machine's processes name those, so each that is
// in one of the jobs and has not ended is one of them. The jobs are read
// before the machine's processes, so a process that joined one just before
// has its name.
func jobEntries(jobs []syscall.Handle) ([]Entry, error) {
	entries, _, _, err := readJobEntries(jobs)
	return entries, err
}

// readJobEntries is jobEntries, and also says what that one read could not
// show: the listed processes still there that it could not inspect, and how
// many more the jobs count than they list.
func readJobEntries(jobs []syscall.Handle) (jobbed []Entry, unread []uint32, unlisted uint32, err error) {
	held := make([][]uint32, len(jobs))
	listed := map[uint32]bool{}
	for index, job := range jobs {
		ids, beyond, err := JobProcessIDs(job)
		if err != nil {
			return nil, nil, 0, err
		}
		held[index] = ids
		unlisted += beyond
		for _, id := range ids {
			listed[id] = true
		}
	}
	processes, err := snapshotProcesses()
	if err != nil {
		return nil, nil, 0, err
	}
	seen := map[uint32]bool{}
	for index, job := range jobs {
		for _, id := range held[index] {
			if seen[id] {
				continue
			}
			start, isMember, err := jobProcessStart(job, id)
			if err != nil {
				unread = append(unread, id)
				continue
			}
			if !isMember {
				continue
			}
			seen[id] = true
			jobbed = append(jobbed, Entry{PID: int(id), ParentPID: int(processes[id].parentPID), ExeBase: processes[id].exeBase, Start: start})
		}
	}
	for id, process := range processes {
		if listed[id] {
			continue
		}
		if start, isMember := unlistedProcessStart(jobs, id); isMember {
			jobbed = append(jobbed, Entry{PID: int(id), ParentPID: int(process.parentPID), ExeBase: process.exeBase, Start: start})
		}
	}
	sort.Slice(jobbed, func(i, j int) bool { return jobbed[i].PID < jobbed[j].PID })
	return jobbed, unread, unlisted, nil
}

// unlistedProcessStart reports when process id started if it is in one of
// jobs and has not ended. Like jobProcessStart it reads membership and birth
// through one handle, so a reused pid never names another process.
func unlistedProcessStart(jobs []syscall.Handle, id uint32) (time.Time, bool) {
	process, err := syscall.OpenProcess(processQueryLimitedInformation|syscall.SYNCHRONIZE, false, id)
	if err != nil {
		return time.Time{}, false
	}
	defer syscall.CloseHandle(process)
	if event, err := syscall.WaitForSingleObject(process, 0); err != nil || event != syscall.WAIT_TIMEOUT {
		return time.Time{}, false
	}
	for _, job := range jobs {
		var isMember int32
		if ok, _, _ := procIsProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&isMember))); ok == 0 || isMember == 0 {
			continue
		}
		var creation, exit, kernel, user syscall.Filetime
		if err := syscall.GetProcessTimes(process, &creation, &exit, &kernel, &user); err != nil {
			return time.Time{}, false
		}
		return time.Unix(0, creation.Nanoseconds()).UTC(), true
	}
	return time.Time{}, false
}

// KeepOnClose stops the held jobs from ending their processes when their
// last handle closes, so a machine service left in one outlives it.
func (h *HeldJobs) KeepOnClose() error {
	for _, job := range h.jobs {
		if err := KeepJobOnClose(windows.Handle(job)); err != nil {
			return fmt.Errorf("proc: a held job: %w", err)
		}
	}
	return nil
}

// End ends every process in the held jobs at once.
func (h *HeldJobs) End() error {
	var failures error
	for _, job := range h.jobs {
		if err := windows.TerminateJobObject(windows.Handle(job), 1); err != nil {
			failures = errors.Join(failures, fmt.Errorf("proc: end a held job: %w", err))
		}
	}
	return failures
}

// Close lets go of the held jobs.
func (h *HeldJobs) Close() {
	closeAll(h.jobs)
	h.jobs = nil
}

// KeepJobOnClose stops job from ending its processes when its last handle
// closes, keeping its other limits.
func KeepJobOnClose(job windows.Handle) error {
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := QueryJobInformation(job, windows.JobObjectExtendedLimitInformation, unsafe.Pointer(&limits), unsafe.Sizeof(limits)); err != nil {
		return fmt.Errorf("read the job's limits: %w", err)
	}
	if limits.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
		return nil
	}
	limits.BasicLimitInformation.LimitFlags &^= windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if err := SetJobInformation(job, windows.JobObjectExtendedLimitInformation, unsafe.Pointer(&limits), unsafe.Sizeof(limits)); err != nil {
		return fmt.Errorf("keep the job's processes when it closes: %w", err)
	}
	return nil
}

// endJobFor bounds how long EndJob keeps ending a job's processes one by one
// while a machine service is spared.
const endJobFor = 5 * time.Second

// EndJob ends every process in job, as TerminateJobObject does, except a
// machine service started in it and what runs under it there
// (RunningServicesAmong): Docker Desktop or the no-mistakes daemon a goblin
// started serves the whole machine, and the end of what started it must not
// end it. With one there, the rest are ended one by one until none is left,
// one Windows no longer lists included (jobEntries), within endJobFor or
// ctx's deadline. It returns the processes the job held as it ended them,
// and the services it spared with what runs under them, each sorted by pid,
// and an end that fails beside a service still returns the services. An end
// whose bound runs out also names the members it could not read, which it can
// neither end nor see exit (issue 1898). A job that ends its processes when
// its last handle closes still does: its caller stops that (KeepJobOnClose)
// once the service is to outlive the job, so a caller that dies first still
// ends the rest.
func EndJob(ctx context.Context, job windows.Handle) (ended, spared []Entry, err error) {
	members, unread, _, err := readJobEntries([]syscall.Handle{syscall.Handle(job)})
	if err != nil {
		return nil, nil, errors.Join(err, windows.TerminateJobObject(job, 1))
	}
	services, err := RunningServicesAmong(members)
	if err != nil {
		return members, nil, errors.Join(err, windows.TerminateJobObject(job, 1))
	}
	if !slices.ContainsFunc(members, func(member Entry) bool { return services[member.PID] != NoService }) {
		if err := windows.TerminateJobObject(job, 1); err != nil {
			return nil, nil, fmt.Errorf("proc: end a job: %w", err)
		}
		return members, nil, nil
	}
	ended, spared, err = endEachBut(ctx, job, members, unread, services)
	sort.Slice(ended, func(i, j int) bool { return ended[i].PID < ended[j].PID })
	return ended, spared, err
}

// endEachBut ends job's processes one by one, members as they were last
// read, but the machine services and what runs under them, until none else
// is left, within endJobFor or ctx's deadline, and returns the processes it
// ended and the services it spared. A failure returns the services last
// seen with it, and a bound that runs out names the members the last read
// could not read (unread). It reads the job again only once each process it
// ended has exited: on a machine whose cores other work fills, those exits take a
// while, and each read of the machine's processes can take seconds, so a
// read begun before they were done found them still there and the next
// began past the bound, which then named them as outliving it (issue 1275).
func endEachBut(ctx context.Context, job windows.Handle, members []Entry, unread []uint32, services map[int]Service) (ended, spared []Entry, err error) {
	ctx, cancel := awake.WithTimeout(ctx, endJobFor)
	defer cancel()
	seen := servicesIn(members, services)
	for {
		var rest []int
		var exits []windows.Handle
		for _, member := range members {
			if services[member.PID] != NoService {
				continue
			}
			if process, isEnded := endJobMember(job, member); isEnded {
				exits = append(exits, process)
				if !slices.Contains(ended, member) {
					ended = append(ended, member)
				}
			}
			rest = append(rest, member.PID)
		}
		if len(rest) == 0 {
			return ended, members, nil
		}
		// While a member it could not end is left, or an exit it asked for
		// is not done, it reads again until the bound ends.
		if hasEachExited := awaitExits(ctx, exits); !hasEachExited || len(exits) < len(rest) {
			select {
			case <-ctx.Done():
				return ended, seen, fmt.Errorf("proc: the job's processes %v outlived it, and it could not read %v, beside the machine services it keeps running: %w", rest, unread, ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
		if members, unread, _, err = readJobEntries([]syscall.Handle{syscall.Handle(job)}); err != nil {
			return ended, seen, err
		}
		if services, err = RunningServicesAmong(members); err != nil {
			return ended, seen, err
		}
		seen = servicesIn(members, services)
	}
}

// JobMembers returns the live processes in job, sorted by pid, with those
// Windows holds in it but lists no more (jobEntries).
func JobMembers(job windows.Handle) ([]Entry, error) {
	return jobEntries([]syscall.Handle{syscall.Handle(job)})
}

// EndJobBut ends every process in job but keep, a machine service among
// them, one by one until none else is left or ctx ends, and returns those it
// ended, sorted by pid. Each is ended only while it is still in job and is
// still the process that started when its member did, so a reused pid never
// ends another process. A process that joins the job meanwhile is ended with
// the rest. An end that runs out of time names what is left.
func EndJobBut(ctx context.Context, job windows.Handle, keep int) ([]Entry, error) {
	var ended []Entry
	for {
		members, unread, _, err := readJobEntries([]syscall.Handle{syscall.Handle(job)})
		if err != nil {
			return ended, err
		}
		var rest []int
		var exits []windows.Handle
		for _, member := range members {
			if member.PID == keep {
				continue
			}
			rest = append(rest, member.PID)
			if process, isEnded := endJobMember(job, member); isEnded {
				exits = append(exits, process)
				if !slices.Contains(ended, member) {
					ended = append(ended, member)
				}
			}
		}
		if len(rest) == 0 && len(unread) == 0 {
			sort.Slice(ended, func(i, j int) bool { return ended[i].PID < ended[j].PID })
			return ended, nil
		}
		if hasEachExited := awaitExits(ctx, exits); !hasEachExited || len(exits) < len(rest) || len(unread) > 0 {
			select {
			case <-ctx.Done():
				sort.Slice(ended, func(i, j int) bool { return ended[i].PID < ended[j].PID })
				return ended, fmt.Errorf("proc: the job's processes %v outlived the end, and it could not read %v: %w", rest, unread, ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}

// servicesIn are the members services names as a machine service or as
// running under one.
func servicesIn(members []Entry, services map[int]Service) []Entry {
	var kept []Entry
	for _, member := range members {
		if services[member.PID] != NoService {
			kept = append(kept, member)
		}
	}
	return kept
}

// endJobMember ends member if it is still in job and still the process that
// started when member did, so a reused ID never ends another process, and
// reports whether it ended it, with the process to wait on for its exit,
// which the caller closes.
func endJobMember(job windows.Handle, member Entry) (windows.Handle, bool) {
	process, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(member.PID))
	if err != nil {
		return 0, false
	}
	var isMember int32
	var creation, exit, kernel, user windows.Filetime
	if ok, _, _ := procIsProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&isMember))); ok == 0 || isMember == 0 ||
		windows.GetProcessTimes(process, &creation, &exit, &kernel, &user) != nil || !time.Unix(0, creation.Nanoseconds()).UTC().Equal(member.Start) ||
		terminateMember(process) != nil {
		windows.CloseHandle(process)
		return 0, false
	}
	return process, true
}

// awaitExits waits until each of processes has exited or ctx has ended,
// closes them, and reports whether each has exited.
func awaitExits(ctx context.Context, processes []windows.Handle) bool {
	hasEachExited := true
	for _, process := range processes {
		event, err := windows.WaitForSingleObject(process, 0)
		for err == nil && event == uint32(windows.WAIT_TIMEOUT) && ctx.Err() == nil {
			event, err = windows.WaitForSingleObject(process, 50)
		}
		hasEachExited = hasEachExited && err == nil && event == windows.WAIT_OBJECT_0
		windows.CloseHandle(process)
	}
	return hasEachExited
}

// terminateMember ends a job's member by its handle. A test stands in for it.
var terminateMember = func(process windows.Handle) error {
	return windows.TerminateProcess(process, 1)
}

// endingWait is how long a holder that refused a handle is given to show an
// exit status. A holder that is ending and one Windows protects refuse a
// handle in the same way, and only the first gets a status.
const endingWait = 2 * time.Second

// heldJobs duplicates, with access, every job object holderPID holds open.
// The caller closes them.
func heldJobs(holderPID int, access uint32) ([]syscall.Handle, error) {
	return heldJobsBy(holderPID, access, syscall.DuplicateHandle)
}

// heldJobsBy is heldJobs copying each handle with duplicate. A holder that is
// ending holds none: Windows lists the handles it has yet to close and
// refuses each, and one that ends after the handle table was read is still
// in it, so a refusal is no error once the holder has an exit status.
func heldJobsBy(holderPID int, access uint32, duplicate func(source, handle, target syscall.Handle, copied *syscall.Handle, access uint32, inherit bool, options uint32) error) ([]syscall.Handle, error) {
	holder, err := syscall.OpenProcess(processDupHandle|processQueryLimitedInformation, false, uint32(holderPID))
	if err != nil {
		return nil, fmt.Errorf("proc: open process %d: %w", holderPID, err)
	}
	defer syscall.CloseHandle(holder)

	// Object type numbers differ between boots, so a job of this process's
	// own shows which type in the handle table is a job.
	own, _, err := procCreateJobObjectW.Call(0, 0)
	if own == 0 {
		return nil, fmt.Errorf("proc: create a job object: %w", err)
	}
	defer syscall.CloseHandle(syscall.Handle(own))
	table, err := handleTable(maxHandleTable)
	if err != nil {
		return nil, err
	}
	jobType, found := uint16(0), false
	for _, entry := range table {
		if entry.process == uintptr(os.Getpid()) && entry.handle == own {
			jobType, found = entry.objectType, true
		}
	}
	if !found {
		return nil, errors.New("proc: the system handle table does not list this process's own job")
	}
	current, err := syscall.GetCurrentProcess()
	if err != nil {
		return nil, err
	}
	var jobs []syscall.Handle
	for _, entry := range table {
		if entry.process != uintptr(holderPID) || entry.objectType != jobType {
			continue
		}
		var job syscall.Handle
		if err := duplicate(holder, syscall.Handle(entry.handle), current, &job, access, false, 0); err != nil {
			closeAll(jobs)
			if isEnding(holder) {
				return nil, nil
			}
			return nil, fmt.Errorf("proc: read a job process %d holds: %w", holderPID, err)
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

// isEnding reports whether the process behind handle has an exit status
// within endingWait. A process being ended refuses its handles a moment
// before it has one.
func isEnding(process syscall.Handle) bool {
	for deadline := time.Now().Add(endingWait); ; time.Sleep(10 * time.Millisecond) {
		var code uint32
		if err := syscall.GetExitCodeProcess(process, &code); err != nil {
			return false
		}
		if code != stillActive {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

func closeAll(handles []syscall.Handle) {
	for _, handle := range handles {
		syscall.CloseHandle(handle)
	}
}

// openJobProcess opens a process a job's list names. A test stands in for it.
var openJobProcess = func(id uint32) (syscall.Handle, error) {
	return syscall.OpenProcess(processQueryLimitedInformation|syscall.SYNCHRONIZE, false, id)
}

// jobProcessStart reports when process id started if it is in job and has not
// ended. A process that has gone from the pid, by its exit or by a reuse of
// the pid, is no member and no error. An error says a process may still be
// there unread: Windows answers ERROR_INVALID_PARAMETER for a pid that names
// no process, and anything else it answers leaves the process unknown.
func jobProcessStart(job syscall.Handle, id uint32) (time.Time, bool, error) {
	process, err := openJobProcess(id)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	defer syscall.CloseHandle(process)
	// A job's list can still name a process that has exited while a handle
	// holds it, and Windows still counts it in the job, so a read made once an
	// end's exits are done named what it ended as a member still to end
	// (issue 1430).
	event, err := syscall.WaitForSingleObject(process, 0)
	if err != nil {
		return time.Time{}, false, err
	}
	if event != syscall.WAIT_TIMEOUT {
		return time.Time{}, false, nil
	}
	// Keep one process handle for membership and birth, so PID reuse between
	// the job snapshot and this read cannot authorize an unrelated process.
	var isMember int32
	if ok, _, err := procIsProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&isMember))); ok == 0 {
		return time.Time{}, false, err
	}
	if isMember == 0 {
		return time.Time{}, false, nil
	}
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(process, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, false, err
	}
	return time.Unix(0, creation.Nanoseconds()).UTC(), true, nil
}

// handleEntry is one open handle on the system.
type handleEntry struct {
	process    uintptr
	handle     uintptr
	objectType uint16
}

// handleTable reads every handle open on the system, in a copy of at most
// bound bytes.
func handleTable(bound int) ([]handleEntry, error) {
	for size := 1 << 20; size <= bound; {
		buffer := make([]byte, size)
		var returned uint32
		status, _, _ := ntQuerySystemInformation.Call(systemExtendedHandleInfo, uintptr(unsafe.Pointer(&buffer[0])), uintptr(size), uintptr(unsafe.Pointer(&returned)))
		if uint32(status) == statusInfoLengthMismatch {
			// Windows says how much the table needs. Asking for that and
			// an eighth more, for the handles opened meanwhile, reads it in
			// two calls, where doubling from the first size made and
			// cleared seven buffers on a machine with a million handles.
			size = max(size*2, int(returned)+int(returned)/8)
			continue
		}
		if status != 0 {
			return nil, fmt.Errorf("proc: NtQuerySystemInformation returned 0x%x", status)
		}
		count := int(*(*uintptr)(unsafe.Pointer(&buffer[0])))
		if count < 0 || handleTableHeader+count*handleEntrySize > len(buffer) {
			return nil, errors.New("proc: the system handle table is truncated")
		}
		entries := make([]handleEntry, count)
		for index := range entries {
			at := handleTableHeader + index*handleEntrySize
			entries[index] = handleEntry{
				process:    *(*uintptr)(unsafe.Pointer(&buffer[at+8])),
				handle:     *(*uintptr)(unsafe.Pointer(&buffer[at+16])),
				objectType: *(*uint16)(unsafe.Pointer(&buffer[at+30])),
			}
		}
		return entries, nil
	}
	return nil, handleTableBound()
}

// handleTableBound says the system handle table is past its bound and names
// the process holding the most handles, which is almost always the one that
// filled it and the one to end.
func handleTableBound() error {
	holder, err := TopHandleHolder()
	if err != nil {
		return fmt.Errorf("proc: the system handle table exceeds its bound, and the process holding the most handles could not be read: %w", err)
	}
	return fmt.Errorf("proc: the system handle table exceeds its bound: %s pid %d, started %s, holds %d handles", holder.ExeBase, holder.PID, holder.Start.Format(time.RFC3339), holder.Handles)
}

// readJobList fills buffer with job's JOBOBJECT_BASIC_PROCESS_ID_LIST: two
// counts, then the ids as pointers. A test stands in for it.
var readJobList = func(job syscall.Handle, buffer []uintptr) error {
	return QueryJobInformation(windows.Handle(job), jobObjectBasicProcessIDList, unsafe.Pointer(&buffer[0]), uintptr(len(buffer))*unsafe.Sizeof(uintptr(0)))
}

// JobProcessIDs lists the processes in a job, and says how many more the job
// counts than it lists. Windows counts a job's processes and lists them in
// one call. A process that a job nested in this one ends leaves the list as
// that end begins, at times before it has an exit status, and the count
// either with it or some time after, as its threads end, which no reader
// bounds. A headless Chrome puts most of its processes each in a job of its
// own inside the one the browser runs in, which ends what it holds once the
// browser has ended: such a process left the list with up to 21 threads not
// yet ended and was done up to 2.5 s later, while the job counted it beyond
// the list for up to 474 ms or not at all (issues 1025 and 1066). A process
// that exits, ends itself, is ended by its handle or ends with this job
// stays listed until it has ended. A sample takes the list as it is, and a
// caller that must show the job holds nothing else, as an end that spares a
// machine service does, also reads the machine's processes for those the
// list leaves out (jobEntries).
func JobProcessIDs(job syscall.Handle) (ids []uint32, unlisted uint32, err error) {
	// Two DWORD counts precede pointer-sized ids. The room grows only when
	// the list does not fit, within a bound, so a changing job cannot turn
	// one read into an unbounded allocation.
	const headerWords = int(8 / unsafe.Sizeof(uintptr(0)))
	capacity := 64
	buffer := make([]uintptr, headerWords+capacity)
	for {
		err := readJobList(job, buffer)
		counts := (*[2]uint32)(unsafe.Pointer(&buffer[0]))
		switch {
		case errors.Is(err, syscall.Errno(errorMoreData)) || (err == nil && counts[0] > uint32(capacity)):
			if capacity *= 4; capacity > 65536 {
				return nil, 0, errors.New("proc: the job's process list exceeds its bound")
			}
			buffer = make([]uintptr, headerWords+capacity)
			continue
		case err != nil:
			return nil, 0, fmt.Errorf("proc: QueryInformationJobObject: %w", err)
		case counts[1] > counts[0]:
			return nil, 0, fmt.Errorf("proc: the job lists %d processes but counts %d", counts[1], counts[0])
		}
		ids = make([]uint32, counts[1])
		for index, id := range buffer[headerWords : headerWords+int(counts[1])] {
			ids[index] = uint32(id)
		}
		return ids, counts[0] - counts[1], nil
	}
}

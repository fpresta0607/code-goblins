package proc

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"syscall"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// ticksPerSecond is how many of the ticks /proc counts a process's start in
// make a second: the kernel's USER_HZ, which is 100 on every architecture Go
// builds for, whatever rate the kernel's own timer runs at.
const ticksPerSecond = 100

// machineStartFile and bootIDFile are the kernel's files that give when the
// machine started and the ID of that start. Neither is any one process's, and
// they are variables for a test of a machine where one cannot be read.
var (
	machineStartFile = "/proc/stat"
	bootIDFile       = "/proc/sys/kernel/random/boot_id"
)

// status is what /proc/<pid>/stat says of a process: its name, which the
// kernel cuts to 15 bytes, its state, its parent, its process group, its
// session, the ticks of processor time it and the children it collected
// used, of which it used own itself, and how many ticks after the machine
// started it was created. It also says whether its exec has not yet set up
// the arguments and the environment it was started with.
type status struct {
	name    string
	state   byte
	parent  int
	group   int
	session int
	used    uint64
	own     uint64
	started uint64

	isExecSettingUp bool
}

// kernelThreadFlag is PF_KTHREAD among a process's flags.
const kernelThreadFlag = 0x00200000

// readStatus reads pid's line of /proc. A process that is gone, or that has
// exited and only waits for its parent to collect it, is fs.ErrNotExist.
func readStatus(pid int) (status, error) {
	read, err := readAnyStatus(pid)
	if err != nil {
		return status{}, err
	}
	if read.state == 'Z' || read.state == 'X' {
		return status{}, fmt.Errorf("proc: process %d has exited: %w", pid, fs.ErrNotExist)
	}
	return read, nil
}

// readAnyStatus reads pid's line of /proc, even once it has exited and only
// waits for its parent to collect it. A process that is gone is
// fs.ErrNotExist.
func readAnyStatus(pid int) (status, error) {
	line, err := fsx.ReadKernelFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		// A process that exits between the open and the read fails the read
		// with ESRCH.
		if errors.Is(err, syscall.ESRCH) {
			err = fs.ErrNotExist
		}
		return status{}, fmt.Errorf("proc: read process %d: %w", pid, err)
	}
	read, err := parseStatus(line)
	if err != nil {
		return status{}, fmt.Errorf("proc: read process %d: %w", pid, err)
	}
	return read, nil
}

// parseStatus reads a line of /proc/<pid>/stat. The name stands in brackets
// and may itself hold spaces and brackets, so the fields after it are counted
// from the last closing bracket: the state is the first, the parent the
// second, the group the third, the session the fourth, the flags the
// seventh, the processor time the twelfth to the fifteenth, the start the
// twentieth and where the environment ends the forty-ninth. That end is 0 for a kernel thread, and for a process
// whose exec has installed its new program but not yet set up its arguments
// and environment, which it sets up together; a kernel older than 3.5 does
// not give it.
func parseStatus(line []byte) (status, error) {
	open, shut := bytes.IndexByte(line, '('), bytes.LastIndexByte(line, ')')
	if open < 0 || shut < open {
		return status{}, fmt.Errorf("its line %q names no program", line)
	}
	fields := bytes.Fields(line[shut+1:])
	if len(fields) < 20 || len(fields[0]) != 1 {
		return status{}, fmt.Errorf("its line %q is cut short", line)
	}
	parent, err := strconv.Atoi(string(fields[1]))
	if err != nil {
		return status{}, fmt.Errorf("its parent %q is no number", fields[1])
	}
	group, err := strconv.Atoi(string(fields[2]))
	if err != nil {
		return status{}, fmt.Errorf("its process group %q is no number", fields[2])
	}
	session, err := strconv.Atoi(string(fields[3]))
	if err != nil {
		return status{}, fmt.Errorf("its session %q is no number", fields[3])
	}
	var used, own uint64
	for index, field := range fields[11:15] {
		ticks, err := strconv.ParseUint(string(field), 10, 64)
		if err != nil {
			return status{}, fmt.Errorf("its processor time %q is no number", field)
		}
		used += ticks
		if index < 2 {
			own += ticks
		}
	}
	started, err := strconv.ParseUint(string(fields[19]), 10, 64)
	if err != nil {
		return status{}, fmt.Errorf("its start %q is no number", fields[19])
	}
	flags, err := strconv.ParseUint(string(fields[6]), 10, 64)
	if err != nil {
		return status{}, fmt.Errorf("its flags %q are no number", fields[6])
	}
	isExecSettingUp := false
	if len(fields) > 48 {
		environmentEnd, err := strconv.ParseUint(string(fields[48]), 10, 64)
		if err != nil {
			return status{}, fmt.Errorf("its environment's end %q is no number", fields[48])
		}
		isExecSettingUp = environmentEnd == 0 && flags&kernelThreadFlag == 0
	}
	return status{name: string(line[open+1 : shut]), state: fields[0][0], parent: parent, group: group, session: session, used: used, own: own, started: started, isExecSettingUp: isExecSettingUp}, nil
}

// bootTime is when the machine started, as /proc/stat gives it in whole
// seconds. Every process's start is counted from it, so two readings of one
// process agree to the tick. The kernel works it out from the clock as it
// stands and cuts it to the second, so any step of the clock that carries it
// across a second, however small the step, moves it, and with it the start
// of every process read after the step: a start recorded before the step no
// longer matches its process, which then reads as another program. A check
// by start therefore only ever refuses after a step (Identify,
// TerminateVerified), and what must still know a process after one knows it
// by its Instance, as the lock does.
func bootTime() (time.Time, error) {
	// A start of the machine that cannot be read says nothing of a process,
	// so its error is never fs.ErrNotExist.
	stat, err := fsx.ReadKernelFile(machineStartFile)
	if err != nil {
		return time.Time{}, fmt.Errorf("proc: read the machine's start: %v", err)
	}
	for line := range bytes.Lines(stat) {
		if value, isBoot := bytes.CutPrefix(line, []byte("btime ")); isBoot {
			seconds, err := strconv.ParseInt(string(bytes.TrimSpace(value)), 10, 64)
			if err != nil {
				return time.Time{}, fmt.Errorf("proc: the machine's start %q is no number", value)
			}
			return time.Unix(seconds, 0).UTC(), nil
		}
	}
	return time.Time{}, errors.New("proc: /proc/stat names no start of the machine")
}

// Instance names the one run of a program that has pid now, as
// "<boot>/<ticks>": the ID the kernel gave this start of the machine, and how
// many ticks after it the process was created. Both are fixed when the
// process is made and neither is worked out from the clock, so every reading
// of one process gives the same instance whatever the clock was stepped to in
// between, and a process that took the ID later, on this start of the machine
// or another, gives a different one. A process that is gone or has exited is
// fs.ErrNotExist, and any other error says only that the process could not
// be read, never that it is gone.
func Instance(pid int) (string, error) {
	read, err := readStatus(pid)
	if err != nil {
		return "", err
	}
	// A boot ID that cannot be read says nothing of the process, so its error
	// is never fs.ErrNotExist.
	raw, err := fsx.ReadKernelFile(bootIDFile)
	if err != nil {
		return "", fmt.Errorf("proc: read the machine's boot ID: %v", err)
	}
	boot := string(bytes.TrimSpace(raw))
	if boot == "" {
		return "", errors.New("proc: the machine's boot ID is empty")
	}
	return boot + "/" + strconv.FormatUint(read.started, 10), nil
}

// entry is pid as read, started that long after boot.
func (s status) entry(pid int, boot time.Time) Entry {
	return Entry{PID: pid, ParentPID: s.parent, Group: s.group, IsSessionLeader: s.session == pid, ExeBase: s.name, Start: boot.Add(time.Duration(s.started) * (time.Second / ticksPerSecond))}
}

// UseOf reads what the running process pid uses now: the processor time it
// and the children it collected used, and its private memory, the
// anonymous memory it holds in RAM (RssAnon in /proc/<pid>/status). A
// process that is gone or has exited is fs.ErrNotExist.
func UseOf(pid int) (Use, error) {
	read, err := readStatus(pid)
	if err != nil {
		return Use{}, err
	}
	sizes, err := readMemorySizes(pid, "RssAnon")
	if err != nil {
		return Use{}, err
	}
	return Use{CPU: time.Duration(read.used) * (time.Second / ticksPerSecond), PrivateBytes: sizes["RssAnon"]}, nil
}

// Lookup reads one running process from /proc: its parent, its name and its
// start. A process that is gone or has exited is fs.ErrNotExist, and any
// other error says only that the process could not be read, never that it is
// gone.
func Lookup(pid int) (Entry, error) {
	read, err := readStatus(pid)
	if err != nil {
		return Entry{}, err
	}
	boot, err := bootTime()
	if err != nil {
		return Entry{}, err
	}
	return read.entry(pid, boot), nil
}

// ChildStartTime reads when pid, a child of this process that nothing has
// waited for yet, started, even once it has exited: until it is waited for
// it keeps its ID, so the start read is its own. A process that is gone is
// fs.ErrNotExist.
func ChildStartTime(pid int) (time.Time, error) {
	read, err := readAnyStatus(pid)
	if err != nil {
		return time.Time{}, err
	}
	boot, err := bootTime()
	if err != nil {
		return time.Time{}, err
	}
	return read.entry(pid, boot).Start, nil
}

// maxListings is how many times Processes lists /proc again because a
// process it listed ended before its line was read.
const maxListings = 100

// Processes lists every running process from /proc, with its parent, its
// name and its start, which Identify proves it by. /proc is listed first and
// each process read after, so a process listed that ended before it was read
// may have started another after the list was taken: /proc is then listed
// again for the processes not yet read, until none of them ended unread.
func Processes() ([]Entry, error) {
	var entries []Entry
	err := eachProcess(func(pid int, read status, boot time.Time) error {
		entries = append(entries, read.entry(pid, boot))
		return nil
	})
	return entries, err
}

// eachProcess hands each running process's line of /proc to use, with when
// the machine started, as Processes lists them. A use that finds the process
// gone, fs.ErrNotExist, counts it as one that ended before it was read, and
// a process whose files are refused, fs.ErrPermission, as /proc refuses
// another user's under hidepid=1, is left out.
func eachProcess(use func(pid int, read status, boot time.Time) error) error {
	boot, err := bootTime()
	if err != nil {
		return err
	}
	isRead := map[int]bool{}
	for range maxListings {
		names, err := os.ReadDir("/proc")
		if err != nil {
			return fmt.Errorf("proc: list processes: %w", err)
		}
		hasProcessEnded := false
		for _, name := range names {
			pid, err := strconv.Atoi(name.Name())
			if err != nil || isRead[pid] {
				continue
			}
			isRead[pid] = true
			read, err := readStatus(pid)
			if err == nil {
				err = use(pid, read, boot)
			}
			if errors.Is(err, fs.ErrNotExist) {
				hasProcessEnded = true
				continue
			}
			if err != nil && !errors.Is(err, fs.ErrPermission) {
				return err
			}
		}
		if !hasProcessEnded {
			return nil
		}
	}
	return fmt.Errorf("proc: list processes: a process listed ended before it was read in each of %d listings", maxListings)
}

// Ancestry walks the parent chain starting at pid (included as the first
// entry) up to maxHops entries. The walk stops early when a process is gone,
// has no parent, or its parent started after it did, which a parent never
// does: the kernel gave an ended parent's ID to another process.
func Ancestry(pid int, maxHops int) ([]Entry, error) {
	boot, err := bootTime()
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for hop := 0; hop < maxHops; hop++ {
		read, err := readStatus(pid)
		if err != nil {
			break
		}
		entry := read.entry(pid, boot)
		if hop > 0 && entry.Start.After(entries[hop-1].Start) {
			break
		}
		entries = append(entries, entry)
		if entry.ParentPID == 0 {
			break
		}
		pid = entry.ParentPID
	}
	return entries, nil
}

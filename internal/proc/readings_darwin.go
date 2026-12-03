package proc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// WorkingDirectory returns the directory pid is currently running in, which
// only a process of the same user, or root, may read.
func WorkingDirectory(pid int) (string, error) {
	directory, err := workingDirectoryOf(pid)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrDirectoryUnreadable, err)
	}
	return directory, nil
}

// Arguments returns the arguments pid was started with, as the kernel keeps
// them, each one whole. A process part-way through its exec reads as
// unreadable (EIO, or EINVAL) until its exec has set them up, so such a
// reading is read again as startedWhileStarting says.
func Arguments(pid int) ([]string, error) {
	arguments, _, err := startedWhileStarting(pid, func([]string) bool { return true })
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCommandLineUnreadable, err)
	}
	return arguments, nil
}

// Environment returns the environment pid was started with: what the process
// set for itself since is in its own memory, which the kernel does not show.
// Environment is private input to a scoped connection check. Callers must
// verify process ownership and must never serialize or log this value.
// A process part-way through its exec reads as having no environment, or
// not at all, so such a reading is read again as startedWhileStarting says;
// a process that has exited is an error, never an empty environment.
func Environment(pid int) ([]string, error) {
	_, environment, err := startedWhileStarting(pid, func(environment []string) bool { return len(environment) > 0 })
	if err != nil {
		return nil, fmt.Errorf("process environment unavailable: %v", err)
	}
	return environment, nil
}

// startedWhileStarting reads what pid was started with (startedWith), and
// reads it again while the reading fails or isWhole says it is not yet the
// process's own and pid is a process this user started less than a second
// ago, until it is a second old, for at most a second: its exec may still be
// setting them up. A process that has exited is an error.
func startedWhileStarting(pid int, isWhole func(environment []string) bool) (arguments, environment []string, err error) {
	deadline := time.Now().Add(time.Second)
	for {
		arguments, environment, readErr := startedWith(pid)
		if readErr == nil && isWhole(environment) {
			return arguments, environment, nil
		}
		process, err := readProcess(pid)
		if err != nil {
			return nil, nil, err
		}
		now := time.Now()
		if !isStartingAs(process, uint32(os.Getuid()), now) || now.After(deadline) {
			return arguments, environment, readErr
		}
		time.Sleep(time.Millisecond)
	}
}

// isStartingAs reports whether process, as the kernel keeps it, started
// less than a second before now and runs wholly as user, by its real, saved
// and effective IDs: a setuid program keeps the user's real ID and is read
// so for good.
func isStartingAs(process unix.KinfoProc, user uint32, now time.Time) bool {
	started := process.Proc.P_starttime
	age := now.Sub(time.Unix(started.Sec, int64(started.Usec)*int64(time.Microsecond)))
	credentials := process.Eproc.Pcred
	return age < time.Second && credentials.P_ruid == user && credentials.P_svuid == user && process.Eproc.Ucred.Uid == user
}

// startedWith reads the arguments and the environment pid was started with
// (kern.procargs2), which only a process of the same user, or root, may
// read.
func startedWith(pid int) (arguments, environment []string, err error) {
	raw, err := readProcArgs(pid)
	if err != nil {
		return nil, nil, err
	}
	return parseStartedWith(raw)
}

// readProcArgs is the kernel's record of what pid was started with, which a
// test replaces to read as a process part-way through its exec does.
var readProcArgs = func(pid int) ([]byte, error) {
	return unix.SysctlRaw("kern.procargs2", pid)
}

// parseStartedWith reads what kern.procargs2 gives: the count of arguments
// as a 32-bit number, the path the program was started from, the zero bytes
// that pad it, and then the arguments and the environment, each string ended
// by a zero byte. The environment ends at the first empty string or at the
// end of what was read.
func parseStartedWith(raw []byte) (arguments, environment []string, err error) {
	if len(raw) < 4 {
		return nil, nil, errors.New("its arguments are cut short")
	}
	count := int(binary.NativeEndian.Uint32(raw))
	rest := raw[4:]
	pathEnd := bytes.IndexByte(rest, 0)
	if pathEnd < 0 {
		return nil, nil, errors.New("its arguments name no program")
	}
	rest = bytes.TrimLeft(rest[pathEnd:], "\x00")
	values := bytes.Split(rest, []byte{0})
	if len(values) < count {
		return nil, nil, fmt.Errorf("it names %d arguments and holds %d", count, len(values))
	}
	for _, argument := range values[:count] {
		arguments = append(arguments, string(argument))
	}
	for _, variable := range values[count:] {
		if len(variable) == 0 {
			break
		}
		environment = append(environment, string(variable))
	}
	return arguments, environment, nil
}

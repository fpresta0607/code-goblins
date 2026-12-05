package proc

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// Sample is one running process as a reading of the machine's processes
// takes it: its parent, its name and its start, as Processes lists it, and
// what it uses.
type Sample struct {
	Entry
	// Name is the name its program was started by, whole, where ExeBase is
	// the kernel's name for it, which the kernel cuts to 15 bytes.
	Name string
	// StartTicks is when it started, in the kernel's ticks after the machine
	// started. No step of the clock moves it, as one can move Start, and
	// Claude Code's own record of its process names its start by it.
	StartTicks uint64
	// CPU is the processor time it used itself, without the children it
	// collected, whose time each of them used already.
	CPU time.Duration
	// PrivateBytes is its anonymous memory in RAM (RssAnon), and
	// CommittedBytes its private writable memory and its stack (VmData and
	// VmStk), whether touched yet or not: what the kernel charges to commit
	// for it under strict accounting, the one mode in which commit runs out
	// before memory. In the other modes the kernel leaves out what a program
	// mapped without reserving it. A kernel thread has neither.
	PrivateBytes, CommittedBytes uint64
}

// Samples reads every running process from /proc, as Processes lists them,
// with what each uses. A process that ends while it is read is left out.
func Samples() ([]Sample, error) {
	var samples []Sample
	err := eachProcess(func(pid int, read status, boot time.Time) error {
		sizes, err := readMemorySizes(pid, "RssAnon", "VmData", "VmStk")
		if err != nil {
			return err
		}
		samples = append(samples, Sample{
			Entry:          read.entry(pid, boot),
			Name:           wholeName(pid, read.name),
			StartTicks:     read.started,
			CPU:            time.Duration(read.own) * (time.Second / ticksPerSecond),
			PrivateBytes:   sizes["RssAnon"],
			CommittedBytes: sizes["VmData"] + sizes["VmStk"],
		})
		return nil
	})
	return samples, err
}

// kernelNameLength is how many bytes of a program's name the kernel keeps.
const kernelNameLength = 15

// wholeName is the name pid's program was started by, in full: the kernel's
// name for it when that is shorter than the kernel keeps, and else the file
// name its first argument gives, which every user may read, so a program
// reads alike whoever runs it. A first argument that does not start with the
// kernel's name, or cannot be read, leaves the kernel's name.
func wholeName(pid int, kernelName string) string {
	if len(kernelName) < kernelNameLength {
		return kernelName
	}
	arguments, err := readList(pid, "cmdline")
	if err != nil || len(arguments) == 0 {
		return kernelName
	}
	name := filepath.Base(arguments[0])
	if !strings.HasPrefix(name, kernelName) {
		return kernelName
	}
	return name
}

// readMemorySizes reads the sizes names gives from pid's
// /proc/<pid>/status, in bytes: a size the process does not have, as a
// kernel thread has no memory of its own, reads as 0. A process that is gone
// or has exited is fs.ErrNotExist.
func readMemorySizes(pid int, names ...string) (map[string]uint64, error) {
	lines, err := fsx.ReadKernelFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		if errors.Is(err, syscall.ESRCH) {
			err = fs.ErrNotExist
		}
		return nil, fmt.Errorf("proc: read process %d's memory: %w", pid, err)
	}
	sizes := make(map[string]uint64, len(names))
	for line := range bytes.Lines(lines) {
		name, value, isField := bytes.Cut(line, []byte(":"))
		if !isField || !slices.Contains(names, string(name)) {
			continue
		}
		kilobytes, err := strconv.ParseUint(string(bytes.TrimSuffix(bytes.TrimSpace(value), []byte(" kB"))), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("proc: process %d's %s %q is no size", pid, name, bytes.TrimSpace(value))
		}
		sizes[string(name)] = kilobytes << 10
	}
	return sizes, nil
}

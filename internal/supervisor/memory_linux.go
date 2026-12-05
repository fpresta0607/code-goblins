package supervisor

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"github.com/fpresta0607/code-goblins/internal/proc"
)

// MachineMemory reads the machine's memory from /proc (readMachineMemory).
func MachineMemory() (Memory, error) {
	return readMachineMemory(os.DirFS("/proc"))
}

// readMachineMemory reads the machine's memory from the proc file system
// procfs. Available is MemAvailable, the kernel's own count of what a new
// process can have without the machine swapping, which counts the page cache
// it can drop as the fleet's memory rule counts Windows' standby list. Commit
// is what a new process can still be charged, as on Windows: under the
// kernel's strict accounting, vm.overcommit_memory 2, what is left under its
// CommitLimit.
// Under its other modes the kernel hands out memory past that limit and ends
// a process once memory and swap run out, so commit is then the free memory
// and swap, of all of both. Linux has no kernel pools to read.
func readMachineMemory(procfs fs.FS) (Memory, error) {
	meminfo, err := fs.ReadFile(procfs, "meminfo")
	if err != nil {
		return Memory{}, fmt.Errorf("read the machine's memory: %w", err)
	}
	mode, err := fs.ReadFile(procfs, "sys/vm/overcommit_memory")
	if err != nil {
		return Memory{}, fmt.Errorf("read how the kernel accounts commit: %w", err)
	}
	sizes := map[string]uint64{"MemTotal": 0, "MemAvailable": 0, "SwapTotal": 0, "SwapFree": 0, "CommitLimit": 0, "Committed_AS": 0}
	isRead := map[string]bool{}
	for line := range bytes.Lines(meminfo) {
		name, value, isSize := bytes.Cut(line, []byte(":"))
		if _, isWanted := sizes[string(name)]; !isSize || !isWanted {
			continue
		}
		kilobytes, err := strconv.ParseUint(string(bytes.TrimSuffix(bytes.TrimSpace(value), []byte(" kB"))), 10, 64)
		if err != nil {
			return Memory{}, fmt.Errorf("the machine's %s %q is no size", name, bytes.TrimSpace(value))
		}
		sizes[string(name)], isRead[string(name)] = kilobytes<<10, true
	}
	for name := range sizes {
		if !isRead[name] {
			return Memory{}, fmt.Errorf("the machine's memory names no %s", name)
		}
	}
	memory := Memory{
		Available:       sizes["MemAvailable"],
		Total:           sizes["MemTotal"],
		CommitAvailable: sizes["MemAvailable"] + sizes["SwapFree"],
		CommitLimit:     sizes["MemTotal"] + sizes["SwapTotal"],
	}
	if string(bytes.TrimSpace(mode)) == "2" {
		memory.CommitLimit = sizes["CommitLimit"]
		memory.CommitAvailable = sizes["CommitLimit"] - min(sizes["Committed_AS"], sizes["CommitLimit"])
	}
	return memory, nil
}

// machineProcessList reads every running process from /proc: its commit,
// the memory the kernel's commit counts for it, and the processor time it
// used itself. It names a process's start by the kernel's ticks, which no
// step of the clock moves, so two lists a minute apart know a process as
// the same one.
func machineProcessList() ([]processCommit, error) {
	samples, err := proc.Samples()
	if err != nil {
		return nil, err
	}
	processes := make([]processCommit, len(samples))
	for index, sample := range samples {
		processes[index] = processCommit{
			pid:     uint32(sample.PID),
			parent:  uint32(sample.ParentPID),
			name:    sample.Name,
			created: int64(sample.StartTicks),
			commit:  sample.CommittedBytes,
			cpu:     uint64(sample.CPU / 100),
		}
	}
	return processes, nil
}

package supervisor

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// machineProcessorTimes reads each thread's idle and whole time since the
// machine started from /proc (readProcessorTimes).
func machineProcessorTimes() ([]processorTime, error) {
	return readProcessorTimes(os.DirFS("/proc"))
}

// readProcessorTimes reads each thread's idle and whole time since the
// machine started, in ticks, from the stat file of the proc file system
// procfs, at the thread's number, by which the cores name their threads: a
// thread that is offline has no line there and reads as no time. The idle
// time counts the time spent waiting on a disk, since the kernel moves time
// between the two and only their sum keeps growing.
func readProcessorTimes(procfs fs.FS) ([]processorTime, error) {
	stat, err := fs.ReadFile(procfs, "stat")
	if err != nil {
		return nil, fmt.Errorf("read the processors' times: %w", err)
	}
	var times []processorTime
	for line := range bytes.Lines(stat) {
		fields := strings.Fields(string(line))
		if len(fields) == 0 {
			continue
		}
		name, isThread := strings.CutPrefix(fields[0], "cpu")
		if !isThread || name == "" {
			continue
		}
		thread, err := strconv.Atoi(name)
		if err != nil || thread < 0 {
			return nil, fmt.Errorf("the processors' times name a thread %q", fields[0])
		}
		// user, nice, system, idle, iowait, irq, softirq and steal: the time
		// a guest ran is counted in user and nice already.
		if len(fields) < 9 {
			return nil, fmt.Errorf("the processors' times give thread %d %d times, not 8", thread, len(fields)-1)
		}
		var ticks [8]uint64
		for kind := range ticks {
			if ticks[kind], err = strconv.ParseUint(fields[1+kind], 10, 64); err != nil {
				return nil, fmt.Errorf("thread %d's time %q is no number", thread, fields[1+kind])
			}
		}
		if thread >= len(times) {
			times = append(times, make([]processorTime, thread+1-len(times))...)
		}
		times[thread] = processorTime{idle: ticks[3] + ticks[4]}
		for _, tick := range ticks {
			times[thread].total += tick
		}
	}
	if len(times) == 0 {
		return nil, errors.New("the processors' times name no thread")
	}
	return times, nil
}

package supervisor

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// systemProcessorPerformance is Windows'
// SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION, in units of 100 ns: the kernel
// time counts the idle time.
type systemProcessorPerformance struct {
	idle, kernel, user, dpc, interrupt int64
	interrupts                         uint32
}

// machineProcessorTimes reads each thread's idle and whole time since the
// machine started, for the threads of the first processor group.
func machineProcessorTimes() ([]processorTime, error) {
	rows := make([]systemProcessorPerformance, 64)
	var written uint32
	if err := windows.NtQuerySystemInformation(windows.SystemProcessorPerformanceInformation, unsafe.Pointer(&rows[0]), uint32(len(rows))*uint32(unsafe.Sizeof(rows[0])), &written); err != nil {
		return nil, fmt.Errorf("read the processors' times: %w", err)
	}
	count := int(written) / int(unsafe.Sizeof(rows[0]))
	times := make([]processorTime, count)
	for thread := range count {
		times[thread] = processorTime{idle: uint64(rows[thread].idle), total: uint64(rows[thread].kernel + rows[thread].user)}
	}
	return times, nil
}

package supervisor

import (
	"strings"
	"testing"
	"testing/fstest"
)

const linuxMeminfo = `MemTotal:       16000000 kB
MemFree:         2000000 kB
MemAvailable:    6000000 kB
SwapTotal:       4000000 kB
SwapFree:        3000000 kB
CommitLimit:    12000000 kB
Committed_AS:   10000000 kB
`

func TestTheMachinesMemoryIsReadAsTheKernelAccountsCommit(t *testing.T) {
	const kilobyte = 1 << 10
	tests := []struct {
		name, meminfo, mode string
		want                Memory
	}{
		{"by its guess, commit is free memory and swap", linuxMeminfo, "0\n", Memory{Available: 6000000 * kilobyte, Total: 16000000 * kilobyte, CommitAvailable: 9000000 * kilobyte, CommitLimit: 20000000 * kilobyte}},
		{"handing out all it is asked, commit is free memory and swap", linuxMeminfo, "1\n", Memory{Available: 6000000 * kilobyte, Total: 16000000 * kilobyte, CommitAvailable: 9000000 * kilobyte, CommitLimit: 20000000 * kilobyte}},
		{"strictly, commit is what is left under its limit", linuxMeminfo, "2\n", Memory{Available: 6000000 * kilobyte, Total: 16000000 * kilobyte, CommitAvailable: 2000000 * kilobyte, CommitLimit: 12000000 * kilobyte}},
		{"strictly, commit past its limit leaves none", strings.Replace(linuxMeminfo, "10000000", "13000000", 1), "2\n", Memory{Available: 6000000 * kilobyte, Total: 16000000 * kilobyte, CommitAvailable: 0, CommitLimit: 12000000 * kilobyte}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			procfs := fstest.MapFS{"meminfo": {Data: []byte(test.meminfo)}, "sys/vm/overcommit_memory": {Data: []byte(test.mode)}}

			// Act
			memory, err := readMachineMemory(procfs)

			// Assert
			if err != nil || memory.Available != test.want.Available || memory.Total != test.want.Total || memory.CommitAvailable != test.want.CommitAvailable || memory.CommitLimit != test.want.CommitLimit {
				t.Fatalf("readMachineMemory = %+v, %v; want %+v", memory, err, test.want)
			}
		})
	}
}

func TestTheMachinesMemoryIsNeverGuessedFromAnIncompleteReading(t *testing.T) {
	tests := []struct {
		name    string
		procfs  fstest.MapFS
		message string
	}{
		{"a kernel too old to count what is available", fstest.MapFS{"meminfo": {Data: []byte(strings.Replace(linuxMeminfo, "MemAvailable:    6000000 kB\n", "", 1))}, "sys/vm/overcommit_memory": {Data: []byte("0\n")}}, "names no MemAvailable"},
		{"a size that is no number", fstest.MapFS{"meminfo": {Data: []byte(strings.Replace(linuxMeminfo, "4000000 kB", "lots kB", 1))}, "sys/vm/overcommit_memory": {Data: []byte("0\n")}}, `SwapTotal "lots kB" is no size`},
		{"no way to tell how commit is accounted", fstest.MapFS{"meminfo": {Data: []byte(linuxMeminfo)}}, "how the kernel accounts commit"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Act
			memory, err := readMachineMemory(test.procfs)

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("readMachineMemory = %+v, %v; want an error that says %q", memory, err, test.message)
			}
		})
	}
}

func TestTheProcessorsTimesAreReadByTheThreadsNumber(t *testing.T) {
	// Arrange: thread 1 is offline, so /proc/stat has no line for it.
	procfs := fstest.MapFS{"stat": {Data: []byte(`cpu  900 0 300 5000 100 0 50 0 0 0
cpu0 400 0 100 2000 50 0 25 0 0 0
cpu2 500 0 200 3000 50 0 25 0 0 0

intr 12345 0 0
ctxt 67890
`)}}

	// Act
	times, err := readProcessorTimes(procfs)

	// Assert
	want := []processorTime{{idle: 2050, total: 2575}, {}, {idle: 3050, total: 3775}}
	if err != nil || len(times) != len(want) || times[0] != want[0] || times[1] != want[1] || times[2] != want[2] {
		t.Fatalf("readProcessorTimes = %+v, %v; want %+v", times, err, want)
	}
}

func TestTheProcessorsTimesAreNeverGuessedFromAnIncompleteReading(t *testing.T) {
	tests := []struct{ name, stat, message string }{
		{"no thread at all", "cpu  900 0 300 5000 100 0 50 0 0 0\nctxt 67890\n", "name no thread"},
		{"a thread with too few times", "cpu0 400 0 100 2000\n", "thread 0 4 times, not 8"},
		{"a time that is no number", "cpu0 400 0 100 lots 50 0 25 0 0 0\n", `thread 0's time "lots" is no number`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Act
			times, err := readProcessorTimes(fstest.MapFS{"stat": {Data: []byte(test.stat)}})

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("readProcessorTimes = %+v, %v; want an error that says %q", times, err, test.message)
			}
		})
	}
}

func TestThisLinuxMachinesMemoryProcessorsAndCommitHoldersAreRead(t *testing.T) {
	// Act
	memory, memoryErr := MachineMemory()
	processors, processorsErr := MachineProcessors()
	holders, holdersErr := CommitHolders()

	// Assert
	if memoryErr != nil || memory.Total == 0 || memory.Available == 0 || memory.Available > memory.Total || memory.CommitLimit == 0 || memory.CommitAvailable > memory.CommitLimit {
		t.Fatalf("MachineMemory = %+v, %v; want this machine's memory", memory, memoryErr)
	}
	if processorsErr != nil || processors.PerformanceCores == 0 || processors.Free < 0 || processors.Free > 1 {
		t.Fatalf("MachineProcessors = %+v, %v; want this machine's cores and how free they are", processors, processorsErr)
	}
	if holdersErr != nil || len(holders) == 0 || holders[0].Commit == 0 {
		t.Fatalf("CommitHolders = %+v, %v; want the apps holding the most commit, this test among the processes read", holders, holdersErr)
	}
}

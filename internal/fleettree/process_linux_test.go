package fleettree

import (
	"bytes"
	"os"
	"strconv"
	"testing"
)

// A process is named on Linux by its start in the kernel's ticks after the
// machine started, the form Claude Code's own record of its process names it
// in, which no step of the clock moves.
func TestAProcessIsNamedByItsStartInTheKernelsTicks(t *testing.T) {
	// Arrange
	line, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Fatal(err)
	}
	fields := bytes.Fields(line[bytes.LastIndexByte(line, ')')+1:])
	if len(fields) < 20 {
		t.Fatalf("this process's line %q has no start", line)
	}
	want, err := strconv.ParseInt(string(fields[19]), 10, 64)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	processes, err := Processes()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, process := range processes {
		if process.PID == os.Getpid() {
			if process.Created != want || process.Started.IsZero() {
				t.Errorf("this process is named created at %d, started %v: want %d, its start in ticks", process.Created, process.Started, want)
			}
			return
		}
	}
	t.Fatalf("the %d processes listed hold none of this process", len(processes))
}

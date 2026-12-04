package proc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/standin"
)

// startHeld starts program, the stand-in program by a long name, held until
// the test ends, and returns its pid once it runs. The stand-in runs by
// whatever name it was started by. A system program may not: the Rust
// coreutils Ubuntu 26.04 ships is one program that picks its tool by that
// name, so sleep started by another name exits at once. The stand-in writes
// its record once it runs, so the sample is read only after its exec, during
// which the kernel still shows its parent's name.
func startHeld(t *testing.T, program string) int {
	t.Helper()
	record := filepath.Join(t.TempDir(), "record")
	held := exec.Command(program)
	held.Env = append(os.Environ(), standin.Env(record, standin.Rule{Any: true, Hold: true})...)
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = held.Process.Kill()
		_ = held.Wait()
	})
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(record); err == nil {
			return held.Process.Pid
		}
	}
	t.Fatalf("%s did not run within a minute", program)
	return 0
}

// sampleOf is the sample of pid among samples.
func sampleOf(t *testing.T, samples []proc.Sample, pid int) proc.Sample {
	t.Helper()
	for _, sample := range samples {
		if sample.PID == pid {
			return sample
		}
	}
	t.Fatalf("the samples of %d processes hold none of process %d", len(samples), pid)
	return proc.Sample{}
}

// A program whose name is longer than the kernel keeps is named whole, so
// two programs whose names start alike are told apart.
func TestASampleNamesAProgramWhoseNameTheKernelCutWhole(t *testing.T) {
	// Arrange
	program := filepath.Join(t.TempDir(), "a-program-named-at-length")
	standin.Put(t, program)
	pid := startHeld(t, program)

	// Act
	samples, err := proc.Samples()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if sample := sampleOf(t, samples, pid); sample.Name != "a-program-named-at-length" || sample.ExeBase != "a-program-named" {
		t.Errorf("the program's sample names it %q, as the kernel names it %q: want a-program-named-at-length, which the kernel cuts to a-program-named", sample.Name, sample.ExeBase)
	}
}

// A program started by a name longer than the kernel keeps is named by it
// whole, as the kernel names a shorter one by the name it was started by,
// even where that name is a link to a file of another name.
func TestASampleNamesAProgramByTheWholeNameItWasStartedBy(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	program := filepath.Join(dir, "standin")
	standin.Put(t, program)
	link := filepath.Join(dir, "a-program-started-by-a-link")
	if err := os.Symlink(program, link); err != nil {
		t.Fatal(err)
	}
	pid := startHeld(t, link)

	// Act
	samples, err := proc.Samples()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if sample := sampleOf(t, samples, pid); sample.Name != "a-program-started-by-a-link" {
		t.Errorf("the program started by a link is named %q, as the kernel names it %q: want a-program-started-by-a-link", sample.Name, sample.ExeBase)
	}
}

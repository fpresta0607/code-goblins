package proc

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
)

// sampleOf is the sample of pid among samples.
func sampleOf(t *testing.T, samples []Sample, pid int) Sample {
	t.Helper()
	for _, sample := range samples {
		if sample.PID == pid {
			return sample
		}
	}
	t.Fatalf("the samples of %d processes hold none of process %d", len(samples), pid)
	return Sample{}
}

// startHelper starts program, this test binary by some name, as the helper
// of the test named, with variable set to value, and ends it when the test
// ends.
func startHelper(t *testing.T, program, test, variable, value string) *exec.Cmd {
	t.Helper()
	helper := exec.Command(program, "-test.run=^"+test+"$")
	helper.Env = append(os.Environ(), variable+"="+value)
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = helper.Process.Kill()
		_ = helper.Wait()
	})
	return helper
}

// awaitFile waits up to a minute for the file at path.
func awaitFile(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
	t.Fatalf("%s was not written within a minute", path)
}

// busyFor is the processor time the busy helper uses itself.
const busyFor = 300 * time.Millisecond

// A process's processor time in a sample is the time it used itself: the
// kernel adds the time of the children it collected to its line as well,
// and each child's own time was counted in its own sample while it ran.
func TestASamplesProcessorTimeLeavesOutTheChildrenItCollected(t *testing.T) {
	if os.Getenv("GOBLINS_PROC_TEST_BUSY") != "" {
		for {
			var used syscall.Rusage
			if err := syscall.Getrusage(syscall.RUSAGE_SELF, &used); err != nil {
				os.Exit(7)
			}
			if time.Duration(used.Utime.Nano()+used.Stime.Nano()) >= busyFor {
				os.Exit(0)
			}
		}
	}
	// Arrange: a child that keeps a processor busy, collected.
	busy := exec.Command(os.Args[0], "-test.run=^TestASamplesProcessorTimeLeavesOutTheChildrenItCollected$")
	busy.Env = append(os.Environ(), "GOBLINS_PROC_TEST_BUSY=1")
	if err := busy.Run(); err != nil {
		t.Fatal(err)
	}
	childTime := busy.ProcessState.UserTime() + busy.ProcessState.SystemTime()

	// Act
	samples, err := Samples()
	use, useErr := UseOf(os.Getpid())

	// Assert
	if err != nil || useErr != nil {
		t.Fatalf("Samples = %v, UseOf = %v", err, useErr)
	}
	own := sampleOf(t, samples, os.Getpid())
	if collected := use.CPU - own.CPU; collected < childTime/2 {
		t.Errorf("this process's sample counts %v of processor time, and %v with the children it collected: want the %v its busy child used left out", own.CPU, use.CPU, childTime)
	}
}

// namedHelperReady names the file a helper started by a long name writes
// once it runs. The helper is this test binary, which runs by whatever name
// it was started by. A system program may not: the Rust coreutils Ubuntu
// 26.04 ships is one program that picks its tool by that name, so sleep
// started by another name exits at once.
const namedHelperReady = "GOBLINS_PROC_TEST_NAMED"

// runAsNamedHelper writes ready, so the test reads the helper only once its
// exec is over and it runs by its name, and waits to be ended.
func runAsNamedHelper(ready string) {
	if err := os.WriteFile(ready, nil, 0o600); err != nil {
		os.Exit(7)
	}
	time.Sleep(10 * time.Minute)
	os.Exit(9)
}

// A program whose name is longer than the kernel keeps is named whole, so
// two programs whose names start alike are told apart.
func TestASampleNamesAProgramWhoseNameTheKernelCutWhole(t *testing.T) {
	if ready := os.Getenv(namedHelperReady); ready != "" {
		runAsNamedHelper(ready)
	}
	// Arrange
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "a-program-named-at-length")
	if err := os.WriteFile(program, body, 0o755); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(dir, "ready")
	child := startHelper(t, program, "TestASampleNamesAProgramWhoseNameTheKernelCutWhole", namedHelperReady, ready)
	awaitFile(t, ready)

	// Act
	samples, err := Samples()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if sample := sampleOf(t, samples, child.Process.Pid); sample.Name != "a-program-named-at-length" || sample.ExeBase != "a-program-named" {
		t.Errorf("the program's sample names it %q, as the kernel names it %q: want a-program-named-at-length, which the kernel cuts to a-program-named", sample.Name, sample.ExeBase)
	}
}

// A program started by a name longer than the kernel keeps is named by it
// whole, as the kernel names a shorter one by the name it was started by,
// even where that name is a link to a file of another name.
func TestASampleNamesAProgramByTheWholeNameItWasStartedBy(t *testing.T) {
	if ready := os.Getenv(namedHelperReady); ready != "" {
		runAsNamedHelper(ready)
	}
	// Arrange
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "a-program-started-by-a-link")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(dir, "ready")
	child := startHelper(t, link, "TestASampleNamesAProgramByTheWholeNameItWasStartedBy", namedHelperReady, ready)
	awaitFile(t, ready)

	// Act
	samples, err := Samples()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if sample := sampleOf(t, samples, child.Process.Pid); sample.Name != "a-program-started-by-a-link" {
		t.Errorf("the program started by a link is named %q, as the kernel names it %q: want a-program-started-by-a-link", sample.Name, sample.ExeBase)
	}
}

// askedBytes is the memory the asking helper asks for and never touches.
const askedBytes = 512 << 20

// A process's commit is the memory it asked for, touched yet or not, as the
// kernel's commit counts it, where its private bytes are only the memory it
// holds in RAM.
func TestASampleCountsTheMemoryAProcessAskedForThoughItNeverTouchedIt(t *testing.T) {
	if ready := os.Getenv("GOBLINS_PROC_TEST_ASKED"); ready != "" {
		asked := make([]byte, askedBytes)
		if err := os.WriteFile(ready, nil, 0o600); err != nil {
			os.Exit(7)
		}
		time.Sleep(10 * time.Minute)
		runtime.KeepAlive(asked)
		os.Exit(9)
	}
	// Arrange: a fresh process, whose memory the kernel gives it untouched.
	ready := filepath.Join(t.TempDir(), "ready")
	helper := startHelper(t, os.Args[0], "TestASampleCountsTheMemoryAProcessAskedForThoughItNeverTouchedIt", "GOBLINS_PROC_TEST_ASKED", ready)
	awaitFile(t, ready)

	// Act
	samples, err := Samples()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	sample := sampleOf(t, samples, helper.Process.Pid)
	if sample.CommittedBytes < askedBytes || sample.PrivateBytes > sample.CommittedBytes-askedBytes/2 {
		t.Errorf("the helper that asked for %d MiB it never touched commits %d MiB and holds %d MiB in RAM: want its commit to count what it asked for and RAM not", askedBytes>>20, sample.CommittedBytes>>20, sample.PrivateBytes>>20)
	}
}

// A process whose files /proc refuses, as it refuses another user's under
// hidepid=1, is left out of the listing, which goes on with the rest.
func TestAProcessWhoseFilesAreRefusedIsLeftOutOfTheListing(t *testing.T) {
	// Arrange
	refused := os.Getpid()
	var listed []int

	// Act
	err := eachProcess(func(pid int, _ status, _ time.Time) error {
		if pid == refused {
			return fmt.Errorf("proc: read process %d's memory: %w", pid, fs.ErrPermission)
		}
		listed = append(listed, pid)
		return nil
	})

	// Assert
	if err != nil || slices.Contains(listed, refused) || !slices.Contains(listed, os.Getppid()) {
		t.Errorf("eachProcess = %v, listing %d processes; want this process left out and its parent listed", err, len(listed))
	}
}

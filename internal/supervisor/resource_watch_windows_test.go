package supervisor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/home"
)

// processTime is the processor time this process has used, its own and the
// kernel's on its behalf.
func processTime(b *testing.B) time.Duration {
	b.Helper()
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user); err != nil {
		b.Fatal(err)
	}
	return time.Duration(kernel.Nanoseconds() + user.Nanoseconds())
}

// BenchmarkResourceSample measures one sample of the machine as the board's
// watch takes it every resourceWatchEvery, with this machine's own readers:
// a reading of the processors from the last one's times, of memory and
// commit, a look at each drive's folder and the heavy line's wait. The gate
// daemon's reply is left out, since its time is the daemon's and not the
// supervisor's. It reports the processor time a sample used, its looks off
// the watch's goroutine with it, and how long the watch's goroutine took.
func BenchmarkResourceSample(b *testing.B) {
	dir := b.TempDir()
	h := home.Home{Root: dir, State: filepath.Join(dir, "state"), Data: filepath.Join(dir, "data")}
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		b.Fatal(err)
	}
	store, err := Open(h)
	if err != nil {
		b.Fatal(err)
	}
	service := &Service{Store: store, Options: Options{Dispatch: &Dispatch{Memory: MachineMemory, Processors: MachineProcessors}}}
	watch := &MachineWatch{FileAccess: func(folder string) error {
		_, err := os.Stat(folder)
		return err
	}, LineWait: MachineLineWait}
	service.restoreResourceWatch(time.Now().UTC())
	if _, err := MachineProcessors(); err != nil {
		b.Fatal(err)
	}
	var sampling, used time.Duration
	for b.Loop() {
		machineProcessors.mu.Lock()
		machineProcessors.at = time.Now().Add(-resourceWatchEvery)
		machineProcessors.mu.Unlock()
		before, start := processTime(b), time.Now()
		service.sampleResources(context.Background(), time.Now().UTC(), watch)
		sampling += time.Since(start)
		awaitEveryLook(b, service)
		used += processTime(b) - before
	}
	b.ReportMetric(float64(used.Microseconds())/float64(b.N), "cpu-us/sample")
	b.ReportMetric(float64(sampling.Microseconds())/float64(b.N), "watch-us/sample")
}

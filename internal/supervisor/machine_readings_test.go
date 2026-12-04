//go:build windows || linux

package supervisor

import (
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/processor"
)

// A meter whose cores changed since it read them, as when a thread is taken
// offline on Linux, reads them again at its next reading, rather than failing
// every reading after.
func TestAProcessorMeterWhoseCoresChangedReadsThemAgain(t *testing.T) {
	// Arrange: a minute ago, the meter read a core whose thread is not online.
	times, err := machineProcessorTimes()
	if err != nil {
		t.Fatal(err)
	}
	meter := processorMeter{cores: []processor.Core{{Threads: []int{len(times) + 8}}}, times: times, at: time.Now().Add(-time.Minute)}
	if processors, err := meter.read(); err == nil {
		t.Fatalf("a reading of a core whose thread is not online = %+v; want an error", processors)
	}

	// Act
	processors, err := meter.read()

	// Assert
	if err != nil || processors.PerformanceCores == 0 {
		t.Fatalf("the next reading = %+v, %v; want the cores as they are now", processors, err)
	}
}

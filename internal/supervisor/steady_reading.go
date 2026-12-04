package supervisor

import (
	"sync"
	"time"
)

// steadyReading keeps one reading of the machine for a processorWindow, the
// window the processor and GPU meters already keep theirs for, so every meter
// on the board reads on one steady beat (#3393). A snapshot is built on every
// change of the fleet and at least every snapshotRefresh, and a reading taken
// at each build reached the board at the builds' uneven pace. A reading that
// failed waits out its beat as one that worked does.
type steadyReading[T any] struct {
	mu    sync.Mutex
	at    time.Time
	value T
	err   error
}

// read gives the reading taken within the beat before now, or takes one with
// read.
func (r *steadyReading[T]) read(now time.Time, read func() (T, error)) (T, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at.IsZero() || now.Sub(r.at) >= processorWindow {
		r.value, r.err = read()
		r.at = now
	}
	return r.value, r.err
}

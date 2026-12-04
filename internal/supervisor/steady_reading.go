package supervisor

import (
	"sync"
	"time"
)

// steadyReading keeps one reading of the machine for a processorWindow, the
// window the processor and GPU meters already keep theirs for, so a meter on
// the board changes at most once a window (#3393). A snapshot is built on
// every change of the fleet and at least every snapshotRefresh, and a reading
// taken at each build reached the board at the builds' uneven pace. A reading
// that failed is not kept, so the next build tries again, and a clock set
// back takes a new one rather than holding the old until it catches up.
type steadyReading[T any] struct {
	mu    sync.Mutex
	at    time.Time
	value T
}

// read gives the reading taken within the window before now, or takes one
// with read.
func (r *steadyReading[T]) read(now time.Time, read func() (T, error)) (T, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at.IsZero() || now.Before(r.at) || now.Sub(r.at) >= processorWindow {
		value, err := read()
		if err != nil {
			return value, err
		}
		r.value, r.at = value, now
	}
	return r.value, nil
}

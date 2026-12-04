package supervisor

import (
	"sync"
	"time"
)

// steadyReading keeps one reading of the machine for a beat, so every reader
// within it, the meter beat and each snapshot build, shows the same reading
// and a meter on the board changes at most once a beat (#3393). A snapshot is
// built on every change of the fleet and at least every snapshotRefresh, and a
// reading taken at each build reached the board at the builds' uneven pace. A
// reading that failed is kept for its beat too, since the meter beat reads
// every second while a board is open and a drive that cannot be read would
// otherwise cost a disk read each second (#3395), and a clock set back takes a
// new reading rather than holding the old until it catches up.
type steadyReading[T any] struct {
	mu    sync.Mutex
	at    time.Time
	value T
	err   error
}

// read gives the reading taken within the beat of every before now, or takes
// one with read.
func (r *steadyReading[T]) read(now time.Time, every time.Duration, read func() (T, error)) (T, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at.IsZero() || now.Before(r.at) || now.Sub(r.at) >= every {
		r.value, r.err = read()
		r.at = now
	}
	return r.value, r.err
}

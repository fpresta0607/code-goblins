package supervisor

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// liveBeat is how often the meter beat reads the machine while a board is
// open, so the meters move on a steady beat of their own and never wait on a
// snapshot build, which reads the fleet from disk and took 5 to 55 seconds on
// 2026-12-02 (#3395). The Overlord, 2026-12-03: "Is there a better streaming
// architecture for faster realtime display of time and stats".
const liveBeat = time.Second

// liveMeters is what the meter box shows of the machine, under the keys the
// snapshot gives it, which a board's stream sends at each beat as a change of
// its own, the "live" event, carrying only what moved.
type liveMeters struct {
	Memory     *Memory     `json:"memory,omitempty"`
	Disk       *Disk       `json:"disk,omitempty"`
	Processors *Processors `json:"processors,omitempty"`
	GPU        *GPU        `json:"gpu,omitempty"`
}

// meterBeat is the beat's state: the boards open, each told of every beat by
// its channel, the meters the last snapshot built, whose marks and names a
// beat keeps, and the meters the last beat read.
type meterBeat struct {
	mu       sync.Mutex
	watchers map[chan struct{}]struct{}
	frame    liveMeters
	last     liveMeters
}

// keepMeterBeat reads the machine every beat while a board is open, and not
// at all while none is.
func (s *Service) keepMeterBeat(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.beat.mu.Lock()
			isWatched := len(s.beat.watchers) > 0
			s.beat.mu.Unlock()
			if isWatched {
				s.readMeters(now.UTC(), every)
			}
		}
	}
}

// readMeters takes one beat's readings, each at its own pace: memory every
// beat, the processors' times every beat when the dispatch reads them alone,
// and disk and the graphics adapters at the pace their readers keep. A beat
// lays them over the last snapshot's meters, so the marks the fleet sets, the
// commit holders and the busiest apps stay as that build read them, and a
// reading that fails keeps that build's. It tells each open board. A tick
// comes a moment less than a beat after a late one, so a beat takes memory
// again once its reading is half a beat old.
func (s *Service) readMeters(now time.Time, every time.Duration) {
	dispatch := s.Options.Dispatch
	if dispatch == nil {
		return
	}
	s.beat.mu.Lock()
	next := s.beat.frame
	s.beat.mu.Unlock()
	if next.Memory != nil {
		if reading, err := s.steadyMemory.read(now, every/2, dispatch.Memory); err == nil {
			memory := next.Memory.withReading(reading)
			next.Memory = &memory
		}
	}
	if next.Disk != nil && dispatch.Disk != nil {
		if disk, err := s.steadyDisk.read(now, processorWindow, dispatch.Disk); err == nil || len(disk.Drives) > 0 {
			next.Disk = &disk
		}
	}
	if next.Processors != nil && dispatch.ProcessorsNow != nil {
		if processors, err := dispatch.ProcessorsNow(); err == nil {
			processors.Next, processors.Busiest = next.Processors.Next, next.Processors.Busiest
			next.Processors = &processors
		}
	}
	if next.GPU != nil && dispatch.GPU != nil {
		if gpu, err := dispatch.GPU(); err == nil {
			next.GPU = &gpu
		}
	}
	s.beat.mu.Lock()
	defer s.beat.mu.Unlock()
	s.beat.last = next
	for ch := range s.beat.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// keepMeterFrame keeps the meters a snapshot built, which each beat lays its
// readings over.
func (s *Service) keepMeterFrame(meters liveMeters) {
	s.beat.mu.Lock()
	defer s.beat.mu.Unlock()
	s.beat.frame = meters
}

// watchMeters tells the channel it returns of every beat until its stop is
// called; the beat reads the machine only while one board watches.
func (s *Service) watchMeters() (chan struct{}, func()) {
	s.beat.mu.Lock()
	defer s.beat.mu.Unlock()
	if s.beat.watchers == nil {
		s.beat.watchers = map[chan struct{}]struct{}{}
	}
	ch := make(chan struct{}, 1)
	s.beat.watchers[ch] = struct{}{}
	return ch, func() {
		s.beat.mu.Lock()
		defer s.beat.mu.Unlock()
		delete(s.beat.watchers, ch)
	}
}

// meterKeys are the last beat's meters as a board's stream compares them,
// key by key.
func (s *Service) meterKeys() (map[string]json.RawMessage, error) {
	s.beat.mu.Lock()
	last := s.beat.last
	s.beat.mu.Unlock()
	data, err := json.Marshal(last)
	if err != nil {
		return nil, err
	}
	return keysOf(data), nil
}

// withReading is this memory with another reading's measures of the machine,
// its marks, the guard's reading and the holders it names kept.
func (m Memory) withReading(reading Memory) Memory {
	m.Available, m.Total, m.CommitAvailable, m.CommitLimit = reading.Available, reading.Total, reading.CommitAvailable, reading.CommitLimit
	m.PagedPool, m.NonpagedPool = reading.PagedPool, reading.NonpagedPool
	return m
}

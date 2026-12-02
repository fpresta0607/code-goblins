package monitor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/claudestream"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// screenReads is how many times a native screen is read before a failed read
// counts, screenReread apart.
const (
	screenReads  = 3
	screenReread = 250 * time.Millisecond
)

// NativeProber reads a native task's terminal: its host's record says whether
// the terminal still runs, and the console's own screen, read the way a
// native spawn reads it, says what the harness shows. The host ends with the
// harness it runs, so a running terminal is a live harness.
type NativeProber struct {
	StateDir string
	// ReadScreen reads a host's console; nil reads it through the host.
	ReadScreen func(host.Record) ([]string, error)
	// ReadState reads what a stream session's lines say of it; nil reads it
	// through its host.
	ReadState func(host.Record) (claudestream.Session, error)
	// Dial checks that a host answers on its pipe; nil dials it.
	Dial func(host.Record) error
}

// Inspect samples the task's native terminal. The sample names the terminal
// as its tab, gb-<id>, the way a Herdr task's tab is named.
func (p NativeProber) Inspect(ctx context.Context, meta state.TaskMeta) (EndpointSample, error) {
	if err := ctx.Err(); err != nil {
		return EndpointSample{}, err
	}
	unknown := func(detail string) EndpointSample {
		return EndpointSample{Verdict: ProbeUnknown, Detail: detail}
	}
	screens, ok := harness.NativeScreens(harness.Kind(meta.Harness))
	if !ok {
		return unknown(fmt.Sprintf("native task %s runs %s, whose screen the monitor cannot read", meta.ID, meta.Harness)), nil
	}
	// A native terminal ends with its harness, and a reboot or sign-out
	// ends every one; goblins resume brings them all back in place on their
	// own resume, and switch one alone.
	resume := fmt.Sprintf("goblins resume brings it back in place, resuming its session, as goblins switch %s --harness %s does for it alone", meta.ID, meta.Harness)
	// One the supervisor's comeback after a restart, or after Code Goblins
	// ended, holds comes back by itself, so nothing is to be done for it.
	comeback, err := state.ReadComeback(p.StateDir)
	isComingBack := err == nil && comeback.Waiting(meta.ID, meta.SpawnGen)
	if isComingBack {
		resume = "the machine restarted or Code Goblins ended, and the supervisor brings it back by itself, one goblin at a time as memory allows; nothing is to be done unless its card says it did not come back"
	}
	record, err := host.ReadRecord(p.StateDir, meta.ID)
	if errors.Is(err, fs.ErrNotExist) {
		return EndpointSample{Verdict: ProbeMissing, Detail: fmt.Sprintf("native terminal %s has no running host; %s", meta.ID, resume), IsComingBack: isComingBack}, nil
	}
	if err != nil {
		return unknown(fmt.Sprintf("native terminal %s's host record is unreadable: %v", meta.ID, err)), nil
	}
	read := p.ReadScreen
	if read == nil {
		read = host.ReadScreen
	}
	// A stream session has no screen: its rows are what its lines say, and
	// its status is Claude Code's own.
	var session claudestream.Session
	if record.Stream {
		readState := p.ReadState
		if readState == nil {
			readState = host.ReadStreamState
		}
		read = func(record host.Record) ([]string, error) {
			var err error
			session, err = readState(record)
			return session.Rows(), err
		}
	}
	// A read can fail while the terminal is alive and working, as one that
	// times out on a loaded machine does, so a failed read is read again
	// before anything is concluded from it.
	screen, err := read(record)
	for attempt := 1; err != nil && attempt < screenReads; attempt++ {
		select {
		case <-ctx.Done():
			return EndpointSample{}, ctx.Err()
		case <-time.After(screenReread):
		}
		screen, err = read(record)
	}
	if err != nil {
		// A host that was killed leaves its record behind, so only an answer
		// on its pipe says the terminal still runs.
		dial := p.Dial
		if dial == nil {
			dial = host.Answer
		}
		if dialErr := dial(record); dialErr != nil {
			return EndpointSample{Verdict: ProbeMissing, Detail: fmt.Sprintf("native terminal %s's host does not answer (%v); %s", meta.ID, dialErr, resume), IsComingBack: isComingBack}, nil
		}
		sample := unknown(fmt.Sprintf("native terminal %s's screen is unreadable: %v", meta.ID, err))
		sample.ReadFailed = true
		return sample, nil
	}
	sample := EndpointSample{
		Verdict:             ProbePresent,
		TabLabel:            "gb-" + meta.ID,
		Agent:               herdr.AgentAlive,
		Capture:             []byte(strings.Join(screen, "\n")),
		Harness:             meta.Harness,
		CountersUnavailable: true,
	}
	if record.Stream {
		switch {
		case session.IsExited:
			sample.Status, sample.Busy = herdr.AgentUnknown, herdr.BusyUnknown
		case len(session.Asks) > 0:
			sample.Status, sample.Busy = herdr.AgentBlocked, herdr.BusyIdle
		case session.IsWorking:
			sample.Status, sample.Busy = herdr.AgentWorking, herdr.BusyWorking
		default:
			sample.Status, sample.Busy, sample.InteractiveReady = herdr.AgentDone, herdr.BusyIdle, true
		}
		return sample, nil
	}
	_, dialog := screens.Dialog(screen)
	switch {
	case screens.IsWorking(screen):
		sample.Status, sample.Busy = herdr.AgentWorking, herdr.BusyWorking
	case dialog:
		sample.Status, sample.Busy = herdr.AgentBlocked, herdr.BusyIdle
	case screens.IsReady(screen):
		sample.Status, sample.Busy, sample.InteractiveReady = herdr.AgentDone, herdr.BusyIdle, true
	default:
		sample.Status, sample.Busy = herdr.AgentUnknown, herdr.BusyUnknown
	}
	return sample, nil
}

// BackendProber inspects each task with the prober of the terminal backend
// it runs in.
type BackendProber struct {
	Herdr  Prober
	Native Prober
}

// BeginScan starts the Herdr prober's cycle, which reads one snapshot of the
// whole session for every Herdr task.
func (p BackendProber) BeginScan(ctx context.Context) {
	if cycle, ok := p.Herdr.(CycleProber); ok {
		cycle.BeginScan(ctx)
	}
}

// Inspect samples meta's terminal through its backend's prober.
func (p BackendProber) Inspect(ctx context.Context, meta state.TaskMeta) (EndpointSample, error) {
	if meta.Backend == "native" {
		return p.Native.Inspect(ctx, meta)
	}
	return p.Herdr.Inspect(ctx, meta)
}

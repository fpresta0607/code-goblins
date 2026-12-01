package gatehome

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/installbase"
)

// Daemon is the gate's daemon for the home at root, as a move needs it.
// InFlight, Stop and Hold answer the gate's own no as a Refusal, which a move
// waits on; any other error of theirs ends the move.
type Daemon interface {
	// InFlight names the gate runs in flight in root's home, a run parked
	// on an answer and one in an agent step among them, and is nil when
	// there is none.
	InFlight(ctx context.Context, root string) error
	// Stop stops root's daemon by its own consent. It is refused while a
	// gate run is in flight, and never forced.
	Stop(ctx context.Context, root string) error
	// Hold keeps any daemon of root from starting and proves no gate run is
	// in flight, until release.
	Hold(ctx context.Context, root string) (release func() error, err error)
	// Start installs root's scheduled task and starts its daemon, and
	// returns once it runs. A daemon that runs already is started.
	Start(ctx context.Context, root string) error
	// Forget removes the scheduled task that starts root's daemon at
	// sign-in, which no-mistakes names after the home and a stop leaves.
	Forget(ctx context.Context, root string) error
}

// ErrGateBusy is a move that changed nothing because the gate never came to
// rest while it waited: gate runs stayed in flight, a daemon held the home,
// or another move of it ran all the while. The same move carries the home
// once the gate rests.
var ErrGateBusy = errors.New("gate home: the gate stayed busy")

// errStalled is a step of a move that made no progress for the move's Stall,
// or ran past its limit, and was ended.
var errStalled = errors.New("stalled")

// stepGrace is how long a step that was ended is given to stop before the
// move undoes without it: a read the drive never answers cannot be ended.
const stepGrace = 5 * time.Second

// Refusal is the gate's own no to a move that asks it to rest, in Err's
// words: a gate run in flight, a daemon that would not stop, or one that
// holds the home. Waiting mends it, as it mends no other error, such as a
// command that could not run or a database that could not be read.
type Refusal struct{ Err error }

func (r Refusal) Error() string { return r.Err.Error() }

func (r Refusal) Unwrap() error { return r.Err }

// Mover moves the gate's home onto the Dev Drive.
type Mover struct {
	Daemon Daemon
	// Lock is the file one move of the gate's home holds for its whole run,
	// outside every gate home, so a move started while another runs waits on
	// it as on a busy gate and asks the daemon nothing until it frees.
	Lock string
	// Env is the user's persistent environment, where NM_HOME is set.
	Env installbase.EnvStore
	// Git runs git, to point each gated checkout's no-mistakes remote at
	// its moved repository.
	Git execx.Runner
	// Tries is how many times the gate is looked at for a moment with no
	// run in flight, in which the daemon stops and is held off, before the
	// move gives up, Every apart; at least one.
	Tries int
	Every time.Duration
	Now   func() time.Time
	// Stall is how long a step of the move may go without progress before
	// the move ends it: no byte copied or proved, no record or link pointed,
	// or a call to the daemon not answered for that long (#2859). A step
	// ended while the daemon is stopped undoes the move and starts the
	// daemon on the old home again.
	Stall time.Duration
	// CopyLimit bounds each copy made while the gate still serves, and
	// DownLimit the time the gate is down, from the daemon's stop to its
	// start on the new home: the final copy of what changed, the records,
	// the links and the switch.
	CopyLimit, DownLimit time.Duration
	// Waiting is told each Refusal the move waits on: another move that
	// holds Lock, a gate run in flight, or a daemon that refused to stop or
	// to be held off.
	Waiting func(err error)
}

// Move moves the gate's home at old into the Dev Drive folder devDrive
// through one path. It holds Lock until it ends, waiting first on another
// move that holds it, and finds a home such a move carried while it waited,
// which the user's NM_HOME names in the Dev Drive folder, already there. A
// move with a single try that finds a gate run in flight gives up as a busy
// gate before it copies anything. It copies the home while the gate still
// serves and proves every copied file holds the same bytes. It then waits
// until no gate run is in flight, copies again what changed meanwhile, and
// asks the daemon to stop by its own consent, never a forced stop, and holds
// it off. Only the switch runs while
// the gate is down (#2933): the final copy of what changed since, the copy's
// own records pointed at its new place, the user's NM_HOME named at the copy,
// each gated checkout's no-mistakes remote at its moved repository, and the
// daemon started on the copy. Only once it runs there does the old home go.
// Each step ends once it makes no progress for Stall or runs past its limit
// (#2859). A step that fails or is ended undoes every step before it and,
// once the daemon was stopped, starts it on the old home again, which the
// move never changed. No gate run is in flight while it switches, so the
// daemon has none to recover on the copy.
//
// A home already in the Dev Drive folder changes nothing, and a home not made
// yet is named on the Dev Drive from the start. A home whose folders a move by
// hand put in the Dev Drive folder behind junctions moves around them: they
// stay where they are, and what else that move left in the Dev Drive folder
// is set aside and goes once the move is done. A home that is itself a
// junction to the gate's home on the Dev Drive is carried there in place.
// What either carries without a copy keeps its links, and each one that
// leads into the old home is made again to lead to the same place in the new
// one, as the copy makes its links. It returns what it did, in a line for the person, and whether the user's
// NM_HOME names the Dev Drive by this call, which an error after the switch
// does not undo.
func (m Mover) Move(ctx context.Context, old, devDrive string) (line string, isCarried bool, err error) {
	if devDrive == "" {
		return "", false, errors.New("gate home: the fleet has no Dev Drive folder to move it to")
	}
	unlock, err := m.lock(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	target := Target(devDrive)
	if isUnder(old, devDrive) {
		return "already on the Dev Drive: the gate's home is " + old + ", named by NM_HOME; nothing changed", false, nil
	}
	named, isNamed, err := m.Env.Get(Variable)
	if err != nil {
		return "", false, err
	}
	if _, statErr := os.Stat(target); isNamed && sameFolder(named, target) && statErr == nil {
		return "already on the Dev Drive: the gate's home is " + target + ", named by NM_HOME; nothing changed", false, nil
	}
	if _, err := os.Lstat(old); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(target, 0o700); err != nil {
			return "", false, err
		}
		if err := m.setEnv(target); err != nil {
			return "", false, err
		}
		return fmt.Sprintf("placed: the gate's home is %s on the Dev Drive from the start, named by NM_HOME", target), true, nil
	}
	if linked, isLink := linkTarget(old); isLink && sameFolder(linked, target) {
		return m.carryInPlace(ctx, old, target)
	}
	if max(1, m.Tries) == 1 {
		if err := m.Daemon.InFlight(ctx, old); errors.As(err, new(Refusal)) {
			if m.Waiting != nil {
				m.Waiting(err)
			}
			return "", false, fmt.Errorf("gate home: nothing moved, and the daemon was never stopped; the home moves once no gate run is in flight: %w: %w", ErrGateBusy, err)
		} else if err != nil {
			return "", false, fmt.Errorf("gate home: nothing moved, and the daemon was never stopped: %w", err)
		}
	}
	plan, err := planCopy(old, target, devDrive, m.Now())
	if err != nil {
		return "", false, err
	}
	move := &moving{mover: m, old: old, target: target, plan: plan}
	copyServing := func(ctx context.Context) error {
		if err := m.step(ctx, "copy", m.CopyLimit, func(ctx context.Context, report func(path string)) error { return plan.sync(ctx, false, report) }); err != nil {
			return fmt.Errorf("the copy to %s failed while the gate still served: %w", target, err)
		}
		return nil
	}
	if err := plan.setAside(); err != nil {
		err = fmt.Errorf("gate home: what a move by hand left in %s could not be set aside, so nothing moved, and the daemon was never stopped: %w", target, err)
		return "", false, errors.Join(err, move.undo(context.WithoutCancel(ctx)))
	}
	if err := copyServing(ctx); err != nil {
		err = fmt.Errorf("gate home: nothing moved, and the daemon was never stopped: %w", err)
		return "", false, errors.Join(err, move.undo(context.WithoutCancel(ctx)))
	}
	release, stopped, err := m.rest(ctx, old, copyServing)
	if err != nil {
		return "", false, errors.Join(err, move.undo(context.WithoutCancel(ctx)))
	}
	move.release, move.isStopped = release, true
	if err := move.run(ctx, stopped); err != nil {
		return "", false, errors.Join(err, move.undo(context.WithoutCancel(ctx)))
	}
	return move.finish(context.WithoutCancel(ctx)), true, nil
}

// carryInPlace carries a home that is itself a junction to target without a
// copy: the daemon stops and is held off, the records in target are pointed
// at it, its links into the old home are made again to lead into target,
// NM_HOME and each gated checkout's remote name it, and the daemon
// starts there. Only then the junction goes, as a link alone, and target is
// read again for the database and every repository it held before.
func (m Mover) carryInPlace(ctx context.Context, old, target string) (string, bool, error) {
	repositories, err := filepath.Glob(filepath.Join(target, "repos", "*.git"))
	if err != nil {
		return "", false, err
	}
	release, stopped, err := m.rest(ctx, old, nil)
	if err != nil {
		return "", false, err
	}
	move := &moving{mover: m, old: old, target: target, release: release, isStopped: true}
	if err := move.run(ctx, stopped); err != nil {
		return "", false, errors.Join(err, move.undo(context.WithoutCancel(ctx)))
	}
	line, err := move.unlink(repositories)
	if err == nil {
		line += move.forget(context.WithoutCancel(ctx))
	}
	return line, true, err
}

// moving is one move of the gate's home, with what it changed so far for its
// undo. release ends the daemon's hold once it stopped.
type moving struct {
	mover       Mover
	old, target string
	// plan is what the move copies, nil for a home carried in place.
	plan *copyPlan
	// mu guards what the move records for its undo, which a step ended for a
	// stall may still record while the move undoes.
	mu          sync.Mutex
	release     func() error
	isStopped   bool
	edits       []edit
	relinks     []relink
	previous    string
	hadPrevious bool
	isEnvSet    bool
	remotes     []remote
	isStarted   bool
}

// run is the switch, while the daemon is stopped and held off: each step ends
// once it makes no progress for Stall or the gate has been down DownLimit
// since stopped, when the daemon was asked to stop.
func (m *moving) run(ctx context.Context, stopped time.Time) error {
	down := stopped.Add(m.mover.DownLimit)
	step := func(name string, work func(ctx context.Context, report func(path string)) error) error {
		return m.mover.step(ctx, name, time.Until(down), work)
	}
	if m.plan != nil {
		if err := step("final copy", func(ctx context.Context, report func(path string)) error { return m.plan.sync(ctx, true, report) }); err != nil {
			return fmt.Errorf("gate home: the copy to %s failed, so nothing moved: %w", m.target, err)
		}
	}
	if err := step("records", func(ctx context.Context, report func(path string)) error {
		return pointRecords(ctx, m.old, m.target, m.keepEdit, report)
	}); err != nil {
		return fmt.Errorf("gate home: the records in %s could not be pointed at it, so nothing moved: %w", m.target, err)
	}
	inPlace := []string{m.target}
	if m.plan != nil {
		inPlace = m.plan.kept
	}
	for _, folder := range inPlace {
		err := step("links", func(ctx context.Context, report func(path string)) error {
			return walkLinks(folder, func(path, linked string) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				report(path)
				return m.rebase(path, linked)
			})
		})
		if err != nil {
			return fmt.Errorf("gate home: the links in %s that lead through %s could not be pointed at it, so nothing moved: %w", folder, m.old, err)
		}
	}
	if err := step("switch", m.switchTo); err != nil {
		return err
	}
	if err := step("daemon start", func(ctx context.Context, _ func(path string)) error {
		m.mu.Lock()
		m.isStarted = true
		m.mu.Unlock()
		return m.mover.Daemon.Start(ctx, m.target)
	}); err != nil {
		return fmt.Errorf("gate home: the daemon did not start on %s, so the move was undone: %w", m.target, err)
	}
	return nil
}

// switchTo names target with the user's NM_HOME, points each gated checkout's
// remote at its moved repository and ends the daemon's hold.
func (m *moving) switchTo(ctx context.Context, report func(path string)) error {
	report(Variable)
	previous, hadPrevious, err := m.mover.Env.Get(Variable)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	m.previous, m.hadPrevious, m.isEnvSet = previous, hadPrevious, true
	m.mu.Unlock()
	if err := m.mover.setEnv(m.target); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	report("the gated checkouts' no-mistakes remotes")
	remotes, err := repointRemotes(ctx, m.mover.Git, m.old, m.target)
	m.mu.Lock()
	m.remotes = remotes
	release := m.release
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		m.release = nil
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return release()
}

// keepEdit records a file the move may change, as it was, for the undo.
func (m *moving) keepEdit(edit edit) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.edits = append(m.edits, edit)
}

// undo reverses what the move did, last step first, and starts the daemon on
// the old home again once the move stopped it. Only then does it remove the
// copy and put back what a move by hand left aside, which the daemon on the
// old home does not use, so the gate serves again before that slow removal.
// Each call to the daemon ends once it is not answered for Stall.
func (m *moving) undo(ctx context.Context) error {
	m.mu.Lock()
	isStarted, isStopped, release := m.isStarted, m.isStopped, m.release
	isEnvSet, hadPrevious, previous := m.isEnvSet, m.hadPrevious, m.previous
	remotes, relinks, edits := slices.Clone(m.remotes), slices.Clone(m.relinks), slices.Clone(m.edits)
	m.mu.Unlock()
	daemon := func(name string, call func(ctx context.Context) error) error {
		return m.mover.step(ctx, name, m.mover.Stall, func(ctx context.Context, _ func(path string)) error { return call(ctx) })
	}
	var errs []error
	if isStarted {
		errs = append(errs,
			daemon("daemon stop", func(ctx context.Context) error { return m.mover.Daemon.Stop(ctx, m.target) }),
			daemon("daemon forget", func(ctx context.Context) error { return m.mover.Daemon.Forget(ctx, m.target) }))
	}
	errs = append(errs, restoreRemotes(ctx, m.mover.Git, remotes))
	if isEnvSet {
		if hadPrevious {
			errs = append(errs, m.mover.Env.Set(Variable, previous))
		} else {
			errs = append(errs, m.mover.Env.Unset(Variable))
		}
		errs = append(errs, m.mover.Env.Broadcast())
	}
	for _, relink := range slices.Backward(relinks) {
		errs = append(errs, relink.restore())
	}
	errs = append(errs, restoreEdits(edits))
	if release != nil {
		errs = append(errs, release())
	}
	if isStopped {
		if err := daemon("daemon start", func(ctx context.Context) error { return m.mover.Daemon.Start(ctx, m.old) }); err != nil {
			errs = append(errs, fmt.Errorf("gate home: the daemon did not start again on %s: %w", m.old, err))
		}
	}
	if m.plan != nil {
		errs = append(errs, m.plan.discard(), m.plan.restore())
	}
	return errors.Join(errs...)
}

// step runs work, which tells report what it works on each time it makes
// progress, and ends it once it made no progress for Stall or ran past
// limit: it ends work's context, gives it stepGrace to stop, and returns
// without it, since a read the drive never answers cannot be ended (#2859).
// The error names the step and the place it last worked on.
func (m Mover) step(ctx context.Context, name string, limit time.Duration, work func(ctx context.Context, report func(path string)) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	began := time.Now()
	var last atomic.Int64
	var on atomic.Pointer[string]
	last.Store(began.UnixNano())
	report := func(path string) {
		on.Store(&path)
		last.Store(time.Now().UnixNano())
	}
	done := make(chan error, 1)
	go func() { done <- work(ctx, report) }()
	tick := time.NewTicker(max(min(m.Stall, limit)/10, time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-tick.C:
		}
		var why string
		switch now := time.Now(); {
		case now.Sub(began) >= limit:
			why = fmt.Sprintf("ran past its limit of %s", max(limit, 0))
		case now.Sub(time.Unix(0, last.Load())) >= m.Stall:
			why = fmt.Sprintf("made no progress for %s", m.Stall)
		default:
			continue
		}
		if path := on.Load(); path != nil {
			why += ", last on " + *path
		}
		cancel()
		select {
		case <-done:
		case <-time.After(min(m.Stall, stepGrace)):
		}
		return fmt.Errorf("the %s step %s, so it was ended: %w", name, why, errStalled)
	}
}

// relink is a link the move made again to lead where it carried what it led
// to, with where it led before, for the undo.
type relink struct {
	path, linked            string
	isJunction, isDirectory bool
}

// rebase makes the link at path, which leads to linked, again as its own
// kind to lead to the same place in target when linked is in the old home,
// and proves at once it leads there. Any other link stays as it is.
func (m *moving) rebase(path, linked string) error {
	want := carried(m.old, m.target, linked)
	if want == linked {
		return nil
	}
	isJunction, isDirectory, err := linkKind(path)
	if err != nil {
		return err
	}
	if err := removeLink(path); err != nil {
		return err
	}
	m.mu.Lock()
	m.relinks = append(m.relinks, relink{path: path, linked: linked, isJunction: isJunction, isDirectory: isDirectory})
	m.mu.Unlock()
	if err := makeLink(path, want, isJunction, isDirectory); err != nil {
		return fmt.Errorf("the link %s could not be made again to lead to %s: %w", path, want, err)
	}
	if got, isLink := linkTarget(path); !isLink || !sameFolder(got, want) {
		return fmt.Errorf("%s does not lead to %s, where the move carries the link", path, want)
	}
	return nil
}

// restore makes the link again as its own kind to lead where it led before
// the move, removing the link the move made in its place.
func (r relink) restore() error {
	if _, err := os.Lstat(r.path); err == nil {
		if err := removeLink(r.path); err != nil {
			return err
		}
	}
	return makeLink(r.path, r.linked, r.isJunction, r.isDirectory)
}

// finish removes the old home's sign-in task, the old home, its links as
// links so what they lead to stays, and what a move by hand left aside, and
// says what the move did.
func (m *moving) finish(ctx context.Context) string {
	line := fmt.Sprintf("moved: the gate's home is %s on the Dev Drive, named by NM_HOME for every program started from now on, and its daemon runs there; %d gated checkout(s) push to it", m.target, len(m.remotes))
	line += m.forget(ctx)
	if err := removeTree(m.old); err != nil {
		line += fmt.Sprintf("; the old home %s could not be removed (%v) and stays as a backup", m.old, err)
	} else {
		line += "; the old home " + m.old + " is gone"
	}
	if err := m.plan.done(); err != nil {
		line += fmt.Sprintf("; what an earlier move left in the Dev Drive folder may stay in %s (%v)", m.plan.aside, err)
	}
	return line
}

// forget removes the old home's sign-in task once the daemon runs on the new
// one, and says so when it could not: the move is done either way.
func (m *moving) forget(ctx context.Context) string {
	if err := m.mover.Daemon.Forget(ctx, m.old); err != nil {
		return fmt.Sprintf("; the sign-in task that started the daemon on %s could not be removed (%v)", m.old, err)
	}
	return ""
}

// unlink removes the junction at the old home as a link alone, once the
// daemon runs on target, then proves target still holds its database and
// each repository it held before the move, and says what the move did.
func (m *moving) unlink(repositories []string) (string, error) {
	info, err := os.Lstat(m.old)
	if err != nil {
		return "", fmt.Errorf("gate home: the gate's home is %s, named by NM_HOME, but the junction %s could not be read: %w", m.target, m.old, err)
	}
	if !isLinkMode(info) {
		return "", fmt.Errorf("gate home: the gate's home is %s, named by NM_HOME, but %s is no longer a junction, so it stays", m.target, m.old)
	}
	if err := os.Remove(m.old); err != nil {
		return "", fmt.Errorf("gate home: the gate's home is %s, named by NM_HOME, but the junction %s could not be removed: %w", m.target, m.old, err)
	}
	var missing []string
	for _, path := range append([]string{filepath.Join(m.target, "state.sqlite")}, repositories...) {
		if _, err := os.Stat(path); err != nil {
			missing = append(missing, path)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("gate home: the junction %s is gone, but the gate's home %s lacks %s", m.old, m.target, strings.Join(missing, ", "))
	}
	return fmt.Sprintf("moved: the gate's home is %s on the Dev Drive, named by NM_HOME for every program started from now on, and its daemon runs there; %d gated checkout(s) push to it; the junction %s is gone, removed as a link", m.target, len(m.remotes), m.old), nil
}

// lock takes Lock, waiting on another move that holds it as on a busy gate,
// up to Tries times Every apart. It asks the daemon nothing.
func (m Mover) lock(ctx context.Context) (func() error, error) {
	held := Refusal{Err: fmt.Errorf("another move of the gate's home runs and holds %s", m.Lock)}
	for try := 0; try < max(1, m.Tries); try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("gate home: nothing moved, and the daemon was never stopped: %w", ctx.Err())
			case <-time.After(m.Every):
			}
		}
		unlock, isTaken, err := lockFile(m.Lock)
		if err != nil {
			return nil, fmt.Errorf("gate home: nothing moved, and the daemon was never stopped: the move's lock %s could not be taken: %w", m.Lock, err)
		}
		if isTaken {
			return unlock, nil
		}
		if m.Waiting != nil {
			m.Waiting(held)
		}
	}
	return nil, fmt.Errorf("gate home: nothing moved, and the daemon was never stopped; the home moves once no other move of it runs: %w: %w", ErrGateBusy, held)
}

// IsMoving says whether a move of the gate's home holds lock, the file every
// move holds for its whole run, now.
func IsMoving(lock string) (bool, error) {
	if _, err := os.Stat(lock); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	unlock, isTaken, err := lockFile(lock)
	if err != nil || !isTaken {
		return err == nil, err
	}
	return false, unlock()
}

func (m Mover) setEnv(target string) error {
	if err := m.Env.Set(Variable, target); err != nil {
		return err
	}
	return m.Env.Broadcast()
}

// rest brings the gate of the home at root to rest: once no gate run is in
// flight it runs catchUp, the copy of what changed while the gate served,
// when there is one, asks the daemon to stop, which the daemon refuses for a
// run of its own, and then holds it off, until all of them hold or the tries
// run out. It never asks a daemon to stop while a run is in flight, and a
// daemon it stopped but could not hold off it starts again at once; a stop
// or hold not answered for Stall counts as one that failed. It waits on the
// gate's own no alone, a Refusal: any other failure ends it at once and is
// no busy gate. A move that gives up, fails or is interrupted while it waits
// says whether the daemon was stopped and whether it runs now. It returns the
// daemon's release and when the daemon was asked to stop, where the time the
// gate is down begins.
func (m Mover) rest(ctx context.Context, root string, catchUp func(ctx context.Context) error) (func() error, time.Time, error) {
	var err error
	daemon := "the daemon was never stopped"
	call := func(ctx context.Context, name string, work func(ctx context.Context) error) error {
		return m.step(ctx, name, m.Stall, func(ctx context.Context, _ func(path string)) error { return work(ctx) })
	}
	for try := 0; try < max(1, m.Tries) && ctx.Err() == nil; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				continue
			case <-time.After(m.Every):
			}
		}
		if err = m.Daemon.InFlight(ctx, root); err == nil && catchUp != nil {
			err = catchUp(ctx)
		}
		if err == nil {
			stopped := time.Now()
			err = call(ctx, "daemon stop", func(ctx context.Context) error { return m.Daemon.Stop(ctx, root) })
			if err == nil || errors.Is(err, errStalled) {
				var release func() error
				if err == nil {
					err = call(ctx, "daemon hold", func(ctx context.Context) (holdErr error) {
						release, holdErr = m.Daemon.Hold(ctx, root)
						return holdErr
					})
				}
				if err == nil {
					return release, stopped, nil
				}
				if startErr := call(context.WithoutCancel(ctx), "daemon start", func(ctx context.Context) error { return m.Daemon.Start(ctx, root) }); startErr != nil {
					return nil, time.Time{}, fmt.Errorf("gate home: nothing moved, and the daemon was stopped and did not start again on %s: %w", root, errors.Join(err, startErr))
				}
				daemon = "the daemon was stopped and runs again on " + root
			}
		}
		if !errors.As(err, new(Refusal)) {
			break
		}
		if m.Waiting != nil {
			m.Waiting(err)
		}
	}
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case errors.As(err, new(Refusal)):
		err = fmt.Errorf("%w: %w", ErrGateBusy, err)
	default:
		return nil, time.Time{}, fmt.Errorf("gate home: nothing moved, and %s: %w", daemon, err)
	}
	return nil, time.Time{}, fmt.Errorf("gate home: nothing moved, and %s; the home moves once no gate run is in flight: %w", daemon, err)
}

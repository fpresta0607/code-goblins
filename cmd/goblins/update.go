package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/boardweb"
	"github.com/fpresta0607/code-goblins/internal/cutover"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/install"
	"github.com/fpresta0607/code-goblins/internal/installbase"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/update"
)

// Exit codes of goblins update.
const (
	// updateInstalled: the candidate serves.
	updateInstalled = 0
	// updateRolledBack: the previous build was put back and serves.
	updateRolledBack = 3
	// updateBoardDown: neither build serves.
	updateBoardDown = 4
	// updateDegraded: the previous build serves from its verified copy,
	// but an alias still needs repair by update --recover.
	updateDegraded = 5
	// updateHomeIncomplete: the candidate serves, but the home's refresh failed.
	updateHomeIncomplete = 6
)

// Bounds on the steps of an update.
var (
	// updateStopWait is how long a supervisor asked to stop has before it
	// is ended. One of this build stops within a second or two whatever its
	// cycle is doing (see supervisor.Service.watchForStop), so the wait is
	// for an older one, and for the moment a busy machine takes.
	updateStopWait = 10 * time.Second
	// updateServeWait is how long a supervisor started has to serve. It
	// is handed the watcher lock as it starts, so it waits for nothing,
	// and the wait fits inside updateBound with room to roll back.
	updateServeWait = 30 * time.Second
	// updateServeTries is how often the previous build's supervisor is
	// started before the update gives up on it.
	updateServeTries = 3
	// updatePrepareBound is how long an update has to back the previous
	// build up and stage the new one, while the board still serves. Past it
	// the update is stopped with nothing changed.
	updatePrepareBound = time.Minute
	// updateBound is how long an update has from there until the new build
	// serves, the time the board is away. Past it the update is stopped
	// and the previous build put back.
	updateBound = time.Minute
	// updateRecoverBound is how long putting the previous build back has.
	// Past it the recovery is stopped, and the next update tries again.
	updateRecoverBound = time.Minute
	// updateQuietWait is how long an update waits, before it stops the
	// supervisor, for lifecycle work in flight to finish.
	updateQuietWait = 15 * time.Second
)

// Seams a test ends the process at, or makes a journal write fail at, to
// leave an update interrupted exactly there.
var (
	updateInterrupt = func(step string) {}
	recordUpdate    = update.Record
)

// newCrossingMachine is the machine around the home h as the build at
// program moves it to goblins, a seam a test replaces with a machine of
// fakes.
var newCrossingMachine = func(h home.Home, program string) (cutover.Machine, error) {
	return crossingMachine(installbase.NewEnvStore(execx.OSRunner{}), h, program)
}

// boardBuilt is a seam for the board preflight: CI's Go jobs build no board,
// but their test binaries stand in for builds that carry one.
var boardBuilt = boardweb.Built

// noBoard says why a build that carries no board is not installed, and how
// to make one that does.
const noBoard = "this build carries no board, so it would show a page saying the board was not built in place of the board: in the checkout it was built from, run npm ci and then npm run build in the frontend folder, then build goblins.exe again"

func refuseUnbuiltBoard(command string, stderr io.Writer) bool {
	if boardBuilt() {
		return false
	}
	fmt.Fprintf(stderr, "goblins %s: %s, and run its %s; nothing was changed\n", command, noBoard, command)
	return true
}

// serveProcess is a supervisor by pid and start time, so it is never
// mistaken for a process that reused its pid.
type serveProcess struct {
	pid   int
	start time.Time
}

// runUpdate is goblins update, run by a verified candidate build to install it as
// this home's goblins.exe, or with --recover to finish an update
// that ended part way by putting the previous build back. It restarts only
// the supervisor, never a goblin's or the CEO's terminal, and leaves a board
// answering either way. Run as the home's installed build it updates the home
// from the newest published release instead, which installs itself the same
// way.
func runUpdate(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	f := flag.NewFlagSet("update", flag.ContinueOnError)
	f.SetOutput(stderr)
	recover := f.Bool("recover", false, "finish an update that ended part way by putting the previous build back")
	check := f.Bool("check", false, "say whether a newer release is published, and change nothing")
	to := f.String("to", "", "the release to update to, refused unless it is still the newest one published")
	pressed := f.String("run", "", "the Update item the Overlord pressed in the Command Center, whose grant this run takes in place of his terminal")
	work := f.Bool("work", false, "do the update's work, as the update that bounds it runs it")
	if !parseFlags(f, args) {
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	program, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	installed := !*recover && !*work && installedBuild(h, program)
	if !installed && (*check || *to != "" || *pressed != "") || *pressed != "" && (*to == "" || *check) {
		fmt.Fprintln(stderr, "goblins update: --check, --to and --run update a home from a release, so run them as the home's own goblins or ceo, and --run goes with --to")
		return 2
	}
	if !installed && !*recover && refuseUnbuiltBoard("update", stderr) {
		return 1
	}
	if h, err = pinHome(h); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := os.MkdirAll(update.Dir(h.State), 0o700); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if installed {
		return releaseUpdate(h, *check, *to, *pressed, stdout, stderr)
	}
	if !*work {
		return boundedUpdate(h, program, *recover, stdout, stderr)
	}
	endWithParent()
	// One update owns a home at a time, and its recovery the same.
	if _, err := lock.AcquireExclusiveNamed(update.Dir(h.State), update.LockName); err != nil {
		fmt.Fprintf(stderr, "goblins update: another update of this home is running: %v\n", err)
		return 1
	}
	defer lock.ReleaseExclusiveNamed(update.Dir(h.State), update.LockName)
	defer releaseWatchLock(h)

	if *recover {
		return recoverUpdate(h, stdout, stderr)
	}
	return installUpdate(h, stdout, stderr)
}

// boundedUpdate runs the update's work, or its recovery's, in a process of
// its own and ends it when it runs past its bound, so the board is never away
// for as long as a step happens to take. On 2026-10-09 an update took two
// minutes to copy three files and seven more between two lines of output,
// and the card showed it running for twelve. The work is ended where
// it is, which the journal is built for, and the previous build is put back
// by the same bounded recovery. An update ended before it prepared changed
// nothing, and says so.
func boundedUpdate(h home.Home, program string, recover bool, stdout, stderr io.Writer) int {
	began := time.Now()
	arguments := []string{"update", "--work"}
	if recover {
		arguments = append(arguments, "--recover")
	}
	code, bound, isLate := runWork(h, program, arguments, !recover, stdout, stderr)
	if !isLate {
		return code
	}
	journal, err := update.ReadJournal(h.State)
	switch {
	case recover:
		return putBackLate(bound, stderr)
	case err == nil && journal.Phase == update.Done && !journal.Started.Before(began):
		// It was ended while it tidied up after the new build served.
		fmt.Fprintf(stdout, "Updated: goblins.exe is %s, and its supervisor serves the board.\n", journal.Hash)
		return updateInstalled
	case err == nil && journal.Phase == update.RolledBack && !journal.Started.Before(began):
		// It was ended while it tidied up after putting the previous build back.
		fmt.Fprintln(stdout, "Rolled back: the previous build serves the board.")
		return updateRolledBack
	case err != nil || journal.Phase.Finished():
		fmt.Fprintf(stderr, "Failed: the update took longer than %s before it changed anything, so it was stopped and nothing was changed.\n", bound)
		return 1
	}
	fmt.Fprintf(stderr, "goblins update: the update took longer than %s, so it was stopped and the previous build is put back\n", bound)
	code, bound, isLate = runWork(h, program, []string{"update", "--work", "--recover"}, false, stdout, stderr)
	if isLate {
		return putBackLate(bound, stderr)
	}
	return code
}

// putBackLate says a recovery ran past its bound and was ended.
func putBackLate(bound time.Duration, stderr io.Writer) int {
	fmt.Fprintf(stderr, "Failed: putting the previous build back took longer than %s, so it was stopped, and the board is down until Code Goblins is opened again.\n", bound)
	return updateBoardDown
}

// runWork runs the update's work as arguments name it, with this command's
// output, and returns its exit code, or, when it ran past its bound and was
// ended, the bound it ran past. Work that prepares an update has
// updatePrepareBound until its journal says it is prepared, while the board
// still serves, and updateBound from there. A recovery has
// updateRecoverBound.
func runWork(h home.Home, program string, arguments []string, prepares bool, stdout, stderr io.Writer) (code int, bound time.Duration, isLate bool) {
	command := execx.Command(program, arguments...)
	command.Stdout, command.Stderr = stdout, stderr
	began := time.Now()
	if err := command.Start(); err != nil {
		fmt.Fprintf(stderr, "goblins update: start the update's work from %s: %v\n", program, err)
		return 1, 0, false
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	bound = updateRecoverBound
	if prepares {
		bound = updatePrepareBound
	}
	deadline := began.Add(bound)
	for {
		select {
		case err := <-exited:
			var exit *exec.ExitError
			switch {
			case err == nil:
				return 0, 0, false
			case errors.As(err, &exit):
				return exit.ExitCode(), 0, false
			}
			fmt.Fprintf(stderr, "goblins update: run %s: %v\n", program, err)
			return 1, 0, false
		case <-time.After(250 * time.Millisecond):
		}
		if prepares {
			if journal, err := update.ReadJournal(h.State); err == nil && !journal.Started.Before(began) {
				prepares, bound, deadline = false, updateBound, time.Now().Add(updateBound)
			}
		}
		if time.Now().After(deadline) {
			_ = command.Process.Kill()
			<-exited
			return 0, bound, true
		}
	}
}

// stepClock times the steps of an update for its journal.
type stepClock struct {
	journal *update.Journal
	last    time.Time
}

// done records the step that just finished and how long it took.
func (c *stepClock) done(name string) {
	now := time.Now()
	c.journal.Steps = append(c.journal.Steps, update.Step{Name: name, Took: now.Sub(c.last)})
	c.last = now
}

// stepTimes says where an update's time went, each step to a tenth of a
// second, in the order they ran.
func stepTimes(steps []update.Step) string {
	var total time.Duration
	parts := make([]string, 0, len(steps))
	for _, step := range steps {
		total += step.Took
		parts = append(parts, fmt.Sprintf("%s %.1fs", step.Name, step.Took.Seconds()))
	}
	return fmt.Sprintf("%.1fs (%s)", total.Seconds(), strings.Join(parts, ", "))
}

// lifecycleLocks are the locks lifecycle work holds under the home's state
// while it runs, by prefix, and what each is held for. Their names are the
// ones internal/spawn, internal/lifecycle, internal/cleanup and the
// supervisor's own start take. Each is held for seconds to a few minutes; a
// gate's .pipeline- lock, held for hours, is not lifecycle work.
var lifecycleLocks = []struct {
	prefix string
	// work says what holds the lock, for the task its name carries.
	work func(id string) string
}{
	{".spawn", func(string) string { return "the start of a goblin" }},
	{".ceo-launch", func(string) string { return "the start of the CEO" }},
	{".queued-", func(id string) string { return "the start of " + id }},
	{".switch-", func(id string) string { return "the start of " + id + "'s agent" }},
	{".lifecycle-", func(id string) string { return "the pause, resume or stop of " + id }},
	{".cleanup-", func(id string) string { return "the clean-up of " + id }},
}

// lifecycleInFlight names the lifecycle work whose lock a process that runs
// holds under stateDir.
func lifecycleInFlight(stateDir string) []string {
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return nil
	}
	var inFlight []string
	for _, entry := range entries {
		name, isLock := strings.CutSuffix(entry.Name(), ".lock")
		if !isLock {
			continue
		}
		for _, held := range lifecycleLocks {
			id, ok := strings.CutPrefix(name, held.prefix)
			if !ok || id != "" && !strings.HasSuffix(held.prefix, "-") {
				continue
			}
			if holder, err := lock.ReadNamed(stateDir, entry.Name()); err == nil && holder.Alive() {
				// A lock that says what it is held for, as the spawn lock
				// does, is named in its own words.
				work := held.work(id)
				if holder.Purpose != "" {
					work = holder.Purpose
				}
				inFlight = append(inFlight, work)
			}
			break
		}
	}
	return inFlight
}

// awaitLifecycleWork gives lifecycle work in flight, a start, a pause, a
// resume or a clean-up, up to updateQuietWait to finish before the supervisor
// is stopped and the programs are swapped under it, and says what it waits
// for. That work runs in processes of its own, which an update never ends, so
// work still running past the wait carries on by itself while the update goes
// on. On 2026-10-09 a clean-up and a resume of one task were in flight when
// an update stopped the supervisor under them. The lock of this update
// refuses new such work meanwhile (see refusedWhileInstalling).
func awaitLifecycleWork(stateDir string, stdout io.Writer) {
	inFlight := lifecycleInFlight(stateDir)
	if len(inFlight) == 0 {
		return
	}
	fmt.Fprintf(stdout, "Waiting for %s to finish before the board restarts.\n", strings.Join(inFlight, " and "))
	for deadline := time.Now().Add(updateQuietWait); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if inFlight = lifecycleInFlight(stateDir); len(inFlight) == 0 {
			return
		}
	}
	fmt.Fprintf(stdout, "%s still runs after %s, so the board restarts now and that work carries on by itself.\n", upperFirst(strings.Join(inFlight, " and ")), updateQuietWait)
}

// refusedWhileInstalling refuses a lifecycle command, one that starts, stops
// or moves a goblin's terminal or removes its worktree, started while an
// update of the home installs, with one sentence and before it changes
// anything: the update swaps the programs such a command starts a terminal
// from, and restarts the supervisor under it. Work already under way is left
// to finish (see awaitLifecycleWork).
func refusedWhileInstalling(args []string, stderr io.Writer, runtime commandRuntime) bool {
	name := args[0]
	switch name {
	case "spawn", "switch", "pause", "resume", "kill", "cleanup":
	case "helper":
		if len(args) > 1 {
			name += " " + args[1]
		}
	default:
		return false
	}
	h, err := runtime.resolveHome()
	if err != nil || !update.Installing(h.State) {
		return false
	}
	fmt.Fprintf(stderr, "goblins %s: Code Goblins is installing an update, so this did not run and can be tried again in a minute\n", name)
	return true
}

// upperFirst is text with its first letter a capital.
func upperFirst(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// recoverAddress is the address a previous build's supervisor starts on when
// an update is recovered: the one this home's board record names, the one it
// last served on whether or not that supervisor still answers, and the
// board's own only when no record can be read.
func recoverAddress(h home.Home) string {
	if record, err := readBoardRecord(h.State); err == nil {
		return strings.TrimPrefix(record.URL, "http://")
	}
	return boardAddress()
}

// installUpdate installs the running binary, a candidate build that is not
// one of the home's installed programs.
func installUpdate(h home.Home, stdout, stderr io.Writer) int {
	began := time.Now()
	candidate, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// An earlier update whose journal cannot be read, or is another home's
	// and unfinished, is never overwritten: its verified copies are the way
	// back. A finished update of another home, such as this one before it
	// moved, or one a build before the rename made, is history: nothing it
	// kept is a way back any more.
	var unfinished *update.Journal
	switch last, err := update.ReadJournal(h.State); {
	case errors.Is(err, os.ErrNotExist):
	case err != nil && cutover.FinishedOldUpdate(h.State):
	case err == nil && journalFolder(h, last) == "" && last.Phase.Finished():
	case err == nil && journalFolder(h, last) == "":
		fmt.Fprintf(stderr, "goblins update: the last update's journal is for %s, not this home %s, and that update stopped at %s, so nothing was changed, and its journal and copies in %s are kept as its way back\n", last.Root, h.Root, last.Phase, update.Dir(h.State))
		return 1
	default:
		if err == nil {
			err = update.Validate(last, journalFolder(h, last), h.State)
		}
		if err != nil {
			fmt.Fprintf(stderr, "goblins update: the last update's journal cannot be trusted (%v), so nothing was changed, and journal.json, candidate.exe and the previous-*.exe copies in %s are kept as they are\n", err, update.Dir(h.State))
			return 1
		}
		if !last.Phase.Finished() {
			unfinished = &last
		}
	}
	// The update stops only this home's own supervisor, so one it cannot
	// prove is refused before anything changes, never left serving behind a
	// rollback that cannot start the previous build.
	if err := unprovedSupervisor(h); err != nil {
		fmt.Fprintf(stderr, "goblins update: %v. An update stops only this home's own supervisor, so nothing was changed.\n", err)
		return 1
	}
	// An earlier update of this home that stopped part way is finished first,
	// by putting its previous build back, so the update that Try again on the
	// card runs asks for nothing to be done by hand before it.
	if unfinished != nil {
		fmt.Fprintf(stdout, "An earlier update stopped at %s, so the previous build is put back first.\n", unfinished.Phase)
		if code := rollBack(h, unfinished, recoverAddress(h), fmt.Errorf("the earlier update stopped at %s", unfinished.Phase), stdout, stderr); code != updateRolledBack {
			return code
		}
	}
	// The build is swapped where the home keeps it: bin, or the root of a
	// home a build before bin set up.
	programs := h.Programs()
	if _, err := os.Stat(filepath.Join(programs, "goblins.exe")); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stderr, "goblins update: the home %s holds no goblins.exe, in bin or at its root, so it has no build to update and nothing was changed. Set it up with this build's goblins install.\n", h.Root)
		return 1
	}

	// A home an older build made of a checkout has no marker, which that
	// build did not need and the candidate takes a home by; marked first, the
	// home is one to the candidate's commands and hooks the moment it serves,
	// and to the previous build after a rollback as before.
	switch marked, err := install.MarkHome(h.Root); {
	case err != nil:
		fmt.Fprintf(stderr, "goblins update: %v, so nothing was changed\n", err)
		return 1
	case marked:
		fmt.Fprintf(stdout, "Marked %s as a CEO home with %s, which this build's commands and hooks look for.\n", h.Root, home.InstalledMarker)
	}
	// Prepare is where an update waits for the virus scanner to read the
	// staged build, so an update its bound ends here says what it waited on.
	fmt.Fprintln(stdout, "Preparing: the previous build is backed up and this one is staged beside it and read back once, which waits for the virus scanner to read it. The board serves meanwhile.")
	journal, err := update.Prepare(programs, h.State, candidate)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	clock := &stepClock{journal: journal, last: began}
	clock.done("prepare")
	updateInterrupt("prepared")
	// An update trusts a build because the Overlord ran it; nothing here
	// checks who built it, so it says so and names what he can check.
	fmt.Fprintf(stdout, "Installing the build that runs this command, SHA-256 %s. An update checks no code signature, so the build is yours to check: compare that SHA-256 with the build you made or were given.\n", journal.Hash)
	fmt.Fprintf(stdout, "Prepared: the previous build is backed up in %s, and it is put back by itself if this update does not finish.\n", update.Dir(h.State))

	// The supervisor is restarted on the address the one stopped here serves,
	// so a home on an address of its own keeps it whatever shell runs the
	// update.
	awaitLifecycleWork(h.State, stdout)
	clock.done("wait")
	address := boardAddress()
	if running, ok := homeSupervisor(h.State); ok {
		if record, err := readBoardRecord(h.State); err == nil && record.PID == running.pid {
			address = strings.TrimPrefix(record.URL, "http://")
		}
		fmt.Fprintf(stdout, "Stopping the supervisor (pid %d).\n", running.pid)
		if err := endSupervisor(h, running); err != nil {
			return rollBack(h, journal, address, fmt.Errorf("stop the supervisor: %w", err), stdout, stderr)
		}
	}
	if err := takeWatchLock(h); err != nil {
		return rollBack(h, journal, address, err, stdout, stderr)
	}
	clock.done("stop")
	if err := recordUpdate(h.State, journal, update.Stopped, ""); err != nil {
		return rollBack(h, journal, address, err, stdout, stderr)
	}
	updateInterrupt("stopped")

	// A home a release before the rename set up moves to goblins in this
	// update, planned now that its supervisor no longer writes the state it
	// reads, and made once the build is swapped, before the supervisor starts
	// under the new names. The journal names the move's undo folder from the
	// swap on, before the move begins, so a rollback after a process ended
	// part way through it undoes what it made.
	crossedAt := time.Now()
	var crossing cutover.Machine
	var crossingPlan cutover.Plan
	isCrossing := cutover.PreRename(h.Root)
	if isCrossing {
		if crossing, err = newCrossingMachine(h, candidate); err == nil {
			crossingPlan, err = crossing.PlanCrossing(crossedAt)
		}
		if err != nil {
			return rollBack(h, journal, address, fmt.Errorf("plan the move of the home to goblins: %w", err), stdout, stderr)
		}
		journal.Crossing = cutover.BackupFolder(h.Root, crossedAt)
	}

	if err := update.Swap(journal); err != nil {
		return rollBack(h, journal, address, err, stdout, stderr)
	}
	clock.done("swap")
	if err := recordUpdate(h.State, journal, update.Swapped, ""); err != nil {
		return rollBack(h, journal, address, err, stdout, stderr)
	}
	updateInterrupt("swapped")

	if isCrossing {
		fmt.Fprintln(stdout, "Moving the home to goblins: its programs, settings, hooks, skills, scheduled job, credentials and records take the new names, and what it changes is kept to undo.")
		if _, err := crossing.Apply(crossingPlan, crossedAt); err != nil {
			return rollBack(h, journal, address, fmt.Errorf("move the home to goblins: %w", err), stdout, stderr)
		}
		clock.done("cross")
		updateInterrupt("crossed")
	}

	// A key the candidate no longer reads makes it refuse config/fleet.json,
	// and with it every start, so it goes before the supervisor starts; one
	// that cannot be taken out puts the previous build back, which reads it.
	retired, err := fleetconfig.RetireKeys(h.Root)
	if err != nil {
		return rollBack(h, journal, address, err, stdout, stderr)
	}
	if retired != "" {
		fmt.Fprintf(stdout, "Settings: %s.\n", retired)
	}
	started, err := startSupervisor(h, filepath.Join(programs, "goblins.exe"), address)
	if err != nil {
		return rollBack(h, journal, address, err, stdout, stderr)
	}
	updateInterrupt("started")
	journal.Attempts = append(journal.Attempts, update.Attempt{PID: started.pid, Start: started.start, Program: filepath.Join(programs, "goblins.exe")})
	if err := recordUpdate(h.State, journal, update.Swapped, ""); err != nil {
		return rollBack(h, journal, address, err, stdout, stderr)
	}
	if err := awaitSupervisor(h.State, started, true); err != nil {
		return rollBack(h, journal, address, err, stdout, stderr)
	}
	clock.done("start")
	// A success the journal cannot record is not one: a later --recover
	// would put the previous build back over a build that serves, so the
	// update rolls back now instead.
	if err := recordUpdate(h.State, journal, update.Done, "the candidate serves"); err != nil {
		return rollBack(h, journal, address, fmt.Errorf("record the update as done: %w", err), stdout, stderr)
	}
	update.CleanUp(journal)
	_, running := update.RemoveAsideCopies(programs)
	for _, kept := range running {
		fmt.Fprintf(stdout, "Kept %s: something still runs it, and the janitor removes it once nothing does.\n", kept)
	}
	fmt.Fprintf(stdout, "Updated: goblins.exe in %s is %s, and its supervisor (pid %d) serves the board. It took %s.\n", programs, journal.Hash, started.pid, stepTimes(journal.Steps))
	if journal.Crossing != "" {
		fmt.Fprintf(stdout, "Moved the home to goblins: the command is goblins and the settings begin GOBLINS_. A terminal opened before this update needs opening again, and the goblins' and the CEO's terminals restart under the new names once each is idle. The way back, with the fleet paused: goblins cutover --undo '%s'\n", journal.Crossing)
	}
	// The desktop window beside the candidate follows the update into the
	// home, beside goblins.exe. It takes no part in it: the window of the
	// previous build shows this build's board, so one that could not be
	// replaced leaves the update done.
	if err := install.CarryWindow(programs, candidate, stdout); err != nil {
		fmt.Fprintf(stderr, "goblins update: the update is done, but the desktop window in %s was not replaced, and the one there keeps working: %v\n", programs, err)
	}
	// So does the hook program, goblins built as a windowed program, which the
	// goblins' hooks run only while it is the candidate's build: one that
	// could not be replaced leaves them on goblins.exe.
	if err := install.CarryHookProgram(programs, candidate, stdout); err != nil {
		fmt.Fprintf(stderr, "goblins update: the update is done, but the hook program in %s was not replaced, so goblins' hooks run goblins.exe: %v\n", programs, err)
	}
	return updateInstalled
}

// recoverUpdate finishes an update that ended part way by putting the
// previous build back and starting its supervisor, deciding from what each
// alias holds rather than from how far the journal says it got. A journal it
// cannot read, or that is not this home's, changes nothing.
func recoverUpdate(h home.Home, stdout, stderr io.Writer) int {
	journal, err := update.ReadJournal(h.State)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stdout, "No update of the home %s to recover.\n", h.Root)
		return 0
	}
	if err == nil && journalFolder(h, journal) == "" {
		err = fmt.Errorf("it is for %s, not this home %s", journal.Root, h.Root)
	}
	if err == nil {
		err = update.Validate(journal, journalFolder(h, journal), h.State)
	}
	if err != nil {
		fmt.Fprintf(stderr, "goblins update: the update's journal cannot be trusted (%v), so nothing was changed\n", err)
		return 1
	}
	if journal.Phase.Finished() {
		fmt.Fprintf(stdout, "The last update of this home finished: %s.\n", journal.Outcome)
		return 0
	}
	if err := unprovedSupervisor(h); err != nil {
		fmt.Fprintf(stderr, "goblins update: %v. Recovery stops only this home's own supervisor, so nothing was changed. Stop it with goblins stop, and the next update puts the previous build back first.\n", err)
		return 1
	}
	return rollBack(h, &journal, recoverAddress(h), fmt.Errorf("the update stopped at %s", journal.Phase), stdout, stderr)
}

// rollBack puts the previous build back and starts its supervisor on
// address, and says whether the board serves. The verified backups are copied
// back, never moved, so a rollback that stops part way can run again.
func rollBack(h home.Home, journal *update.Journal, address string, cause error, stdout, stderr io.Writer) int {
	clock := &stepClock{journal: journal, last: time.Now()}
	fmt.Fprintf(stderr, "goblins update: %v, so the previous build is put back\n", cause)
	_ = recordUpdate(h.State, journal, update.RollingBack, cause.Error())
	updateInterrupt("rolling-back")
	endHomeSupervisors(h, journal, stderr)
	// A supervisor that could not be stopped keeps the lock, and is judged
	// below by the build it runs.
	if err := takeWatchLock(h); err != nil {
		fmt.Fprintf(stderr, "goblins update: %v\n", err)
	}
	// The previous build may be one from before the rename, which reads this
	// process's settings only by the old names, whether or not the home moved
	// yet. A move of the home to goblins is undone first, so it starts on the
	// home and the settings it knows.
	cutover.HandBackSettings()
	if journal.Crossing != "" {
		if err := undoCrossing(h, journal.Crossing); err != nil {
			fmt.Fprintf(stderr, "goblins update: the move of the home to goblins was not undone (%v), and %s keeps how to undo it\n", err, journal.Crossing)
		} else {
			journal.Crossing = ""
			_ = recordUpdate(h.State, journal, update.RollingBack, "")
		}
	}
	updateInterrupt("restoring")
	restoreErr := update.Restore(journal)
	if restoreErr != nil {
		fmt.Fprintf(stderr, "goblins update: %v, so the previous build starts from a copy proved to be it\n", restoreErr)
	}
	// A supervisor that could not be stopped still serves; it is the
	// rollback's result only when the program it runs now is proved the
	// previous build, never a candidate answering from its moved-aside file.
	if running, ok := homeSupervisor(h.State); ok && restoreErr == nil && runsPreviousBuild(running, journal) && serves(h.State, running, false) == nil {
		return rolledBack(h, journal, running, "the previous build's supervisor still serves after: "+cause.Error(), stdout, stderr)
	}
	var lastErr error
	for try := 0; try < updateServeTries; try++ {
		program, held, err := previousProgram(journal)
		if err != nil {
			lastErr = err
			break
		}
		started, err := startSupervisor(h, program, address)
		held.Close()
		if err == nil {
			journal.Attempts = append(journal.Attempts, update.Attempt{PID: started.pid, Start: started.start, Program: program})
			_ = recordUpdate(h.State, journal, update.RollingBack, "")
			if err = awaitSupervisor(h.State, started, false); err == nil {
				clock.done("put back")
				if restoreErr != nil {
					_ = recordUpdate(h.State, journal, update.Degraded, fmt.Sprintf("the previous build serves from %s (pid %d); goblins.exe still needs repair: %v", program, started.pid, restoreErr))
					fmt.Fprintf(stderr, "Rolled back: the previous build serves the board from %s (pid %d), but goblins.exe is not repaired yet, and the next update repairs it first.\n", program, started.pid)
					return updateDegraded
				}
				return rolledBack(h, journal, started, "the previous build serves again after: "+cause.Error(), stdout, stderr)
			}
			// A supervisor that runs but does not serve keeps the lock it
			// was handed from the next try: end it, and only it.
			if endErr := endSupervisor(h, started); endErr != nil {
				err = errors.Join(err, endErr)
			}
		}
		lastErr = err
	}
	_ = recordUpdate(h.State, journal, update.RollingBack, "the previous build did not serve: "+lastErr.Error())
	fmt.Fprintf(stderr, "Failed: neither build serves the board (%v), so it is down until Code Goblins is opened again, and the next update puts the previous build back first.\n", lastErr)
	return updateBoardDown
}

// undoCrossing undoes the move of the home h to goblins whose undo folder is
// folder; one already undone, whose folder is gone, or one that ended before
// it wrote how to undo it, which it does before it changes anything, has
// nothing to undo.
func undoCrossing(h home.Home, folder string) error {
	if _, err := os.Stat(filepath.Join(folder, cutover.UndoFile)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	machine, err := newCrossingMachine(h, "")
	if err != nil {
		return err
	}
	return machine.Undo(folder)
}

// rolledBack finishes a rollback whose previous build serves: it records the
// update as rolled back and only then removes what it moved aside. A record
// that fails keeps every file, so the next update, or update --recover, can
// still finish it.
func rolledBack(h home.Home, journal *update.Journal, running serveProcess, outcome string, stdout, stderr io.Writer) int {
	if err := recordUpdate(h.State, journal, update.RolledBack, outcome); err != nil {
		fmt.Fprintf(stderr, "Rolled back: the previous build serves the board (pid %d), but the update's journal could not record it (%v), so the next update finishes the rollback first.\n", running.pid, err)
		return updateRolledBack
	}
	update.CleanUp(journal)
	fmt.Fprintf(stdout, "Rolled back: the previous build serves the board (pid %d).\n", running.pid)
	return updateRolledBack
}

// resolvedFrom is path as a process working in folder resolves it: an
// absolute path as it is, a rooted one on that folder's drive, and any other
// relative to the folder.
func resolvedFrom(folder, path string) string {
	switch {
	case filepath.IsAbs(path):
		return path
	case strings.HasPrefix(path, `\`) || strings.HasPrefix(path, "/"):
		return filepath.VolumeName(folder) + path
	default:
		return filepath.Join(folder, path)
	}
}

// pinHome makes the home's root and state absolute against this process's
// folder and names both in this process's environment, which every
// supervisor it starts inherits. A relative GOBLINS_HOME or GOBLINS_STATE_OVERRIDE
// resolves against each process's own folder, and those supervisors run in
// the home's root, not here: pinned, the update, its supervisors, its journal
// and its recovery line all mean the one home and state.
func pinHome(h home.Home) (home.Home, error) {
	var err error
	if h.Root, err = filepath.Abs(h.Root); err != nil {
		return h, err
	}
	if h.State, err = filepath.Abs(h.State); err != nil {
		return h, err
	}
	if err := os.Setenv("GOBLINS_HOME", h.Root); err != nil {
		return h, err
	}
	return h, os.Setenv("GOBLINS_STATE_OVERRIDE", h.State)
}

// previousProgram is the program the previous build's supervisor starts
// from: goblins.exe once it is put back, or, while it cannot be, a verified
// copy, which runs the previous build as well as the alias would. Each is
// hashed through a handle that keeps it from changing until it is closed, and
// the caller closes it only once the supervisor has started, so a program
// whose content is not the previous build never runs; with none proved,
// nothing is started.
func previousProgram(journal *update.Journal) (string, *os.File, error) {
	programs := []string{filepath.Join(journal.Root, "goblins.exe")}
	for _, alias := range journal.Aliases {
		programs = append(programs, alias.Backup)
	}
	for _, program := range programs {
		held, hash, err := update.Hold(program)
		if err != nil {
			continue
		}
		if isPreviousBuild(hash, journal) {
			return program, held, nil
		}
		held.Close()
	}
	return "", nil, errors.New("no copy of the previous build still hashes to the build it replaced, so none was started")
}

func isPreviousBuild(hash string, journal *update.Journal) bool {
	for _, alias := range journal.Aliases {
		if hash == alias.Previous {
			return true
		}
	}
	return false
}

// endHomeSupervisors ends every supervisor this update may have started or
// left: those the journal recorded, the one holding this home's watcher
// lock, and any started since the update began from this home's programs,
// such as one started just before the process running the update ended.
func endHomeSupervisors(h home.Home, journal *update.Journal, stderr io.Writer) {
	var supervisors []serveProcess
	for _, attempt := range journal.Attempts {
		// An attempt is trusted only as far as it names this home's
		// program, started during this update; ending it proves the rest.
		if homeProgram(h, attempt.Program) && !attempt.Start.Before(journal.Started.Add(-time.Second)) {
			supervisors = append(supervisors, serveProcess{pid: attempt.PID, start: attempt.Start})
		}
	}
	if running, ok := homeSupervisor(h.State); ok {
		supervisors = append(supervisors, running)
	}
	supervisors = append(supervisors, homeServesSince(h, journal.Started)...)
	ended := map[int]bool{}
	for _, running := range supervisors {
		if ended[running.pid] || !processIs(running) {
			continue
		}
		ended[running.pid] = true
		if err := endSupervisor(h, running); err != nil {
			fmt.Fprintf(stderr, "goblins update: %v\n", err)
		}
	}
}

// homeSupervisor is the supervisor holding this home's watcher lock, proved
// by the lock record's pid, start time and host. A process holding the lock
// itself, between the supervisor it stopped and the one it starts, is not
// one.
func homeSupervisor(stateDir string) (serveProcess, bool) {
	holder, err := lock.ReadNamed(stateDir, ".watch.lock")
	if err != nil || holder.Session != "exclusive-spawn" || holder.PID <= 0 || holder.PID == os.Getpid() || !holder.VerifiedAlive() {
		return serveProcess{}, false
	}
	return serveProcess{pid: holder.PID, start: holder.Start}, true
}

// homeServesSince finds supervisors running from this home's programs, the
// aliases or the update's verified copies, started at since or later.
func homeServesSince(h home.Home, since time.Time) []serveProcess {
	processes, err := proc.Processes()
	if err != nil {
		return nil
	}
	var found []serveProcess
	for _, process := range processes {
		if !homeImages[strings.ToLower(process.ExeBase)] {
			continue
		}
		start, ok := proc.StartTime(process.PID)
		if !ok || start.Before(since.Add(-time.Second)) {
			continue
		}
		identity, err := proc.Identify(process.PID, start)
		if err != nil || homeServe(h)(identity) != nil {
			continue
		}
		found = append(found, serveProcess{pid: process.PID, start: start})
	}
	return found
}

// homeImages are the program names a supervisor of a home runs as.
var homeImages = map[string]bool{"goblins.exe": true, "previous-goblins.exe": true}

// homeServe accepts a process that is this home's supervisor: a program of
// this home, by the image it has loaded, running serve for this home as
// home.Resolve finds one, from GOBLINS_HOME or else the per-user home its
// LOCALAPPDATA names, with GOBLINS_STATE_OVERRIDE or else the home's state,
// each by its old name where a release before the rename started it. A
// supervisor can run from any folder, and the fleet runs scratch supervisors
// from the same binary for other homes and states, none of them this home's.
func homeServe(h home.Home) func(proc.Identity) error {
	return func(identity proc.Identity) error {
		if err := serveRole(identity.Arguments); err != nil {
			return err
		}
		if !homeProgram(h, identity.Image) {
			return fmt.Errorf("it runs %s, not a program of this home", identity.Image)
		}
		// Its home and state are where its own file operations land: a
		// relative name resolves against its own working folder.
		root := cutover.SettingIn(identity.Environment, "GOBLINS_HOME")
		if root == "" {
			local := identity.Getenv("LOCALAPPDATA")
			if local == "" {
				return errors.New("it names no home: neither GOBLINS_HOME nor LOCALAPPDATA is set in its environment")
			}
			root = filepath.Join(resolvedFrom(identity.Directory, local), "CodeGoblins")
		} else {
			root = resolvedFrom(identity.Directory, root)
		}
		state := cutover.SettingIn(identity.Environment, "GOBLINS_STATE_OVERRIDE")
		if state == "" {
			state = filepath.Join(root, "state")
		} else {
			state = resolvedFrom(identity.Directory, state)
		}
		if !sameHomePath(root, h.Root) || !sameHomePath(state, h.State) {
			return fmt.Errorf("it serves the home %s with state %s, not this one", root, state)
		}
		return nil
	}
}

func sameHomePath(a, b string) bool {
	return fsx.EqualPath(filepath.Clean(a), filepath.Clean(b))
}

// journalFolder is the folder of this home's build that the journal's update
// swapped: bin, or the root, where a home a build before bin set up keeps its
// build and its updates swapped it. A journal of another home names neither
// and gets "".
func journalFolder(h home.Home, journal update.Journal) string {
	for _, folder := range []string{h.Bin(), h.Root} {
		if sameHomePath(journal.Root, folder) {
			return folder
		}
	}
	return ""
}

// runsPreviousBuild reports whether the program the supervisor runs now, read
// from its process, hashes to the build the update replaced.
func runsPreviousBuild(running serveProcess, journal *update.Journal) bool {
	identity, err := proc.Identify(running.pid, running.start)
	if err != nil {
		return false
	}
	hash, err := update.HashFile(identity.Image)
	return err == nil && isPreviousBuild(hash, journal)
}

// homeProgram reports whether program is one of this home's: an alias in its
// bin, one at its root, where an older install put them and an install keeps
// them current, or a verified copy an update keeps.
func homeProgram(h home.Home, program string) bool {
	directory := filepath.Clean(filepath.Dir(program))
	for _, folder := range []string{h.Bin(), h.Root, update.Dir(h.State)} {
		if fsx.EqualPath(directory, filepath.Clean(folder)) {
			return true
		}
	}
	return false
}

// fleetHeld is the home's fleet this process holds from its first stop of
// the supervisor until it ends (endSupervisor).
var fleetHeld *fleetjob.Held

// endSupervisor asks the supervisor to stop and waits for it to exit,
// ending it, and it alone, when it does not. A supervisor asked to stop
// leaves its fleet running, and this process holds the fleet's job until it
// ends, so the supervisor it starts next takes the same fleet over. One that
// does not stop is ended only once its fleet is left running, as a stop
// leaves it.
func endSupervisor(h home.Home, running serveProcess) error {
	if !processIs(running) {
		return nil
	}
	if err := provedHomeSupervisor(h, running); err != nil {
		return fmt.Errorf("pid %d is not proved this home's supervisor (%v), so it was left running", running.pid, err)
	}
	var holdErr error
	if fleetHeld == nil {
		fleetHeld, holdErr = fleetjob.Hold(h.State)
		if errors.Is(holdErr, fleetjob.ErrNoFleet) {
			holdErr = nil
		}
	}
	// The supervisor hands this process the watcher lock as it ends, where
	// it is of a build that reads the request's successor.
	if err := supervisor.RequestStopFor(h.State, running.pid, os.Getpid()); err != nil {
		return err
	}
	if awaitExit(running, updateStopWait) {
		return nil
	}
	if holdErr != nil {
		return fmt.Errorf("the supervisor (pid %d) did not stop, and was left running, since ending it would end every goblin: its fleet could not be held: %w", running.pid, holdErr)
	}
	if fleetHeld != nil {
		if err := fleetHeld.Release(); err != nil {
			return fmt.Errorf("the supervisor (pid %d) did not stop, and was left running, since ending it would end every goblin: its fleet could not be left running: %w", running.pid, err)
		}
	}
	if err := proc.TerminateVerifiedIn(running.pid, running.start, homeServe(h)); err != nil && processIs(running) {
		if fleetHeld != nil {
			err = errors.Join(err, fleetHeld.Arm())
		}
		return fmt.Errorf("the supervisor (pid %d) did not stop and could not be ended: %w", running.pid, err)
	}
	if !awaitExit(running, 10*time.Second) {
		return fmt.Errorf("the supervisor (pid %d) still runs", running.pid)
	}
	return nil
}

// unprovedSupervisor says why this home's watcher lock may be held by a
// supervisor this update cannot prove is this home's, or nothing when the
// lock is free, is held by a watcher (which a supervisor takes over), names a
// supervisor proved to have ended or a pid now another process's, or is held
// by a supervisor proved this home's. It reads the lock as the lock package
// does: a holder that may still run but cannot be verified, as one on another
// host or one this user cannot inspect is, counts as running; content that
// stays empty or malformed through the grace lock.acquire gives a holder
// mid-write (3 reads over 150 ms) is a crash orphan the next supervisor's lock
// reclaims; and a record the system cannot read proves nothing either way.
func unprovedSupervisor(h home.Home) error {
	var holder *lock.Info
	var err error
	var unread *os.PathError
	for reads, first := 1, time.Now(); ; reads++ {
		holder, err = readWatchLock(h.State, ".watch.lock")
		if err == nil || errors.As(err, &unread) || reads >= 3 && time.Since(first) >= 150*time.Millisecond {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if unread != nil {
		return fmt.Errorf("the watcher lock's record cannot be read (%v), so who holds it is not proved", err)
	}
	if err != nil {
		return nil
	}
	if holder.Session != "exclusive-spawn" || !holder.Alive() {
		return nil
	}
	if !holder.VerifiedAlive() {
		return fmt.Errorf("the watcher lock is held by pid %d on %q, which may still be running but cannot be verified as this home's supervisor", holder.PID, holder.Hostname)
	}
	if err := provedHomeSupervisor(h, serveProcess{pid: holder.PID, start: holder.Start}); err != nil {
		return fmt.Errorf("the watcher lock is held by pid %d, which is not proved this home's supervisor (%v)", holder.PID, err)
	}
	return nil
}

// readWatchLock is how unprovedSupervisor reads the watcher lock's record, a
// seam for a test that finishes writing the record between two of its reads.
var readWatchLock = lock.ReadNamed

// provedHomeSupervisor proves the running process this home's supervisor by
// the identity it runs with.
func provedHomeSupervisor(h home.Home, running serveProcess) error {
	identity, err := proc.Identify(running.pid, running.start)
	if err != nil {
		return err
	}
	return homeServe(h)(identity)
}

// serveRole accepts the command line of a supervisor: goblins, or an
// update's verified copy of it, running serve.
func serveRole(arguments []string) error {
	if len(arguments) > 1 {
		name := strings.TrimSuffix(strings.ToLower(filepath.Base(arguments[0])), ".exe")
		if (name == "goblins" || name == "previous-goblins") && arguments[1] == "serve" {
			return nil
		}
	}
	return fmt.Errorf("it runs %q, not goblins serve", strings.Join(arguments, " "))
}

// processIs reports whether the process still runs as itself: not ended, and
// created at its start time. Windows keeps an ended process's start time
// readable while any handle to it stays open, so the lock's identity proof,
// which reads the exit status first, decides.
func processIs(running serveProcess) bool {
	hostname, _ := os.Hostname()
	return (&lock.Info{PID: running.pid, Start: running.start, Hostname: hostname}).VerifiedAlive()
}

func awaitExit(running serveProcess, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if !processIs(running) {
			return true
		}
	}
	return !processIs(running)
}

// takeWatchLock takes this home's watcher lock for the process restarting its
// supervisor, which holds it from the moment the supervisor it stopped let
// go until the one it starts has it (see startSupervisor), and an update
// through its rollback too. No supervisor of either build that starts in
// between, as one a goblins opened beside the update starts, can then take
// it, and neither can the CEO's Stop hook. On 2026-10-09 two supervisors
// the update had not started did: the first served when the new build's
// supervisor started, which exited, and the second, started while the
// rollback restored the files, held the lock the previous build was then
// refused three times. A watcher holding the lock hands it over, as it does to
// serve. A supervisor of this home holding it, started in the moment before
// this took it, is ended first, and only one proved this home's.
func takeWatchLock(h home.Home) error {
	if lock.HeldByNamed(h.State, ".watch.lock", os.Getpid()) {
		return nil
	}
	var err error
	for try := 0; try < updateServeTries; try++ {
		if err = supervisor.AcquireWatchLock(h.State); err == nil {
			return nil
		}
		running, ok := homeSupervisor(h.State)
		if !ok {
			break
		}
		if endErr := endSupervisor(h, running); endErr != nil {
			return errors.Join(err, endErr)
		}
	}
	return fmt.Errorf("take the watcher lock to restart the supervisor: %w", err)
}

// releaseWatchLock lets go of the watcher lock when this process still holds
// it as it ends, having started no supervisor to hand it to.
func releaseWatchLock(h home.Home) {
	if lock.HeldByNamed(h.State, ".watch.lock", os.Getpid()) {
		_ = supervisor.ReleaseWatchLock(h.State)
	}
}

// startSupervisor starts serve from program on address, detached, as goblins
// does, and hands it the watcher lock, which this process takes first: the
// supervisor is created suspended, the lock's record is changed to name it,
// and only then does it run, so the lock is never free for another
// supervisor to take. Every build since v0.1.0 takes a record naming itself
// as its own, so a previous build is handed the lock as the new one is.
func startSupervisor(h home.Home, program, address string) (serveProcess, error) {
	if err := takeWatchLock(h); err != nil {
		return serveProcess{}, err
	}
	var started serveProcess
	handOver := func(pid int) error {
		start, ok := proc.StartTime(pid)
		if !ok {
			return fmt.Errorf("the supervisor started from %s exited at once", program)
		}
		started = serveProcess{pid: pid, start: start}
		return lock.HandOverExclusiveNamed(h.State, ".watch.lock", pid)
	}
	var command *exec.Cmd
	var err error
	// serve.log can still be held for a moment by the console of the
	// supervisor just stopped.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		command, err = startServe(handOver, program, h, address)
		if err == nil || !errors.Is(err, errorSharingViolation) || time.Now().After(deadline) {
			break
		}
	}
	if err != nil {
		return serveProcess{}, fmt.Errorf("start the supervisor from %s: %w", program, err)
	}
	go func() { _ = command.Wait() }()
	return started, nil
}

// awaitSupervisor waits until the supervisor started serves as itself: it
// holds the watcher lock by its own pid and start time, the board record
// names it, and its board answers. A build with /api/alive must answer it
// with its pid; the previous build, which may be older than that route, must
// answer its board page. A supervisor that exits fails at once.
func awaitSupervisor(stateDir string, started serveProcess, alive bool) error {
	deadline := time.Now().Add(updateServeWait)
	for {
		if !processIs(started) {
			return fmt.Errorf("the supervisor (pid %d) exited before it served, and %s says why", started.pid, serveLogPath(stateDir))
		}
		if serves(stateDir, started, alive) == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the supervisor (pid %d) did not serve within %s", started.pid, updateServeWait)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// serves reports whether the supervisor serves as itself now.
func serves(stateDir string, running serveProcess, alive bool) error {
	holder, err := lock.ReadNamed(stateDir, ".watch.lock")
	if err != nil {
		return err
	}
	record, err := readBoardRecord(stateDir)
	if err != nil {
		return err
	}
	if holder.PID != running.pid || holder.Session != "exclusive-spawn" || record.PID != running.pid {
		return fmt.Errorf("the supervisor (pid %d) does not hold the watcher lock and the board record", running.pid)
	}
	if start := holder.Start.Sub(running.start); start <= -time.Second || start >= time.Second {
		return fmt.Errorf("the watcher lock names another process with pid %d", running.pid)
	}
	return boardAnswers(record, alive)
}

// boardAnswers checks the board record's address answers: with /api/alive
// naming its pid, or, for a build that may predate that route, with its
// board page.
func boardAnswers(record boardRecord, alive bool) error {
	if alive {
		return boardAlive(context.Background(), record)
	}
	ctx, cancel := context.WithTimeout(context.Background(), aliveTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, record.URL+"/", nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the board at %s answered HTTP %d", record.URL, response.StatusCode)
	}
	return nil
}

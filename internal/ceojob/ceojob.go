// Package ceojob keeps the jobs the CEO's long commands run as. A command the
// CEO runs that waits or computes for longer than a moment, as a gate command,
// a merge train or a memory sync does, records its request here and returns at
// once, and the job runs it hidden and detached under a limit and tells the CEO
// how it ended with one wake. A second request of the same command while its
// job runs finds that job and starts nothing (issues 3216 and 3218).
package ceojob

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// Variable names the job a process runs for. A job's command carries it, so
// it runs in place rather than as a job of its own.
const Variable = "GOBLINS_CEO_JOB"

const (
	folder   = "ceo-jobs"
	lockName = ".ceo-jobs.lock"
	// lockWait bounds the wait for another request, end or reading of the
	// jobs, each of which holds the lock for a few file reads and writes.
	lockWait = 2 * time.Second
	// startGrace is how long a job may name no runner, between its record and
	// its runner's start, before it reads as lost.
	startGrace = time.Minute
	// overdueGrace is how long past its limit a runner, which ends its
	// command at the limit itself, may still run before the supervisor ends
	// it.
	overdueGrace = 2 * time.Minute
	// keptFor is how long an ended job and its output are kept.
	keptFor = 24 * time.Hour
)

// The states of a job.
const (
	Running = "running"
	Ended   = "ended"
)

// The exits a job is given whose runner did not say how its command ended:
// ExitLost when the runner ended by itself, ExitStopped when goblins job stop
// ended it and ExitPastLimit when the supervisor ended it past its limit.
const (
	ExitLost      = -1
	ExitStopped   = -2
	ExitPastLimit = -3
)

// Job is one long command the CEO ran. Args are the goblins command's
// arguments, Subject the task it acts on, if any, and Runner the hidden
// process that runs it, which its record names once it has started.
type Job struct {
	ID           string    `json:"id"`
	Args         []string  `json:"args"`
	Dir          string    `json:"dir"`
	Subject      string    `json:"subject,omitempty"`
	LimitSeconds int64     `json:"limit_seconds"`
	Started      time.Time `json:"started"`
	Runner       lock.Info `json:"runner"`
	State        string    `json:"state"`
	Ended        time.Time `json:"ended,omitzero"`
	Exit         int       `json:"exit"`
	Outcome      string    `json:"outcome,omitempty"`
}

// Limit is how long the job's command may run.
func (j Job) Limit() time.Duration {
	return time.Duration(j.LimitSeconds) * time.Second
}

// Command is the job's command as the CEO typed it, an argument that is empty
// or holds a space or a quote quoted, so each reads as the one it is.
func (j Job) Command() string {
	words := []string{"goblins"}
	for _, arg := range j.Args {
		if arg == "" || strings.ContainsAny(arg, " \t\n\"") {
			arg = strconv.Quote(arg)
		}
		words = append(words, arg)
	}
	return strings.Join(words, " ")
}

// StopCommand is the command that ends the job.
func StopCommand(id string) string {
	return "goblins job stop " + id
}

var validID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{6}$`)

// ValidID refuses an id no job could have.
func ValidID(id string) error {
	if !validID.MatchString(id) {
		return fmt.Errorf("ceojob: %q is no job id", id)
	}
	return nil
}

// LogPath is where job id's output goes.
func LogPath(stateDir, id string) string {
	return filepath.Join(stateDir, folder, id+".log")
}

func recordPath(stateDir, id string) string {
	return filepath.Join(stateDir, folder, id+".json")
}

// deciding keeps one goroutine of a process in the jobs' lock at a time,
// since the lock's file takes a holder of the same process.
var deciding sync.Mutex

func withLock(stateDir string, change func() error) error {
	deciding.Lock()
	defer deciding.Unlock()
	if err := os.MkdirAll(filepath.Join(stateDir, folder), 0o700); err != nil {
		return err
	}
	if _, err := lock.AcquireNamedOwnerWithin(stateDir, lockName, os.Getpid(), "the CEO's jobs", lockWait); err != nil {
		return fmt.Errorf("ceojob: the jobs' lock could not be taken: %w", err)
	}
	return errors.Join(change(), lock.ReleaseNamed(stateDir, lockName))
}

// Start records job and starts its runner with launch, which returns the
// runner process, unless a job of the same command still runs: that job is
// returned, with false, and nothing starts. A job whose runner could not be
// started is not kept, nor one whose record could not name the runner it
// started, which is ended.
func Start(stateDir string, job Job, now time.Time, launch func(Job) (lock.Info, error)) (Job, bool, error) {
	var started Job
	isNew := false
	err := withLock(stateDir, func() error {
		jobs, err := list(stateDir)
		if err != nil {
			return err
		}
		for _, running := range jobs {
			if running.State == Running && slices.Equal(running.Args, job.Args) && isAlive(running, now) {
				started = running
				return nil
			}
		}
		job.ID, err = newID(now)
		if err != nil {
			return err
		}
		job.Started, job.State, job.Runner = now.UTC(), Running, lock.Info{}
		if err := write(stateDir, job); err != nil {
			return err
		}
		runner, err := launch(job)
		if err != nil {
			return errors.Join(fmt.Errorf("ceojob: the job's runner could not be started: %w", err), os.Remove(recordPath(stateDir, job.ID)))
		}
		job.Runner = runner
		if err := write(stateDir, job); err != nil {
			// A runner its record does not name would run unseen, so it is
			// ended before the start is refused.
			return errors.Join(fmt.Errorf("ceojob: the job's runner could not be recorded, so it was ended: %w", err), proc.TerminateVerified(runner.PID, runner.Start, func([]string) error { return nil }), os.Remove(recordPath(stateDir, job.ID)))
		}
		started, isNew = job, true
		return nil
	})
	return started, isNew, err
}

// Finish records how job id's command ended and tells the CEO with one wake.
// A job already ended is returned as it was, and no second wake is sent.
func Finish(stateDir, id string, exit int, outcome string, now time.Time) (Job, error) {
	var ended Job
	err := withLock(stateDir, func() error {
		job, err := read(stateDir, id)
		if err != nil {
			return err
		}
		ended, err = end(stateDir, job, exit, outcome, now)
		return err
	})
	return ended, err
}

// end records job's end under the jobs' lock, telling the CEO first, so a
// wake that could not be sent leaves the job running for the next end.
func end(stateDir string, job Job, exit int, outcome string, now time.Time) (Job, error) {
	if job.State != Running {
		return job, nil
	}
	ended := job
	ended.State, ended.Ended, ended.Exit, ended.Outcome = Ended, now.UTC(), exit, outcome
	key := job.Subject
	if key == "" {
		key = job.ID
	}
	if err := wake.AppendFirstAndPublish(stateDir, "ceo-job/"+job.ID, "job", key, Told(stateDir, ended)); err != nil {
		return job, fmt.Errorf("ceojob: the CEO could not be told job %s ended: %w", job.ID, err)
	}
	return ended, write(stateDir, ended)
}

// Told is what the CEO is told of an ended job.
func Told(stateDir string, job Job) string {
	how := fmt.Sprintf("ended with exit %d", job.Exit)
	switch job.Exit {
	case ExitLost:
		how = "ended without saying how"
	case ExitStopped:
		how = "was stopped"
	case ExitPastLimit:
		how = "was ended at its limit"
	}
	return fmt.Sprintf("Your job %s, %s, %s after %s: %s Its whole output is in %s.", job.ID, job.Command(), how, job.Ended.Sub(job.Started).Round(time.Second), job.Outcome, LogPath(stateDir, job.ID))
}

// Reconcile keeps the jobs as the supervisor does: a running job whose
// runner is gone ends as lost, one past its limit and grace has its runner
// ended with terminate, and an ended job is forgotten keptFor after it ended.
// It returns the jobs left, newest first.
func Reconcile(stateDir string, now time.Time, terminate func(lock.Info) error) ([]Job, error) {
	if _, err := os.Stat(filepath.Join(stateDir, folder)); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var kept []Job
	err := withLock(stateDir, func() error {
		jobs, err := list(stateDir)
		var failures []error
		failures = append(failures, err)
		for _, job := range jobs {
			switch {
			case job.State == Running && !isAlive(job, now):
				job, err = end(stateDir, job, ExitLost, "its runner ended before it could say how its command ended, so read its output for what it did.", now)
				failures = append(failures, err)
			case job.State == Running && job.Runner.PID != 0 && now.Sub(job.Started) > job.Limit()+overdueGrace:
				if err := terminate(job.Runner); err != nil {
					failures = append(failures, fmt.Errorf("ceojob: job %s ran past its limit and its runner could not be ended: %w", job.ID, err))
					break
				}
				job, err = end(stateDir, job, ExitPastLimit, fmt.Sprintf("it ran past its limit of %s, so the supervisor ended it with everything it started.", job.Limit()), now)
				failures = append(failures, err)
			case job.State == Ended && now.Sub(job.Ended) > keptFor:
				failures = append(failures, os.Remove(recordPath(stateDir, job.ID)), removeIfThere(LogPath(stateDir, job.ID)))
				continue
			}
			kept = append(kept, job)
		}
		return errors.Join(failures...)
	})
	return kept, err
}

// Stop ends job id's runner with terminate and records that the CEO stopped
// it. A job that already ended is refused.
func Stop(stateDir, id string, now time.Time, terminate func(lock.Info) error) (Job, error) {
	var stopped Job
	err := withLock(stateDir, func() error {
		job, err := read(stateDir, id)
		if err != nil {
			return err
		}
		if job.State != Running {
			return fmt.Errorf("ceojob: job %s already ended with exit %d", id, job.Exit)
		}
		if job.Runner.PID != 0 && job.Runner.VerifiedAlive() {
			if err := terminate(job.Runner); err != nil {
				return fmt.Errorf("ceojob: job %s's runner could not be ended: %w", id, err)
			}
		}
		stopped, err = end(stateDir, job, ExitStopped, "it was stopped with "+StopCommand(id)+".", now)
		return err
	})
	return stopped, err
}

// List reads every job kept, newest first, taking no lock.
func List(stateDir string) ([]Job, error) {
	return list(stateDir)
}

// Read reads job id.
func Read(stateDir, id string) (Job, error) {
	if err := ValidID(id); err != nil {
		return Job{}, err
	}
	return read(stateDir, id)
}

// isAlive says whether a running job's runner still runs, or may yet: one
// that names no runner is starting for startGrace.
func isAlive(job Job, now time.Time) bool {
	if job.Runner.PID == 0 {
		return now.Sub(job.Started) < startGrace
	}
	return job.Runner.VerifiedAlive()
}

func list(stateDir string) ([]Job, error) {
	entries, err := os.ReadDir(filepath.Join(stateDir, folder))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var jobs []Job
	var failures []error
	for _, entry := range entries {
		id, isRecord := strings.CutSuffix(entry.Name(), ".json")
		if !isRecord || ValidID(id) != nil {
			continue
		}
		job, err := read(stateDir, id)
		// A record forgotten since the folder was read is no job.
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		jobs = append(jobs, job)
	}
	slices.SortFunc(jobs, func(a, b Job) int { return strings.Compare(b.ID, a.ID) })
	return jobs, errors.Join(failures...)
}

func read(stateDir, id string) (Job, error) {
	data, err := fsx.ReadFile(recordPath(stateDir, id))
	if err != nil {
		return Job{}, err
	}
	var job Job
	if err := json.Unmarshal(data, &job); err != nil {
		return Job{}, fmt.Errorf("ceojob: job %s's record cannot be read: %w", id, err)
	}
	if job.ID != id {
		return Job{}, fmt.Errorf("ceojob: the record of job %s names job %s", id, job.ID)
	}
	return job, nil
}

func write(stateDir string, job Job) error {
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(recordPath(stateDir, job.ID), append(data, '\n'))
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func newID(now time.Time) (string, error) {
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(suffix), nil
}

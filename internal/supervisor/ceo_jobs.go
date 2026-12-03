package supervisor

import (
	"context"
	"reflect"
	"time"

	"github.com/fpresta0607/code-goblins/internal/ceojob"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// ceoJobsShownFor is how long the board keeps showing a CEO job that ended.
const ceoJobsShownFor = 6 * time.Hour

// keepCEOJobs keeps the CEO's jobs in the supervisor's custody on a loop of
// its own, as often as the board refreshes (readCEOJobs).
func (s *Service) keepCEOJobs(ctx context.Context) {
	ticker := time.NewTicker(snapshotRefresh)
	defer ticker.Stop()
	for {
		s.readCEOJobs(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// readCEOJobs ends each CEO job whose runner is gone, or that ran past its
// limit, each with one wake (ceojob.Reconcile), and keeps for the board every
// job that runs and each that ended within ceoJobsShownFor, newest first.
func (s *Service) readCEOJobs(now time.Time) {
	jobs, err := ceojob.Reconcile(s.Store.Home.State, now, func(runner lock.Info) error {
		// The runner's command runs in a tree of the runner's, which ends
		// with it.
		return proc.TerminateVerified(runner.PID, runner.Start, func([]string) error { return nil })
	})
	shown := []ceojob.Job{}
	for _, job := range jobs {
		if job.State == ceojob.Running || now.Sub(job.Ended) < ceoJobsShownFor {
			shown = append(shown, job)
		}
	}
	s.mu.Lock()
	isChanged := !reflect.DeepEqual(s.ceoJobs, shown) || (err == nil) != (s.ceoJobsErr == nil)
	s.ceoJobs, s.ceoJobsErr = shown, err
	s.mu.Unlock()
	if isChanged {
		s.notify()
	}
}

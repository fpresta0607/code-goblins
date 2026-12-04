package supervisor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
)

// CloudPlaces is what the supervisor needs to watch tasks at cloud places
// (#3400).
type CloudPlaces struct {
	GitHub cloudplace.Getter
	// Providers hold each place's own reads and stop, by place. A place
	// without one reads StatusUnknown and cannot be stopped, so its task is
	// still watched past its limit, whose wake says so.
	Providers map[string]cloudplace.Provider
}

// cloudWatchEvery is how often the supervisor reads the tasks at cloud places.
const cloudWatchEvery = 2 * time.Minute

// cloudReadPrefix starts the name of each read of one task, for w.failing.
const cloudReadPrefix = "cloud-place:"

// checkCloudPlaces reads every watched task at a cloud place, at most every
// cloudWatchEvery, and wakes the CEO for what it finds: a pull request at a new
// head, a failure, a stall, and a task past its time limit, which it stops
// first. A task whose read fails is left as it was until a pass reads it, and
// is reported once its read has failed failingPasses passes in a row.
func (s *Service) checkCloudPlaces(ctx context.Context, w *fleetWakes, now time.Time) error {
	places := s.Options.CloudPlaces
	if places == nil || now.Sub(w.CloudPolled) < cloudWatchEvery {
		return nil
	}
	w.CloudPolled = now
	settings, settingsErr := fleetconfig.Read(s.Store.Home.Root)
	if settingsErr != nil {
		settings = fleetconfig.Defaults()
	}
	stall := time.Duration(settings.CloudPlaces.StallMinutes) * time.Minute
	records, recordsErr := cloudplace.Records(s.Store.Home.State)
	problems := errors.Join(settingsErr, recordsErr)
	failed := map[string]bool{}
	for _, record := range records {
		if !record.IsWatched() {
			continue
		}
		seen, err := readCloudTask(ctx, places, record)
		if err != nil {
			failed[record.Task] = true
			problems = errors.Join(problems, w.failing(cloudReadPrefix+record.Task, fmt.Errorf("cloud place: read task %s: %w", record.Task, err)))
			continue
		}
		w.failing(cloudReadPrefix+record.Task, nil)
		problems = errors.Join(problems, s.actOnCloudTask(ctx, w, places, record, seen, stall, now))
	}
	if recordsErr == nil {
		w.stillFailing(cloudReadPrefix, failed)
	}
	return problems
}

// readCloudTask reads what GitHub and the task's place, when it has a
// provider, say of record's task, each read bounded by ghCallTimeout.
func readCloudTask(ctx context.Context, places *CloudPlaces, record cloudplace.Record) (cloudplace.Seen, error) {
	pullCtx, cancelPull := context.WithTimeout(ctx, ghCallTimeout)
	defer cancelPull()
	pull, err := cloudplace.FindPullRequest(pullCtx, places.GitHub, record.Repository, record.Task, record.PullRequest)
	if err != nil {
		return cloudplace.Seen{}, err
	}
	seen := cloudplace.Seen{PullRequest: pull}
	if provider, hasProvider := places.Providers[record.Place]; hasProvider {
		statusCtx, cancelStatus := context.WithTimeout(ctx, ghCallTimeout)
		defer cancelStatus()
		if seen.Status, err = provider.Status(statusCtx, record); err != nil {
			return cloudplace.Seen{}, fmt.Errorf("read the status of %s at %s: %w", record.Task, record.Place, err)
		}
	}
	return seen, nil
}

// actOnCloudTask applies what a pass saw of record's task: it stops the task
// when it ran out of time, saves its record when it changed, and then wakes
// the CEO for each event that has not woken him.
func (s *Service) actOnCloudTask(ctx context.Context, w *fleetWakes, places *CloudPlaces, record cloudplace.Record, seen cloudplace.Seen, stall time.Duration, now time.Time) error {
	provider, hasProvider := places.Providers[record.Place]
	updated, events, isStopping := cloudplace.Watch(record, seen, now, stall, hasProvider)
	var problems error
	if isStopping {
		stopCtx, cancelStop := context.WithTimeout(ctx, ghCallTimeout)
		stopErr := provider.Stop(stopCtx, record)
		cancelStop()
		if stopErr != nil {
			problems = fmt.Errorf("cloud place: stop task %s at %s: %w", record.Task, record.Place, stopErr)
			for i := range events {
				if events[i].Kind == cloudplace.EventLimit {
					events[i].Detail = strings.TrimSuffix(events[i].Detail, ".") + "; its stop failed: " + stopErr.Error() + "."
				}
			}
		}
	}
	// Each wake is raised before the record moves on, and the record is
	// saved only once every one of them has been, so a wake that cannot be
	// raised now is seen again, and raised, on the next pass.
	for _, event := range events {
		if _, hasWoken := w.Woke[event.Key]; hasWoken {
			continue
		}
		if err := raiseFleetWake(s.Store.Home.State, "cloud-place", event.Key, event.Detail); err != nil {
			return errors.Join(problems, fmt.Errorf("cloud place: wake for task %s: %w", record.Task, err))
		}
		w.woke(event.Key, now)
	}
	if updated != record {
		problems = errors.Join(problems, cloudplace.Save(s.Store.Home.State, updated))
	}
	return problems
}

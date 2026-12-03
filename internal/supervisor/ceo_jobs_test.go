package supervisor

import (
	"os"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/ceojob"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

func TestTheBoardShowsTheCEOsJobsAndTheSupervisorEndsALostOneOnce(t *testing.T) {
	// Arrange
	service, h := fleetService(t)
	// This live process is a runner recorded as a lock records its holder, by
	// its instance where the system has one; the gone runner is its pid under
	// an earlier start and another instance.
	dir := t.TempDir()
	held, err := lock.AcquireNamedOwner(dir, ".runner.lock", os.Getpid(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.ReleaseNamed(dir, ".runner.lock"); err != nil {
		t.Fatal(err)
	}
	live := *held
	gone := live
	gone.Start = gone.Start.Add(-time.Hour)
	if gone.Instance != "" {
		gone.Instance += "-earlier"
	}
	now := time.Now()
	// The train's limit outlasts every reading, so no reading ends this
	// process as its overdue runner.
	start := func(args []string, runner lock.Info) ceojob.Job {
		job, _, err := ceojob.Start(h.State, ceojob.Job{Args: args, LimitSeconds: int64(48 * time.Hour / time.Second)}, now, func(ceojob.Job) (lock.Info, error) { return runner, nil })
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	train := start([]string{"pr", "train", "code-goblins"}, live)
	lost := start([]string{"memory", "sync"}, gone)

	// Act
	service.readCEOJobs(now.Add(time.Minute))
	service.readCEOJobs(now.Add(2 * time.Minute))
	snapshot, err := service.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]ceojob.Job{}
	for _, job := range snapshot.CEOJobs {
		shown[job.ID] = job
	}
	if len(shown) != 2 || shown[train.ID].State != ceojob.Running || !shown[train.ID].Started.Equal(train.Started) || shown[lost.ID].State != ceojob.Ended {
		t.Fatalf("the board shows %+v, want the train running since its start and the lost sync ended", snapshot.CEOJobs)
	}
	records, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if count := len(records); count != 1 || records[0].Kind != "job" {
		t.Fatalf("the CEO was woken with %+v, want one job wake for the lost sync", records)
	}

	// Act: the ended job stays on the board while it is kept, and leaves it
	// once it is forgotten, a day after it ended.
	service.readCEOJobs(now.Add(12 * time.Hour))
	halfADay, _ := service.Snapshot()
	service.readCEOJobs(now.Add(25 * time.Hour))
	aDay, _ := service.Snapshot()

	// Assert
	if len(halfADay.CEOJobs) != 2 {
		t.Fatalf("the board shows %+v half a day later, want the train and the sync it still keeps", halfADay.CEOJobs)
	}
	if len(aDay.CEOJobs) != 1 || aDay.CEOJobs[0].ID != train.ID {
		t.Fatalf("the board shows %+v a day later, want only the running train", aDay.CEOJobs)
	}
}

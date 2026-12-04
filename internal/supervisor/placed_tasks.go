package supervisor

import (
	"cmp"
	"errors"
	"fmt"
	"time"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// placedTasks are the board's rows for the tasks placed on the machines
// that work for it: each waits for its machine or for room on it, starts
// there, runs there as its machine says, or did not start there, and none
// of them is this PC's to act on. One that finished there is in Completed
// instead. After them come the tasks at cloud places (#3400), one row each by
// where its record says it stands at now, whether or not any machine works
// for this board.
func (s *Service) placedTasks(now time.Time) ([]Task, error) {
	// A record that cannot be read costs the board that task's row only:
	// every other row comes back beside the error naming it.
	tasks, machinesErr := s.machineTasks()
	records, recordsErr := cloudplace.Records(s.Store.Home.State)
	for _, record := range records {
		if record.State != cloudplace.StateFinished {
			tasks = append(tasks, cloudTask(record, now))
		}
	}
	return tasks, errors.Join(machinesErr, recordsErr)
}

// machineTasks are the rows for the tasks placed on machines.
func (s *Service) machineTasks() ([]Task, error) {
	link := s.Options.Link
	if link == nil {
		return nil, nil
	}
	placements, err := link.Placements()
	if err != nil {
		return nil, err
	}
	machines, err := link.Machines()
	if err != nil {
		return nil, err
	}
	reach := map[string]fleetlink.MachineState{}
	for _, machine := range machines {
		reach[machine.Name] = machine
	}
	tasks := make([]Task, 0, len(placements))
	for _, placement := range placements {
		name := placement.Machine
		task := placedTask(placement)
		switch {
		case placement.State == fleetlink.Finished:
			continue
		case placement.State == fleetlink.Taken:
			task.Reason = "Starting on " + name
		case placement.State == fleetlink.Started:
			task.Phase, task.Reason = "working", "Runs on "+name
			if err := remoteRow(link, placement.ID, &task); err != nil {
				return nil, err
			}
		case placement.State == fleetlink.Failed:
			task.Phase, task.Reason, task.StartError = "failed", "Did not start on "+name, placement.Error
		case reach[name].State == "connected" && reach[name].IsFull:
			task.Reason = "Waits for room on " + name
		case reach[name].State == "connected":
			task.Reason = "Goes to " + name + " at its next call"
		case reach[name].State == "":
			task.Reason = "Waits for " + name + ", which no longer works for this board"
		default:
			task.Reason = "Waits for " + name + ", which is out of reach"
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

// placedTask is the board's row for a task placed on another machine, as
// it was placed.
func placedTask(placement fleetlink.Placement) Task {
	return Task{ID: placement.ID, Title: placement.Title, Project: placement.Project, Harness: placement.Harness, Model: placement.Model, Effort: placement.Effort, Mode: placement.Mode, Machine: placement.Machine, Since: placement.PlacedAt, Evaluation: Evaluation{Phase: "waiting", At: placement.PlacedAt}}
}

// cloudTask is the board's row for a task at a cloud place, as its record
// says it stands at now. It names the place as a machine, so the board offers
// no control on it.
func cloudTask(record cloudplace.Record, now time.Time) Task {
	place := cloudplace.PlaceName(record.Place)
	task := Task{ID: record.Task, Title: cmp.Or(record.Title, record.Task), Project: record.Project, Branch: record.Branch, Machine: place, Since: record.Started, Evaluation: Evaluation{Phase: "waiting", At: record.Started}}
	switch record.State {
	case cloudplace.StateStarting:
		task.Reason = "Starting in " + place
	case cloudplace.StateWorking:
		minutes := max(0, int(now.Sub(record.Started)/time.Minute))
		unit := "minutes"
		if minutes == 1 {
			unit = "minute"
		}
		task.Phase, task.Reason = "working", fmt.Sprintf("Runs in %s, %d %s in", place, minutes, unit)
	case cloudplace.StatePullRequest:
		task.Phase, task.Reason = "working", "Its pull request is open in "+place+": "+record.PullRequest
	case cloudplace.StateFailed:
		task.Phase, task.Reason = "failed", "Failed in "+place
	case cloudplace.StateStopped:
		task.Phase, task.Reason = "failed", "Stopped in "+place
	}
	if record.Link != "" && (record.State == cloudplace.StateStarting || record.State == cloudplace.StateWorking) {
		task.Reason += " (" + record.Link + ")"
	}
	return task
}

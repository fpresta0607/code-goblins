package supervisor

import (
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// placedTasks are the board's rows for the tasks placed on the machines
// that work for it: each waits for its machine or for room on it, starts
// there, runs there, or did not start there, and none of them is this PC's
// to act on.
func (s *Service) placedTasks() ([]Task, error) {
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
		task := Task{ID: placement.ID, Title: placement.Title, Project: placement.Project, Harness: placement.Harness, Model: placement.Model, Effort: placement.Effort, Mode: placement.Mode, Machine: name, Since: placement.PlacedAt, Evaluation: Evaluation{Phase: "waiting", At: placement.PlacedAt}}
		switch {
		case placement.State == fleetlink.Taken:
			task.Reason = "Starting on " + name
		case placement.State == fleetlink.Started:
			task.Phase, task.Reason = "working", "Runs on "+name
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

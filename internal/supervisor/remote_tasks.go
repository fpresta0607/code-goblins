package supervisor

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// remoteTask is what a machine that works for another board tells that
// board of a task it started for it: how the task stands as the machine's
// own board reads it, with nothing that names the machine's files,
// terminals or sessions, and its words redacted, and the cards it raised.
type remoteTask struct {
	GoblinName  string     `json:"goblin_name,omitempty"`
	GoblinTitle string     `json:"goblin_title,omitempty"`
	Harness     string     `json:"harness,omitempty"`
	Model       string     `json:"model,omitempty"`
	Effort      string     `json:"effort,omitempty"`
	Mode        string     `json:"mode,omitempty"`
	Branch      string     `json:"branch,omitempty"`
	Phase       string     `json:"phase"`
	Reason      string     `json:"reason,omitempty"`
	WaitingOn   string     `json:"waiting_on,omitempty"`
	Activity    string     `json:"activity,omitempty"`
	Report      string     `json:"report,omitempty"`
	LastReport  string     `json:"last_report,omitempty"`
	ClosedIssue string     `json:"closed_issue,omitempty"`
	ReportedAt  time.Time  `json:"reported_at,omitzero"`
	RetiredAt   time.Time  `json:"retired_at,omitzero"`
	PR          string     `json:"pr,omitempty"`
	Verified    bool       `json:"verified,omitempty"`
	At          time.Time  `json:"at,omitzero"`
	Questions   []Question `json:"questions,omitempty"`
	Reviews     []Review   `json:"reviews,omitempty"`
}

// RemoteReports says, for each task that this home started for the board
// it works for, placed at the time given, how it stands as this home's
// board reads it, with the cards it raised here, as many as one report
// holds: its row while its record is here, and once cleanup retired it,
// that it finished, with its row in Completed of that placement. A task
// whose record is here with no row yet is left out, and so is one whose
// record is gone with no row in Completed until this home rebuilt
// Completed since it first found the record gone: then it only says the
// task finished.
func (s *Service) RemoteReports(started map[string]time.Time) (map[string]fleetlink.Report, error) {
	goneSince := map[string]uint64{}
	for id := range started {
		_, err := os.Stat(state.TaskMetaPath(s.Store.Home.State, id))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err != nil {
			goneSince[id] = 0
		}
	}
	s.mu.Lock()
	revision, rebuilt := s.revision, s.historyDone
	if s.gone == nil {
		s.gone = map[string]uint64{}
	}
	for id := range goneSince {
		if _, isSeen := s.gone[id]; !isSeen {
			s.gone[id] = s.historyBegun
		}
		goneSince[id] = s.gone[id]
	}
	s.mu.Unlock()
	snapshot, err := s.SnapshotSince(revision)
	if err != nil {
		return nil, err
	}
	items := boardItems(s.Store.Snapshot())
	reports := map[string]fleetlink.Report{}
	for id, placedAt := range started {
		since, isFinished := goneSince[id]
		at := slices.IndexFunc(snapshot.Tasks, func(task Task) bool { return task.ID == id })
		if isFinished {
			// A row of the same name from before this placement is another
			// run's, allowing for the two machines' clocks.
			at = slices.IndexFunc(snapshot.Tasks, func(task Task) bool {
				return task.ID == "finished:"+id && !task.At.Before(placedAt.Add(-2*time.Minute))
			})
		}
		switch {
		case at < 0 && isFinished && rebuilt > since:
			reports[id] = fleetlink.Report{IsFinished: true}
			continue
		case at < 0:
			continue
		}
		task := snapshot.Tasks[at]
		row := remoteTask{
			GoblinName: task.GoblinName, GoblinTitle: redact(bounded(task.GoblinTitle, 200)), Harness: task.Harness, Model: task.Model, Effort: task.Effort, Mode: task.Mode, Branch: redact(bounded(task.Branch, 250)),
			Phase: task.Phase, Reason: redact(bounded(task.Reason, 1000)), WaitingOn: redact(bounded(task.WaitingOn, 200)),
			Activity: redact(bounded(task.Activity, 2000)), Report: task.Report, LastReport: redact(bounded(task.LastReport, 2000)), ClosedIssue: redact(bounded(task.ClosedIssue, 200)),
			ReportedAt: task.ReportedAt, RetiredAt: task.RetiredAt, PR: task.PR, Verified: task.Verified, At: task.At,
		}
		row.Questions, row.Reviews = s.tasksCards(id, items)
		data, err := json.Marshal(row)
		// The oldest closed card of either list goes first, and an open one
		// only once no closed card is left, so the report fits.
		for err == nil && len(data) > fleetlink.MaxReport && len(row.Questions)+len(row.Reviews) > 0 {
			isQuestionDropped := len(row.Reviews) == 0
			if len(row.Questions) > 0 && len(row.Reviews) > 0 {
				q, r := row.Questions[len(row.Questions)-1], row.Reviews[len(row.Reviews)-1]
				isQuestionDropped = cmp.Or(compareOpen(r.isOpen(), q.isOpen()), q.CreatedAt.Compare(r.CreatedAt)) <= 0
			}
			if isQuestionDropped {
				row.Questions = row.Questions[:len(row.Questions)-1]
			} else {
				row.Reviews = row.Reviews[:len(row.Reviews)-1]
			}
			data, err = json.Marshal(row)
		}
		if err != nil {
			return nil, err
		}
		reports[id] = fleetlink.Report{Task: data, IsFinished: isFinished}
	}
	s.mu.Lock()
	for id, report := range reports {
		if report.IsFinished {
			delete(s.gone, id)
		}
	}
	s.mu.Unlock()
	return reports, nil
}

// remotePhases are the phases a machine's word may give a task of this
// board; any other reads as working. remoteReports are the kinds of report
// it may say the task made.
var (
	remotePhases  = []string{"working", "waiting", "review", "idle", "blocked", "failed", "needs-decision", "done", "stopped", "unavailable", "paused"}
	remoteReports = []string{"", "working", "blocked", "failed", "done", "needs-decision", "checks-passed", "checks_passed", "waiting"}
)

// remoteRow lays what the machine of task id last said of it over its row,
// checked and bounded, since another machine wrote it. A row its machine
// has not sent leaves the task as it was.
func remoteRow(link *fleetlink.Board, id string, task *Task) error {
	data, err := link.Reported(id)
	if err != nil || data == nil {
		return err
	}
	var remote remoteTask
	if err := json.Unmarshal(data, &remote); err != nil {
		task.Reason = "Runs on " + task.Machine + ", which said what cannot be read: " + bounded(err.Error(), 200)
		return nil
	}
	task.GoblinName, task.GoblinTitle, task.Branch = bounded(remote.GoblinName, 100), bounded(remote.GoblinTitle, 200), bounded(remote.Branch, 250)
	task.Harness, task.Model = cmp.Or(bounded(remote.Harness, 40), task.Harness), cmp.Or(bounded(remote.Model, 100), task.Model)
	task.Effort, task.Mode = cmp.Or(bounded(remote.Effort, 40), task.Effort), cmp.Or(bounded(remote.Mode, 40), task.Mode)
	task.Phase = "working"
	switch {
	case remote.Phase == "merged":
		// Whether its pull request merged is GitHub's to say, as this board
		// reads it.
		task.Phase = "done"
	case slices.Contains(remotePhases, remote.Phase):
		task.Phase = remote.Phase
	}
	task.Reason = "On " + task.Machine
	if remote.Reason != "" {
		task.Reason += ": " + bounded(remote.Reason, 1000)
	}
	task.WaitingOn, task.Activity, task.LastReport, task.ClosedIssue = bounded(remote.WaitingOn, 200), bounded(remote.Activity, 2000), bounded(remote.LastReport, 2000), bounded(remote.ClosedIssue, 200)
	if slices.Contains(remoteReports, remote.Report) {
		task.Report = remote.Report
	}
	task.ReportedAt, task.RetiredAt = remote.ReportedAt, remote.RetiredAt
	// Only an https link is a pull request.
	if strings.HasPrefix(remote.PR, "https://") && len(remote.PR) <= 500 {
		task.PR = remote.PR
	}
	task.Verified = remote.Verified
	if !remote.At.IsZero() {
		task.At = remote.At
	}
	return nil
}

// finishedElsewhere are the tasks that finished on the machines that work
// for this board within the history window, as their machines last said,
// once those that finished before it are put away. One whose machine said
// it finished with no row in Completed shows only who worked on it, what
// it last reported and its pull request of the row its machine last sent,
// which was of the task still running.
func (s *Service) finishedElsewhere(now time.Time) ([]Task, error) {
	link := s.Options.Link
	if link == nil {
		return nil, nil
	}
	if err := link.Prune(now.Add(-historyWindow)); err != nil {
		return nil, err
	}
	placements, err := link.Placements()
	if err != nil {
		return nil, err
	}
	tasks := []Task{}
	for _, placement := range placements {
		if placement.State != fleetlink.Finished {
			continue
		}
		task := placedTask(placement)
		finished := "Finished on " + placement.Machine
		task.ID, task.Title, task.Phase, task.Reason = "finished:"+placement.ID, cmp.Or(placement.Title, placement.ID), "stopped", finished
		if err := remoteRow(link, placement.ID, &task); err != nil {
			return nil, err
		}
		if !placement.HasFinalRow {
			task.Phase, task.Reason, task.Activity, task.WaitingOn = "stopped", finished, "", ""
		}
		task.Archived, task.At = true, placement.FinishedAt
		tasks = append(tasks, task)
	}
	return tasks, nil
}

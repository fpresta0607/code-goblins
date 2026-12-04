package cloudplace

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// The states a cloud task's record moves through.
const (
	StateStarting    = "starting"
	StateWorking     = "working"
	StatePullRequest = "pull-request"
	StateFailed      = "failed"
	StateStopped     = "stopped"
	StateFinished    = "finished"
)

// Record is what the home keeps of one task at a cloud place (#3400): where
// it runs, as what, what it has opened and when it last moved. It is a record
// of its own, beside fleetlink's placements, since a cloud place answers
// through its provider and GitHub rather than through a machine's beat.
type Record struct {
	Task string `json:"task"`
	// Title and Project are what the board's row for it says, which the start
	// that wrote the record fills in.
	Title   string `json:"title,omitempty"`
	Project string `json:"project,omitempty"`
	// Place is claude-cloud, codex-cloud or github-runner, never "cloud".
	Place string `json:"place"`
	// Account is the Claude account or Codex environment it runs on.
	Account string `json:"account,omitempty"`
	// Run is the session, task or run id it runs as, and Link an https link
	// to it.
	Run  string `json:"run"`
	Link string `json:"link,omitempty"`
	// Repository is owner/name.
	Repository string `json:"repository"`
	// Branch is known from the start for a runner or Codex task, and for a
	// Claude session only once its marked pull request appears.
	Branch       string    `json:"branch,omitempty"`
	Issue        string    `json:"issue,omitempty"`
	Started      time.Time `json:"started"`
	LimitMinutes int       `json:"limit_minutes"`
	// Moved is when it last moved: when it started, or when its pull
	// request's head last changed.
	Moved       time.Time `json:"moved"`
	PullRequest string    `json:"pull_request,omitempty"`
	Head        string    `json:"head,omitempty"`
	// Digest is the digest of its start packet.
	Digest string `json:"digest,omitempty"`
	State  string `json:"state"`
	// Stalled is what its one stall wake was raised for: "queued", or the
	// head whose checks failed.
	Stalled string `json:"stalled,omitempty"`
	// Ended is when it failed, was stopped or finished, zero while it is
	// watched.
	Ended time.Time `json:"ended,omitzero"`
}

// PlaceName is how the board and goblins status name place: "Claude cloud",
// "Codex cloud" or "GitHub runner", and any other word as it is.
func PlaceName(place string) string {
	switch place {
	case fleetlink.ClaudeCloud:
		return "Claude cloud"
	case fleetlink.CodexCloud:
		return "Codex cloud"
	case fleetlink.GitHubRunner:
		return "GitHub runner"
	}
	return place
}

// Dir is the folder under stateDir that holds one record file per task.
func Dir(stateDir string) string {
	return filepath.Join(stateDir, "cloud-places")
}

// Save writes record as its task's file, replacing the one it holds. A record
// no place could have made is refused and nothing is written.
func Save(stateDir string, record Record) error {
	if err := record.validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	dir := Dir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsx.AtomicWriteFile(filepath.Join(dir, record.Task+".json"), data)
}

func (record Record) validate() error {
	if err := state.ValidTaskID(record.Task); err != nil {
		return err
	}
	switch record.Place {
	case fleetlink.ClaudeCloud, fleetlink.CodexCloud, fleetlink.GitHubRunner:
	default:
		return fmt.Errorf("cloudplace: task %s has place %q, which is not a cloud place", record.Task, record.Place)
	}
	switch record.State {
	case StateStarting, StateWorking, StatePullRequest, StateFailed, StateStopped, StateFinished:
	default:
		return fmt.Errorf("cloudplace: task %s has unknown state %q", record.Task, record.State)
	}
	if record.LimitMinutes < 1 {
		return fmt.Errorf("cloudplace: task %s has a limit of %d minutes", record.Task, record.LimitMinutes)
	}
	if record.Started.IsZero() {
		return fmt.Errorf("cloudplace: task %s has no start time", record.Task)
	}
	return nil
}

// Records reads every record under stateDir, sorted by task. A home with no
// cloud tasks yet has no records. A file that cannot be read or parsed is an
// error naming it, never a task silently left unwatched, and every record
// that can be read still comes back beside that error, so one bad file never
// stops the watch of the others.
func Records(stateDir string) ([]Record, error) {
	entries, err := os.ReadDir(Dir(stateDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []Record
	var problems error
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(Dir(stateDir), entry.Name())
		data, err := fsx.ReadFile(path)
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("cloudplace: %s: %w", path, err))
			continue
		}
		var record Record
		if err := json.Unmarshal(data, &record); err != nil {
			problems = errors.Join(problems, fmt.Errorf("cloudplace: %s: %w", path, err))
			continue
		}
		if err := record.validate(); err != nil {
			problems = errors.Join(problems, fmt.Errorf("cloudplace: %s: %w", path, err))
			continue
		}
		records = append(records, record)
	}
	slices.SortFunc(records, func(a, b Record) int { return cmp.Compare(a.Task, b.Task) })
	return records, problems
}

// IsWatched reports whether the supervisor still watches record: it has
// neither failed, been stopped nor finished.
func (record Record) IsWatched() bool {
	switch record.State {
	case StateStarting, StateWorking, StatePullRequest:
		return true
	}
	return false
}

// IsCounting reports whether record counts against its place's budget: it is
// still starting or working, since once its pull request is open its place
// has room again.
func (record Record) IsCounting() bool {
	return record.State == StateStarting || record.State == StateWorking
}

// EndedShownFor is how long the board and goblins status show a task that
// failed or was stopped after it ended, so the Overlord sees it and ended
// tasks never pile up.
const EndedShownFor = 24 * time.Hour

// IsShown reports whether the board and goblins status show record at now:
// while it is watched, and for EndedShownFor after it failed or was stopped.
// A finished task is in its pull request's history instead.
func (record Record) IsShown(now time.Time) bool {
	if record.IsWatched() {
		return true
	}
	isEndedShown := record.State == StateFailed || record.State == StateStopped
	return isEndedShown && !record.Ended.IsZero() && now.Sub(record.Ended) < EndedShownFor
}

package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/lock"
)

// ErrNoRoom marks a relaunch refused for room: the machine has no room for
// one more running terminal yet, nothing was started, and a later try can
// find room.
var ErrNoRoom = errors.New("waits for room")

// ErrResumeRefused marks a resume whose relaunch was refused before it
// started anything, for something no later reading clears by itself: the task
// is left as it was, and it resumes once what refused it is put right.
var ErrResumeRefused = errors.New("resume refused, and the task is left as it was")

// ErrInvalidLifecycle marks a lifecycle record that was read whole but is not
// a valid record, which no later reading makes valid, unlike a read that
// failed.
var ErrInvalidLifecycle = errors.New("not a valid lifecycle record")

type Lifecycle struct {
	ID                string            `json:"id"`
	Generation        string            `json:"generation"`
	RequestGeneration string            `json:"request_generation"`
	Title             string            `json:"title,omitempty"`
	GoblinName        string            `json:"goblin_name,omitempty"`
	GoblinTitle       string            `json:"goblin_title,omitempty"`
	Project           string            `json:"project,omitempty"`
	Operation         string            `json:"operation"`
	Action            string            `json:"action"`
	Phase             string            `json:"phase"`
	Started           time.Time         `json:"started"`
	Updated           time.Time         `json:"updated"`
	Reason            string            `json:"reason"`
	Pause             *PauseCondition   `json:"pause,omitempty"`
	ResumeNote        string            `json:"resume_note,omitempty"`
	Session           string            `json:"session,omitempty"`
	GateRun           string            `json:"gate_run,omitempty"`
	GateIntent        string            `json:"gate_intent,omitempty"`
	GateHead          string            `json:"gate_head,omitempty"`
	Handoff           string            `json:"handoff,omitempty"`
	HandoffSaved      bool              `json:"handoff_saved"`
	Stopped           []string          `json:"stopped,omitempty"`
	Teardown          []TeardownProcess `json:"teardown,omitempty"`
	Kept              []string          `json:"kept,omitempty"`
	Problems          []string          `json:"problems,omitempty"`
	NoticeSent        bool              `json:"notice_sent"`
	// Watched says the request's own caller reads its outcome, so no notice
	// is sent for it.
	Watched bool `json:"watched,omitempty"`
	// HandoffFallback says the pause wrote the saved handoff itself, from the
	// task's record, since the goblin wrote none: it carries the goblin's last
	// status line word for word, so it is never published.
	HandoffFallback bool `json:"handoff_fallback,omitempty"`
}

type TeardownProcess struct {
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
	Name    string    `json:"name"`
}

// IsHandedOff says record is a handoff pause that holds a saved handoff its
// goblin wrote for publication, so its branch is the cloud session's to build
// on until goblins handoff return or cancel. A helper paused with its
// handed-off parent resumes with that parent, and a pause that saved no
// handoff, or only the fallback it wrote, published nothing, so none of them
// is handed off. It says nothing of which session the record is of.
func (record Lifecycle) IsHandedOff() bool {
	return record.Phase == "paused" && record.Pause != nil && record.Pause.Reason == "handoff" && record.HandoffSaved && !record.HandoffFallback && !IsHelperOperation(record.Operation)
}

func (record Lifecycle) TeardownLabels() []string {
	var labels []string
	for _, process := range record.Teardown {
		labels = append(labels, fmt.Sprintf("%s pid %d", process.Name, process.PID))
	}
	return labels
}

func (record Lifecycle) TeardownStatus() string {
	if len(record.Teardown) == 0 {
		return ""
	}
	return "finishing Windows teardown: " + strings.Join(record.TeardownLabels(), ", ")
}

// SuppressesMonitoring requires a completed stop or a live controller.
// Failed and interrupted operations can leave live processes behind.
func (record Lifecycle) SuppressesMonitoring(directory string) bool {
	if record.Phase == "paused" || record.Phase == "stopped" {
		return true
	}
	if record.Phase == "pausing" || record.Phase == "resuming" || record.Phase == "stopping" {
		controller, err := lock.ReadNamed(directory, LifecycleLockName(record.ID))
		return err == nil && controller.Alive()
	}
	return false
}

// IsInterruptedResume reports whether record is the last resume of meta's
// task, cut short or failed, which a Resume takes up again.
func (record Lifecycle) IsInterruptedResume(meta TaskMeta) bool {
	return record.Action == "resume" && (record.Phase == "resuming" || record.Phase == "failed") && meta.ResumeOperation == record.Operation
}

// LeavesRunning reports whether record leaves meta's goblin meant to run, so
// a goblin whose terminal is gone, as a restart leaves every one, comes back:
// a running goblin, and one whose resume was cut short, before or after it
// published its new generation, with no controller left to finish it. A
// goblin paused or stopped, whose pause or stop was cut short, whose failed
// pause took hold, or whose resume failed and waits for a Resume, stays as it
// was left. A record of another generation says nothing of this goblin,
// unless it is the resume that published that generation.
func (record Lifecycle) LeavesRunning(directory string, meta TaskMeta) bool {
	if record.Generation != meta.SpawnGen && !record.IsInterruptedResume(meta) {
		return true
	}
	return record.Phase == "running" || record.Phase == "resuming" && !record.SuppressesMonitoring(directory)
}

// LifecyclePath is where task id's lifecycle record is.
func LifecyclePath(directory, id string) string {
	return filepath.Join(directory, "lifecycle", id+".json")
}

func ReadLifecycle(directory, id string) (Lifecycle, error) {
	if err := ValidTaskID(id); err != nil {
		return Lifecycle{}, err
	}
	data, err := fsx.ReadFile(LifecyclePath(directory, id))
	if err != nil {
		return Lifecycle{}, err
	}
	var record Lifecycle
	if err := json.Unmarshal(data, &record); err != nil {
		return Lifecycle{}, fmt.Errorf("read lifecycle %s: %w: %w", id, ErrInvalidLifecycle, err)
	}
	if record.ID != id {
		return Lifecycle{}, fmt.Errorf("%w: lifecycle task identity does not match", ErrInvalidLifecycle)
	}
	if err := record.validate(); err != nil {
		return record, fmt.Errorf("%w: %w", ErrInvalidLifecycle, err)
	}
	record.Teardown = pendingTeardown(record.Teardown)
	return record, nil
}

func WriteLifecycle(directory string, record Lifecycle) error {
	if err := record.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(directory, "lifecycle"), 0o700); err != nil {
		return err
	}
	return fsx.AtomicWriteFile(filepath.Join(directory, "lifecycle", record.ID+".json"), data)
}

func (record Lifecycle) validate() error {
	if record.Pause != nil {
		if _, err := NewPauseCondition(record.Pause.Reason, record.Pause.Until, record.Pause.At); err != nil {
			return err
		}
		if record.Pause.At.IsZero() {
			return errors.New("pause condition requires its original timestamp")
		}
	}
	for _, process := range record.Teardown {
		if process.PID <= 0 || process.Started.IsZero() || process.Name == "" {
			return errors.New("teardown requires a named process and birth-checked identity")
		}
	}
	if err := ValidTaskID(record.ID); err != nil {
		return err
	}
	if record.Operation == "" || !slices.Contains([]string{"pause", "resume", "stop"}, record.Action) {
		return errors.New("lifecycle requires a known action and operation identity")
	}
	if !slices.Contains([]string{"pausing", "paused", "resuming", "running", "stopping", "stopped", "failed"}, record.Phase) {
		return fmt.Errorf("unknown lifecycle phase %q", record.Phase)
	}
	return nil
}

package cloudplace

import (
	"context"
	"fmt"
	"time"
)

// The provider's word on a task, as Status reads it.
const (
	// StatusUnknown is a place that cannot say, as a Claude session cannot.
	StatusUnknown = ""
	// StatusQueued is a run still queued or a Codex task still pending.
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusFailed    = "failed"
	StatusSucceeded = "succeeded"
)

// Status is what a place says of a task. Detail is the provider's own words,
// for a wake.
type Status struct {
	State  string
	Detail string
}

// PullRequest is what GitHub says of the pull request holding a task's
// marker.
type PullRequest struct {
	URL             string
	Branch          string
	Head            string
	IsOpen          bool
	IsMerged        bool
	HasFailedChecks bool
}

// Provider is a place's own reads and stop. Each place's pull request adds
// its real one, and tests use a double.
type Provider interface {
	Status(ctx context.Context, record Record) (Status, error)
	Stop(ctx context.Context, record Record) error
}

// Seen is what one watch pass read of a task: the pull request holding its
// marker, nil when none does, and its place's word on it.
type Seen struct {
	PullRequest *PullRequest
	Status      Status
}

// Event kinds, each one wake of the CEO.
const (
	EventPullRequest = "pull-request"
	EventFailed      = "failed"
	EventStalled     = "stalled"
	EventLimit       = "limit"
)

// Event is one wake. Key is unique to its occurrence, so a repeat is the same
// wake, and Detail is one plain sentence naming the task, its place and what
// happened.
type Event struct {
	Kind   string
	Key    string
	Detail string
}

// Watch applies what a pass saw of a watched task and returns its new record,
// the events to wake the CEO for, and whether the task must be stopped now. A
// record that is not watched is returned unchanged.
//
// A pull request decides first: merged finishes the task silently, closed
// unmerged fails it, and an open one at a head the record does not hold is a
// move, which wakes once per head. Otherwise the provider's failure fails it.
// A stall is raised at most once for what it is about: a run still queued, or
// the head whose checks failed. A Claude session reports StatusUnknown, so
// before its pull request it never stalls. Only a task still starting or
// working runs out of time, since once its pull request is open GitHub's
// checks and the train judge it. canStop says whether its place can be told
// to stop from this PC: one that cannot is still watched past its limit, and
// its limit's event says so on every pass, keyed alike, for the caller to
// raise once.
func Watch(record Record, seen Seen, now time.Time, stall time.Duration, canStop bool) (Record, []Event, bool) {
	if !record.IsWatched() {
		return record, nil, false
	}
	var events []Event
	pull := seen.PullRequest
	if pull != nil {
		switch {
		case pull.IsMerged:
			record.State, record.Ended = StateFinished, now
			return record, nil, false
		case !pull.IsOpen:
			record.State, record.Ended = StateFailed, now
			detail := fmt.Sprintf("Cloud task %s at %s failed: its pull request %s was closed without merging.", record.Task, record.Place, pull.URL)
			return record, []Event{{EventFailed, eventKey(record, EventFailed, ""), detail}}, false
		case pull.Head != record.Head:
			record.PullRequest = pull.URL
			record.Head = pull.Head
			if record.Branch == "" {
				record.Branch = pull.Branch
			}
			record.Moved = now
			record.State = StatePullRequest
			record.Stalled = ""
			detail := fmt.Sprintf("Cloud task %s at %s has a pull request at head %s: %s.", record.Task, record.Place, pull.Head, pull.URL)
			events = append(events, Event{EventPullRequest, eventKey(record, EventPullRequest, pull.Head), detail})
		}
	}
	isPullRequestOpen := pull != nil && pull.IsOpen
	if !isPullRequestOpen && seen.Status.State == StatusFailed {
		record.State, record.Ended = StateFailed, now
		detail := fmt.Sprintf("Cloud task %s at %s failed: %s%s.", record.Task, record.Place, seen.Status.Detail, linkOf(record))
		return record, []Event{{EventFailed, eventKey(record, EventFailed, ""), detail}}, false
	}
	if seen.Status.State == StatusQueued && now.Sub(record.Started) >= stall && record.Stalled != StatusQueued {
		record.Stalled = StatusQueued
		detail := fmt.Sprintf("Cloud task %s at %s is still queued %d minutes after its start%s.", record.Task, record.Place, int(now.Sub(record.Started)/time.Minute), linkOf(record))
		events = append(events, Event{EventStalled, eventKey(record, EventStalled, StatusQueued), detail})
	}
	if isPullRequestOpen && pull.HasFailedChecks && now.Sub(record.Moved) >= stall && record.Stalled != record.Head {
		record.Stalled = record.Head
		detail := fmt.Sprintf("Cloud task %s at %s has failed checks on its pull request %s, unmoved for %d minutes.", record.Task, record.Place, pull.URL, int(now.Sub(record.Moved)/time.Minute))
		events = append(events, Event{EventStalled, eventKey(record, EventStalled, record.Head), detail})
	}
	if record.IsCounting() && now.Sub(record.Started) >= time.Duration(record.LimitMinutes)*time.Minute {
		if !canStop {
			detail := fmt.Sprintf("Cloud task %s at %s ran past its %d minute limit and cannot be stopped from this PC, so it runs on and is still watched%s.", record.Task, record.Place, record.LimitMinutes, linkOf(record))
			return record, append(events, Event{EventLimit, eventKey(record, EventLimit, ""), detail}), false
		}
		record.State, record.Ended = StateStopped, now
		detail := fmt.Sprintf("Cloud task %s at %s ran past its %d minute limit and is being stopped%s.", record.Task, record.Place, record.LimitMinutes, linkOf(record))
		events = append(events, Event{EventLimit, eventKey(record, EventLimit, ""), detail})
		return record, events, true
	}
	return record, events, false
}

// eventKey is the key of one occurrence of an event of record's task, from
// what makes it new: a head, or what a stall is about.
func eventKey(record Record, kind, occurrence string) string {
	key := "cloud-place:" + record.Task + ":" + kind
	if occurrence != "" {
		key += ":" + occurrence
	}
	return key
}

// linkOf is record's link to its session, task or run, as a sentence's tail.
func linkOf(record Record) string {
	if record.Link == "" {
		return ""
	}
	return " (" + record.Link + ")"
}

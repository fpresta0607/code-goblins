package cloudplace

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

var (
	passTime  = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	stallTime = 45 * time.Minute
)

const (
	pullRequestURL = "https://github.com/owner/demo/pull/9"
	headOne        = "1111111"
	headTwo        = "2222222"
)

// startedAgo is a watched record that began that long before passTime and
// has not moved since.
func startedAgo(age time.Duration, state string) Record {
	record := recordOf("task-a")
	record.Started = passTime.Add(-age)
	record.Moved = record.Started
	record.State = state
	return record
}

// openPullRequest is the task's open pull request at head, whose checks have
// failed or not.
func openPullRequest(head string, hasFailedChecks bool) *PullRequest {
	return &PullRequest{URL: pullRequestURL, Branch: "claude/fix-it", Head: head, IsOpen: true, HasFailedChecks: hasFailedChecks}
}

// kinds are the kinds of events, in order.
func kinds(events []Event) []string {
	var found []string
	for _, event := range events {
		found = append(found, event.Kind)
	}
	return found
}

// What a pass sees of a task decides its next record, the wakes it raises and
// whether it must be stopped now.
func TestWatchReadsWhatAPassSawOfATask(t *testing.T) {
	// A record that already holds the first head of its open pull request.
	atHeadOne := startedAgo(time.Hour, StatePullRequest)
	atHeadOne.PullRequest = pullRequestURL
	atHeadOne.Head = headOne
	atHeadOne.Branch = "claude/fix-it"
	atHeadOne.Moved = passTime.Add(-time.Hour)

	// A record whose queued run was already raised for its stall.
	alreadyQueued := startedAgo(time.Hour, StateStarting)
	alreadyQueued.Stalled = "queued"

	// A record whose pull request already raised its stall at head one.
	alreadyFailing := atHeadOne
	alreadyFailing.Stalled = headOne

	for name, c := range map[string]struct {
		record   Record
		seen     Seen
		want     func(Record) Record
		wantKind []string
		isStop   bool
	}{
		"a new pull request moves the record to it and wakes once": {
			record:   startedAgo(10*time.Minute, StateWorking),
			seen:     Seen{PullRequest: openPullRequest(headOne, false)},
			want:     func(r Record) Record { return atHeadOneAt(r, headOne, passTime) },
			wantKind: []string{EventPullRequest},
		},
		"a branch the record knew is kept": {
			record: func() Record { r := startedAgo(10*time.Minute, StateWorking); r.Branch = "goblins/task-a"; return r }(),
			seen:   Seen{PullRequest: openPullRequest(headOne, false)},
			want: func(r Record) Record {
				r = atHeadOneAt(r, headOne, passTime)
				r.Branch = "goblins/task-a"
				return r
			},
			wantKind: []string{EventPullRequest},
		},
		"the same head wakes nothing": {
			record: atHeadOne,
			seen:   Seen{PullRequest: openPullRequest(headOne, false)},
			want:   func(r Record) Record { return r },
		},
		"a moved head wakes again and counts as moving": {
			record:   atHeadOne,
			seen:     Seen{PullRequest: openPullRequest(headTwo, false)},
			want:     func(r Record) Record { return atHeadOneAt(r, headTwo, passTime) },
			wantKind: []string{EventPullRequest},
		},
		"a moved head clears the stall raised for the old one": {
			record: alreadyFailing,
			seen:   Seen{PullRequest: openPullRequest(headTwo, true)},
			want: func(r Record) Record {
				r = atHeadOneAt(r, headTwo, passTime)
				r.Stalled = ""
				return r
			},
			wantKind: []string{EventPullRequest},
		},
		"a merged pull request finishes the task silently": {
			record: atHeadOne,
			seen:   Seen{PullRequest: &PullRequest{URL: pullRequestURL, Head: headOne, IsMerged: true}},
			want:   func(r Record) Record { r.State, r.Ended = StateFinished, passTime; return r },
		},
		"a pull request closed unmerged fails the task": {
			record:   atHeadOne,
			seen:     Seen{PullRequest: &PullRequest{URL: pullRequestURL, Head: headOne}},
			want:     func(r Record) Record { r.State, r.Ended = StateFailed, passTime; return r },
			wantKind: []string{EventFailed},
		},
		"the provider's failure fails the task": {
			record:   startedAgo(10*time.Minute, StateWorking),
			seen:     Seen{Status: Status{State: StatusFailed, Detail: "setup script exited 1"}},
			want:     func(r Record) Record { r.State, r.Ended = StateFailed, passTime; return r },
			wantKind: []string{EventFailed},
		},
		"a provider failure behind an open pull request does not fail the task": {
			record:   startedAgo(10*time.Minute, StateWorking),
			seen:     Seen{PullRequest: openPullRequest(headOne, false), Status: Status{State: StatusFailed}},
			want:     func(r Record) Record { return atHeadOneAt(r, headOne, passTime) },
			wantKind: []string{EventPullRequest},
		},
		"a run still queued past the stall time wakes once": {
			record:   startedAgo(stallTime, StateStarting),
			seen:     Seen{Status: Status{State: StatusQueued}},
			want:     func(r Record) Record { r.Stalled = "queued"; return r },
			wantKind: []string{EventStalled},
		},
		"a run queued for less than the stall time is left alone": {
			record: startedAgo(stallTime-time.Minute, StateStarting),
			seen:   Seen{Status: Status{State: StatusQueued}},
			want:   func(r Record) Record { return r },
		},
		"a queued stall already raised is not raised again": {
			record: alreadyQueued,
			seen:   Seen{Status: Status{State: StatusQueued}},
			want:   func(r Record) Record { return r },
		},
		"failed checks that have not moved for the stall time wake once": {
			record:   func() Record { r := atHeadOne; r.Moved = passTime.Add(-stallTime); return r }(),
			seen:     Seen{PullRequest: openPullRequest(headOne, true)},
			want:     func(r Record) Record { r.Stalled = headOne; return r },
			wantKind: []string{EventStalled},
		},
		"failed checks on a head that moved recently are left alone": {
			record: func() Record { r := atHeadOne; r.Moved = passTime.Add(-stallTime + time.Minute); return r }(),
			seen:   Seen{PullRequest: openPullRequest(headOne, true)},
			want:   func(r Record) Record { return r },
		},
		"failed checks already raised for this head are not raised again": {
			record: alreadyFailing,
			seen:   Seen{PullRequest: openPullRequest(headOne, true)},
			want:   func(r Record) Record { return r },
		},
		"passing checks never stall": {
			record: atHeadOne,
			seen:   Seen{PullRequest: openPullRequest(headOne, false)},
			want:   func(r Record) Record { return r },
		},
		"a session whose status is unknown never stalls before its pull request": {
			record: func() Record {
				r := startedAgo(2*stallTime, StateWorking)
				r.Place = fleetlink.ClaudeCloud
				r.Branch = ""
				return r
			}(),
			seen: Seen{Status: Status{State: StatusUnknown}},
			want: func(r Record) Record { return r },
		},
		"a running or succeeded provider changes nothing by itself": {
			record: startedAgo(time.Hour, StateWorking),
			seen:   Seen{Status: Status{State: StatusRunning}},
			want:   func(r Record) Record { return r },
		},
		"a starting task past its limit is stopped": {
			record:   startedAgo(180*time.Minute, StateStarting),
			seen:     Seen{Status: Status{State: StatusRunning}},
			want:     func(r Record) Record { r.State, r.Ended = StateStopped, passTime; return r },
			wantKind: []string{EventLimit},
			isStop:   true,
		},
		"a working task past its limit is stopped": {
			record:   startedAgo(181*time.Minute, StateWorking),
			seen:     Seen{},
			want:     func(r Record) Record { r.State, r.Ended = StateStopped, passTime; return r },
			wantKind: []string{EventLimit},
			isStop:   true,
		},
		"a working task just short of its limit runs on": {
			record: startedAgo(179*time.Minute, StateWorking),
			want:   func(r Record) Record { return r },
		},
		"a task whose pull request is open is not stopped at the limit": {
			record: func() Record { r := atHeadOne; r.Started = passTime.Add(-5 * time.Hour); return r }(),
			seen:   Seen{PullRequest: openPullRequest(headOne, false)},
			want:   func(r Record) Record { return r },
		},
		"a task whose pull request opens past the limit is not stopped": {
			record:   startedAgo(5*time.Hour, StateWorking),
			seen:     Seen{PullRequest: openPullRequest(headOne, false)},
			want:     func(r Record) Record { return atHeadOneAt(r, headOne, passTime) },
			wantKind: []string{EventPullRequest},
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			got, events, isStop := Watch(c.record, c.seen, passTime, stallTime, true)

			// Assert
			if want := c.want(c.record); !reflect.DeepEqual(got, want) {
				t.Errorf("record = %+v, want %+v", got, want)
			}
			if !reflect.DeepEqual(kinds(events), c.wantKind) {
				t.Errorf("events = %v, want %v", kinds(events), c.wantKind)
			}
			if isStop != c.isStop {
				t.Errorf("isStop = %v, want %v", isStop, c.isStop)
			}
		})
	}
}

// atHeadOneAt is record as a pass leaves it once it first sees an open pull
// request at head: the pull request noted, the task moved at at, and no stall
// held over.
func atHeadOneAt(record Record, head string, at time.Time) Record {
	record.PullRequest = pullRequestURL
	record.Head = head
	if record.Branch == "" {
		record.Branch = "claude/fix-it"
	}
	record.Moved = at
	record.State = StatePullRequest
	record.Stalled = ""
	return record
}

// A record that has ended is left exactly as it is, whatever a pass saw.
func TestWatchLeavesAnEndedRecordAlone(t *testing.T) {
	for _, state := range []string{StateFailed, StateStopped, StateFinished} {
		t.Run(state, func(t *testing.T) {
			// Arrange
			record := startedAgo(10*time.Hour, state)
			seen := Seen{PullRequest: openPullRequest(headOne, true), Status: Status{State: StatusFailed}}

			// Act
			got, events, isStop := Watch(record, seen, passTime, stallTime, true)

			// Assert
			if !reflect.DeepEqual(got, record) || len(events) != 0 || isStop {
				t.Errorf("Watch = %+v, %v, %v; want the record unchanged and nothing else", got, events, isStop)
			}
		})
	}
}

// A queued stall is raised once: the record a pass returns holds that it was
// raised, so the next pass raises nothing.
func TestWatchRaisesAQueuedStallOnlyOnce(t *testing.T) {
	// Arrange
	record := startedAgo(stallTime, StateStarting)
	seen := Seen{Status: Status{State: StatusQueued}}

	// Act
	once, first, _ := Watch(record, seen, passTime, stallTime, true)
	_, second, _ := Watch(once, seen, passTime.Add(2*time.Minute), stallTime, true)

	// Assert
	if len(first) != 1 || len(second) != 0 {
		t.Errorf("wakes = %d then %d, want 1 then 0", len(first), len(second))
	}
}

// Failed checks stall once for each head, and a new head that also fails
// stalls again once it too has gone the stall time unmoved.
func TestWatchRaisesAFailedChecksStallOncePerHead(t *testing.T) {
	// Arrange
	record := startedAgo(3*time.Hour, StateWorking)
	opened := passTime.Add(-2 * time.Hour)
	moved := opened.Add(time.Hour)

	// Act
	record, _, _ = Watch(record, Seen{PullRequest: openPullRequest(headOne, true)}, opened, stallTime, true)
	_, tooSoon, _ := Watch(record, Seen{PullRequest: openPullRequest(headOne, true)}, opened.Add(stallTime-time.Minute), stallTime, true)
	record, stalledOne, _ := Watch(record, Seen{PullRequest: openPullRequest(headOne, true)}, opened.Add(stallTime), stallTime, true)
	_, again, _ := Watch(record, Seen{PullRequest: openPullRequest(headOne, true)}, opened.Add(stallTime+time.Minute), stallTime, true)
	record, newHead, _ := Watch(record, Seen{PullRequest: openPullRequest(headTwo, true)}, moved, stallTime, true)
	_, early, _ := Watch(record, Seen{PullRequest: openPullRequest(headTwo, true)}, moved.Add(stallTime-time.Minute), stallTime, true)
	_, stalledTwo, _ := Watch(record, Seen{PullRequest: openPullRequest(headTwo, true)}, moved.Add(stallTime), stallTime, true)

	// Assert
	for name, got := range map[string]struct {
		events []Event
		want   []string
	}{
		"before the stall time":                {tooSoon, nil},
		"at the stall time":                    {stalledOne, []string{EventStalled}},
		"again for the same head":              {again, nil},
		"the new head's own wake":              {newHead, []string{EventPullRequest}},
		"the new head before the stall time":   {early, nil},
		"the new head once it too has stalled": {stalledTwo, []string{EventStalled}},
	} {
		if !reflect.DeepEqual(kinds(got.events), got.want) {
			t.Errorf("%s: events = %v, want %v", name, kinds(got.events), got.want)
		}
	}
}

// Each wake names its task, its place and what happened, with the pull
// request's address or the run's link, and its key is unique to the
// occurrence so a repeat is the same wake and a new head is another.
func TestWatchEventsNameTheTaskAndAreKeyedByOccurrence(t *testing.T) {
	// Arrange
	record := startedAgo(10*time.Minute, StateWorking)

	// Act
	_, opened, _ := Watch(record, Seen{PullRequest: openPullRequest(headOne, false)}, passTime, stallTime, true)
	_, moved, _ := Watch(record, Seen{PullRequest: openPullRequest(headTwo, false)}, passTime, stallTime, true)
	_, failed, _ := Watch(record, Seen{Status: Status{State: StatusFailed, Detail: "setup script exited 1"}}, passTime, stallTime, true)
	_, limited, _ := Watch(startedAgo(4*time.Hour, StateWorking), Seen{}, passTime, stallTime, true)

	// Assert
	if len(opened) != 1 || len(moved) != 1 || len(failed) != 1 || len(limited) != 1 {
		t.Fatalf("events = %v, %v, %v, %v; want one each", opened, moved, failed, limited)
	}
	if opened[0].Key != "cloud-place:task-a:pull-request:"+headOne || moved[0].Key == opened[0].Key {
		t.Errorf("keys = %q, %q; want one per head", opened[0].Key, moved[0].Key)
	}
	for name, c := range map[string]struct {
		event Event
		words []string
	}{
		"pull request": {opened[0], []string{"task-a", fleetlink.GitHubRunner, pullRequestURL}},
		"failed":       {failed[0], []string{"task-a", fleetlink.GitHubRunner, "setup script exited 1", record.Link}},
		"limit":        {limited[0], []string{"task-a", fleetlink.GitHubRunner, record.Link}},
	} {
		for _, word := range c.words {
			if !strings.Contains(c.event.Detail, word) {
				t.Errorf("%s detail %q lacks %q", name, c.event.Detail, word)
			}
		}
		if c.event.Key == "" {
			t.Errorf("%s has no key", name)
		}
	}
}

// A task whose place cannot be stopped from this PC wakes the CEO once at
// its limit, saying so, and is still watched rather than recorded as
// stopped while it runs on.
func TestWatchKeepsWatchingATaskItCannotStopAtItsLimit(t *testing.T) {
	// Arrange
	record := startedAgo(4*time.Hour, StateWorking)

	// Act
	got, events, isStop := Watch(record, Seen{}, passTime, stallTime, false)
	_, again, _ := Watch(got, Seen{}, passTime.Add(2*time.Minute), stallTime, false)

	// Assert
	if isStop || got.State != StateWorking {
		t.Errorf("Watch = state %q, stop %v; want still working and no stop", got.State, isStop)
	}
	if len(events) != 1 || events[0].Kind != EventLimit || !strings.Contains(events[0].Detail, "cannot be stopped from this PC") {
		t.Errorf("events = %+v, want one limit wake saying it cannot be stopped", events)
	}
	if len(again) != 1 || again[0].Key != events[0].Key {
		t.Errorf("second pass events = %+v, want the same limit wake, which the supervisor raises once by its key", again)
	}
}

// Watch notes when a task ended, by failing, being stopped or finishing, so
// the board can show an ended task for a while and then let it go, and a
// task that only moved has not ended.
func TestWatchNotesWhenATaskEnded(t *testing.T) {
	merged := &PullRequest{URL: pullRequestURL, Head: "head-one", IsMerged: true}
	for name, c := range map[string]struct {
		record  Record
		seen    Seen
		isEnded bool
	}{
		"failed by its place":       {startedAgo(time.Hour, StateWorking), Seen{Status: Status{State: StatusFailed}}, true},
		"stopped at its limit":      {startedAgo(4*time.Hour, StateWorking), Seen{}, true},
		"finished by its merge":     {startedAgo(time.Hour, StatePullRequest), Seen{PullRequest: merged}, true},
		"moved to its pull request": {startedAgo(time.Hour, StateWorking), Seen{PullRequest: openPullRequest("head-one", false)}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			got, _, _ := Watch(c.record, c.seen, passTime, stallTime, true)

			// Assert
			if isEnded := got.Ended.Equal(passTime); isEnded != c.isEnded || !c.isEnded && !got.Ended.IsZero() {
				t.Errorf("Ended = %v, want ended at the pass %v", got.Ended, c.isEnded)
			}
		})
	}
}

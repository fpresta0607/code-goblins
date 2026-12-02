package supervisor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/schedule"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// ownerZone is the owner's stand-in time zone, five hours behind UTC.
var ownerZone = time.FixedZone("owner", -5*60*60)

// mondayAsk is a rule that asks every Monday at 08:00 in ownerZone, running
// since the Sunday before 2026-11-30.
func mondayAsk(isPaused bool) schedule.Rule {
	return schedule.Rule{Name: "pull-requests", Project: "code-goblins", Ask: "Summarize open pull requests", At: "08:00", Days: []string{"mon"}, IsPaused: isPaused, Since: time.Date(2026, 11, 29, 12, 0, 0, 0, ownerZone)}
}

// scheduledFleet is a fleet in ownerZone that keeps rules.
func scheduledFleet(t *testing.T, rules ...schedule.Rule) (*Service, home.Home) {
	t.Helper()
	s, h := fleetService(t)
	s.Options.Zone = ownerZone
	if err := schedule.Write(h.Root, rules); err != nil {
		t.Fatal(err)
	}
	return s, h
}

// scheduledWakes are every wake a scheduled ask raised, read or not.
func scheduledWakes(t *testing.T, h home.Home) []wake.Record {
	t.Helper()
	var asked []wake.Record
	for _, record := range fleetWakeRecords(t, h, "check") {
		if strings.HasPrefix(record.Detail, "scheduled_ask: ") {
			asked = append(asked, record)
		}
	}
	return asked
}

// readAt takes one fleet reading at each of times.
func readAt(t *testing.T, s *Service, times ...time.Time) {
	t.Helper()
	for _, now := range times {
		if err := s.checkFleet(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScheduledAskDueAtAFixedTimeDeliversExactlyOneWake(t *testing.T) {
	// Arrange: an ask as long as a rule may hold.
	rule := mondayAsk(false)
	rule.Ask = strings.Repeat("Summarize open pull requests. ", 66)
	s, h := scheduledFleet(t, rule)
	due := time.Date(2026, 11, 30, 8, 0, 0, 0, ownerZone)

	// Act
	readAt(t, s, due.Add(-time.Minute), due, due.Add(time.Minute), due.Add(2*time.Minute))

	// Assert
	asked := scheduledWakes(t, h)
	if len(asked) != 1 {
		t.Fatalf("scheduled wakes = %d, want exactly 1: %+v", len(asked), asked)
	}
	for _, words := range []string{"pull-requests", "mon at 08:00", "project code-goblins", "Mon 30 Nov 08:00", "goblins schedule list", scheduledAskAuthority} {
		if !strings.Contains(asked[0].Detail, words) {
			t.Errorf("wake %q does not say %q", asked[0].Detail, words)
		}
	}
	if strings.Contains(asked[0].Detail, "Summarize open pull requests") {
		t.Errorf("wake %q carries the ask, want it named where to read", asked[0].Detail)
	}
	if asked[0].Key != "schedule:pull-requests" {
		t.Errorf("wake key = %q, want schedule:pull-requests", asked[0].Key)
	}
}

func TestScheduledAskPausedDeliversNothing(t *testing.T) {
	// Arrange
	s, h := scheduledFleet(t, mondayAsk(true))

	// Act
	readAt(t, s, time.Date(2026, 11, 30, 8, 0, 0, 0, ownerZone), time.Date(2026, 12, 7, 8, 1, 0, 0, ownerZone))

	// Assert
	if asked := scheduledWakes(t, h); len(asked) != 0 {
		t.Fatalf("a paused rule woke the CEO: %+v", asked)
	}
}

func TestScheduledAskThreeMissedRunsDeliverOneWakeThatSaysThree(t *testing.T) {
	// Arrange: the PC was off from Sunday until a Tuesday two weeks on.
	s, h := scheduledFleet(t, mondayAsk(false))
	readAt(t, s, time.Date(2026, 11, 29, 13, 0, 0, 0, ownerZone))

	// Act
	readAt(t, s, time.Date(2026, 12, 15, 9, 0, 0, 0, ownerZone), time.Date(2026, 12, 15, 9, 1, 0, 0, ownerZone))

	// Assert
	asked := scheduledWakes(t, h)
	if len(asked) != 1 {
		t.Fatalf("scheduled wakes = %d, want 1: %+v", len(asked), asked)
	}
	if !strings.Contains(asked[0].Detail, "3 of its runs are due") || !strings.Contains(asked[0].Detail, "Mon 14 Dec 08:00") {
		t.Fatalf("wake %q does not say three runs, the newest on 14 December", asked[0].Detail)
	}
	asks, err := ScheduledAsks(h, ownerZone)
	if err != nil {
		t.Fatal(err)
	}
	if len(asks) != 1 || asks[0].Last == nil || asks[0].Last.Count != 3 || asks[0].Last.Result != "asked the CEO" || !asks[0].Next.Equal(time.Date(2026, 12, 21, 8, 0, 0, 0, ownerZone)) {
		t.Fatalf("asks = %+v, want its last run of three and its next on 21 December", asks)
	}
}

func TestScheduledAskIsNeverDeliveredTwiceAcrossASupervisorRestart(t *testing.T) {
	cases := []struct {
		name         string
		isRecordLost bool
	}{
		{"the supervisor kept the run", false},
		{"the supervisor stopped before it kept the run", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s, h := scheduledFleet(t, mondayAsk(false))
			due := time.Date(2026, 11, 30, 8, 0, 0, 0, ownerZone)
			readAt(t, s, due)
			asked := scheduledWakes(t, h)
			if len(asked) != 1 {
				t.Fatalf("scheduled wakes before the restart = %d, want 1", len(asked))
			}
			if err := wake.AckThrough(h.State, asked[0].Seq); err != nil {
				t.Fatal(err)
			}
			if tc.isRecordLost {
				if err := os.Remove(fleetWakesPath(h.State)); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			restarted, _ := fleetService(t)
			restarted.Store.Home = h
			restarted.Options.Zone = ownerZone
			readAt(t, restarted, due.Add(time.Minute), due.Add(2*time.Minute))

			// Assert
			pending, err := wake.Pending(h.State)
			if err != nil {
				t.Fatal(err)
			}
			for _, record := range pending {
				if strings.HasPrefix(record.Detail, "scheduled_ask: ") {
					t.Fatalf("the restarted supervisor delivered the run again: %+v", record)
				}
			}
		})
	}
}

func TestScheduledAskAfterALostRecordStillAsksItsNextRun(t *testing.T) {
	// Arrange: the rule asked its run on 30 November, the CEO read it, and
	// the supervisor's record was lost before the next Monday.
	s, h := scheduledFleet(t, mondayAsk(false))
	readAt(t, s, time.Date(2026, 11, 30, 8, 0, 0, 0, ownerZone))
	asked := scheduledWakes(t, h)
	if len(asked) != 1 {
		t.Fatalf("scheduled wakes on 30 November = %d, want 1", len(asked))
	}
	if err := wake.AckThrough(h.State, asked[0].Seq); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fleetWakesPath(h.State)); err != nil {
		t.Fatal(err)
	}

	// Act
	readAt(t, s, time.Date(2026, 12, 7, 8, 0, 0, 0, ownerZone), time.Date(2026, 12, 7, 8, 1, 0, 0, ownerZone))

	// Assert
	asked = scheduledWakes(t, h)
	if len(asked) != 1 {
		t.Fatalf("scheduled wakes on 7 December = %d, want exactly 1: %+v", len(asked), asked)
	}
	if !strings.Contains(asked[0].Detail, "Mon 7 Dec 08:00") {
		t.Fatalf("wake %q does not ask the run of 7 December", asked[0].Detail)
	}
}

func TestScheduledAskTheQueueRefusedShowsTheAttemptAndIsAskedAtTheNextReading(t *testing.T) {
	// Arrange: the wake queue cannot be read while a directory stands in its
	// place.
	s, h := scheduledFleet(t, mondayAsk(false))
	due := time.Date(2026, 11, 30, 8, 0, 0, 0, ownerZone)
	queue := filepath.Join(h.State, ".wake-queue")
	if err := os.Mkdir(queue, 0o700); err != nil {
		t.Fatal(err)
	}

	// Act
	refusedErr := s.checkFleet(context.Background(), due)
	if err := os.Remove(queue); err != nil {
		t.Fatal(err)
	}
	snapshot, snapshotErr := s.Snapshot()
	kept, keptErr := ScheduledAsks(h, ownerZone)

	// Assert
	if refusedErr == nil {
		t.Fatal("a refused scheduled ask gave the reading no error")
	}
	if snapshotErr != nil || keptErr != nil {
		t.Fatal(snapshotErr, keptErr)
	}
	for _, asks := range [][]ScheduledAsk{snapshot.ScheduledAsks, kept} {
		if len(asks) != 1 || asks[0].Last == nil {
			t.Fatalf("asks = %+v, want pull-requests with its refused run", asks)
		}
		last := *asks[0].Last
		if !last.At.Equal(due) || last.Count != 1 || !strings.HasPrefix(last.Result, "could not ask the CEO: ") || !last.Planned.IsZero() {
			t.Fatalf("last run = %+v, want the refused attempt at %v of 1 run, with no run kept as asked", last, due)
		}
		if !asks[0].Next.Equal(due) {
			t.Fatalf("next run = %v, want the refused run of %v, asked again at the next reading", asks[0].Next, due)
		}
	}
	readAt(t, s, due.Add(time.Minute))
	asked := scheduledWakes(t, h)
	if len(asked) != 1 || !strings.Contains(asked[0].Detail, "Mon 30 Nov 08:00") {
		t.Fatalf("scheduled wakes after the queue came back = %+v, want the run of 30 November once", asked)
	}
}

func TestScheduledAskWakesAgainAtItsNextRun(t *testing.T) {
	// Arrange
	s, h := scheduledFleet(t, mondayAsk(false))

	// Act
	readAt(t, s, time.Date(2026, 11, 30, 8, 0, 0, 0, ownerZone), time.Date(2026, 12, 3, 8, 0, 0, 0, ownerZone), time.Date(2026, 12, 7, 8, 0, 0, 0, ownerZone))

	// Assert
	if asked := scheduledWakes(t, h); len(asked) != 2 {
		t.Fatalf("scheduled wakes over two Mondays = %d, want 2", len(asked))
	}
}

func TestScheduledAsksShowOnTheBoard(t *testing.T) {
	// Arrange
	s, _ := scheduledFleet(t, mondayAsk(false), schedule.Rule{Name: "weekly-audit", Project: "code-goblins", Ask: "Audit the backlog", Interval: 60, IsPaused: true, Since: time.Date(2026, 11, 29, 12, 0, 0, 0, ownerZone)})
	readAt(t, s, time.Date(2026, 11, 30, 8, 0, 0, 0, ownerZone))

	// Act
	snapshot, err := s.Snapshot()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	asks := snapshot.ScheduledAsks
	if len(asks) != 2 || asks[0].Name != "pull-requests" || asks[0].Last == nil || !asks[0].Next.Equal(time.Date(2026, 12, 7, 8, 0, 0, 0, ownerZone)) {
		t.Fatalf("board asks = %+v, want pull-requests with its last run and next Monday", asks)
	}
	if !asks[1].IsPaused || !asks[1].Next.IsZero() || asks[1].Schedule != "every 60 minutes" {
		t.Fatalf("board asks[1] = %+v, want weekly-audit paused", asks[1])
	}
}

func TestScheduledAsksSayWhenTheirFileCannotBeRead(t *testing.T) {
	// Arrange
	s, h := scheduledFleet(t)
	writeFile(t, schedule.Path(h.Root), "{not json")

	// Act
	err := s.checkFleet(context.Background(), time.Date(2026, 11, 30, 8, 0, 0, 0, ownerZone))
	snapshot, snapshotErr := s.Snapshot()

	// Assert
	if err == nil {
		t.Fatal("a damaged file of scheduled asks gave the reading no error")
	}
	if snapshotErr != nil {
		t.Fatal(snapshotErr)
	}
	if !strings.Contains(strings.Join(snapshot.Issues, "\n"), "schedules.json") {
		t.Fatalf("board issues = %v, want the damaged file named", snapshot.Issues)
	}
}

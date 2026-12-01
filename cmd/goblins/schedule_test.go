package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/schedule"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

func runScheduleAt(t *testing.T, h home.Home, now time.Time, args ...string) (int, string, string) {
	t.Helper()
	runtime := testCommandRuntimeForHome(h)
	runtime.now = func() time.Time { return now }
	var stdout, stderr bytes.Buffer
	code := runSchedule(args, &stdout, &stderr, runtime)
	return code, stdout.String(), stderr.String()
}

var scheduleAddedAt = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func TestScheduleAddKeepsANewRulePaused(t *testing.T) {
	// Arrange
	h := testHome(t)

	// Act
	code, stdout, stderr := runScheduleAt(t, h, scheduleAddedAt, "add", "pull-requests", "--project", "code-goblins", "--ask", "Summarize open pull requests", "--at", "08:00", "--days", "Mon")

	// Assert
	if code != 0 {
		t.Fatalf("add = %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "paused") {
		t.Errorf("add said %q, want it to say the rule is paused", stdout)
	}
	rules, err := schedule.Read(h.Root)
	if err != nil {
		t.Fatal(err)
	}
	want := schedule.Rule{Name: "pull-requests", Project: "code-goblins", Ask: "Summarize open pull requests", At: "08:00", Days: []string{"mon"}, IsPaused: true, Since: scheduleAddedAt}
	if len(rules) != 1 || rules[0].Name != want.Name || !rules[0].IsPaused || rules[0].At != want.At || strings.Join(rules[0].Days, ",") != "mon" || !rules[0].Since.Equal(want.Since) {
		t.Fatalf("rules = %+v, want %+v", rules, want)
	}
}

func TestScheduleRefusesWhatCannotRun(t *testing.T) {
	cases := []struct {
		name string
		args []string
		code int
	}{
		{"no name", []string{"add", "--project", "p", "--ask", "a", "--every", "30m"}, 2},
		{"every 10 minutes", []string{"add", "fast", "--project", "p", "--ask", "a", "--every", "10m"}, 1},
		{"an interval of seconds", []string{"add", "odd", "--project", "p", "--ask", "a", "--every", "90s"}, 2},
		{"no time", []string{"add", "never", "--project", "p", "--ask", "a"}, 1},
		{"no ask", []string{"add", "mute", "--project", "p", "--every", "30m"}, 1},
		{"an unknown action", []string{"edit", "x"}, 2},
		{"a rule that is not there", []string{"pause", "missing"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)

			// Act
			code, _, _ := runScheduleAt(t, h, scheduleAddedAt, tc.args...)

			// Assert
			if code != tc.code {
				t.Fatalf("exit = %d, want %d", code, tc.code)
			}
		})
	}
}

func TestScheduleRefusesASecondRuleOfOneName(t *testing.T) {
	// Arrange
	h := testHome(t)
	add := []string{"add", "audit", "--project", "p", "--ask", "Audit the backlog", "--every", "1h"}
	if code, _, stderr := runScheduleAt(t, h, scheduleAddedAt, add...); code != 0 {
		t.Fatal(stderr)
	}

	// Act
	code, _, stderr := runScheduleAt(t, h, scheduleAddedAt, add...)

	// Assert
	if code != 1 || !strings.Contains(stderr, "exists") {
		t.Fatalf("second add = %d %q, want a refusal", code, stderr)
	}
}

func TestScheduleResumeStartsTheRuleFromNow(t *testing.T) {
	// Arrange
	h := testHome(t)
	if code, _, stderr := runScheduleAt(t, h, scheduleAddedAt, "add", "audit", "--project", "p", "--ask", "Audit the backlog", "--every", "1h"); code != 0 {
		t.Fatal(stderr)
	}
	resumedAt := scheduleAddedAt.Add(5 * time.Hour)

	// Act
	code, _, stderr := runScheduleAt(t, h, resumedAt, "resume", "audit")

	// Assert
	if code != 0 {
		t.Fatal(stderr)
	}
	rules, err := schedule.Read(h.Root)
	if err != nil {
		t.Fatal(err)
	}
	if rules[0].IsPaused || !rules[0].Since.Equal(resumedAt) {
		t.Fatalf("rule = %+v, want it running since %v, so the hours it was paused ask nothing", rules[0], resumedAt)
	}
}

func TestScheduleListShowsEachRuleWithItsNextRun(t *testing.T) {
	// Arrange
	h := testHome(t)
	for _, args := range [][]string{
		{"add", "audit", "--project", "p", "--ask", "Audit the backlog", "--every", "1h"},
		{"resume", "audit"},
		{"add", "pull-requests", "--project", "code-goblins", "--ask", "Summarize open pull requests", "--at", "08:00", "--days", "mon"},
	} {
		if code, _, stderr := runScheduleAt(t, h, scheduleAddedAt, args...); code != 0 {
			t.Fatal(stderr)
		}
	}

	// Act
	code, stdout, stderr := runScheduleAt(t, h, scheduleAddedAt.Add(10*time.Minute), "list", "--json")

	// Assert
	if code != 0 {
		t.Fatal(stderr)
	}
	var asks []supervisor.ScheduledAsk
	if err := json.Unmarshal([]byte(stdout), &asks); err != nil {
		t.Fatal(err)
	}
	if len(asks) != 2 || asks[0].Name != "audit" || asks[0].IsPaused || !asks[0].Next.Equal(scheduleAddedAt.Add(time.Hour)) {
		t.Fatalf("asks = %+v, want audit running with its next run an hour after it resumed", asks)
	}
	if !asks[1].IsPaused || !asks[1].Next.IsZero() || asks[1].Schedule != "mon at 08:00" {
		t.Fatalf("asks[1] = %+v, want pull-requests paused with no next run", asks[1])
	}
}

func TestScheduleRemoveDropsTheRule(t *testing.T) {
	// Arrange
	h := testHome(t)
	if code, _, stderr := runScheduleAt(t, h, scheduleAddedAt, "add", "audit", "--project", "p", "--ask", "Audit the backlog", "--every", "1h"); code != 0 {
		t.Fatal(stderr)
	}

	// Act
	code, _, stderr := runScheduleAt(t, h, scheduleAddedAt, "remove", "audit")

	// Assert
	if code != 0 {
		t.Fatal(stderr)
	}
	if _, stdout, _ := runScheduleAt(t, h, scheduleAddedAt, "list"); !strings.Contains(stdout, "No scheduled asks") {
		t.Fatalf("list after remove = %q", stdout)
	}
}

// Serve's supervisor runs scheduled asks in the machine's zone, and an example
// home runs none of the real home's rules.
func TestServeRunsScheduledAsksInTheMachineZoneUnlessTheHomeIsAnExample(t *testing.T) {
	cases := []struct {
		name      string
		isExample bool
		want      *time.Location
	}{
		{"a real home", false, time.Local},
		{"an example home", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			options := scheduledOptions(tc.isExample, supervisor.Options{HoldsWatchLock: true})

			// Assert
			if options.Zone != tc.want {
				t.Fatalf("zone = %v, want %v", options.Zone, tc.want)
			}
			if !options.HoldsWatchLock {
				t.Fatal("the zone dropped serve's other options")
			}
		})
	}
}

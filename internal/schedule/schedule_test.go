package schedule

import (
	"os"
	"strings"
	"testing"
	"time"
)

// zone is the owner's stand-in time zone, five hours behind UTC.
var zone = time.FixedZone("owner", -5*60*60)

// sunday is a Sunday at noon in zone.
var sunday = time.Date(2026, 11, 29, 12, 0, 0, 0, zone)

func rule(change func(*Rule)) Rule {
	r := Rule{Name: "pull-requests", Project: "code-goblins", Ask: "Summarize open pull requests", At: "08:00", Days: []string{"mon"}, Since: sunday}
	change(&r)
	return r
}

func TestNextIsTheFirstPlannedRunAfter(t *testing.T) {
	cases := []struct {
		name  string
		rule  Rule
		after time.Time
		want  time.Time
	}{
		{"every Monday at 8", rule(func(*Rule) {}), sunday, time.Date(2026, 11, 30, 8, 0, 0, 0, zone)},
		{"a Monday at 8 is past", rule(func(*Rule) {}), time.Date(2026, 11, 30, 8, 0, 0, 0, zone), time.Date(2026, 12, 7, 8, 0, 0, 0, zone)},
		{"daily, later today", rule(func(r *Rule) { r.Days, r.At = nil, "18:30" }), sunday, time.Date(2026, 11, 29, 18, 30, 0, 0, zone)},
		{"daily, tomorrow", rule(func(r *Rule) { r.Days = nil }), sunday, time.Date(2026, 11, 30, 8, 0, 0, 0, zone)},
		{"two days, the nearer", rule(func(r *Rule) { r.Days = []string{"fri", "tue"} }), sunday, time.Date(2026, 12, 1, 8, 0, 0, 0, zone)},
		{"every 15 minutes", rule(func(r *Rule) { r.Days, r.At, r.Interval = nil, "", 15 }), sunday.Add(20 * time.Minute), sunday.Add(30 * time.Minute)},
		{"never before its start", rule(func(r *Rule) { r.Days, r.At, r.Interval = nil, "", 60 }), sunday.Add(-48 * time.Hour), sunday.Add(time.Hour)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := tc.rule.Next(tc.after, zone)

			// Assert
			if !got.Equal(tc.want) {
				t.Fatalf("Next = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDueCountsEveryRunMissed(t *testing.T) {
	cases := []struct {
		name          string
		rule          Rule
		after, now    time.Time
		want          int
		first, newest time.Time
	}{
		{"none due yet", rule(func(*Rule) {}), sunday, sunday.Add(time.Hour), 0, time.Time{}, time.Time{}},
		{"one Monday", rule(func(*Rule) {}), sunday, time.Date(2026, 11, 30, 8, 0, 0, 0, zone), 1, time.Date(2026, 11, 30, 8, 0, 0, 0, zone), time.Date(2026, 11, 30, 8, 0, 0, 0, zone)},
		{"three Mondays missed", rule(func(*Rule) {}), sunday, time.Date(2026, 12, 15, 9, 0, 0, 0, zone), 3, time.Date(2026, 11, 30, 8, 0, 0, 0, zone), time.Date(2026, 12, 14, 8, 0, 0, 0, zone)},
		{"three intervals missed", rule(func(r *Rule) { r.Days, r.At, r.Interval = nil, "", 30 }), sunday, sunday.Add(100 * time.Minute), 3, sunday.Add(30 * time.Minute), sunday.Add(90 * time.Minute)},
		{"nothing after the newest asked", rule(func(r *Rule) { r.Days, r.At, r.Interval = nil, "", 30 }), sunday.Add(90 * time.Minute), sunday.Add(100 * time.Minute), 0, time.Time{}, time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			count, first, newest := tc.rule.Due(tc.after, tc.now, zone)

			// Assert
			if count != tc.want || !first.Equal(tc.first) || !newest.Equal(tc.newest) {
				t.Fatalf("Due = %d, %v, %v, want %d, %v, %v", count, first, newest, tc.want, tc.first, tc.newest)
			}
		})
	}
}

func TestCheckRefusesARuleThatCannotRun(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Rule)
		words  string
	}{
		{"a name with spaces", func(r *Rule) { r.Name = "pull requests" }, "lowercase"},
		{"no project", func(r *Rule) { r.Project = " " }, "no project"},
		{"no ask", func(r *Rule) { r.Ask = "" }, "asks nothing"},
		{"an ask too long", func(r *Rule) { r.Ask = strings.Repeat("a", maxAsk+1) }, "over"},
		{"every 10 minutes", func(r *Rule) { r.Days, r.At, r.Interval = nil, "", 10 }, "under the 15"},
		{"both an interval and a time", func(r *Rule) { r.Interval = 30 }, "not both"},
		{"a time that is not one", func(r *Rule) { r.At = "8am" }, "HH:MM"},
		{"a day that is not one", func(r *Rule) { r.Days = []string{"monday"} }, "not one of"},
		{"no start", func(r *Rule) { r.Since = time.Time{} }, "no start"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			err := rule(tc.change).Check()

			// Assert
			if err == nil || !strings.Contains(err.Error(), tc.words) {
				t.Fatalf("Check = %v, want an error saying %q", err, tc.words)
			}
		})
	}
}

func TestRulesAreKeptInOneFileInTheHome(t *testing.T) {
	// Arrange
	root := t.TempDir()
	rules := []Rule{rule(func(r *Rule) { r.Name = "weekly-audit" }), rule(func(r *Rule) { r.IsPaused = true })}

	// Act
	if err := Write(root, rules); err != nil {
		t.Fatal(err)
	}
	read, err := Read(root)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 2 || read[0].Name != "pull-requests" || !read[0].IsPaused || read[1].Name != "weekly-audit" {
		t.Fatalf("Read = %+v, want both rules in name order", read)
	}
}

func TestReadSaysSoWhenTheFileIsDamaged(t *testing.T) {
	// Arrange
	root := t.TempDir()
	if err := Write(root, nil); err != nil {
		t.Fatal(err)
	}
	none, err := Read(root)
	if err != nil || len(none) != 0 {
		t.Fatalf("Read of no rules = %v, %v", none, err)
	}
	if err := writeRaw(root, "{not json"); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err = Read(root)

	// Assert
	if err == nil {
		t.Fatal("Read of a damaged file gave no error")
	}
}

func TestReadOfAHomeWithNoFileIsNoRules(t *testing.T) {
	rules, err := Read(t.TempDir())
	if err != nil || rules != nil {
		t.Fatalf("Read = %v, %v, want no rules and no error", rules, err)
	}
}

func writeRaw(root, text string) error {
	return os.WriteFile(Path(root), []byte(text), 0o600)
}

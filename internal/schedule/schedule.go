// Package schedule keeps the scheduled asks to the CEO: each rule's name, its
// project, its ask and when it runs, in one file in the home that goblins
// schedule writes and the supervisor reads once a minute.
package schedule

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

const (
	schema = "schedules.v1"
	// MinInterval is the shortest interval a rule may run at.
	MinInterval = 15 * time.Minute
	// maxAsk bounds an ask's words, which go into the CEO's wake whole.
	maxAsk = 2000
)

// Days are the days a rule can run on, as goblins schedule names them, in
// the order time.Weekday counts them.
var Days = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Rule is one scheduled ask. It runs every Interval minutes from Since, or
// at At, a time of day in the owner's time zone, on each of Days, every day
// when Days is empty. A rule runs only while it is not Paused, and no run
// planned at or before Since is due: a rule added or resumed asks nothing
// for the time before.
type Rule struct {
	Name     string    `json:"name"`
	Project  string    `json:"project"`
	Ask      string    `json:"ask"`
	Interval int       `json:"interval_minutes,omitempty"`
	At       string    `json:"at,omitempty"`
	Days     []string  `json:"days,omitempty"`
	IsPaused bool      `json:"paused"`
	Since    time.Time `json:"since"`
}

var (
	ruleName  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	timeOfDay = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// Check reports why the rule cannot run, or nil.
func (r Rule) Check() error {
	switch {
	case !ruleName.MatchString(r.Name):
		return fmt.Errorf("schedule: name %q is not lowercase letters, digits and dashes, at most 48", r.Name)
	case strings.TrimSpace(r.Project) == "":
		return fmt.Errorf("schedule: rule %s names no project", r.Name)
	case strings.TrimSpace(r.Ask) == "":
		return fmt.Errorf("schedule: rule %s asks nothing", r.Name)
	case len(r.Ask) > maxAsk:
		return fmt.Errorf("schedule: the ask of rule %s is over %d characters", r.Name, maxAsk)
	case r.Interval != 0 && (r.At != "" || len(r.Days) > 0):
		return fmt.Errorf("schedule: rule %s runs at an interval or at a time, not both", r.Name)
	case r.Interval != 0 && time.Duration(r.Interval)*time.Minute < MinInterval:
		return fmt.Errorf("schedule: rule %s runs every %d minutes, under the %d the fleet allows", r.Name, r.Interval, int(MinInterval/time.Minute))
	case r.Interval == 0 && !timeOfDay.MatchString(r.At):
		return fmt.Errorf("schedule: rule %s needs an interval or a time of day as HH:MM", r.Name)
	case r.Since.IsZero():
		return fmt.Errorf("schedule: rule %s has no start", r.Name)
	}
	for _, day := range r.Days {
		if !slices.Contains(Days, day) {
			return fmt.Errorf("schedule: rule %s names day %q, not one of %s", r.Name, day, strings.Join(Days, ", "))
		}
	}
	return nil
}

// Words say when the rule runs: "every 30 minutes", "daily at 08:00" or
// "mon, thu at 08:00".
func (r Rule) Words() string {
	switch {
	case r.Interval != 0:
		return fmt.Sprintf("every %d minutes", r.Interval)
	case len(r.Days) == 0:
		return "daily at " + r.At
	}
	return strings.Join(r.Days, ", ") + " at " + r.At
}

// Next is the first run of the rule planned after after, in zone, the owner's
// time zone, and never one at or before Since.
func (r Rule) Next(after time.Time, zone *time.Location) time.Time {
	if after.Before(r.Since) {
		after = r.Since
	}
	if r.Interval != 0 {
		every := time.Duration(r.Interval) * time.Minute
		return r.Since.Add((after.Sub(r.Since)/every + 1) * every)
	}
	hour, minute := clock(r.At)
	local := after.In(zone)
	// A day a rule runs on comes within a week, and the eighth day is the
	// first one's next week.
	for day := range 8 {
		planned := time.Date(local.Year(), local.Month(), local.Day()+day, hour, minute, 0, 0, zone)
		if planned.After(after) && (len(r.Days) == 0 || slices.Contains(r.Days, Days[planned.Weekday()])) {
			return planned
		}
	}
	return time.Time{}
}

// Due is the runs of the rule planned after after and at or before now, in
// zone: how many, the first and the newest. A supervisor that was off for a
// day has a day of runs due at once.
func (r Rule) Due(after, now time.Time, zone *time.Location) (count int, first, newest time.Time) {
	if r.Interval != 0 {
		first = r.Next(after, zone)
		if first.After(now) {
			return 0, time.Time{}, time.Time{}
		}
		every := time.Duration(r.Interval) * time.Minute
		count = int(now.Sub(first)/every) + 1
		return count, first, first.Add(time.Duration(count-1) * every)
	}
	for planned := r.Next(after, zone); !planned.IsZero() && !planned.After(now); planned = r.Next(planned, zone) {
		if count == 0 {
			first = planned
		}
		count, newest = count+1, planned
	}
	return count, first, newest
}

// clock is the hour and minute of a checked time of day.
func clock(at string) (int, int) {
	var hour, minute int
	_, _ = fmt.Sscanf(at, "%d:%d", &hour, &minute)
	return hour, minute
}

// file is the rules as the home keeps them.
type file struct {
	Schema string `json:"schema"`
	Rules  []Rule `json:"rules"`
}

// Path is the file the home keeps its rules in.
func Path(root string) string {
	return filepath.Join(root, "config", "schedules.json")
}

// Read reads the home's rules, none when it keeps none. A file that cannot be
// read, or holds a rule that cannot run, is an error, never no rules.
func Read(root string) ([]Rule, error) {
	data, err := fsx.ReadFile(Path(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("schedule: %w", err)
	}
	var kept file
	if err := json.Unmarshal(data, &kept); err != nil || kept.Schema != schema {
		return nil, fmt.Errorf("schedule: %s is not a file of scheduled asks", Path(root))
	}
	for _, rule := range kept.Rules {
		if err := rule.Check(); err != nil {
			return nil, err
		}
	}
	return kept.Rules, nil
}

// Write keeps rules as the home's, in name order.
func Write(root string, rules []Rule) error {
	for _, rule := range rules {
		if err := rule.Check(); err != nil {
			return err
		}
	}
	sorted := slices.SortedFunc(slices.Values(rules), func(a, b Rule) int { return strings.Compare(a.Name, b.Name) })
	data, err := json.MarshalIndent(file{Schema: schema, Rules: sorted}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(Path(root)), 0o700); err != nil {
		return err
	}
	return fsx.AtomicWriteFile(Path(root), append(data, '\n'))
}

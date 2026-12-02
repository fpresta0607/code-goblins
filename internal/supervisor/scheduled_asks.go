package supervisor

import (
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/schedule"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// scheduledAskAuthority closes every scheduled ask's wake: the rule ran by
// itself, so nobody gave the word a merge or a delivery needs.
const scheduledAskAuthority = "A scheduled ask carries no authority to merge or deliver."

// ScheduledRun is a scheduled ask's last run: the newest planned run it asked
// the CEO for, how many planned runs that one wake covered, when it asked,
// and what came of it.
type ScheduledRun struct {
	Planned time.Time `json:"planned"`
	Count   int       `json:"count"`
	At      time.Time `json:"at"`
	Result  string    `json:"result"`
}

// checkScheduledAsks wakes the CEO once for each rule that has runs due, with
// how many, and keeps each rule's last run in the fleet wakes' record. A rule
// that is paused asks nothing. The wake is the queue's once-only notice of
// the rule and its newest run due, so no run is dropped and none is asked
// twice as its own, even by a supervisor that stopped before it kept the run;
// after a lost record, a wake's count of missed runs may include a run
// already asked. A wake the queue refused is asked again at the next reading.
func (s *Service) checkScheduledAsks(w *fleetWakes, now time.Time) error {
	zone := s.Options.Zone
	if zone == nil {
		return nil
	}
	rules, err := schedule.Read(s.Store.Home.Root)
	defer func() {
		s.mu.Lock()
		s.scheduledAsks, s.scheduledAsksErr = scheduledAskList(rules, w.Scheduled, zone), err
		s.mu.Unlock()
	}()
	if err != nil {
		return err
	}
	if w.Scheduled == nil {
		w.Scheduled = map[string]ScheduledRun{}
	}
	kept := map[string]bool{}
	var problems error
	for _, rule := range rules {
		kept[rule.Name] = true
		if rule.IsPaused {
			continue
		}
		last := w.Scheduled[rule.Name]
		after := rule.Since
		if last.Planned.After(after) {
			after = last.Planned
		}
		count, newest := rule.Due(after, now, zone)
		if count == 0 {
			continue
		}
		identity := "scheduled-ask:" + rule.Name + "@" + newest.UTC().Format(time.RFC3339)
		if err := wake.AppendFirstAndPublish(s.Store.Home.State, identity, "check", "schedule:"+rule.Name, scheduledAskDetail(rule, count, newest, zone)); err != nil {
			w.Scheduled[rule.Name] = ScheduledRun{Planned: last.Planned, Count: count, At: now, Result: "could not ask the CEO: " + err.Error()}
			problems = errors.Join(problems, fmt.Errorf("scheduled ask %s: %w", rule.Name, err))
			continue
		}
		w.Scheduled[rule.Name] = ScheduledRun{Planned: newest, Count: count, At: now, Result: "asked the CEO"}
	}
	maps.DeleteFunc(w.Scheduled, func(name string, _ ScheduledRun) bool { return !kept[name] })
	return problems
}

// scheduledAskDetail is the wake of count runs of rule due, the newest at
// newest. It names where to read the ask rather than carrying it.
func scheduledAskDetail(rule schedule.Rule, count int, newest time.Time, zone *time.Location) string {
	when := "Its run at " + newest.In(zone).Format("Mon 2 Jan 15:04") + " is due."
	if count > 1 {
		when = fmt.Sprintf("%d of its runs are due, missed while the supervisor was off, the newest at %s. Run it once.", count, newest.In(zone).Format("Mon 2 Jan 15:04"))
	}
	return fmt.Sprintf("scheduled_ask: %s (%s, project %s)\n%s Read its ask with: goblins schedule list. %s", rule.Name, rule.Words(), rule.Project, when, scheduledAskAuthority)
}

// ScheduledAsk is a rule as the board and goblins schedule list show it: the
// rule, when it runs next, and its last run.
type ScheduledAsk struct {
	Name     string        `json:"name"`
	Project  string        `json:"project"`
	Ask      string        `json:"ask"`
	Schedule string        `json:"schedule"`
	IsPaused bool          `json:"paused"`
	Next     time.Time     `json:"next,omitzero"`
	Last     *ScheduledRun `json:"last,omitempty"`
}

// ScheduledAsks reads the rules of h and what the supervisor kept of each
// one's last run, in name order, with each running rule's next run to ask in
// zone. A paused rule has no next run.
func ScheduledAsks(h home.Home, zone *time.Location) ([]ScheduledAsk, error) {
	rules, err := schedule.Read(h.Root)
	if err != nil {
		return nil, err
	}
	watched, err := readFleetWakes(h.State)
	return scheduledAskList(rules, watched.Scheduled, zone), err
}

// scheduledAskList is rules as the board shows them, with each one's last
// run among runs. A running rule's next run is the first one after the last
// it asked, so a run the queue refused is next until it is asked.
func scheduledAskList(rules []schedule.Rule, runs map[string]ScheduledRun, zone *time.Location) []ScheduledAsk {
	asks := make([]ScheduledAsk, 0, len(rules))
	for _, rule := range rules {
		ask := ScheduledAsk{Name: rule.Name, Project: rule.Project, Ask: rule.Ask, Schedule: rule.Words(), IsPaused: rule.IsPaused}
		last, isRun := runs[rule.Name]
		if isRun {
			ask.Last = &last
		}
		if !rule.IsPaused {
			ask.Next = rule.Next(last.Planned, zone)
		}
		asks = append(asks, ask)
	}
	return asks
}

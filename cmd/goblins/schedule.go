package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/schedule"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

const scheduleUsage = `usage: goblins schedule add <name> --project <name|path> --ask "<words>" (--every <minutes>m | --at <HH:MM> [--days mon,thu])
       goblins schedule list [--json]
       goblins schedule pause|resume|remove <name>`

// scheduleZone is the owner's time zone, the machine's, which scheduled asks
// run in, and none in an example home, which runs none.
func scheduleZone(isExample bool) *time.Location {
	if isExample {
		return nil
	}
	return time.Local
}

// scheduledOptions are serve's supervisor options with the zone its scheduled
// asks run in, none in an example home.
func scheduledOptions(isExample bool, options supervisor.Options) supervisor.Options {
	options.Zone = scheduleZone(isExample)
	return options
}

// runSchedule keeps the home's scheduled asks to the CEO: it adds a rule
// paused, lists the rules with each one's next and last run as the supervisor
// kept them, and pauses, resumes or removes one. The supervisor asks the CEO
// for each rule's due runs once a minute, and a scheduled ask carries no
// authority to merge or deliver.
func runSchedule(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, scheduleUsage)
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	now := time.Now()
	if runtime.now != nil {
		now = runtime.now()
	}
	switch args[0] {
	case "add":
		return addSchedule(args[1:], h.Root, now, stdout, stderr)
	case "list":
		flags := flag.NewFlagSet("schedule list", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		isJSON := flags.Bool("json", false, "print the rules as JSON")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			fmt.Fprintln(stderr, scheduleUsage)
			return 2
		}
		asks, err := supervisor.ScheduledAsks(h, now, scheduleZone(false))
		if err != nil {
			fmt.Fprintln(stderr, "goblins schedule:", err)
			return 1
		}
		if *isJSON {
			data, err := json.MarshalIndent(asks, "", "  ")
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			fmt.Fprintln(stdout, string(data))
			return 0
		}
		printSchedule(stdout, asks)
		return 0
	case "pause", "resume", "remove":
		if len(args) != 2 {
			fmt.Fprintln(stderr, scheduleUsage)
			return 2
		}
		return changeSchedule(args[0], args[1], h.Root, now, stdout, stderr)
	}
	fmt.Fprintln(stderr, scheduleUsage)
	return 2
}

// addSchedule adds rule name, paused, so it asks nothing until resumed.
func addSchedule(args []string, root string, now time.Time, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, scheduleUsage)
		return 2
	}
	flags := flag.NewFlagSet("schedule add", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	project := flags.String("project", "", "the project the ask is about")
	ask := flags.String("ask", "", "what to ask the CEO")
	every := flags.Duration("every", 0, "run at this interval")
	at := flags.String("at", "", "run at this time of day, HH:MM")
	days := flags.String("days", "", "run on these days only, as mon,thu")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *every%time.Minute != 0 {
		fmt.Fprintln(stderr, scheduleUsage)
		return 2
	}
	rule := schedule.Rule{Name: args[0], Project: *project, Ask: strings.TrimSpace(*ask), Interval: int(*every / time.Minute), At: *at, IsPaused: true, Since: now.UTC()}
	if *days != "" {
		rule.Days = strings.Split(strings.ToLower(*days), ",")
	}
	rules, err := schedule.Read(root)
	if err != nil {
		fmt.Fprintln(stderr, "goblins schedule:", err)
		return 1
	}
	if slices.ContainsFunc(rules, func(kept schedule.Rule) bool { return kept.Name == rule.Name }) {
		fmt.Fprintf(stderr, "goblins schedule: a rule named %s exists; remove it first\n", rule.Name)
		return 1
	}
	if err := schedule.Write(root, append(rules, rule)); err != nil {
		fmt.Fprintln(stderr, "goblins schedule:", err)
		return 1
	}
	fmt.Fprintf(stdout, "added %s, %s, paused: it asks nothing until goblins schedule resume %s\n", rule.Name, rule.Words(), rule.Name)
	return 0
}

// changeSchedule pauses, resumes or removes rule name. A rule resumed asks
// nothing for the time it was paused.
func changeSchedule(action, name, root string, now time.Time, stdout, stderr io.Writer) int {
	rules, err := schedule.Read(root)
	if err != nil {
		fmt.Fprintln(stderr, "goblins schedule:", err)
		return 1
	}
	at := slices.IndexFunc(rules, func(rule schedule.Rule) bool { return rule.Name == name })
	if at < 0 {
		fmt.Fprintf(stderr, "goblins schedule: no rule is named %s\n", name)
		return 1
	}
	switch action {
	case "pause":
		rules[at].IsPaused = true
	case "resume":
		if rules[at].IsPaused {
			rules[at].IsPaused, rules[at].Since = false, now.UTC()
		}
	case "remove":
		rules = slices.Delete(rules, at, at+1)
	}
	if err := schedule.Write(root, rules); err != nil {
		fmt.Fprintln(stderr, "goblins schedule:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s: %s\n", name, map[string]string{"pause": "paused", "resume": "running", "remove": "removed"}[action])
	return 0
}

// printSchedule prints each rule: its name and state, when it runs, its
// project and ask, its next run and its last.
func printSchedule(stdout io.Writer, asks []supervisor.ScheduledAsk) {
	if len(asks) == 0 {
		fmt.Fprintln(stdout, "No scheduled asks. Add one with goblins schedule add.")
		return
	}
	for _, ask := range asks {
		standing := "running"
		if ask.IsPaused {
			standing = "paused"
		}
		fmt.Fprintf(stdout, "%s (%s): %s, project %s\n  asks: %s\n", ask.Name, standing, ask.Schedule, ask.Project, ask.Ask)
		if !ask.Next.IsZero() {
			fmt.Fprintf(stdout, "  next: %s\n", ask.Next.Local().Format("Mon 2 Jan 15:04"))
		}
		if ask.Last != nil {
			fmt.Fprintf(stdout, "  last: %s at %s", ask.Last.Result, ask.Last.At.Local().Format("Mon 2 Jan 15:04"))
			if ask.Last.Count > 1 {
				fmt.Fprintf(stdout, ", %d runs at once", ask.Last.Count)
			}
			fmt.Fprintln(stdout)
		}
	}
}

package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// notTheCEO is why this process may not act as the CEO, or nil when it may. A
// test replaces it, since a test binary an agent runs has that agent's
// harness among its parents.
var notTheCEO = supervisor.NotTheCEO

// actsAsCEO reports whether the command line args asks for something that is
// the CEO's to decide for the fleet: dispatching a task (brief, spawn),
// steering one (send, switch, title), stopping or retiring one (pause,
// resume, kill, cleanup, supersede, a backlog that changes a row, a reap that
// acts), landing its
// work (pr, merge-local, deploy), acknowledging the wake queue (a drain that
// acknowledges), setting the weekly allowance floor every goblin pauses at
// (an allowance-floor that names one), adding a Claude account goblins run on
// or raising its sign-in (an accounts that names one), setting what goblins
// may spend over OpenRouter (an openrouter-cap that names it), accepting a Python start hook a
// goblin's seal stopped (start-hook), deciding a lesson a done report
// proposed for memory (memory lesson), writing the catalog that decides what
// startup loads (memory sync, and every memory scope but the one spelled
// exactly memory scope --list, the only one that cannot tag), authorizing a
// task to spend paid Codex credits (an auth grant --codex-credits) and ending
// one of the CEO's own long commands that runs as a job (job stop). Reading
// the fleet is anyone's:
// fleet-view, peek, runtime, tickets, a backlog review, which only reads, a
// drain that only prints, a reap that
// only reports, an allowance-floor that only says the floors, an accounts
// that only says the accounts, an openrouter-cap that only says the cap, the
// rest of
// memory, and process-plan, which says what the process sweeps would end and
// ends nothing, writes nothing into the home and acknowledges nothing.
//
// The commands bound to the registered CEO by its process (answer, question,
// run-request, a review cleared, AFK mode at his ask) need no entry: only the
// CEO's own session registers. A goblin's commands for its own task (notify,
// helper, pipeline, worktree, services, present, deliver, review) are a
// goblin's, and are not the CEO's acts.
func actsAsCEO(args []string) bool {
	hasFlag := func(names ...string) bool {
		return slices.ContainsFunc(args[1:], func(arg string) bool {
			name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			return strings.HasPrefix(arg, "-") && slices.Contains(names, name)
		})
	}
	switch args[0] {
	case "brief", "spawn", "send", "switch", "title", "pause", "resume", "kill", "cleanup", "supersede", "pr", "merge-local", "deploy", "start-hook":
		return true
	case "backlog":
		return !slices.Equal(args[1:], []string{"review"})
	case "drain":
		return hasFlag("ack-through", "recovery-generation", "ack-blocking")
	case "reap":
		return hasFlag("apply", "force")
	case "allowance-floor", "accounts", "openrouter-cap":
		return len(args) > 1
	case "memory":
		return len(args) > 1 && (args[1] == "lesson" || args[1] == "sync" || args[1] == "scope" && !slices.Equal(args[2:], []string{"--list"}))
	case "auth":
		return len(args) > 1 && args[1] == "grant" && hasFlag("codex-credits")
	case "job":
		return len(args) > 1 && args[1] == "stop"
	}
	return false
}

// refuseAnotherAgentsSession is what goblins says instead of running a command
// that acts as the CEO in an agent's session that is not the CEO's own, and
// empty wherever the command may run. `goblins install` puts goblins on every
// session's PATH, and on 2026-10-09 a Claude Code session of the Overlord's
// own drained the fleet's wakes, acknowledged them and steered a goblin while
// the CEO held nothing.
func refuseAnotherAgentsSession(args []string, resolveHome func() (home.Home, error)) string {
	if !actsAsCEO(args) {
		return ""
	}
	// A home that cannot be resolved proves no session the CEO's own.
	stateDir := ""
	if resolveHome == nil {
		resolveHome = home.Resolve
	}
	if h, err := resolveHome(); err == nil {
		stateDir = h.State
	}
	why := notTheCEO(stateDir)
	if why == nil {
		return ""
	}
	return fmt.Sprintf("goblins %s: %s. Dispatching, steering, stopping and landing a goblin's work, acknowledging the fleet's wakes, setting its allowance floor, adding a Claude account, accepting a Python start hook, deciding a lesson for memory, writing the memory catalog and authorizing paid Codex credits are the CEO's alone, so nothing was done. Ask the CEO, or run goblins in a terminal to start it or show it.", args[0], why)
}

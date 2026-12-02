package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/harness"
)

const openRouterCapUsage = "usage: goblins openrouter-cap [<monthly-usd> <task-usd> | off]"

// runOpenRouterCap says the dollars goblins may spend over OpenRouter, sets
// them in the home's config/fleet.json, or takes them out. The routing
// table's last resort lane over OpenRouter takes no work while no cap is set
// (#3033).
func runOpenRouterCap(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) > 2 || len(args) == 1 && args[0] != "off" {
		fmt.Fprintln(stderr, openRouterCapUsage)
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	path := filepath.Join(h.Root, "config", "fleet.json")
	if len(args) > 0 {
		// The cap is the Overlord's to set, which the CEO changes on his
		// word, never a goblin or a gate agent.
		if os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "" {
			fmt.Fprintln(stderr, "goblins openrouter-cap: the OpenRouter cap is the Overlord's setting, which the CEO changes on his word, never a goblin or a gate agent")
			return 2
		}
		var limit *fleetconfig.OpenRouterCap
		if len(args) == 2 {
			monthly, monthlyErr := strconv.ParseFloat(args[0], 64)
			task, taskErr := strconv.ParseFloat(args[1], 64)
			if monthlyErr != nil || taskErr != nil {
				fmt.Fprintf(stderr, "goblins openrouter-cap: %q and %q are not both dollar amounts\n", args[0], args[1])
				return 2
			}
			limit = &fleetconfig.OpenRouterCap{MonthlyUSD: monthly, TaskUSD: task}
		}
		if err := fleetconfig.SetOpenRouterCap(h.Root, limit); err != nil {
			fmt.Fprintf(stderr, "goblins openrouter-cap: %v\n", err)
			return 1
		}
		if limit == nil {
			fmt.Fprintf(stdout, "OpenRouter: off, its cap taken out of %s. The work its lane would take waits\n", path)
			return 0
		}
		fmt.Fprintf(stdout, "OpenRouter: $%.2f a month and $%.2f a task, set in %s. goblins spawn reads it at once, and the supervisor at its next fleet reading, within a minute\n", limit.MonthlyUSD, limit.TaskUSD, path)
		return 0
	}
	settings, err := fleetconfig.Read(h.Root)
	if err != nil {
		fmt.Fprintf(stderr, "goblins openrouter-cap: %v\n", err)
		return 1
	}
	if settings.OpenRouterCap == nil {
		fmt.Fprintf(stdout, "OpenRouter: off, no cap set in %s, so its lane takes no work\n", path)
		return 0
	}
	fmt.Fprintf(stdout, "OpenRouter: $%.2f a month and $%.2f a task, set in %s\n", settings.OpenRouterCap.MonthlyUSD, settings.OpenRouterCap.TaskUSD, path)
	return 0
}

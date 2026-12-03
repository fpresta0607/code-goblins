package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/careful"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

const carefulUsage = "usage: goblins careful <task> [--reread]"

// carefulWithin bounds one pass of a careful review.
const carefulWithin = 30 * time.Minute

// runCareful runs the one read-only review a task the Overlord marks careful
// gets before its pull request, on the routing table's careful lane, or with
// --reread its one reread of only what changed since (#3269). It refuses
// work that is not careful, a table with no careful lane and an OpenRouter
// lane the cap closes, before anything spends.
func runCareful(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, carefulUsage)
		return 2
	}
	id := args[0]
	f := flag.NewFlagSet("careful", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() { fmt.Fprintln(stderr, carefulUsage) }
	isReread := f.Bool("reread", false, "reread only what changed since the review")
	if err := f.Parse(args[1:]); err != nil || f.NArg() > 0 {
		f.Usage()
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	meta, err := state.ReadTaskMeta(h.State, id)
	if err != nil {
		fmt.Fprintf(stderr, "goblins careful: %v\n", err)
		return 1
	}
	brief, err := fsx.ReadFile(meta.Brief)
	if err != nil {
		fmt.Fprintf(stderr, "goblins careful: read the brief: %v\n", err)
		return 1
	}
	if !fleet.IsCareful(brief) {
		fmt.Fprintf(stderr, "goblins careful: %s is not careful work: only a task whose brief says careful: yes, as the Overlord asks, gets a review on another provider\n", id)
		return 1
	}
	policy, err := routing.Load(h.Data)
	if err != nil {
		fmt.Fprintf(stderr, "goblins careful: %v\n", err)
		return 1
	}
	table, err := policy.LaneTable()
	if err != nil {
		fmt.Fprintf(stderr, "goblins careful: %v\n", err)
		return 1
	}
	if policy.CarefulLane == "" {
		fmt.Fprintf(stderr, "goblins careful: off: name a Pi lane as careful_lane in %s\n", policy.Path)
		return 1
	}
	lane := table.Lanes[policy.CarefulLane]
	if harness.ModelProvider(lane.Model) == "openrouter" {
		settings, err := fleetconfig.Read(h.Root)
		if err != nil {
			fmt.Fprintf(stderr, "goblins careful: %v\n", err)
			return 1
		}
		if isOpen, note := supervisor.LastResortOpen(settings.OpenRouterCap, lastResortSpend(runtime, h.Data, meta.Project)); !isOpen {
			fmt.Fprintf(stderr, "goblins careful: %s\n", note)
			return 1
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), carefulWithin)
	defer cancel()
	findings, err := careful.Run(ctx, execx.OSRunner{}, careful.Request{Worktree: meta.Worktree, Dir: meta.TaskTmp, Model: lane.Model, Effort: lane.Effort, IsReread: *isReread})
	if err != nil {
		fmt.Fprintf(stderr, "goblins %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, findings)
	return 0
}

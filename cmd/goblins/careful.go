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
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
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
// work its frozen delivery does not give the review, a table with no careful
// lane, a careful lane whose model the goblin's own maker makes and an
// OpenRouter lane the cap closes, before anything spends.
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
	delivery, err := state.ReadTaskDelivery(meta)
	if err != nil {
		fmt.Fprintf(stderr, "goblins careful: read the frozen delivery: %v\n", err)
		return 1
	}
	if delivery == nil || !delivery.Careful || delivery.Mode != "direct-PR" {
		fmt.Fprintf(stderr, "goblins careful: %s is not careful work delivered direct-PR: only a task whose brief said careful: yes when it started, as the Overlord asks, and that takes no gate run gets a review on another provider\n", id)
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
	if maker := modelMaker(meta.Harness, meta.Model); maker == modelMaker(lane.Harness, lane.Model) {
		fmt.Fprintf(stderr, "goblins careful: the careful lane %s runs a model %s makes, as %s's own is: name a careful_lane on another provider in %s\n", policy.CarefulLane, maker, id, policy.Path)
		return 1
	}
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

// modelMaker is who makes the model a goblin or a lane runs: Anthropic for
// Claude, OpenAI for Codex, and for Pi the maker its model names, as
// deepseek in openrouter/deepseek/deepseek-v4.
func modelMaker(harnessName, model string) string {
	switch harnessName {
	case "claude":
		return "anthropic"
	case "codex":
		return "openai"
	}
	maker, _, _ := strings.Cut(strings.TrimPrefix(model, "openrouter/"), "/")
	return maker
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// pipelineStatus prints a task's gate run as the gate recorded it: the run,
// then each step with its status, when it last moved and what it last did,
// and the open findings of a step that has not completed. It reads the
// gate's database alone, so it takes no pipeline lock and never waits on the
// gate's daemon: the CEO reads a run with it while a command on that run
// holds its lock or the daemon is slow to answer (#3216). With --run it reads
// that run, else the latest run of the branch checked out in the task's
// worktree.
func pipelineStatus(ctx context.Context, h home.Home, reader pipeline.Reader, commands execx.Runner, id string, args []string, now time.Time, out io.Writer) error {
	flags := flag.NewFlagSet("pipeline status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	run := flags.String("run", "", "the run to read")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("pipeline: unexpected arguments")
	}
	meta, err := state.ReadTaskMeta(h.State, id)
	if err != nil {
		return err
	}
	// A run is the task's when its branch is checked out in one of the
	// task's worktrees, as for every pipeline command that takes --run.
	wantBranch := ""
	if *run != "" {
		if wantBranch, err = reader.RunBranch(ctx, meta.Project, *run); err != nil {
			return err
		}
	}
	_, branch, err := taskWorktree(ctx, commands, meta, wantBranch)
	if err != nil {
		return err
	}
	var progress pipeline.Progress
	if *run != "" {
		progress, err = reader.RunProgress(ctx, *run)
	} else {
		progress, err = reader.Progress(ctx, meta.Project, branch)
	}
	if err != nil {
		return err
	}
	details, err := reader.StepDetails(ctx, progress.RunID)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "pipeline run %s: %s at %s", progress.RunID, progress.Status, progress.Head)
	if progress.PR != "" {
		fmt.Fprintf(out, ", pull request %s", progress.PR)
	}
	fmt.Fprintln(out)
	for _, step := range progress.Steps {
		fmt.Fprintf(out, "  %s: %s", step.Name, step.Status)
		if step.MovedAt > 0 {
			fmt.Fprintf(out, ", moved %s ago", now.Sub(time.Unix(step.MovedAt, 0)).Round(time.Second))
		}
		for _, detail := range details {
			if detail.Name == step.Name && detail.LastActivity != "" {
				fmt.Fprintf(out, ": %s", strings.Join(strings.Fields(detail.LastActivity), " "))
			}
		}
		fmt.Fprintln(out)
		if step.Status == "completed" || step.Findings == "" {
			continue
		}
		var report struct {
			Findings []struct{ ID, Action, Severity, Description string } `json:"findings"`
		}
		if err := json.Unmarshal([]byte(step.Findings), &report); err != nil {
			return fmt.Errorf("pipeline: run %s's %s findings cannot be read: %w", progress.RunID, step.Name, err)
		}
		for _, finding := range report.Findings {
			if finding.Action != "no-op" {
				fmt.Fprintf(out, "    finding %s (%s, %s): %s\n", finding.ID, finding.Action, finding.Severity, strings.Join(strings.Fields(finding.Description), " "))
			}
		}
	}
	return nil
}

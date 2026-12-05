package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/handoff"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/tickets"
)

// cloudStartPreflight checks a task before machine placement. A true result
// leaves it on this PC. Cloud choices wait here until a launcher is wired.
func cloudStartPreflight(ctx context.Context, h home.Home, id, project, brief string, runtime commandRuntime) (bool, error) {
	task, err := cloudPlacementTask(h, project, brief)
	if err != nil {
		return false, err
	}
	wanted := cmp.Or(task.ByHand, task.RunsOn)
	if !fleetlink.IsCloud(wanted) {
		return task.ByHand == fleetlink.ThisPC, nil
	}
	if err := state.ValidTaskID(id); err != nil {
		return false, err
	}
	checkout, err := runtime.resolveProject(project)
	if err != nil {
		return false, err
	}
	settings, err := fleetconfig.Read(h.Root)
	if err != nil {
		return false, err
	}
	report, skipped := readQuota(runtime)
	ctx, cancel := context.WithTimeout(ctx, placeReadTimeout)
	defer cancel()
	assessment, err := assessPlace(ctx, h, checkout, brief, id, task, runtime, report, skipped, settings)
	if err != nil {
		return false, err
	}
	switch assessment.choice.Place {
	case fleetlink.ThisPC:
		if fleetlink.IsCloud(task.ByHand) || wanted != fleetlink.Cloud {
			return false, errors.New(assessment.choice.Why)
		}
		return true, nil
	case fleetlink.ClaudeCloud:
		repository := assessment.task.Repository
		workflow, err := fsx.ReadFile(filepath.Join(checkout, ".github", "workflows", "go.yml"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("read the cloud packet's CI workflow: %w", err)
		}
		packet := cloudplace.Packet{
			Task: id, Repository: repository.Name, Issue: assessment.task.Issue,
			DefaultBranch: repository.DefaultBranch, Mode: assessment.task.Mode,
			Commands: handoff.VerificationCommands(assessment.verification, handoff.LinuxExcept(string(workflow))),
		}
		screen := func(ctx context.Context, text string) (tickets.Screen, error) {
			github := tickets.GitHub{API: runtime.githubAPI}
			return issueScreen(ctx, github, runtime, h, checkout, repository.Name, true, tickets.Root{Body: text})
		}
		if _, err := cloudplace.PreflightClaude(ctx, packet, assessment.account, report, quotaClock(runtime), screen, runtime.claudeCloudAccess); err != nil {
			return false, err
		}
		return false, errors.New("Claude cloud preflight passed. Provider launch is pending")
	default:
		return false, errors.New(assessment.choice.Why)
	}
}

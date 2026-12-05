package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	projectcfg "github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/services"
)

// placeReadTimeout bounds the GitHub reads a place preview makes, so a slow
// or unreachable GitHub never holds goblins route.
const placeReadTimeout = 30 * time.Second

// placeOf is the cloud place goblins route previews for brief, a task of the
// project whose checkout is checkout (#3400), with why, or nil when neither
// the project's Runs on nor the brief's place: line names a cloud place, as
// Runs on's own Where then decides it.
func placeOf(h home.Home, checkout, brief string, runtime commandRuntime, report quota.Report, skipped string, settings fleetconfig.Settings) (map[string]any, error) {
	task, err := cloudPlacementTask(h, checkout, brief)
	if err != nil {
		return nil, err
	}
	if !fleetlink.IsCloud(cmp.Or(task.ByHand, task.RunsOn)) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), placeReadTimeout)
	defer cancel()
	assessment, err := assessPlace(ctx, h, checkout, brief, "", task, runtime, report, skipped, settings)
	if err != nil {
		return nil, err
	}
	choice := assessment.choice
	assessment.details["place"], assessment.details["why"], assessment.details["waiting"] = choice.Place, choice.Why, choice.IsWaiting
	return assessment.details, nil
}

func cloudPlacementTask(h home.Home, checkout, brief string) (cloudplace.Task, error) {
	project := filepath.Base(filepath.Clean(checkout))
	runsOn, err := (&fleetlink.Board{Dir: linkDir(h)}).RunsOn(project)
	return cloudplace.Task{RunsOn: runsOn, ByHand: fleet.BriefDelivery([]byte(brief))["place"]}, err
}

type placeAssessment struct {
	task         cloudplace.Task
	choice       cloudplace.Choice
	account      string
	verification projectcfg.Verification
	details      map[string]any
}

func assessPlace(ctx context.Context, h home.Home, checkout, brief, launchTaskID string, task cloudplace.Task, runtime commandRuntime, report quota.Report, skipped string, settings fleetconfig.Settings) (placeAssessment, error) {
	project := filepath.Base(filepath.Clean(checkout))
	manifest, _, err := projectcfg.LoadForCheckout(h.Data, checkout)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return placeAssessment{}, err
	}
	requested := fleet.BriefDelivery([]byte(brief))["mode"]
	authority := ""
	if launchTaskID != "" {
		authority, err = projectcfg.ApprovedDeliveryException(h.Data, launchTaskID, requested, manifest)
		if err != nil {
			return placeAssessment{}, err
		}
	}
	delivery := projectcfg.SelectDelivery(manifest, brief, requested, authority)
	if launchTaskID != "" && requested != "" && delivery.Mode != requested {
		return placeAssessment{}, fmt.Errorf("cloud start is waiting for delivery approval: %s", delivery.Reason)
	}
	task.Mode = delivery.Mode
	if _, err := services.LoadManifest(h.Data, project); err == nil {
		task.HasServices = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return placeAssessment{}, err
	}
	place := map[string]any{}
	if task.Need, err = auth.NeedFromBrief(brief); err != nil {
		task.Need = auth.Need{IsUnstated: true, IsMCPUnstated: true}
		place["need_error"] = err.Error()
	}
	if runtime.repositoryOf != nil && runtime.githubAPI != nil {
		if name, err := runtime.repositoryOf(ctx, checkout); err != nil {
			place["repository_error"] = err.Error()
		} else if task.Repository, err = cloudplace.ReadRepository(ctx, runtime.githubAPI, name); err != nil {
			place["repository_error"] = err.Error()
		}
	}
	task.Issue = cloudplace.IssueIn(brief, cmp.Or(manifest.IssueRepository, task.Repository.Name))
	var rooms map[string]cloudplace.Room
	if records, err := cloudplace.Records(h.State); err != nil {
		// A start never takes a place past its budget, and a record that cannot
		// be read leaves the count unknown.
		uncounted := cloudplace.Room{Why: "its running tasks cannot be counted: " + strings.ReplaceAll(err.Error(), "\n", "; ")}
		rooms = map[string]cloudplace.Room{fleetlink.ClaudeCloud: uncounted, fleetlink.CodexCloud: uncounted, fleetlink.GitHubRunner: uncounted}
	} else {
		rooms = map[string]cloudplace.Room{
			fleetlink.ClaudeCloud: claudeRoom(report, skipped, settings, quotaClock(runtime), records),
			fleetlink.CodexCloud:  {Why: "Codex cloud tasks start once the Codex place lands"},
		}
		if task.Repository.IsPublic && launchTaskID == "" {
			rooms[fleetlink.GitHubRunner] = runnerRoom(ctx, runtime, task.Repository, settings, records)
		} else if task.Repository.IsPublic {
			rooms[fleetlink.GitHubRunner] = cloudplace.Room{Why: "runner launches are not available yet"}
		}
	}
	choice := cloudplace.Choose(task, rooms)
	return placeAssessment{task: task, choice: choice, account: rooms[choice.Place].Account, verification: delivery.Verification, details: place}, nil
}

// runnerRoom is whether a GitHub-hosted runner can take a task of repository
// now: its workflow and secret are installed, and the runs of the whole
// home, since GitHub Free's concurrent jobs are shared by every repository,
// are under the budget.
func runnerRoom(ctx context.Context, runtime commandRuntime, repository cloudplace.Repository, settings fleetconfig.Settings, records []cloudplace.Record) cloudplace.Room {
	room := cloudplace.RunnerRoom(ctx, runtime.githubAPI, repository)
	running, most := cloudplace.Running(records, fleetlink.GitHubRunner, ""), settings.CloudPlaces.GitHubRunner.MostRunning
	if room.IsOpen && running >= most {
		return cloudplace.Room{Why: fmt.Sprintf("%d of its %d runs are running across the home", running, most)}
	}
	return room
}

// claudeRoom is whether a Claude cloud session can start now: on the
// account a Claude goblin would start on, the one with the most week left
// above its floor, since a cloud session shares its account's week, and
// which runs fewer than its most sessions.
func claudeRoom(report quota.Report, skipped string, settings fleetconfig.Settings, now time.Time, records []cloudplace.Record) cloudplace.Room {
	if skipped != "" {
		return cloudplace.Room{Why: "its allowance cannot be read: " + skipped}
	}
	most := settings.CloudPlaces.Claude.MostRunning
	usable := func(allowance string) (bool, string) {
		if isLow, note := atWeeklyFloor(report, settings, allowance, "", now); isLow {
			return false, note
		}
		// With no account named, every account's sessions count.
		account := ""
		if name, isAccount := strings.CutPrefix(allowance, string(harness.Claude)+":"); isAccount {
			account = name
		}
		if running := cloudplace.Running(records, fleetlink.ClaudeCloud, account); running >= most {
			return false, fmt.Sprintf("%s runs %d of its %d Claude cloud sessions", allowance, running, most)
		}
		return true, ""
	}
	allowance, account := string(harness.Claude), ""
	if len(settings.ClaudeAccounts) > 0 {
		var notes string
		account, notes = claudeAccount(report, settings, now, usable)
		if account == "" {
			said := strings.Split(notes, "; ")
			said = slices.DeleteFunc(said, func(note string) bool { return strings.TrimSpace(note) == "" })
			return cloudplace.Room{Why: "no Claude account has room: " + strings.Join(said, "; ")}
		}
		allowance = quota.Allowance(string(harness.Claude), account)
	} else if report.Providers[allowance].Status == "auth_required" {
		return cloudplace.Room{Why: "Claude is not signed in"}
	} else if isUsable, note := usable(allowance); !isUsable {
		return cloudplace.Room{Why: note}
	}
	why := allowance + "'s week is not measured"
	if week := report.Weekly(allowance, now); week.PercentRemaining != nil {
		why = fmt.Sprintf("%s has %.0f%% of its week left", allowance, *week.PercentRemaining)
	}
	return cloudplace.Room{IsOpen: true, Why: why, Account: account}
}

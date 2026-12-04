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
	project := filepath.Base(filepath.Clean(checkout))
	runsOn, err := (&fleetlink.Board{Dir: linkDir(h)}).RunsOn(project)
	if err != nil {
		return nil, err
	}
	task := cloudplace.Task{RunsOn: runsOn, ByHand: fleet.BriefDelivery([]byte(brief))["place"]}
	if !fleetlink.IsCloud(cmp.Or(task.ByHand, task.RunsOn)) {
		return nil, nil
	}
	manifest, _, err := projectcfg.LoadForCheckout(h.Data, checkout)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	task.Mode = projectcfg.SelectDelivery(manifest, brief, "", "").Mode
	if _, err := services.LoadManifest(h.Data, project); err == nil {
		task.HasServices = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	place := map[string]any{}
	if task.Need, err = auth.NeedFromBrief(brief); err != nil {
		task.Need = auth.Need{IsUnstated: true, IsMCPUnstated: true}
		place["need_error"] = err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), placeReadTimeout)
	defer cancel()
	if runtime.repositoryOf != nil && runtime.githubAPI != nil {
		if name, err := runtime.repositoryOf(ctx, checkout); err != nil {
			place["repository_error"] = err.Error()
		} else if task.Repository, err = cloudplace.ReadRepository(ctx, runtime.githubAPI, name); err != nil {
			place["repository_error"] = err.Error()
		}
	}
	task.Issue = cloudplace.IssueIn(brief, cmp.Or(manifest.IssueRepository, task.Repository.Name))
	rooms := map[string]cloudplace.Room{
		fleetlink.ClaudeCloud: claudeRoom(report, skipped, settings, quotaClock(runtime)),
		fleetlink.CodexCloud:  {Why: "Codex cloud tasks start once the Codex place lands"},
	}
	if task.Repository.IsPublic {
		rooms[fleetlink.GitHubRunner] = cloudplace.RunnerRoom(ctx, runtime.githubAPI, task.Repository)
	}
	choice := cloudplace.Choose(task, rooms)
	place["place"], place["why"], place["waiting"] = choice.Place, choice.Why, choice.IsWaiting
	return place, nil
}

// claudeRoom is whether a Claude cloud session can start now: on the
// account a Claude goblin would start on, the one with the most week left
// above its floor, since a cloud session shares its account's week.
func claudeRoom(report quota.Report, skipped string, settings fleetconfig.Settings, now time.Time) cloudplace.Room {
	if skipped != "" {
		return cloudplace.Room{Why: "its allowance cannot be read: " + skipped}
	}
	usable := func(allowance string) (bool, string) {
		isLow, note := atWeeklyFloor(report, settings, allowance, "", now)
		return !isLow, note
	}
	allowance := string(harness.Claude)
	if len(settings.ClaudeAccounts) > 0 {
		account, notes := claudeAccount(report, settings, now, usable)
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
	return cloudplace.Room{IsOpen: true, Why: why}
}

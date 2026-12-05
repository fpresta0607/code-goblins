package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/openrouter"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	projectcfg "github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/tickets"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// quotaTimeout bounds the quota-axi call a spawn makes before picking a
// lane: a slow or hung quota-axi is no evidence, not a stalled dispatch.
const quotaTimeout = 20 * time.Second

// overlapTimeout bounds the GitHub read a spawn makes for teammates' work in
// the brief's area: a read that does not finish in time is a failed read.
const overlapTimeout = 30 * time.Second

// evidenceFileText is how the capsule tells a goblin to read a file's content
// into its evidence: as plain text. Windows PowerShell 5.1's Get-Content
// returns a string carrying PSDrive and PSProvider objects, which
// ConvertTo-Json walks as deep as it is told; one evidence writer grew to
// 7.9 GB that way and never wrote its file.
const evidenceFileText = "[IO.File]::ReadAllText"

func runSpawn(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "goblins spawn: task ID is required")
		return 2
	}
	if strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(stderr, "goblins spawn: unknown flag %q\n", args[0])
		return 2
	}

	fs := flag.NewFlagSet("spawn", flag.ContinueOnError)
	fs.SetOutput(stderr)
	project := fs.String("project", "", "project checkout")
	brief := fs.String("brief", "", "absolute brief file")
	briefRevision := fs.String("brief-revision", "", "supervisor admission revision of the brief")
	harnessName := fs.String("harness", "", "claude, codex, or pi; omitted, the lane table in data/routing.json picks it")
	mode := fs.String("mode", "", "no-mistakes, direct-PR, or local-only; otherwise resolve project posture and change risk")
	deliveryException := fs.String("delivery-exception", "", "explicit Overlord authority for a narrower delivery path")
	model := fs.String("model", "", "harness model")
	effort := fs.String("effort", "", "harness effort")
	class := fs.String("class", "ordinary", "ordinary, high-risk, or mechanical pipeline policy")
	yolo := fs.Bool("yolo", false, "allow the selected delivery posture")
	auto := fs.Bool("auto", false, "route from the lane table; the default without --harness, kept as an alias")
	overlapOK := fs.String("overlap-ok", "", "start although a teammate has work in the same area, and say why; the reason goes on the task's ticket and status log")
	givenTitle := fs.String("title", "", "the task's short title for the board and its ticket; omitted, its backlog row's title")
	machine := fs.String("machine", "", "send the task to this machine paired with the board, whatever its project's setting; the supervisor names the machine it chose")
	parent := fs.String("parent", "", "start the task as a helper of this running goblin: on a branch cut from its last commit, in local-only mode, reporting to it; the supervisor starts helpers for goblins helper start")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "goblins spawn: unexpected arguments")
		return 2
	}
	if *project == "" || *brief == "" {
		fmt.Fprintln(stderr, "goblins spawn: --project and --brief are required")
		return 2
	}
	if *harnessName != "" && !validSpawnHarness(*harnessName) {
		fmt.Fprintln(stderr, "goblins spawn: --harness must be claude, codex, or pi")
		return 2
	}
	if *mode != "" && !validSpawnMode(*mode) {
		fmt.Fprintln(stderr, "goblins spawn: --mode must be no-mistakes, direct-PR, or local-only")
		return 2
	}
	if !pipeline.ValidClass(*class) {
		fmt.Fprintln(stderr, "goblins spawn: --class must be ordinary, high-risk, or mechanical")
		return 2
	}
	title := ""
	if *givenTitle != "" {
		var err error
		if title, err = shortTitle(*givenTitle); err != nil {
			fmt.Fprintf(stderr, "goblins spawn: --title: %v\n", err)
			return 2
		}
	}
	if runtime.resolveHome == nil || runtime.spawn == nil {
		fmt.Fprintln(stderr, "goblins spawn: command runtime is incomplete")
		return 1
	}
	checkout, err := runtime.resolveProject(*project)
	if err != nil {
		fmt.Fprintf(stderr, "goblins spawn: %v\n", err)
		return 1
	}
	*project = checkout
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	briefText, err := fsx.ReadFile(*brief)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	validateBrief := fleet.ValidateBriefReadiness
	if *parent != "" {
		validateBrief = fleet.ValidateHelperBrief
	}
	if err := validateBrief(briefText); err != nil {
		fmt.Fprintf(stderr, "goblins spawn: %v\n", err)
		return 1
	}
	if *briefRevision != "" && *briefRevision != fmt.Sprintf("brief:%x", sha256.Sum256(briefText)) {
		fmt.Fprintf(stderr, "goblins spawn: %v: brief changed after the supervisor selected its launch choices\n", fleet.ErrBriefNotReady)
		return 1
	}
	// The brief's Delivery mode is the one its readiness validated and its
	// author chose, so a spawn that asks for another starts nothing: the mode
	// is changed in the brief.
	if named := fleet.BriefDelivery(briefText)["mode"]; *parent == "" && *mode != "" && *mode != named {
		fmt.Fprintf(stderr, "goblins spawn: --mode %s differs from the brief's Delivery mode %s: change the mode: line under the brief's Delivery heading, or leave --mode out\n", *mode, named)
		return 1
	}
	// A task keeps the short title it was dispatched under for the board and
	// its ticket: the one given with --title, else its backlog row's, cut to
	// a ticket's short title. A task with neither is named by its id; its
	// brief's text is never its title. The title only names the task, so a
	// backlog that cannot be read spawns it without one.
	if title == "" {
		if backlog, err := fleet.ReadBacklog(h); err != nil {
			fmt.Fprintf(stderr, "goblins spawn: the backlog could not be read for the task's title: %v\n", err)
		} else if i := slices.IndexFunc(backlog.Queued, func(row fleet.BacklogRow) bool { return row.Structured && row.ID == args[0] }); i >= 0 {
			title = tickets.ShortTitle(backlog.Queued[i].Title)
		}
	}
	// A task of a project that runs on another machine is sent there, whose
	// own goblins spawn starts it, and nothing starts here.
	if *parent == "" {
		isPlaced, err := placeElsewhere(h, checkout, fleetlink.Placement{ID: args[0], Project: filepath.Base(filepath.Clean(checkout)), Brief: string(briefText), Title: title, Harness: *harnessName, Model: *model, Effort: *effort, Class: *class, Mode: *mode, OverlapOK: *overlapOK, IsYolo: *yolo, Machine: *machine}, *deliveryException != "", stdout, runtime)
		if err != nil {
			fmt.Fprintf(stderr, "goblins spawn: %v\n", err)
			return 1
		}
		if isPlaced {
			return 0
		}
	}
	var delivery *projectcfg.DeliverySelection
	if *parent == "" {
		manifest, _, readErr := projectcfg.LoadForCheckout(h.Data, checkout)
		if readErr != nil {
			manifest = projectcfg.Manifest{}
		}
		// An exception reaches the selection only as the one kept for the
		// task, which the registered primary CEO approved at goblins brief or
		// here, so an automatic and an explicit start select the same mode.
		requested := cmp.Or(*mode, fleet.BriefDelivery(briefText)["mode"])
		if *deliveryException != "" {
			approvedBy, err := primaryApproval(h.State)
			if err != nil {
				fmt.Fprintf(stderr, "goblins spawn: --delivery-exception is honoured only from the registered primary CEO: %v\n", err)
				return 1
			}
			if err := projectcfg.RecordDeliveryException(h.Data, args[0], requested, *deliveryException, approvedBy, manifest); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		authority, err := projectcfg.ApprovedDeliveryException(h.Data, args[0], requested, manifest)
		if err != nil {
			fmt.Fprintf(stderr, "goblins spawn: %v, so it approves nothing\n", err)
		}
		selected := projectcfg.SelectDelivery(manifest, string(briefText), *mode, authority)
		if *mode != "" && selected.Mode != *mode {
			fmt.Fprintf(stderr, "goblins spawn: --mode %s was not selected: %s\n", *mode, selected.Reason)
		}
		*mode, delivery = selected.Mode, &selected
	}
	// A dispatch never waits on GitHub: a read that fails or runs past its
	// bound starts the task unchecked and says so. A project with no GitHub
	// repository has no teammates to read, which is nothing to say. A read
	// that stopped short of something still refuses on what it did find.
	// A helper works inside its parent's area by definition, which its
	// parent's own spawn already checked, so it reads no teammate's work.
	// The read, seconds of GitHub calls, runs beside the rest of the start,
	// and its answer is asked for only before the goblin's terminal launches.
	var overlap tickets.Overlaps
	hasOverlap := false
	teammates := make(chan teammateRead, 1)
	if *parent == "" {
		go func() {
			found, unread, err := teammateOverlap(runtime, h, args[0], checkout, string(briefText), time.Now())
			teammates <- teammateRead{found, unread, err}
		}()
	} else {
		teammates <- teammateRead{}
	}
	checkTeammates := func() error {
		read := <-teammates
		overlap, hasOverlap = read.overlap, len(read.overlap.Files) > 0 || len(read.overlap.Issues) > 0
		if len(read.unread) > 0 {
			warnIncompleteCheck(stderr, read.unread)
		}
		switch {
		case errors.Is(read.err, tickets.ErrNotGitHub):
		case read.err != nil:
			fmt.Fprintf(stderr, "goblins spawn: who else works in this area could not be read, so the task starts unchecked: %v\n", read.err)
		case hasOverlap && strings.TrimSpace(*overlapOK) == "":
			refuseOverlap(stderr, overlap)
			return errOverlapRefused
		}
		return nil
	}
	routed := *harnessName == ""
	var inputs supervisor.RouteInputs
	if routed || *auto {
		if inputs, err = supervisor.LoadRouteInputs(h.Data, *project); err != nil {
			fmt.Fprintf(stderr, "goblins spawn: %v\n", err)
			return 1
		}
	}
	assessment, classBy := routing.Classify(string(briefText)), "rules"
	if routed {
		assessment, classBy = classifyBrief(h, inputs.Decide, args[0], string(briefText))
	}
	assessment.ExplicitModel = *model
	if *parent != "" && assessment.IsVerification {
		parentMeta, err := state.ReadTaskMeta(h.State, *parent)
		if err != nil || parentMeta.Model == "" || parentMeta.Model == "default" {
			fmt.Fprintln(stderr, "goblins spawn: verification requires its parent's recorded model")
			return 1
		}
		assessment.CheckedHarness, assessment.CheckedModel = parentMeta.Harness, parentMeta.Model
	}
	report, skipped := readQuota(runtime)
	now := quotaClock(runtime)
	settings, err := fleetconfig.Read(h.Root)
	if err != nil {
		fmt.Fprintf(stderr, "goblins spawn: %v\n", err)
		return 1
	}

	taskClass, routeLane, repairRounds := *class, "explicit", 0
	var route, routeNotice string
	var implement, review, verify, fix routing.ExecutionLane
	routeReason := "explicit choice"
	if routed {
		if len(inputs.Table.Lanes) == 0 {
			fmt.Fprintf(stderr, "goblins spawn: no execution lanes: define lanes in %s (goblins doctor prints the table) or pass --harness\n", filepath.Join(h.Data, routing.FileName))
			return 1
		}
		var overrides []string
		if *model != "" {
			overrides = append(overrides, "--model "+*model)
		}
		if *effort != "" {
			overrides = append(overrides, "--effort "+*effort)
		}
		for name, lane := range inputs.Table.Lanes {
			if *model != "" {
				lane.Model = *model
			}
			if *effort != "" {
				lane.Effort = *effort
			}
			inputs.Table.Lanes[name] = lane
		}
		usable := usableLane(report, skipped, settings, now, inputs.Table, lastResortSpend(runtime, h.Data, *project))
		choice, err := routing.Choose(assessment, inputs.Table, usable)
		if err != nil {
			fmt.Fprintf(stderr, "goblins spawn: %v\n", err)
			return 1
		}
		if !validSpawnHarness(choice.Harness) {
			fmt.Fprintf(stderr, "goblins spawn: lane %q names harness %q, which is not claude, codex, or pi\n", choice.Name, choice.Harness)
			return 1
		}
		*harnessName, *model, *effort = choice.Harness, choice.Model, choice.Effort
		routeLane = choice.Name
		routeReason = choice.Note
		if routeReason == "" {
			routeReason = string(assessment.Class) + " work"
		}
		if choice.Wanted != choice.Name {
			routeReason += " (fallback from " + choice.Wanted + ")"
			if choice.Name == inputs.Table.LastResort.Lane {
				routeReason = "OpenRouter, because no other lane could take " + string(assessment.Class) + " work"
			}
			routeNotice = "Started " + args[0] + " on " + choice.Harness + " " + choice.Model + " in lane " + choice.Name + " instead of " + choice.Wanted + ": " + strings.Join(choice.Notes, ", ")
		}
		route = routeLine(choice, assessment, classBy, inputs.Table.Source, skipped)
		// The lead hands implementation slices to its lane's implement role,
		// which ends on the lead itself when none of its lanes can run, and
		// its gate reviews, verifies and fixes on those roles' lanes.
		if len(overrides) == 0 {
			for _, role := range []struct {
				name string
				lane *routing.ExecutionLane
			}{{routing.RoleImplement, &implement}, {routing.RoleReview, &review}, {routing.RoleVerify, &verify}, {routing.RoleFix, &fix}} {
				roleChoice, err := inputs.Table.ChooseRole(role.name, choice.ExecutionLane, usable)
				if err != nil {
					fmt.Fprintf(stderr, "goblins spawn: %v\n", err)
					return 1
				}
				if roleChoice.Wanted != choice.Name {
					route += " " + role.name + "=" + roleChoice.Name
					if roleChoice.Wanted != roleChoice.Name {
						route += " " + role.name + "_wanted=" + roleChoice.Wanted + " " + role.name + "_quota=" + strings.Join(roleChoice.Notes, "; ")
					}
				}
				if roleChoice.Name != choice.Name {
					*role.lane = roleChoice.ExecutionLane
				}
			}
		} else {
			route += " overrides=" + strings.Join(overrides, " ")
		}
	} else {
		if assessment.CheckedModel != "" && (*model == "" || *model == "default") {
			fmt.Fprintln(stderr, "goblins spawn: verification requires an explicit model")
			return 1
		}
		route = fmt.Sprintf("routed lane=explicit class=%s risk=%s source=--harness flag", assessment.Class, assessment.Risk)
	}
	// A Claude goblin starts on the Claude account with the most week left,
	// once the home names its accounts. An explicit --harness that finds no
	// account it may start on now wins over a window used up, as it does on
	// the environment's sign-in, and never over an account's weekly floor.
	account := ""
	if *harnessName == string(harness.Claude) && len(settings.ClaudeAccounts) > 0 {
		startFloor := 0.0
		if routed {
			startFloor = inputs.Table.StartFloorPercent
		}
		var notes string
		account, notes = claudeAccount(report, settings, now, func(allowance string) (bool, string) {
			return usableAllowance(report, settings, allowance, *model, now, startFloor)
		})
		if account == "" && !routed {
			account, notes = claudeAccount(report, settings, now, func(allowance string) (bool, string) {
				isLow, note := atWeeklyFloor(report, settings, allowance, *model, now)
				return !isLow, note
			})
		}
		if account == "" {
			fmt.Fprintf(stderr, "goblins spawn: no Claude account can start a goblin now: %s\n", notes)
			return 1
		}
	}
	if !routed && skipped == "" {
		if headroom := report.Headroom(quota.Allowance(*harnessName, account), *model); headroom.Exhausted {
			route += " quota=" + headroom.String() + "; explicit --harness wins"
		}
	}
	if account != "" {
		route += " account=" + account
	}
	if skipped == "" {
		allowance := quota.Allowance(*harnessName, account)
		floor := settings.WeeklyFloor(allowance)
		if reset, isLow := supervisor.AllowanceReset(report, allowance, *model, floor, now); isLow {
			if reset.IsZero() {
				fmt.Fprintf(stderr, "goblins spawn: %s allowance is at its %v percent weekly floor, and its reset time is unknown\n", allowance, floor)
			} else {
				fmt.Fprintf(stderr, "goblins spawn: %s allowance is at its %v percent weekly floor until it resets at %s\n", allowance, floor, reset.UTC().Format(time.RFC3339))
			}
			return 1
		}
	}
	if routed || *auto {
		taskClass = string(assessment.Class)
		if b, ok := inputs.Manifest.Budgets[taskClass]; ok {
			repairRounds = b.MaxRepairRounds
		} else if b, ok := inputs.Manifest.Budgets["builder"]; ok {
			repairRounds = b.MaxRepairRounds
		}
	}
	var writeCapsule func(string) (string, error)
	if (routed || *auto) && inputs.ManifestPath != "" {
		m := inputs.Manifest
		writeCapsule = func(taskTmp string) (string, error) {
			if err := os.MkdirAll(taskTmp, 0o700); err != nil {
				return "", err
			}
			runtimePath := filepath.Join(taskTmp, "runtime-capsule.md")
			if err := os.WriteFile(runtimePath, []byte(m.Capsule()), 0o600); err != nil {
				return "", err
			}
			capsule := map[string]any{
				"objective_file":    *brief,
				"project_manifest":  inputs.ManifestPath,
				"runtime_capsule":   runtimePath,
				"task_class":        taskClass,
				"route_lane":        routeLane,
				"budget":            map[string]any{"max_repair_rounds": repairRounds},
				"hygiene":           map[string]any{"superseded_work_must_be_deleted": m.Hygiene.SupersedeClean},
				"expected_evidence": filepath.Join(taskTmp, "evidence.json"),
			}
			b, _ := json.MarshalIndent(capsule, "", "  ")
			taskCapsule := filepath.Join(taskTmp, "task-capsule.json")
			if err := os.WriteFile(taskCapsule, append(b, '\n'), 0o600); err != nil {
				return "", err
			}
			augmented := filepath.Join(taskTmp, "brief.md")
			extra := fmt.Sprintf("\n\n## CEO durable task capsule\nRead %s and %s before work. Write machine-readable production evidence to %s as JSON of explicit string, number and boolean fields, under 256 KB, from a writer that ends within a minute. Put a file's content in it as plain text read with %s(<path>), never with Get-Content, whose Windows PowerShell 5.1 string carries provider objects that ConvertTo-Json walks, and never put a provider, process or other PowerShell object in it. Rejected unshipped implementation work is disposable: delete superseded files, tests, routes and flags unless explicitly required.\n", taskCapsule, runtimePath, filepath.Join(taskTmp, "evidence.json"), evidenceFileText)
			if err := os.WriteFile(augmented, append(briefText, []byte(extra)...), 0o600); err != nil {
				return "", err
			}
			return augmented, nil
		}
	}
	result, err := runtime.spawn(context.Background(), h, spawn.Request{
		ID:          args[0],
		Project:     *project,
		BriefPath:   *brief,
		BriefHash:   sha256.Sum256(briefText),
		Kind:        "ship",
		Mode:        *mode,
		Delivery:    delivery,
		Yolo:        *yolo,
		Harness:     harness.Kind(*harnessName),
		Model:       *model,
		Effort:      *effort,
		Class:       *class,
		Title:       title,
		Parent:      *parent,
		RouteLane:   routeLane,
		RouteReason: routeReason,
		Account:     account,
		Implement:   implement,
		Review:      review,
		Verify:      verify,
		Fix:         fix,
		Capsule:     writeCapsule,
		// The read of teammates' work answers before the terminal launches.
		BeforeLaunch: checkTeammates,
	})
	// A refusal of the overlap was said as it was made; whatever else the
	// spawn met while taking the start down is said here.
	if err == errOverlapRefused {
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if hasOverlap {
		if err := recordOverlapAccepted(h, args[0], strings.TrimSpace(*overlapOK), overlap); err != nil {
			fmt.Fprintf(stderr, "goblins spawn: the task started, but the accepted overlap could not be recorded: %v\n", err)
		}
	}
	fmt.Fprintln(stdout, result.Output)
	fmt.Fprintln(stdout, route)
	if routeNotice != "" {
		if _, err := wake.Append(h.State, "notify", args[0], routeNotice); err != nil {
			fmt.Fprintf(stderr, "goblins spawn: the task started, but its routing notice could not reach the CEO: %v\n", err)
		} else if _, err := wake.PublishEpisode(h.State); err != nil {
			fmt.Fprintf(stderr, "goblins spawn: the routing notice was queued, but its recovery episode could not be published: %v\n", err)
		}
	}
	if runtime.speedHint != nil {
		if hint := runtime.speedHint(context.Background(), *harnessName); hint != "" {
			fmt.Fprintln(stdout, hint)
		}
	}
	return 0
}

// readQuota runs the quota check under a bound. A runtime without a reader
// (a test's) and every failure read as a skipped check, never a blocked
// spawn.
func readQuota(runtime commandRuntime) (quota.Report, string) {
	if runtime.quota == nil {
		return quota.Report{}, "no quota reader in this runtime"
	}
	ctx, cancel := context.WithTimeout(context.Background(), quotaTimeout)
	defer cancel()
	return runtime.quota(ctx)
}

// quotaClock is the time the runtime's quota reading is judged at.
func quotaClock(runtime commandRuntime) time.Time {
	if runtime.now == nil {
		return time.Now().UTC()
	}
	return runtime.now().UTC()
}

// usableLane is the quota check a routed spawn walks its lanes with: a lane
// whose provider or model scope is exhausted now, or at the weekly floor
// settings keep for its provider, is unusable; no evidence is usable. A
// Claude lane is usable while one of the Claude accounts the home names is.
// A lane that runs as table's last resort lane is usable only while
// supervisor.LastResortOpen says so of the spend readSpend reads. A skipped
// quota check checks nothing else.
func usableLane(report quota.Report, skipped string, settings fleetconfig.Settings, now time.Time, table routing.Table, readSpend func() openrouter.Reading) routing.Usable {
	if skipped != "" && table.LastResort.Lane == "" {
		return nil
	}
	return func(lane routing.ExecutionLane) (bool, string) {
		if supervisor.IsLastResortLane(table, lane) {
			if isOpen, note := supervisor.LastResortOpen(settings.OpenRouterCap, readSpend); !isOpen {
				return false, note
			}
		}
		switch {
		case skipped != "":
			return true, ""
		case lane.Harness == string(harness.Claude) && len(settings.ClaudeAccounts) > 0:
			account, notes := claudeAccount(report, settings, now, func(allowance string) (bool, string) {
				return usableAllowance(report, settings, allowance, lane.Model, now, table.StartFloorPercent)
			})
			return account != "", notes
		}
		return usableAllowance(report, settings, lane.Harness, lane.Model, now, table.StartFloorPercent)
	}
}

// lastResortSpend reads once, within a bound, the spend of the OpenRouter key
// a goblin of project on the last resort lane would run on.
func lastResortSpend(runtime commandRuntime, dataDir, project string) func() openrouter.Reading {
	return sync.OnceValue(func() openrouter.Reading {
		if runtime.keySpend == nil {
			return openrouter.Reading{Status: "unavailable", Detail: "no reader of the key's spend"}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return runtime.keySpend(ctx, supervisor.LastResortSource(dataDir, project))
	})
}

// usableAllowance is whether a goblin on model may start on allowance, a
// harness's own or one of its accounts' as quota.Allowance names it, and
// what the quota check found: not while it is exhausted now, at the weekly
// floor settings keep for its provider or at the table's start floor.
func usableAllowance(report quota.Report, settings fleetconfig.Settings, allowance, model string, now time.Time, startFloor float64) (bool, string) {
	if isLow, note := atWeeklyFloor(report, settings, allowance, model, now); isLow {
		return false, note
	}
	if isLow, note := report.StartFloor(allowance, model, startFloor, now); isLow {
		return false, note
	}
	headroom := report.Headroom(allowance, model)
	return !headroom.Exhausted, headroom.String()
}

// atWeeklyFloor is whether allowance, as quota.Allowance names it, is at the
// weekly floor settings keep for its provider for a goblin on model, and the
// note that says so.
func atWeeklyFloor(report quota.Report, settings fleetconfig.Settings, allowance, model string, now time.Time) (bool, string) {
	floor := settings.WeeklyFloor(allowance)
	reset, isLow := supervisor.AllowanceReset(report, allowance, model, floor, now)
	if !isLow {
		return false, ""
	}
	note := fmt.Sprintf("%s at its %v percent weekly allowance floor", allowance, floor)
	if !reset.IsZero() {
		note += ", resets " + reset.UTC().Format(time.RFC3339)
	}
	return true, note
}

// claudeAccount is the Claude account of settings a goblin starts on, and
// what usable found of each: of the accounts usable lets it start on, the
// one with the most week left, and while none of them has its week
// measured, the first listed. One Claude asks to sign in again is not one it
// may start on. It is empty when none is.
func claudeAccount(report quota.Report, settings fleetconfig.Settings, now time.Time, usable func(allowance string) (bool, string)) (string, string) {
	best, bestLeft, isBestMeasured := "", 0.0, false
	var notes []string
	for _, account := range settings.ClaudeAccounts {
		allowance := quota.Allowance(string(harness.Claude), account.Name)
		if report.Providers[allowance].Status == "auth_required" {
			notes = append(notes, allowance+" is not signed in")
			continue
		}
		isUsable, note := usable(allowance)
		notes = append(notes, note)
		if !isUsable {
			continue
		}
		left, isMeasured := 0.0, false
		if week := report.Weekly(allowance, now); week.PercentRemaining != nil {
			left, isMeasured = *week.PercentRemaining, true
		}
		if best == "" || isMeasured && (!isBestMeasured || left > bestLeft) {
			best, bestLeft, isBestMeasured = account.Name, left, isMeasured
		}
	}
	return best, strings.Join(notes, "; ")
}

// routeLine is the line after "spawned" that names the lane that ran, the
// lane that was wanted when quota moved it, the class and risk the brief was
// classified as, where the table came from, and what the quota check found
// for each lane it tried or why it was skipped.
func routeLine(c routing.Choice, a routing.Assessment, classBy, source, skipped string) string {
	line := "routed lane=" + c.Name
	if c.Wanted != c.Name {
		line += " wanted=" + c.Wanted
	}
	line += fmt.Sprintf(" class=%s class_by=%s risk=%s source=%s", a.Class, classBy, a.Risk, source)
	switch {
	case skipped != "":
		line += " quota=check skipped (" + skipped + ")"
	case len(c.Notes) > 0:
		line += " quota=" + strings.Join(c.Notes, "; ")
	}
	return line
}

func herdrSession() string {
	if session := os.Getenv("HERDR_SESSION"); session != "" {
		return session
	}
	return "default"
}

func validSpawnHarness(name string) bool {
	switch harness.Kind(name) {
	case harness.Claude, harness.Codex, harness.Pi:
		return true
	default:
		return false
	}
}

func validSpawnMode(mode string) bool {
	switch mode {
	case "no-mistakes", "direct-PR", "local-only":
		return true
	default:
		return false
	}
}

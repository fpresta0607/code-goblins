package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/codexguard"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/openrouter"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/update"
)

type allowanceFloor struct {
	IsLow bool      `json:"is_low"`
	Reset time.Time `json:"reset,omitzero"`
}

// AllowanceReset says whether provider's weekly allowance for model is at
// floor, the percent of it the home keeps back, and when the last week at it
// resets. A floor of 0 keeps nothing back: the week runs until the provider
// refuses, which usedUpReset waits out as it does a used-up session.
func AllowanceReset(report quota.Report, provider, model string, floor float64, now time.Time) (time.Time, bool) {
	if floor <= 0 {
		return time.Time{}, false
	}
	return weeklyReset(report, provider, model, floor, now)
}

// weeklyReset says whether provider's weekly allowance for model has used
// all but floor percent of a week, all of it at a floor of 0, and when the
// last such week resets.
func weeklyReset(report quota.Report, provider, model string, floor float64, now time.Time) (time.Time, bool) {
	reading, ok := report.Providers[provider]
	if !ok || reading.Stale || !reading.Known {
		return time.Time{}, false
	}
	scope := boundScope(reading, model)
	var reset time.Time
	isLow := false
	for _, window := range reading.Windows {
		if !isWeekly(window) || !slices.Contains(scope.BoundedBy, window.ID) || window.PercentUsed < 100-floor {
			continue
		}
		if !window.ResetsAt.IsZero() && !now.Before(window.ResetsAt) {
			continue
		}
		isLow = true
		if window.ResetsAt.IsZero() {
			return time.Time{}, true
		}
		if window.ResetsAt.After(reset) {
			reset = window.ResetsAt
		}
	}
	return reset, isLow
}

// isWeekly says whether window measures a week, the account's or a model's.
func isWeekly(window quota.Window) bool {
	return window.Kind == "weekly" || window.Kind == "model" && window.WindowSeconds == 7*24*60*60
}

// usedUpReset is when a used-up window that bounds provider's model scope
// frees again: a session, which is never kept as a reserve, or a week, which
// a floor of 0 keeps none of. Once it is used up, nothing starts or resumes
// on it until it renews, and the goblins it stopped are waited out rather
// than paused.
func usedUpReset(report quota.Report, provider, model string, now time.Time) (time.Time, bool) {
	reading, ok := report.Providers[provider]
	if !ok || reading.Stale || !reading.Known {
		return time.Time{}, false
	}
	scope := boundScope(reading, model)
	var reset time.Time
	for _, window := range reading.Windows {
		if (window.Kind == "session" || isWeekly(window)) && window.PercentUsed >= 100 && slices.Contains(scope.BoundedBy, window.ID) && window.ResetsAt.After(now) && window.ResetsAt.After(reset) {
			reset = window.ResetsAt
		}
	}
	return reset, !reset.IsZero()
}

// boundScope is the scope a goblin on model draws from: the model's own when
// quota-axi measures one, otherwise every model's.
func boundScope(reading quota.Provider, model string) quota.Scope {
	scope, ok := reading.Scopes["model:"+model]
	if !ok || model == "" {
		scope = reading.Scopes["all_models"]
	}
	return scope
}

func allowanceBlocked(watched *fleetWakes, provider, model string, now time.Time) bool {
	floor, ok := watched.AllowanceFloors[provider+"/model:"+model]
	if !ok || model == "" {
		floor = watched.AllowanceFloors[provider+"/all_models"]
	}
	return floor.IsLow && (floor.Reset.IsZero() || now.Before(floor.Reset))
}

// startBlocked is whether a new goblin on harness and model can start on
// none of its allowances: while the home names Claude accounts, a Claude
// goblin waits only once every one of them is at its floor.
func startBlocked(watched *fleetWakes, accounts []fleetconfig.ClaudeAccount, harness, model string, now time.Time) bool {
	if harness != "claude" || len(accounts) == 0 {
		return allowanceBlocked(watched, harness, model, now)
	}
	for _, account := range accounts {
		if !allowanceBlocked(watched, quota.Allowance(harness, account.Name), model, now) {
			return false
		}
	}
	return true
}

// startHeldByAllowance is whether a queued start waits for an allowance to
// renew. A start naming its harness waits on that provider's floor, or on
// every Claude account's. One that leaves the harness to routing waits while
// every lane goblins spawn may choose for its brief is at its floor, so it is
// held rather than started into a spawn that refuses. A queued row without a
// brief is routed by the brief Start will write for it. A lane that runs as
// the table's last resort lane is one it may choose only while LastResortOpen
// says so of the spend readSpend reads for the start's project. A lane table or brief that
// cannot be read holds nothing: the start runs and goblins spawn reports why
// it cannot route. A config/fleet.json that cannot be read, which the fleet
// reading reports, names no Claude account and no OpenRouter cap.
func startHeldByAllowance(h home.Home, plan startPlan, watched *fleetWakes, readSpend func(project string) openrouter.Reading, now time.Time) bool {
	var settings fleetconfig.Settings
	if read, err := fleetconfig.Read(h.Root); err == nil {
		settings = read
	}
	if plan.harness != "" {
		return startBlocked(watched, settings.ClaudeAccounts, plan.harness, plan.model, now)
	}
	inputs, err := LoadRouteInputs(h.Data, plan.project)
	if err != nil {
		return false
	}
	var brief []byte
	if plan.missingBrief != nil {
		brief = []byte(fleet.QueuedBriefText(*plan.missingBrief, nil))
	} else if brief, err = fsx.ReadFile(plan.brief); err != nil {
		return false
	}
	if plan.model != "" {
		for name, lane := range inputs.Table.Lanes {
			lane.Model = plan.model
			inputs.Table.Lanes[name] = lane
		}
	}
	assessment := routing.Classify(string(brief))
	if _, err := routing.Choose(assessment, inputs.Table, nil); err != nil {
		return false
	}
	_, err = routing.Choose(assessment, inputs.Table, func(lane routing.ExecutionLane) (bool, string) {
		if IsLastResortLane(inputs.Table, lane) {
			if isOpen, note := LastResortOpen(settings.OpenRouterCap, func() openrouter.Reading { return readSpend(plan.project) }); !isOpen {
				return false, note
			}
		}
		return !startBlocked(watched, settings.ClaudeAccounts, lane.Harness, lane.Model, now), lane.Harness + " at its weekly allowance floor"
	})
	return err != nil
}

// pauseAtAllowanceFloor is the fleet reading's allowance pass: it reads each
// provider's weekly floor from config/fleet.json and keeps it for the dials,
// holds starts and resumes on a provider at its floor or with a window used
// up, pauses the goblins running on a provider at its floor, and arms the
// codex guard of every goblin while Codex bills credits (guardCodex). A floor
// that cannot be read pauses nothing, and the board says why, while a window
// used up is still waited out.
func (s *Service) pauseAtAllowanceFloor(ctx context.Context, watched *fleetWakes, now time.Time) error {
	watched.AllowanceFloors = map[string]allowanceFloor{}
	settings, problems := fleetconfig.Read(s.Store.Home.Root)
	isFloorKnown := problems == nil
	var floors map[string]float64
	if isFloorKnown {
		floors = map[string]float64{}
		for _, provider := range fleetconfig.WeeklyFloorProviders {
			floors[provider] = settings.WeeklyFloor(provider)
		}
	} else {
		problems = fmt.Errorf("the weekly allowance floor cannot be read, so no goblin pauses at it: %w", problems)
	}
	s.mu.Lock()
	s.weeklyFloors = floors
	s.mu.Unlock()
	report, skipped := quota.Report{}, "no quota reader"
	if s.Options.Quota != nil {
		report, skipped = s.readQuota(ctx, 20*time.Second)
	}
	problems = errors.Join(problems, s.guardCodex(report, skipped, watched, now))
	if skipped != "" {
		// A window seen used up still wakes the CEO when it renews.
		return errors.Join(problems, s.raiseAllowanceWakes(quota.Report{}, watched, now))
	}
	for provider, reading := range report.Providers {
		if reading.Stale || !reading.Known {
			continue
		}
		for name := range reading.Scopes {
			model := strings.TrimPrefix(name, "model:")
			if name == "all_models" {
				model = ""
			}
			reset, isLow := time.Time{}, false
			if isFloorKnown {
				reset, isLow = AllowanceReset(report, provider, model, settings.WeeklyFloor(provider), now)
			}
			if !isLow {
				reset, isLow = usedUpReset(report, provider, model, now)
			}
			watched.AllowanceFloors[provider+"/"+name] = allowanceFloor{IsLow: isLow, Reset: reset}
		}
	}
	problems = errors.Join(problems, s.raiseAllowanceWakes(report, watched, now))
	if isFloorKnown {
		problems = errors.Join(problems, s.offerOpenRouter(settings, report, now))
	}
	if !isFloorKnown || s.Options.Dispatch == nil || s.Options.Dispatch.Spawn == nil {
		return problems
	}
	// The goblins at the floor pause one at a time, the lowest in the
	// Overlord's In progress order first.
	tasks, err := inProgressOrder(s.Store.Home)
	problems = errors.Join(problems, err)
	slices.Reverse(tasks)
	paused := map[string]*accountFloor{}
	for _, meta := range tasks {
		allowance := quota.Allowance(meta.Harness, meta.Account)
		floor := settings.WeeklyFloor(allowance)
		reset, isLow := AllowanceReset(report, allowance, meta.Model, floor, now)
		if !isLow {
			continue
		}
		if reset.IsZero() {
			problems = errors.Join(problems, fmt.Errorf("%s allowance is at its %v percent weekly floor without a reset time, so no pause condition can be recorded", allowance, floor))
			continue
		}
		if meta.Backend != "native" {
			continue
		}
		record, err := state.ReadLifecycle(s.Store.Home.State, meta.ID)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			problems = errors.Join(problems, err)
			continue
		}
		isPaused := false
		if record.Generation == meta.SpawnGen && record.Phase == "paused" && record.Pause != nil && record.Pause.Reason == "allowance" {
			pausedUntil, _ := time.Parse(time.RFC3339, record.Pause.Until)
			isPaused = pausedUntil.Round(time.Minute).Equal(reset.Round(time.Minute))
		}
		if !isPaused {
			hostRecord, err := host.ReadRecord(s.Store.Home.State, meta.ID)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				problems = errors.Join(problems, err)
				continue
			}
			if !host.Running(hostRecord) {
				continue
			}
			if record.Generation == meta.SpawnGen && record.SuppressesMonitoring(s.Store.Home.State) {
				continue
			}
			if record.Generation == meta.SpawnGen && record.Action == "pause" && record.Phase == "failed" {
				if record.Pause != nil && record.Pause.Reason == "allowance" && record.Pause.Until == reset.UTC().Format(time.RFC3339) {
					continue
				}
			}
			evidence := fmt.Sprintf("%s's weekly allowance is at its %v percent floor until it resets at %s", allowance, floor, reset.UTC().Format(time.RFC3339))
			began, err := s.pauseAtFloor(meta, record, "allowance", reset.UTC().Format(time.RFC3339), evidence)
			problems = errors.Join(problems, err)
			if !began {
				continue
			}
		}
		if meta.Harness == "claude" {
			identity := allowance + "/" + reset.UTC().Round(time.Minute).Format(time.RFC3339)
			if paused[identity] == nil {
				paused[identity] = &accountFloor{allowance: allowance, reset: reset}
			}
			paused[identity].goblins = append(paused[identity].goblins, meta.ID)
			if !slices.Contains(paused[identity].models, meta.Model) {
				paused[identity].models = append(paused[identity].models, meta.Model)
			}
		}
	}
	return errors.Join(problems, s.offerAccountMoves(report, settings, paused, now))
}

// guardCodex arms the codex guard of every live task while a window that
// bounds Codex is used up, so that a Codex session started from a goblin's
// terminal would bill paid credits, and disarms it once the window renews.
// A task the operator authorized to spend credits is never armed. A reading
// that says nothing of Codex, one skipped or stale, keeps the last word until
// the window it named renews.
func (s *Service) guardCodex(report quota.Report, skipped string, watched *fleetWakes, now time.Time) error {
	if reading, ok := report.Providers["codex"]; skipped == "" && ok && !reading.Stale && reading.Known {
		watched.CodexUsedUpUntil, _ = usedUpReset(report, "codex", "", now)
	}
	if !now.Before(watched.CodexUsedUpUntil) {
		watched.CodexUsedUpUntil = time.Time{}
	}
	stateDir := s.Store.Home.State
	program := filepath.Join(s.Store.Home.Programs(), "goblins.exe")
	var live []string
	var problems error
	for _, meta := range liveTasks(stateDir) {
		live = append(live, meta.ID)
		if watched.CodexUsedUpUntil.IsZero() || meta.CodexCredits {
			problems = errors.Join(problems, codexguard.Disarm(stateDir, meta.ID))
			continue
		}
		problems = errors.Join(problems, codexguard.Arm(stateDir, program, meta.ID, watched.CodexUsedUpUntil))
	}
	return errors.Join(problems, codexguard.Prune(stateDir, live))
}

// pauseAtFloor pauses meta's goblin for a floor in the background, through
// the lifecycle as the Overlord's own Pause does: reason is the floor's pause
// reason and until its resume condition, empty for none. While AFK mode is
// on its log keeps the pause with evidence, what it stands on, and then with
// how it went, for the report of the stretch. It begins nothing while a start
// or another change of the goblin is under way, and says whether it began.
func (s *Service) pauseAtFloor(meta state.TaskMeta, prior state.Lifecycle, reason, until, evidence string) (bool, error) {
	// The pause is refused while an update installs, and tried again at the
	// floor's next reading.
	if update.Installing(s.Store.Home.State) {
		return false, nil
	}
	s.starts.Lock()
	if s.starting == meta.ID || s.changing[meta.ID] != "" {
		s.starts.Unlock()
		return false, nil
	}
	s.markChanging(meta.ID, "pause")
	s.starts.Unlock()
	what := "at the " + reason + " floor"
	logged := s.logFloorPause(afk.Entry{Task: meta.ID, What: what, Evidence: evidence})
	go func() {
		args := []string{"pause", meta.ID, "--generation", meta.SpawnGen, "--operation", fmt.Sprintf("%s-pause-%d", reason, time.Now().UnixNano()), "--reason", reason}
		if until != "" {
			args = append(args, "--until", until)
		}
		output, err := s.Options.Dispatch.Spawn(context.Background(), args)
		outcome := "paused"
		if err != nil {
			outcome = "the pause failed: " + spawnFailure(output, err)
		}
		unlogged := s.logFloorPause(afk.Entry{Task: meta.ID, What: what, Outcome: outcome})
		problem := ""
		switch {
		case err != nil:
			problem = spawnFailure(output, err)
		case unlogged != nil:
			problem = "paused at the " + reason + " floor, but " + unlogged.Error()
		}
		s.starts.Lock()
		delete(s.changing, meta.ID)
		if problem != "" {
			s.changeErrors[meta.ID] = taskChangeError{Message: problem, Generation: meta.SpawnGen, Operation: prior.Operation, Updated: prior.Updated}
		}
		s.starts.Unlock()
		s.notify()
	}()
	return true, logged
}

// logFloorPause keeps a line of a pause at a floor in AFK mode's log while it
// is on; while it is off there is no stretch to keep it in.
func (s *Service) logFloorPause(entry afk.Entry) error {
	s.afkChange.Lock()
	defer s.afkChange.Unlock()
	if err := afk.Pause(s.Store.Home.State, entry, time.Now()); err != nil && !errors.Is(err, afk.ErrNotOn) {
		return fmt.Errorf("AFK mode's log did not take the pause of %s %s: %w", entry.Task, entry.What, err)
	}
	return nil
}

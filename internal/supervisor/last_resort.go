package supervisor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/openrouter"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// lastResortReadWithin bounds one read of the OpenRouter key's spend.
const lastResortReadWithin = 10 * time.Second

// LastResortSource is the OpenRouter credential a goblin of project on the
// routing table's last resort lane runs on, as its terminal would start: the
// environment Windows gives a new process of this user, with the project's
// worktree manifest in the home's data folder dataDir over it.
func LastResortSource(dataDir, project string) openrouter.Source {
	return piSource(dataDir, project, environmentOf(spawn.UserEnvironment), piProfileDefault())
}

// LastResortOpen says whether the routing table's last resort lane, a Pi
// lane over OpenRouter, may take a goblin now, and what the check found:
// never while the home sets no OpenRouter cap, which is the Overlord's to
// set, and not once the key's spend this month, which read reads, reached the
// monthly cap or cannot be read (#3033).
func LastResortOpen(limit *fleetconfig.OpenRouterCap, read func() openrouter.Reading) (bool, string) {
	if limit == nil {
		return false, "the OpenRouter lane is off until goblins openrouter-cap sets its monthly cap"
	}
	reading := read()
	if reading.Status != openrouter.StatusAvailable || reading.MonthUSD == nil {
		return false, "OpenRouter's spend this month cannot be read: " + cmp.Or(reading.Detail, reading.Status)
	}
	if *reading.MonthUSD >= limit.MonthlyUSD {
		return false, fmt.Sprintf("OpenRouter spent $%.2f this month, at its $%.2f monthly cap", *reading.MonthUSD, limit.MonthlyUSD)
	}
	return true, fmt.Sprintf("OpenRouter spent $%.2f of its $%.2f monthly cap", *reading.MonthUSD, limit.MonthlyUSD)
}

// IsLastResortLane says whether lane is table's last resort lane: one named
// for it, whatever model it runs, or one that runs on its harness and model,
// whatever lane name a task recorded it under. A table that names no last
// resort lane it defines has none.
func IsLastResortLane(table routing.Table, lane routing.ExecutionLane) bool {
	lastResort, isDefined := table.Lanes[table.LastResort.Lane]
	return table.LastResort.Lane != "" && isDefined && (lane.Name == table.LastResort.Lane || lane.Harness == lastResort.Harness && lane.Model == lastResort.Model)
}

// lastResortReading reads the spend of the OpenRouter key a goblin of a
// project on the last resort lane runs on, within a bound, once for each
// project a scheduler pass asks about.
func (s *Service) lastResortReading(ctx context.Context) func(project string) openrouter.Reading {
	readings := map[string]openrouter.Reading{}
	return func(project string) openrouter.Reading {
		if reading, isRead := readings[project]; isRead {
			return reading
		}
		reading := openrouter.Reading{Status: "unavailable", Detail: "no reader of the key's spend"}
		if s.Options.KeySpend != nil {
			probe, cancel := context.WithTimeout(ctx, lastResortReadWithin)
			reading = s.Options.KeySpend(probe, piSource(s.Store.Home.Data, project, s.userEnvironment(), piProfileDefault()))
			cancel()
		}
		readings[project] = reading
		return reading
	}
}

// claudeAllowances are the Claude allowances new goblins start on: each
// Claude account the home names, or the sign-in the environment names.
func claudeAllowances(settings fleetconfig.Settings) []string {
	if len(settings.ClaudeAccounts) == 0 {
		return []string{"claude"}
	}
	var allowances []string
	for _, account := range settings.ClaudeAccounts {
		allowances = append(allowances, quota.Allowance("claude", account.Name))
	}
	return allowances
}

// offerOpenRouter wakes the CEO, while the home's routing table names a last
// resort lane and every Claude allowance's week in report is at its weekly
// floor, used up at a floor of 0, once for each set of resets, so it asks the
// Overlord one question: go on with OpenRouter up to its cap, send build work
// there too, or wait (#3033). A used-up session is no such week.
func (s *Service) offerOpenRouter(settings fleetconfig.Settings, report quota.Report, now time.Time) error {
	policy, err := routing.Load(s.Store.Home.Data)
	if err != nil {
		return nil
	}
	table, err := policy.LaneTable()
	if err != nil || table.LastResort.Lane == "" {
		return nil
	}
	var resets []string
	for _, allowance := range claudeAllowances(settings) {
		reset, isLow := weeklyReset(report, allowance, "", settings.WeeklyFloor(allowance), now)
		if !isLow {
			return nil
		}
		resets = append(resets, allowance+" until "+reset.UTC().Round(time.Minute).Format(time.RFC3339))
	}
	slices.Sort(resets)
	lane := table.Lanes[table.LastResort.Lane]
	goOn := "Set a monthly OpenRouter cap and go on"
	if settings.OpenRouterCap != nil {
		goOn = fmt.Sprintf("Go on with OpenRouter up to the $%.2f monthly cap", settings.OpenRouterCap.MonthlyUSD)
	}
	detail := fmt.Sprintf("claude_spent: every Claude account is at its weekly floor: %s. Ask the Overlord whether to go on over OpenRouter, with the choices %q, \"Send build work there too\" and \"Wait for the resets\". "+
		"The %s lane (%s %s) takes %s work once no other lane can, up to the monthly cap, and past it that work waits. To send build work there too, add the lanes build work routes to to last_resort.for in %s",
		strings.Join(resets, ", "), goOn, lane.Name, lane.Harness, lane.Model, strings.Join(table.LastResort.For, " and "), policy.Path)
	_, isNew, err := wake.AppendFirst(s.Store.Home.State, "claude-spent/"+strings.Join(resets, "/"), "allowance", "claude", detail)
	if err != nil || !isNew {
		return err
	}
	_, err = wake.PublishEpisode(s.Store.Home.State)
	return err
}

// checkTaskSpend tells each live Pi goblin whose session has spent the
// home's OpenRouter task stop, once in its generation, to stop at a safe
// point and ask whether to go on (#3033).
func (s *Service) checkTaskSpend(ctx context.Context, w *fleetWakes) error {
	if s.Options.CEO == nil || s.Options.Tree == nil {
		return nil
	}
	settings, err := fleetconfig.Read(s.Store.Home.Root)
	if err != nil || settings.OpenRouterCap == nil {
		return nil
	}
	stateDir := s.Store.Home.State
	live := map[string]bool{}
	var problems error
	for _, meta := range liveTasks(stateDir) {
		key := meta.ID + "/" + meta.SpawnGen
		live[key] = true
		notice := w.TaskSpend[key]
		if meta.Harness != "pi" || notice.IsTold || notice.Failed >= folderNoticeTries {
			continue
		}
		if terminal, err := host.ReadRecord(stateDir, meta.ID); err != nil || !host.Running(terminal) {
			continue
		}
		session := s.Store.recordedSession(meta)
		if session == "" {
			if session, err = fleettree.KeptSession(stateDir, meta); err != nil || session == "" {
				continue
			}
		}
		page, _, err := s.Options.Tree.MessagePageContext(ctx, fleettree.HeldTranscript(s.Options.Tree.Home, meta.Harness, meta.Worktree, session), -1)
		if err != nil || page.Usage == nil || page.Usage.CostUSD < settings.OpenRouterCap.TaskUSD {
			continue
		}
		text := fmt.Sprintf("Your session has spent $%.2f over OpenRouter, past the $%.2f one task may spend. Stop at the next safe point, keep your work, and ask with goblins notify --blocked whether to go on.", page.Usage.CostUSD, settings.OpenRouterCap.TaskUSD)
		sending, cancel := context.WithTimeout(ctx, folderNoticeWithin)
		_, err = s.Options.CEO.SendGoblin(sending, meta.ID, goblinIdentity(meta), text)
		cancel()
		switch {
		case err == nil || errors.Is(err, fleet.ErrQueuedForToolCall):
			notice.IsTold = true
		default:
			notice.Failed++
			if notice.Failed >= folderNoticeTries {
				problems = errors.Join(problems, fmt.Errorf("task spend: %s could not be told it passed the OpenRouter task stop after %d tries: %w", meta.ID, notice.Failed, err))
			}
		}
		if w.TaskSpend == nil {
			w.TaskSpend = map[string]folderNotice{}
		}
		w.TaskSpend[key] = notice
	}
	for key := range w.TaskSpend {
		if !live[key] {
			delete(w.TaskSpend, key)
		}
	}
	return problems
}

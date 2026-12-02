package supervisor

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// accountFloor is the goblins the weekly floor of one Claude allowance
// paused until one reset, and the models they run on.
type accountFloor struct {
	allowance string
	reset     time.Time
	goblins   []string
	models    []string
}

// offerAccountMoves raises one allowance wake for each Claude allowance and
// reset the weekly floor paused goblins at, naming them and the Claude
// account with the most week left above its floor, so the CEO asks the
// Overlord whether to move them there until the reset (#3037). While no
// other account is above its floor no move is offered, and a reading of the
// same allowance and reset raises no second wake.
func (s *Service) offerAccountMoves(report quota.Report, settings fleetconfig.Settings, floors map[string]*accountFloor, now time.Time) error {
	var problems error
	isRaised := false
	for _, identity := range slices.Sorted(maps.Keys(floors)) {
		floor := floors[identity]
		slices.Sort(floor.goblins)
		next := roomiestAccount(report, settings, floor.allowance, floor.models, now)
		if next == "" {
			continue
		}
		name := "Claude"
		if _, account, isAccount := strings.Cut(floor.allowance, ":"); isAccount {
			name = account
		}
		paused := fmt.Sprintf("%d goblins paused", len(floor.goblins))
		if len(floor.goblins) == 1 {
			paused = "1 goblin paused"
		}
		question := fmt.Sprintf("%s's week is at its floor until %s. %s. Move them to %s until then?", name, floor.reset.UTC().Format(time.RFC3339), paused, next)
		detail := fmt.Sprintf("account_floor: ask the Overlord %q with the choices \"Move them to %s\" and \"Wait for the reset\". On the move run goblins switch <id> --account %s --force-dirty for each of %s",
			question, next, next, strings.Join(floor.goblins, ", "))
		_, isNew, err := wake.AppendFirst(s.Store.Home.State, "account-floor/"+identity, "allowance", floor.allowance, detail)
		problems = errors.Join(problems, err)
		isRaised = isRaised || isNew
	}
	if isRaised {
		_, err := wake.PublishEpisode(s.Store.Home.State)
		problems = errors.Join(problems, err)
	}
	return problems
}

// roomiestAccount is the Claude account settings names, other than the one
// allowance is, with the most measured week left among those above their
// floor for every model and for each of models, or empty while none is.
func roomiestAccount(report quota.Report, settings fleetconfig.Settings, allowance string, models []string, now time.Time) string {
	best, bestLeft := "", 0.0
	for _, account := range settings.ClaudeAccounts {
		candidate := quota.Allowance("claude", account.Name)
		week := report.Weekly(candidate, now)
		if candidate == allowance || week.PercentRemaining == nil {
			continue
		}
		if slices.ContainsFunc(append([]string{""}, models...), func(model string) bool {
			_, isLow := AllowanceReset(report, candidate, model, settings.WeeklyFloor(candidate), now)
			return isLow
		}) {
			continue
		}
		if best == "" || *week.PercentRemaining > bestLeft {
			best, bestLeft = account.Name, *week.PercentRemaining
		}
	}
	return best
}

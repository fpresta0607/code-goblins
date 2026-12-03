package supervisor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// freshAccountsReport is accountsReport as quota-axi reads it fresh at now,
// with each week measured.
func freshAccountsReport(used map[string]float64, reset, now time.Time) quota.Report {
	report := accountsReport(used, reset)
	report.GeneratedAt = now
	for allowance, reading := range report.Providers {
		reading.Status, reading.Source, reading.RefreshedAt = "fresh", "oauth", now
		report.Providers[allowance] = reading
	}
	return report
}

// accountMoveWakes are the queued wakes that offer to move goblins to
// another Claude account.
func accountMoveWakes(t *testing.T, stateDir string) []wake.Record {
	t.Helper()
	records, err := wake.Pending(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var offers []wake.Record
	for _, record := range records {
		if strings.HasPrefix(record.Detail, "account_floor:") {
			offers = append(offers, record)
		}
	}
	return offers
}

func TestTheFloorOffersOnceToMoveTheGoblinsItPausedToTheNextClaudeAccount(t *testing.T) {
	everyGoblin := []string{"first", "second", "third"}
	for _, test := range []struct {
		name         string
		accounts     []string
		isCodex      bool
		account      string
		goblins      []string
		changing     string
		priorPhase   string
		isPriorOlder bool
		priorShift   time.Duration
		used         map[string]float64
		resetDrift   time.Duration
		wantQuestion string
		wantGoblins  string
	}{
		{name: "account two has room", accounts: []string{"one", "two"}, account: "one", goblins: everyGoblin, used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60},
			wantQuestion: "one's week is at its floor until <reset>. 3 goblins paused. Move them to two until then?", wantGoblins: "first, second, third"},
		{name: "no account above its floor", accounts: []string{"one", "two"}, account: "one", goblins: everyGoblin, used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 97}},
		{name: "a second reading whose reset moved by microseconds", accounts: []string{"one", "two"}, account: "one", goblins: everyGoblin, used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60}, resetDrift: -23 * time.Microsecond,
			wantQuestion: "one's week is at its floor until <reset>. 3 goblins paused. Move them to two until then?", wantGoblins: "first, second, third"},
		{name: "one goblin paused", accounts: []string{"one", "two"}, account: "one", goblins: []string{"first"}, used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60},
			wantQuestion: "one's week is at its floor until <reset>. 1 goblin paused. Move them to two until then?", wantGoblins: "first"},
		{name: "goblins on no account", accounts: []string{"one", "two"}, goblins: everyGoblin, used: map[string]float64{"claude": 96, "claude:one": 97, "claude:two": 60},
			wantQuestion: "Claude's week is at its floor until <reset>. 3 goblins paused. Move them to two until then?", wantGoblins: "first, second, third"},
		{name: "a goblin whose pause did not begin", accounts: []string{"one", "two"}, account: "one", goblins: everyGoblin, changing: "third", used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60},
			wantQuestion: "one's week is at its floor until <reset>. 2 goblins paused. Move them to two until then?", wantGoblins: "first, second"},
		{name: "a goblin whose allowance pause failed", accounts: []string{"one", "two"}, account: "one", goblins: everyGoblin, priorPhase: "failed", used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60},
			wantQuestion: "one's week is at its floor until <reset>. 2 goblins paused. Move them to two until then?", wantGoblins: "first, second"},
		{name: "a goblin paused at the floor in an older generation", accounts: []string{"one", "two"}, account: "one", goblins: everyGoblin, priorPhase: "paused", isPriorOlder: true, used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60},
			wantQuestion: "one's week is at its floor until <reset>. 3 goblins paused. Move them to two until then?", wantGoblins: "first, second, third"},
		{name: "a goblin paused until another reset", accounts: []string{"one", "two"}, account: "one", goblins: everyGoblin, priorPhase: "paused", priorShift: 24 * time.Hour, used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60},
			wantQuestion: "one's week is at its floor until <reset>. 2 goblins paused. Move them to two until then?", wantGoblins: "first, second"},
		{name: "Codex goblins at codex's floor", accounts: []string{"one", "two"}, isCodex: true, goblins: everyGoblin, used: map[string]float64{"codex": 96, "claude": 10, "claude:one": 10, "claude:two": 60}},
		{name: "no Claude account named", goblins: everyGoblin, used: map[string]float64{"claude": 96}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 8*gigabyte, spawner)
			writeClaudeAccounts(t, h.Root, test.accounts...)
			now := time.Now().UTC().Truncate(time.Second)
			reset := now.Truncate(time.Minute).Add(time.Hour)
			for _, id := range test.goblins {
				if test.isCodex {
					runningGoblin(t, h, id, "codex")
					continue
				}
				runningGoblinOn(t, h, id, test.account)
			}
			if test.changing != "" {
				handler.Service.starts.Lock()
				handler.Service.markChanging(test.changing, "switch")
				handler.Service.starts.Unlock()
			}
			if test.priorPhase != "" {
				meta, err := state.ReadTaskMeta(h.State, "third")
				if err != nil {
					t.Fatal(err)
				}
				generation := meta.SpawnGen
				if test.isPriorOlder {
					generation = "generation-older"
				}
				condition, err := state.NewPauseCondition("allowance", reset.Add(test.priorShift).Format(time.RFC3339), now)
				if err != nil {
					t.Fatal(err)
				}
				if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: "third", Generation: generation, Operation: "allowance-pause", Action: "pause", Phase: test.priorPhase, Started: now, Updated: now, Pause: &condition, Reason: "allowance"}); err != nil {
					t.Fatal(err)
				}
			}

			// Act, twice, as two fleet readings of one account and reset do
			allowancePass(t, handler.Service, &fleetWakes{}, freshAccountsReport(test.used, reset, now), now)
			handler.Service.starts.Lock()
			delete(handler.Service.changing, test.changing)
			handler.Service.starts.Unlock()
			pausedFirst := awaitDispatch(t, handler.Service, spawner, 0)
			allowancePass(t, handler.Service, &fleetWakes{}, freshAccountsReport(test.used, reset.Add(test.resetDrift), now.Add(time.Minute)), now.Add(time.Minute))
			awaitDispatch(t, handler.Service, spawner, 0)

			// Assert
			offers := accountMoveWakes(t, h.State)
			if test.wantQuestion == "" {
				if len(offers) != 0 {
					t.Fatalf("offers = %+v, want no move offered", offers)
				}
				return
			}
			want := strings.ReplaceAll(test.wantQuestion, "<reset>", reset.Format(time.RFC3339))
			if len(offers) != 1 || !strings.Contains(offers[0].Detail, want) || !strings.HasSuffix(offers[0].Detail, "goblins switch <id> --account two --force-dirty for each of "+test.wantGoblins) {
				t.Fatalf("offers = %+v, want one asking %q for %s", offers, want, test.wantGoblins)
			}
			var pausedIDs []string
			for _, call := range pausedFirst {
				pausedIDs = append(pausedIDs, call[1])
			}
			slices.Sort(pausedIDs)
			if got := strings.Join(pausedIDs, ", "); got != test.wantGoblins {
				t.Fatalf("the first reading paused %s, want each goblin the offer names, %s", got, test.wantGoblins)
			}
		})
	}
}

// Claude reports a week of each model's own beside the account's: an account
// whose fable week is at its floor has no room for goblins on fable.
func TestTheFloorOffersAMoveOnlyToAnAccountAboveItsFloorForThePausedGoblinsModel(t *testing.T) {
	for _, test := range []struct {
		name        string
		twoFable    float64
		shouldOffer bool
	}{
		{name: "two's fable week at its floor", twoFable: 97},
		{name: "two's fable week with room", twoFable: 60, shouldOffer: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 8*gigabyte, spawner)
			writeClaudeAccounts(t, h.Root, "one", "two")
			for _, id := range []string{"first", "second", "third"} {
				runningGoblinOn(t, h, id, "one")
				meta, err := state.ReadTaskMeta(h.State, id)
				if err != nil {
					t.Fatal(err)
				}
				meta.Model = "fable"
				if err := state.WriteTaskMeta(h.State, meta); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now().UTC().Truncate(time.Second)
			reset := now.Add(time.Hour)
			report := freshAccountsReport(map[string]float64{"claude": 10, "claude:one": 50, "claude:two": 30}, reset, now)
			for allowance, fableUsed := range map[string]float64{"claude:one": 96, "claude:two": test.twoFable} {
				reading := report.Providers[allowance]
				reading.Windows = append(reading.Windows, quota.Window{ID: "model:fable", Kind: "model", WindowSeconds: 604800, PercentUsed: fableUsed, ResetsAt: reset})
				reading.Scopes["model:fable"] = quota.Scope{Name: "model:fable", Known: true, BoundedBy: []string{"seven_day", "model:fable"}}
				report.Providers[allowance] = reading
			}

			// Act
			allowancePass(t, handler.Service, &fleetWakes{}, report, now)
			calls := awaitDispatch(t, handler.Service, spawner, 3)

			// Assert
			if len(calls) != 3 {
				t.Fatalf("dispatches = %v, want the three fable goblins paused on one", calls)
			}
			offers := accountMoveWakes(t, h.State)
			if !test.shouldOffer {
				if len(offers) != 0 {
					t.Fatalf("offers = %+v, want no move to two, whose fable week is at its floor", offers)
				}
				return
			}
			if len(offers) != 1 || !strings.Contains(offers[0].Detail, "3 goblins paused. Move them to two until then?") {
				t.Fatalf("offers = %+v, want one to move the three goblins to two", offers)
			}
		})
	}
}

// The move comes once another account is above its floor, for the goblins
// paused at one's floor while there was none, though their hosts have ended.
func TestTheFloorOffersTheMoveOnceAnotherAccountRisesAboveItsFloor(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	writeClaudeAccounts(t, h.Root, "one", "two")
	for _, id := range []string{"first", "second", "third"} {
		runningGoblinOn(t, h, id, "one")
	}
	now := time.Now().UTC().Truncate(time.Second)
	reset := now.Add(48 * time.Hour)
	// goblins pause records the pause and ends the goblin's host.
	spawner.during = func(args []string) {
		id, until := args[1], args[len(args)-1]
		meta, err := state.ReadTaskMeta(h.State, id)
		if err != nil {
			t.Error(err)
			return
		}
		condition, err := state.NewPauseCondition("allowance", until, now)
		if err != nil {
			t.Error(err)
			return
		}
		if err := state.WriteLifecycle(h.State, state.Lifecycle{ID: id, Generation: meta.SpawnGen, Operation: "allowance-pause", Action: "pause", Phase: "paused", Started: now, Updated: now, Pause: &condition, Reason: "allowance"}); err != nil {
			t.Error(err)
		}
		if err := os.Remove(filepath.Join(h.State, "hosts", id+".json")); err != nil {
			t.Error(err)
		}
	}
	twoRenewed := now.Add(24 * time.Hour)

	// Act
	allowancePass(t, handler.Service, &fleetWakes{}, freshAccountsReport(map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 97}, reset, now), now)
	awaitDispatch(t, handler.Service, spawner, 3)
	whileTwoAtItsFloor := accountMoveWakes(t, h.State)
	allowancePass(t, handler.Service, &fleetWakes{}, freshAccountsReport(map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 0}, reset, twoRenewed), twoRenewed)

	// Assert
	if len(whileTwoAtItsFloor) != 0 {
		t.Fatalf("offers while two is at its floor = %+v, want none", whileTwoAtItsFloor)
	}
	want := "one's week is at its floor until " + reset.Format(time.RFC3339) + ". 3 goblins paused. Move them to two until then?"
	if offers := accountMoveWakes(t, h.State); len(offers) != 1 || !strings.Contains(offers[0].Detail, want) || !strings.HasSuffix(offers[0].Detail, "for each of first, second, third") {
		t.Fatalf("offers = %+v, want one asking %q for the three goblins", offers, want)
	}
}

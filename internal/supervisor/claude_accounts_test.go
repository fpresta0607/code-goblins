package supervisor

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// writeClaudeAccounts names Claude accounts in the home's config/fleet.json,
// each signed in to a folder of its own.
func writeClaudeAccounts(t *testing.T, root string, names ...string) {
	t.Helper()
	accounts := []fleetconfig.ClaudeAccount{}
	for _, name := range names {
		accounts = append(accounts, fleetconfig.ClaudeAccount{Name: name, Folder: t.TempDir()})
	}
	data, err := json.Marshal(map[string]any{"claude_accounts": accounts})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "config", "fleet.json"), string(data))
}

// accountsReport is a quota reading in which each allowance has used the
// percent of its week used gives it, every week resetting at reset.
func accountsReport(used map[string]float64, reset time.Time) quota.Report {
	report := quota.Report{Providers: map[string]quota.Provider{}}
	for allowance, percent := range used {
		maps.Copy(report.Providers, map[string]quota.Provider{allowance: weekReport("claude", percent, reset).Providers["claude"]})
	}
	return report
}

// runningGoblinOn is runningGoblin on a Claude account.
func runningGoblinOn(t *testing.T, h home.Home, id, account string) {
	t.Helper()
	runningGoblin(t, h, id, "claude")
	meta, err := state.ReadTaskMeta(h.State, id)
	if err != nil {
		t.Fatal(err)
	}
	meta.Account = account
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
}

func TestAGoblinPausesAtItsOwnClaudeAccountsFloor(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	writeClaudeAccounts(t, h.Root, "one", "two")
	now := time.Now().UTC().Truncate(time.Second)
	if _, _, err := afk.TurnOn(h.State, "his own board (goblins-window.exe pid 4242)", nil, now); err != nil {
		t.Fatal(err)
	}
	runningGoblinOn(t, h, "on-one", "one")
	runningGoblinOn(t, h, "on-two", "two")
	reset := now.Add(time.Hour)

	// Act
	allowancePass(t, handler.Service, &fleetWakes{}, accountsReport(map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 60}, reset), now)

	// Assert
	calls := awaitDispatch(t, handler.Service, spawner, 1)
	if len(calls) != 1 || !strings.Contains(strings.Join(calls[0], " "), "on-one") {
		t.Fatalf("dispatches = %v, want only the goblin on account one paused", calls)
	}
	entries, _, err := afk.Entries(h.State, "")
	if err != nil {
		t.Fatal(err)
	}
	if pauses := afk.Pauses(entries); len(pauses) != 1 || !strings.Contains(pauses[0].Evidence, "claude:one's weekly allowance is at its 5 percent floor") {
		t.Fatalf("logged pauses = %+v, want account one's floor named", pauses)
	}
	if records := fleetWakeRecords(t, h, "allowance"); len(records) != 1 || records[0].Key != "claude:one" || !strings.Contains(records[0].Detail, "on-one") {
		t.Fatalf("allowance wakes = %+v, want one for account one's week naming its goblin", records)
	}
}

// A start naming claude waits only once every Claude account is at its
// floor, and on the environment's sign-in where the home names none or its
// config/fleet.json cannot be read.
func TestANewClaudeGoblinWaitsOnlyOnceEveryClaudeAccountIsAtItsFloor(t *testing.T) {
	for _, test := range []struct {
		name          string
		accounts      []string
		isUnreadable  bool
		used          map[string]float64
		isHeld        bool
		isAccountHeld bool
	}{
		{name: "one account at its floor", accounts: []string{"one", "two"}, used: map[string]float64{"claude": 99, "claude:one": 96, "claude:two": 60}, isAccountHeld: true},
		{name: "every account at its floor", accounts: []string{"one", "two"}, used: map[string]float64{"claude": 10, "claude:one": 96, "claude:two": 97}, isHeld: true, isAccountHeld: true},
		{name: "no account named waits on the environment's sign-in", used: map[string]float64{"claude": 96, "claude:one": 10}, isHeld: true},
		{name: "no account named starts on the environment's sign-in", used: map[string]float64{"claude": 10, "claude:one": 96}, isAccountHeld: true},
		{name: "a config/fleet.json that cannot be read waits on the environment's sign-in", accounts: []string{"one", "two"}, isUnreadable: true, used: map[string]float64{"claude": 96, "claude:one": 10, "claude:two": 10}, isHeld: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, h := fleetService(t)
			writeClaudeAccounts(t, h.Root, test.accounts...)
			now := time.Now().UTC().Truncate(time.Second)
			watched := &fleetWakes{}
			allowancePass(t, s, watched, accountsReport(test.used, now.Add(time.Hour)), now)
			if test.isUnreadable {
				writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"claude_accounts":"one"}`)
			}

			// Act
			isHeld := startHeldByAllowance(h, startPlan{harness: "claude"}, watched, nil, now)
			isCodexHeld := startHeldByAllowance(h, startPlan{harness: "codex"}, watched, nil, now)
			isAccountHeld := allowanceBlocked(watched, quota.Allowance("claude", "one"), "", now)

			// Assert
			if isHeld != test.isHeld || isCodexHeld || isAccountHeld != test.isAccountHeld {
				t.Fatalf("claude held %v, codex held %v, account one held %v; want %v, false, %v", isHeld, isCodexHeld, isAccountHeld, test.isHeld, test.isAccountHeld)
			}
		})
	}
}

func TestTheBoardShowsADialForEachClaudeAccountAGoblinRunsOn(t *testing.T) {
	// Arrange
	s, _ := fleetService(t)
	now := time.Now().UTC().Truncate(time.Second)
	report := accountsReport(map[string]float64{"claude": 20, "claude:one": 96, "claude:two": 60}, now.Add(time.Hour))
	for allowance, reading := range report.Providers {
		reading.Status, reading.Source, reading.RefreshedAt = "fresh", "oauth", now
		report.Providers[allowance] = reading
	}
	report.GeneratedAt = now
	live := RuntimeEvidence{State: "busy", At: now}
	tasks := []Task{
		{ID: "on-one", Harness: "claude", Account: "one", Generation: "g1", Runtime: live},
		{ID: "on-two", Harness: "claude", Account: "two", Generation: "g1", Runtime: live},
		{ID: "also-on-two", Harness: "claude", Account: "two", Generation: "g1", Runtime: live},
	}

	// Act
	allowancePass(t, s, &fleetWakes{}, report, now)
	s.keepSubscriptionReadings(report, "")
	usage := s.subscriptionUsage(ceoState{registered: true, harness: "claude"}, Snapshot{At: now, Tasks: tasks})

	// Assert
	var dials []string
	for _, dial := range usage {
		left := "unread"
		if dial.PercentRemaining != nil {
			left = fmt.Sprint(*dial.PercentRemaining)
		}
		floor := "none"
		if dial.FloorPercent != nil {
			floor = fmt.Sprint(*dial.FloorPercent)
		}
		dials = append(dials, dial.Provider+"/"+dial.Account+"="+left+" floor "+floor)
	}
	if got, want := strings.Join(dials, ", "), "claude/=80 floor 5, claude/one=4 floor 5, claude/two=40 floor 5"; got != want {
		t.Fatalf("dials %s, want %s", got, want)
	}
}

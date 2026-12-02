package supervisor

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/openrouter"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// lastResortTable routes scout work to Claude and, once no other lane can
// take it, to a Pi lane over OpenRouter, which build work never reaches.
const lastResortTable = `{"rules":[],"default_lane":"build","lanes":{
	"build":{"harness":"claude","model":"claude-opus-5-5","effort":"high"},
	"scout":{"harness":"claude","model":"claude-opus-5-5","effort":"medium"},
	"requested-pi":{"harness":"pi","model":"stand-in/model","effort":"medium"}},
	"last_resort":{"lane":"requested-pi","for":["scout"]}}`

// cappedFleet is a config/fleet.json that sets the OpenRouter cap and names
// a Claude account, each with its own folder, for each name given.
func cappedFleet(t *testing.T, names ...string) string {
	t.Helper()
	settings := fleetconfig.Settings{OpenRouterCap: &fleetconfig.OpenRouterCap{MonthlyUSD: 20, TaskUSD: 2}}
	for _, name := range names {
		settings.ClaudeAccounts = append(settings.ClaudeAccounts, fleetconfig.ClaudeAccount{Name: name, Folder: filepath.Join(t.TempDir(), name)})
	}
	data, err := json.Marshal(map[string]any{"openrouter_cap": settings.OpenRouterCap, "claude_accounts": settings.ClaudeAccounts})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// openRouterOffers are the queued wakes that offer OpenRouter once every
// Claude account is spent.
func openRouterOffers(t *testing.T, stateDir string) []wake.Record {
	t.Helper()
	records, err := wake.Pending(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	var offers []wake.Record
	for _, record := range records {
		if strings.HasPrefix(record.Detail, "claude_spent:") {
			offers = append(offers, record)
		}
	}
	return offers
}

func TestEveryClaudeAccountSpentOffersOpenRouterOnce(t *testing.T) {
	const flooredAtZero = `{"openrouter_cap":{"monthly_usd":20,"task_usd":2},"weekly_floor_percent":{"claude":0}}`
	for _, test := range []struct {
		name            string
		accounts        []string
		isCapped        bool
		fleet           string
		hasNoLastResort bool
		isSessionSpent  bool
		used            map[string]float64
		wantChoice      string
	}{
		{name: "the environment's sign-in spent", isCapped: true, used: map[string]float64{"claude": 97}, wantChoice: "Go on with OpenRouter up to the $20.00 monthly cap"},
		{name: "no cap set yet", used: map[string]float64{"claude": 97}, wantChoice: "Set a monthly OpenRouter cap and go on"},
		{name: "every account spent", accounts: []string{"one", "two"}, isCapped: true, used: map[string]float64{"claude": 10, "claude:one": 97, "claude:two": 98}, wantChoice: "Go on with OpenRouter"},
		{name: "one account with week left", accounts: []string{"one", "two"}, isCapped: true, used: map[string]float64{"claude:one": 97, "claude:two": 50}},
		{name: "Claude with week left", isCapped: true, used: map[string]float64{"claude": 50}},
		{name: "no last resort lane", isCapped: true, hasNoLastResort: true, used: map[string]float64{"claude": 97}},
		{name: "the five-hour session spent with week left", isCapped: true, isSessionSpent: true},
		{name: "a floor of 0 and the week used up", fleet: flooredAtZero, used: map[string]float64{"claude": 100}, wantChoice: "Go on with OpenRouter up to the $20.00 monthly cap"},
		{name: "a floor of 0 with a sliver of week left", fleet: flooredAtZero, used: map[string]float64{"claude": 99}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, h := fleetService(t)
			table := lastResortTable
			if test.hasNoLastResort {
				table = strings.Replace(table, `,
	"last_resort":{"lane":"requested-pi","for":["scout"]}`, "", 1)
			}
			writeFile(t, filepath.Join(h.Data, "routing.json"), table)
			fleet := cappedFleet(t, test.accounts...)
			if !test.isCapped {
				fleet = `{}`
			}
			writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), cmp.Or(test.fleet, fleet))
			now := time.Now().UTC().Truncate(time.Second)
			report := accountsReport(test.used, now.Add(time.Hour))
			if test.isSessionSpent {
				report.Providers["claude"] = quota.Provider{Known: true, Windows: []quota.Window{
					{ID: "five_hour", Kind: "session", WindowSeconds: 18000, PercentUsed: 100, ResetsAt: now.Add(time.Hour)},
					{ID: "seven_day", Kind: "weekly", WindowSeconds: 604800, PercentUsed: 26, ResetsAt: now.Add(5 * 24 * time.Hour)},
				}, Scopes: map[string]quota.Scope{"all_models": {Name: "all_models", Known: true, BoundedBy: []string{"five_hour", "seven_day"}}}}
			}

			// Act, twice, as two fleet readings of one set of resets do
			allowancePass(t, s, &fleetWakes{}, report, now)
			allowancePass(t, s, &fleetWakes{}, report, now.Add(time.Minute))

			// Assert
			offers := openRouterOffers(t, h.State)
			if test.wantChoice == "" {
				if len(offers) != 0 {
					t.Fatalf("offers = %+v, want none", offers)
				}
				return
			}
			if len(offers) != 1 {
				t.Fatalf("offers = %+v, want one in two readings", offers)
			}
			for _, want := range []string{test.wantChoice, `"Send build work there too"`, `"Wait for the resets"`, "requested-pi lane (pi stand-in/model) takes scout work"} {
				if !strings.Contains(offers[0].Detail, want) {
					t.Errorf("offer %q lacks %q", offers[0].Detail, want)
				}
			}
		})
	}
}

func TestAScoutStartWaitsWhileOpenRouterIsPastItsCap(t *testing.T) {
	for _, test := range []struct {
		name, kind string
		isCapped   bool
		hasNoTable bool
		claudeUsed float64
		monthUSD   float64
		isHeld     bool
	}{
		{name: "Claude spent and the month under its cap", kind: "scout", isCapped: true, claudeUsed: 97, monthUSD: 5},
		{name: "Claude spent and the month at its cap", kind: "scout", isCapped: true, claudeUsed: 97, monthUSD: 20, isHeld: true},
		{name: "Claude spent and no cap set", kind: "scout", claudeUsed: 97, monthUSD: 5, isHeld: true},
		{name: "Claude spent and build work", kind: "ship", isCapped: true, claudeUsed: 97, monthUSD: 5, isHeld: true},
		{name: "Claude with week left past the cap", kind: "scout", isCapped: true, claudeUsed: 50, monthUSD: 20},
		{name: "no lane table and no cap", kind: "scout", hasNoTable: true, claudeUsed: 50, monthUSD: 20},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, h := fleetService(t)
			if !test.hasNoTable {
				writeFile(t, filepath.Join(h.Data, "routing.json"), lastResortTable)
			}
			fleet := cappedFleet(t)
			if !test.isCapped {
				fleet = `{}`
			}
			writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), fleet)
			brief := filepath.Join(t.TempDir(), "brief.md")
			writeFile(t, brief, "kind: "+test.kind+"\n\n## Task\n\nFind why the card is red.\n")
			now := time.Now().UTC().Truncate(time.Second)
			watched := &fleetWakes{}
			allowancePass(t, s, watched, accountsReport(map[string]float64{"claude": test.claudeUsed}, now.Add(time.Hour)), now)
			readSpend := func(string) openrouter.Reading {
				month := test.monthUSD
				return openrouter.Reading{Status: openrouter.StatusAvailable, MonthUSD: &month}
			}

			// Act
			isHeld := startHeldByAllowance(h, startPlan{id: "scout-task", brief: brief}, watched, readSpend, now)

			// Assert
			if isHeld != test.isHeld {
				t.Fatalf("held = %v, want %v", isHeld, test.isHeld)
			}
		})
	}
}

// The scheduler reads the key's spend through the home's own reader: with
// Claude at its weekly floor, a queued scout starts over OpenRouter under the
// $20 cap and waits once the month reaches it.
func TestTheSchedulerStartsAQueuedScoutOverOpenRouterOnlyUnderItsCap(t *testing.T) {
	for _, test := range []struct {
		name        string
		monthUSD    float64
		shouldStart bool
	}{
		{name: "the month under its cap", monthUSD: 5, shouldStart: true},
		{name: "the month at its cap", monthUSD: 20},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 8*gigabyte, spawner)
			queueBriefedTask(t, h, "- **next-task** - Ship it", strings.Replace(plainBrief, "mode: no-mistakes", "kind: scout\nmode: no-mistakes", 1))
			writeFile(t, filepath.Join(h.Data, "routing.json"), lastResortTable)
			writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), cappedFleet(t))
			now := time.Now().UTC()
			report := weekReport("claude", 97, now.Add(time.Hour))
			handler.Service.Options.Quota = func(context.Context) (quota.Report, string) { return report, "" }
			handler.Service.Options.KeySpend = func(context.Context, openrouter.Source) openrouter.Reading {
				month := test.monthUSD
				return openrouter.Reading{Status: openrouter.StatusAvailable, MonthUSD: &month}
			}

			// Act
			if err := handler.Service.checkFleet(t.Context(), now); err != nil {
				t.Fatal(err)
			}

			// Assert
			if !test.shouldStart {
				if calls := awaitRecorded(t, spawner, 1); len(calls) != 0 {
					t.Fatalf("started past the OpenRouter cap: %v", calls)
				}
				return
			}
			if calls := awaitDispatch(t, handler.Service, spawner, 1); calls[0][0] != "spawn" || calls[0][1] != "next-task" {
				t.Fatalf("dispatches=%v, want next-task spawned", calls)
			}
		})
	}
}

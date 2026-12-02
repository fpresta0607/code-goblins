package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/openrouter"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/routing"
)

// lastResortTable routes scout work to Claude and, once no other lane can
// take it, to a Pi lane over OpenRouter, which build work never reaches.
const lastResortTable = `{"rules":[],"default_lane":"build","lanes":{
	"build":{"harness":"claude","model":"claude-opus-5-5","effort":"high"},
	"scout":{"harness":"claude","model":"claude-opus-5-5","effort":"medium"},
	"requested-pi":{"harness":"pi","model":"stand-in/model","effort":"medium"}},
	"last_resort":{"lane":"requested-pi","for":["scout"]}}`

// cappedFleet is a config/fleet.json that caps OpenRouter at $20 a month and
// $2 a task.
const cappedFleet = `{"openrouter_cap":{"monthly_usd":20,"task_usd":2}}`

// briefOfKind is briefWith of the brief kind given.
func briefOfKind(t *testing.T, kind, task string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "brief.md")
	body := strings.ReplaceAll(strings.ReplaceAll(completedCommandBrief, "do the work", task), "mode: no-mistakes", "kind: "+kind+"\nmode: no-mistakes")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// monthSpend is an OpenRouter reading of a key that spent dollars this month.
func monthSpend(dollars float64) openrouter.Reading {
	return openrouter.Reading{Status: openrouter.StatusAvailable, MonthUSD: &dollars}
}

func TestSpawnSendsScoutWorkOverOpenRouterOnlyOnceClaudeIsSpentAndUnderTheCap(t *testing.T) {
	for _, test := range []struct {
		name, fleet, kind string
		claudeLeft        float64
		spend             openrouter.Reading
		wantHarness       string
		wantRefusal       string
	}{
		{name: "Claude spent and the month under its cap", fleet: cappedFleet, kind: "scout", claudeLeft: 3, spend: monthSpend(5), wantHarness: "pi"},
		{name: "Claude has week left", fleet: cappedFleet, kind: "scout", claudeLeft: 40, spend: monthSpend(5), wantHarness: "claude"},
		{name: "no cap set", fleet: `{}`, kind: "scout", claudeLeft: 3, spend: monthSpend(5), wantRefusal: "off until goblins openrouter-cap sets its monthly cap"},
		{name: "the month at its cap", fleet: cappedFleet, kind: "scout", claudeLeft: 3, spend: monthSpend(20), wantRefusal: "OpenRouter spent $20.00 this month, at its $20.00 monthly cap"},
		{name: "the spend unreadable", fleet: cappedFleet, kind: "scout", claudeLeft: 3, spend: openrouter.Reading{Status: "unavailable", Detail: "no key"}, wantRefusal: "OpenRouter's spend this month cannot be read: no key"},
		{name: "build work never goes there", fleet: cappedFleet, kind: "ship", claudeLeft: 3, spend: monthSpend(5), wantRefusal: "claude at its 5 percent weekly allowance floor"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h, deps := routedRuntime(t, lastResortTable)
			writeTestFile(t, filepath.Join(h.Root, "config", "fleet.json"), test.fleet)
			now := time.Now().UTC().Truncate(time.Second)
			report := claudeWeeks(t, now, map[string]float64{"claude": test.claudeLeft})
			deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
			deps.now = func() time.Time { return now }
			deps.keySpend = func(context.Context, openrouter.Source) openrouter.Reading { return test.spend }
			got := captureSpawn(&deps, "spawned scout-task")
			args := []string{"spawn", "scout-task", "--project", `C:\project`, "--brief", briefOfKind(t, test.kind, "Find why the card is red.")}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(args, &stdout, &stderr, deps)

			// Assert
			if test.wantRefusal != "" {
				if exit != 1 || got.ID != "" || !strings.Contains(stderr.String(), test.wantRefusal) {
					t.Fatalf("exit %d, spawn %q on %q, stderr %q; want it refused naming %q", exit, got.ID, got.Harness, stderr.String(), test.wantRefusal)
				}
				return
			}
			if exit != 0 || string(got.Harness) != test.wantHarness {
				t.Fatalf("exit %d, harness %q, stderr %q; want it started on %s", exit, got.Harness, stderr.String(), test.wantHarness)
			}
			if test.wantHarness == "pi" && (got.RouteLane != "requested-pi" || got.RouteReason != "OpenRouter, because no other lane could take scout work") {
				t.Errorf("lane %q, reason %q; want the Pi lane as scout's fallback", got.RouteLane, got.RouteReason)
			}
		})
	}
}

// goblins route previews the lane a spawn would take, so with Claude at its
// weekly floor it reads the same OpenRouter cap.
func TestRunRouteTakesTheOpenRouterLaneOnlyUnderTheCap(t *testing.T) {
	for _, test := range []struct {
		name        string
		monthUSD    float64
		wantLane    string
		wantRefusal string
	}{
		{name: "the month under its cap", monthUSD: 5, wantLane: "requested-pi"},
		{name: "the month at its cap", monthUSD: 20, wantRefusal: "OpenRouter spent $20.00 this month, at its $20.00 monthly cap"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h, deps := routedRuntime(t, lastResortTable)
			writeTestFile(t, filepath.Join(h.Root, "config", "fleet.json"), cappedFleet)
			now := time.Now().UTC().Truncate(time.Second)
			report := claudeWeeks(t, now, map[string]float64{"claude": 3})
			deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
			deps.now = func() time.Time { return now }
			deps.keySpend = func(context.Context, openrouter.Source) openrouter.Reading { return monthSpend(test.monthUSD) }
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"route", "--project", `C:\project`, "kind: scout\n\nFind why the card is red."}, &stdout, &stderr, deps)

			// Assert
			if test.wantRefusal != "" {
				if exit != 1 || !strings.Contains(stderr.String(), test.wantRefusal) {
					t.Fatalf("exit %d, stdout %s, stderr %q; want it refused naming %q", exit, stdout.String(), stderr.String(), test.wantRefusal)
				}
				return
			}
			var preview struct{ Lane routing.ExecutionLane }
			if exit != 0 || json.Unmarshal(stdout.Bytes(), &preview) != nil || preview.Lane.Name != test.wantLane || preview.Lane.Harness != "pi" {
				t.Fatalf("exit %d, stdout %s, stderr %q; want the %s lane on pi", exit, stdout.String(), stderr.String(), test.wantLane)
			}
		})
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/quota"
)

// claudeLaneTable routes every brief to Claude Opus.
const claudeLaneTable = `{"rules":[],"default_lane":"build","lanes":{"build":{"harness":"claude","model":"claude-opus-5-5","effort":"high"}}}`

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
	writeTestFile(t, filepath.Join(root, "config", "fleet.json"), string(data))
}

// claudeWeeks is a quota reading in which each Claude allowance, the
// environment's own as "claude" and an account's as quota.Allowance names it,
// has the percent of its week left that weeks gives it, or asks to sign in
// again where that is negative, and each allowance exhausted names has a
// window used up now.
func claudeWeeks(t *testing.T, now time.Time, weeks map[string]float64, exhausted ...string) quota.Report {
	t.Helper()
	report := quota.Report{GeneratedAt: now, Providers: map[string]quota.Provider{}}
	for allowance, left := range weeks {
		runway := ""
		if slices.Contains(exhausted, allowance) {
			runway = "exhausted_now"
		}
		data := fmt.Sprintf(`{"generatedAt":%q,"providers":[{"provider":"claude","source":"oauth","state":{"status":"fresh","refreshedAt":%q,"stale":false},
			"windows":[{"id":"seven_day","kind":"weekly","windowSeconds":604800,"percentUsed":%v,"resetsAt":%q}],
			"quotaSemantics":{"status":"known","effectiveAvailability":[{"scope":"all_models","status":"known",
				"effectivePercentRemaining":%v,"boundedBy":["seven_day"],"runway":{"status":%q,"limitingWindowId":"seven_day"}}]}}]}`,
			now.Format(time.RFC3339), now.Format(time.RFC3339), 100-left, now.Add(72*time.Hour).Format(time.RFC3339), left, runway)
		reading, err := quota.Parse([]byte(data), now)
		if err != nil {
			t.Fatal(err)
		}
		provider := reading.Providers["claude"]
		if left < 0 {
			provider.Status = "auth_required"
		}
		report.Providers[allowance] = provider
	}
	return report
}

// An explicit --harness claude that finds no account it may start on now
// wins over a window used up, as it does on the environment's sign-in, and
// names the quota of the account it starts on.
func TestSpawnStartsAClaudeGoblinOnTheAccountWithTheMostWeekLeftAboveItsFloor(t *testing.T) {
	both := []string{"one", "two"}
	for _, test := range []struct {
		name               string
		accounts           []string
		weeks              map[string]float64
		exhausted          []string
		want, wantExplicit string
		wantNote           string
		isExplicitOnly     bool
	}{
		{name: "account one at its floor and account two at 40 percent", accounts: both, weeks: map[string]float64{"claude:one": 4, "claude:two": 40}, want: "two", wantExplicit: "two"},
		{name: "the most week left wins", accounts: both, weeks: map[string]float64{"claude:one": 60, "claude:two": 40}, want: "one", wantExplicit: "one"},
		{name: "an account Claude asks to sign in again is passed over", accounts: both, weeks: map[string]float64{"claude:one": -1, "claude:two": 40}, want: "two", wantExplicit: "two"},
		{name: "an account whose week is unread starts only once no read one can", accounts: both, weeks: map[string]float64{"claude:two": 40}, want: "two", wantExplicit: "two"},
		{name: "a window used up passes an account over", accounts: both, weeks: map[string]float64{"claude": 90, "claude:one": 60, "claude:two": 40}, exhausted: []string{"claude", "claude:one"}, want: "two", wantExplicit: "two"},
		{name: "every window used up starts an explicit harness on the most week left", accounts: both, weeks: map[string]float64{"claude": 90, "claude:one": 60, "claude:two": 40}, exhausted: []string{"claude", "claude:one", "claude:two"}, wantExplicit: "one", wantNote: " quota=claude:one all_models exhausted_now", isExplicitOnly: true},
		{name: "with no account named a goblin starts on the environment's sign-in", weeks: map[string]float64{"claude": 40}},
	} {
		for _, isExplicit := range []bool{false, true} {
			if test.isExplicitOnly && !isExplicit {
				continue
			}
			t.Run(fmt.Sprintf("%s explicit %v", test.name, isExplicit), func(t *testing.T) {
				// Arrange
				h, deps := routedRuntime(t, claudeLaneTable)
				writeClaudeAccounts(t, h.Root, test.accounts...)
				now := time.Now().UTC().Truncate(time.Second)
				report := claudeWeeks(t, now, test.weeks, test.exhausted...)
				deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
				deps.now = func() time.Time { return now }
				got := captureSpawn(&deps, "spawned account-task")
				args := []string{"spawn", "account-task", "--project", `C:\project`, "--brief", briefWith(t, "Repair the account pick.")}
				want := test.want
				if isExplicit {
					args = append(args, "--harness", "claude", "--model", "claude-opus-5-5")
					want = test.wantExplicit
				}
				var stdout, stderr bytes.Buffer

				// Act
				exit := runWithRuntime(args, &stdout, &stderr, deps)

				// Assert
				if exit != 0 || got.ID != "account-task" || got.Account != want {
					t.Fatalf("exit %d, account %q, stderr %q; want it started on %q", exit, got.Account, stderr.String(), want)
				}
				if isNamed := strings.Contains(stdout.String(), " account="+want+"\n"); isNamed != (want != "") {
					t.Errorf("stdout %q, want the route to name account %q only when one is named", stdout.String(), want)
				}
				if isExplicit && !strings.Contains(stdout.String(), test.wantNote) {
					t.Errorf("stdout %q, want the route to note %q", stdout.String(), test.wantNote)
				}
			})
		}
	}
}

func TestSpawnRefusesAClaudeGoblinWhileEveryAccountIsAtItsFloorOrSignedOut(t *testing.T) {
	for _, test := range []struct {
		name      string
		weeks     map[string]float64
		wantNotes []string
	}{
		{name: "every account at its floor", weeks: map[string]float64{"claude": 90, "claude:one": 3, "claude:two": 5}, wantNotes: []string{"claude:one at its 5 percent weekly allowance floor", "claude:two at its 5 percent weekly allowance floor"}},
		{name: "one account signed out and the other at its floor", weeks: map[string]float64{"claude": 90, "claude:one": -1, "claude:two": 5}, wantNotes: []string{"claude:one is not signed in", "claude:two at its 5 percent weekly allowance floor"}},
	} {
		for _, isExplicit := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s explicit %v", test.name, isExplicit), func(t *testing.T) {
				// Arrange
				h, deps := routedRuntime(t, claudeLaneTable)
				writeClaudeAccounts(t, h.Root, "one", "two")
				now := time.Now().UTC().Truncate(time.Second)
				report := claudeWeeks(t, now, test.weeks)
				deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
				deps.now = func() time.Time { return now }
				got := captureSpawn(&deps, "spawned account-task")
				args := []string{"spawn", "account-task", "--project", `C:\project`, "--brief", briefWith(t, "Repair the account pick.")}
				if isExplicit {
					args = append(args, "--harness", "claude", "--model", "claude-opus-5-5")
				}
				var stdout, stderr bytes.Buffer

				// Act
				exit := runWithRuntime(args, &stdout, &stderr, deps)

				// Assert
				if exit != 1 || got.ID != "" || !strings.Contains(stderr.String(), test.wantNotes[0]) || !strings.Contains(stderr.String(), test.wantNotes[1]) {
					t.Fatalf("exit %d, spawn %+v, stderr %q; want it refused naming %q", exit, *got, stderr.String(), test.wantNotes)
				}
			})
		}
	}
}

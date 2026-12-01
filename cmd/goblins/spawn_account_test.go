package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/quota"
)

// claudeLaneTable routes every brief to Claude Opus.
const claudeLaneTable = `{"rules":[],"default_lane":"build","lanes":{"build":{"harness":"claude","model":"claude-opus-5-5","effort":"high"}}}`

// claudeWeeks is a quota reading in which each Claude allowance, the
// environment's own as "claude" and an account's as quota.Allowance names it,
// has the percent of its week left that weeks gives it, or asks to sign in
// again where that is negative.
func claudeWeeks(t *testing.T, now time.Time, weeks map[string]float64) quota.Report {
	t.Helper()
	report := quota.Report{GeneratedAt: now, Providers: map[string]quota.Provider{}}
	for allowance, left := range weeks {
		data := fmt.Sprintf(`{"generatedAt":%q,"providers":[{"provider":"claude","source":"oauth","state":{"status":"fresh","refreshedAt":%q,"stale":false},
			"windows":[{"id":"seven_day","kind":"weekly","windowSeconds":604800,"percentUsed":%v,"resetsAt":%q}],
			"quotaSemantics":{"status":"known","effectiveAvailability":[{"scope":"all_models","status":"known",
				"effectivePercentRemaining":%v,"boundedBy":["seven_day"],"runway":{"limitingWindowId":"seven_day"}}]}}]}`,
			now.Format(time.RFC3339), now.Format(time.RFC3339), 100-left, now.Add(72*time.Hour).Format(time.RFC3339), left)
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

func TestSpawnStartsAClaudeGoblinOnTheAccountWithTheMostWeekLeftAboveItsFloor(t *testing.T) {
	const accounts = `{"claude_accounts":[{"name":"one","folder":"C:\\accounts\\one"},{"name":"two","folder":"C:\\accounts\\two"}]}`
	for _, isExplicit := range []bool{false, true} {
		for _, test := range []struct {
			name, fleet, want string
			weeks             map[string]float64
		}{
			{"account one at its floor and account two at 40 percent", accounts, "two", map[string]float64{"claude:one": 4, "claude:two": 40}},
			{"the most week left wins", accounts, "one", map[string]float64{"claude:one": 60, "claude:two": 40}},
			{"an account Claude asks to sign in again is passed over", accounts, "two", map[string]float64{"claude:one": -1, "claude:two": 40}},
			{"an account whose week is unread starts only once no read one can", accounts, "two", map[string]float64{"claude:two": 40}},
			{"with no account named a goblin starts on the environment's sign-in", `{}`, "", map[string]float64{"claude": 40}},
		} {
			t.Run(fmt.Sprintf("%s explicit %v", test.name, isExplicit), func(t *testing.T) {
				// Arrange
				h, deps := routedRuntime(t, claudeLaneTable)
				writeTestFile(t, filepath.Join(h.Root, "config", "fleet.json"), test.fleet)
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
				if exit != 0 || got.ID != "account-task" || got.Account != test.want {
					t.Fatalf("exit %d, account %q, stderr %q; want it started on %q", exit, got.Account, stderr.String(), test.want)
				}
				if isNamed := strings.Contains(stdout.String(), " account="+test.want+"\n"); isNamed != (test.want != "") {
					t.Errorf("stdout %q, want the route to name account %q only when one is named", stdout.String(), test.want)
				}
			})
		}
	}
}

func TestSpawnRefusesAClaudeGoblinWhileEveryAccountIsAtItsFloor(t *testing.T) {
	for _, isExplicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit %v", isExplicit), func(t *testing.T) {
			// Arrange
			h, deps := routedRuntime(t, claudeLaneTable)
			writeTestFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"claude_accounts":[{"name":"one","folder":"C:\\accounts\\one"},{"name":"two","folder":"C:\\accounts\\two"}]}`)
			now := time.Now().UTC().Truncate(time.Second)
			report := claudeWeeks(t, now, map[string]float64{"claude": 90, "claude:one": 3, "claude:two": 5})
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
			if exit != 1 || got.ID != "" || !strings.Contains(stderr.String(), "claude:one at its 5 percent weekly allowance floor") || !strings.Contains(stderr.String(), "claude:two at its 5 percent weekly allowance floor") {
				t.Fatalf("exit %d, spawn %+v, stderr %q; want it refused naming each account at its floor", exit, *got, stderr.String())
			}
		})
	}
}

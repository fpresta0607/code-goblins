package cloudplace

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/handoff"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/tickets"
)

func TestClaudePreflightRequiresEvidenceForTheSelectedAccountAndRepository(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	packet := fullPacket()
	for _, test := range []struct {
		name, allowance, plan, accessAccount, accessRepository, accessTask, refusal string
		age                                                                         time.Duration
		isApproved, hasAccess, hasUnsafePacket                                      bool
	}{
		{name: "approved", allowance: "claude:work", plan: "max", accessAccount: "work", accessRepository: "owner/demo", accessTask: "dark-mode", isApproved: true, hasAccess: true},
		{name: "missing plan", allowance: "claude:work", refusal: "subscription plan"},
		{name: "stale reading", allowance: "claude:work", plan: "max", age: 2 * quota.MaxAge, refusal: "fresh allowance"},
		{name: "plan for another account", allowance: "claude:other", plan: "max", refusal: "fresh allowance"},
		{name: "unsupported plan", allowance: "claude:work", plan: "free", refusal: "subscription plan"},
		{name: "wrong connection", allowance: "claude:work", plan: "max", accessAccount: "other", accessRepository: "owner/demo", accessTask: "dark-mode", isApproved: true, hasAccess: true, refusal: "different task, account or repository"},
		{name: "wrong repository", allowance: "claude:work", plan: "max", accessAccount: "work", accessRepository: "owner/other", accessTask: "dark-mode", isApproved: true, hasAccess: true, refusal: "different task, account or repository"},
		{name: "wrong task", allowance: "claude:work", plan: "max", accessAccount: "work", accessRepository: "owner/demo", accessTask: "other-task", isApproved: true, hasAccess: true, refusal: "different task, account or repository"},
		{name: "unapproved", allowance: "claude:work", plan: "max", accessAccount: "work", accessRepository: "owner/demo", accessTask: "dark-mode", hasAccess: true, refusal: "approval"},
		{name: "repository inaccessible", allowance: "claude:work", plan: "max", accessAccount: "work", accessRepository: "owner/demo", accessTask: "dark-mode", isApproved: true, refusal: "GitHub access"},
		{name: "unscreened packet", allowance: "claude:work", plan: "max", accessAccount: "work", accessRepository: "owner/demo", accessTask: "dark-mode", isApproved: true, hasAccess: true, hasUnsafePacket: true, refusal: "credential value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			report, err := quota.Parse(claudePreflightReading(now, now.Add(-test.age), test.plan), now)
			if err != nil {
				t.Fatal(err)
			}
			report.Providers = map[string]quota.Provider{test.allowance: report.Providers["claude"]}
			startPacket := packet
			const credential = "fixture-credential-for-screening"
			if test.hasUnsafePacket {
				startPacket.Commands = []handoff.Command{{Text: "tool " + credential}}
			}
			provider := func(_ context.Context, request ClaudeAccessRequest) (ClaudeAccess, error) {
				if request.Account != "work" || request.Repository != packet.Repository || request.Task != packet.Task {
					t.Errorf("provider read requested for %+v", request)
				}
				return ClaudeAccess{ClaudeAccessRequest: ClaudeAccessRequest{Task: test.accessTask, Account: test.accessAccount, Repository: test.accessRepository}, IsApproved: test.isApproved, HasRepositoryAccess: test.hasAccess}, nil
			}
			screen := func(context.Context, string) (tickets.Screen, error) {
				return tickets.Screen{Secrets: []string{credential}}, nil
			}
			text, err := PreflightClaude(context.Background(), startPacket, "work", report, now, screen, provider)
			if test.refusal == "" {
				if err != nil || text != packet.Text() {
					t.Fatalf("approved preflight returned %q, %v", text, err)
				}
			} else if text != "" || err == nil || !strings.Contains(err.Error(), test.refusal) || strings.Contains(err.Error(), credential) {
				t.Fatalf("preflight returned packet=%t, error=%v, want %q", text != "", err, test.refusal)
			}
		})
	}
}

func claudePreflightReading(generated, refreshed time.Time, plan string) []byte {
	return []byte(`{"generatedAt":"` + generated.Format(time.RFC3339) + `","providers":[{"provider":"claude","source":"oauth","plan":"` + plan + `","state":{"status":"fresh","refreshedAt":"` + refreshed.Format(time.RFC3339) + `"},"windows":[{"id":"seven_day","percentUsed":20}],"quotaSemantics":{"status":"known"}}]}`)
}

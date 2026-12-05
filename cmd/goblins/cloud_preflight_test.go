package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/spawn"
)

func TestSpawnWaitsForCloudEvidenceBeforeStartingLocally(t *testing.T) {
	h, deps := routedRuntime(t, shippedRoutingJSON(t))
	placedProject(t, h, &deps, fleetlink.ClaudeCloud, plainManifest, nil)
	deps.quota = nil
	deps.spawn = func(context.Context, home.Home, spawn.Request) (spawn.Result, error) {
		t.Error("cloud start fell through to local spawn")
		return spawn.Result{}, nil
	}
	checkout := filepath.Join(t.TempDir(), "project")
	brief := briefFile(t)
	writeTestFile(t, brief, strings.Replace(completedCommandBrief, "do the work", "Fix https://github.com/owner/demo/issues/12", 1))
	var stdout, stderr bytes.Buffer
	exit := runWithRuntime([]string{"spawn", "cloud-task", "--project", checkout, "--brief", brief}, &stdout, &stderr, deps)
	if exit != 1 || !strings.Contains(stderr.String(), "allowance cannot be read") {
		t.Fatalf("exit %d, stdout %q, stderr %q", exit, stdout.String(), stderr.String())
	}
}

func TestCloudStartPreflightPassesOnlyTheSelectedClaudeAccountToApproval(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h, deps := routedRuntime(t, shippedRoutingJSON(t))
	placedProject(t, h, &deps, fleetlink.ClaudeCloud, plainManifest, nil)
	writeClaudeAccounts(t, h.Root, "one", "two")
	report := claudeWeeks(t, now, map[string]float64{"claude:one": 60, "claude:two": 80})
	selected := report.Providers["claude:two"]
	selected.Plan = "max"
	report.Providers["claude:two"] = selected
	deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
	deps.now = func() time.Time { return now }
	calls := 0
	deps.claudeCloudAccess = func(_ context.Context, request cloudplace.ClaudeAccessRequest) (cloudplace.ClaudeAccess, error) {
		calls++
		if request.Task != "cloud-task" || request.Account != "two" || request.Repository != "owner/demo" {
			t.Errorf("authorization read for %+v", request)
		}
		return cloudplace.ClaudeAccess{ClaudeAccessRequest: request, HasRepositoryAccess: true}, nil
	}
	brief := strings.Replace(completedCommandBrief, "do the work", "Fix https://github.com/owner/demo/issues/12", 1)
	staysHere, err := cloudStartPreflight(t.Context(), h, "cloud-task", filepath.Join(t.TempDir(), "project"), brief, deps)
	if staysHere || err == nil || !strings.Contains(err.Error(), "waiting for approval") || calls != 1 {
		t.Fatalf("preflight returned stays here=%t, err=%v, with %d authorization reads", staysHere, err, calls)
	}
}

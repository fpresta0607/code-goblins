package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/spawn"
)

// shippedRoutingJSON is the lane table that ships in data/routing.json, so a
// routed spawn is tested against the table the fleet actually runs.
func shippedRoutingJSON(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "data", "routing.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func routedRuntime(t *testing.T, routingJSON string) (home.Home, commandRuntime) {
	t.Helper()
	h := testHome(t)
	if err := os.MkdirAll(h.State, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.Data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.Data, "routing.json"), []byte(routingJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return h, testCommandRuntimeForHome(h)
}

func briefWith(t *testing.T, task string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "brief.md")
	body := strings.ReplaceAll(strings.ReplaceAll(completedCommandBrief, "do the work", task), "mode: no-mistakes", "kind: ship\nmode: no-mistakes")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// fixtureQuota gives deps the quota reading in the named fixture and a clock
// stopped at the moment it was taken, so the reading is judged as it was
// then on any date.
func fixtureQuota(t *testing.T, deps *commandRuntime, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "internal", "quota", "testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var reading struct {
		GeneratedAt time.Time `json:"generatedAt"`
	}
	if err := json.Unmarshal(data, &reading); err != nil {
		t.Fatal(err)
	}
	taken := reading.GeneratedAt
	report, err := quota.Parse(data, taken)
	if err != nil {
		t.Fatal(err)
	}
	deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
	deps.now = func() time.Time { return taken }
}

func captureSpawn(deps *commandRuntime, output string) *spawn.Request {
	var got spawn.Request
	deps.spawn = func(_ context.Context, _ home.Home, request spawn.Request) (spawn.Result, error) {
		got = request
		return spawn.Result{Output: output}, nil
	}
	return &got
}

func TestRunSpawnHonorsFivePercentWeeklyReserve(t *testing.T) {
	for _, isExplicit := range []bool{false, true} {
		for _, testCase := range []struct {
			name, kind, used, remaining string
			isStale, shouldRefuse       bool
		}{
			{name: "weekly 4.99 remaining", kind: "weekly", used: "95.01", remaining: "4.99", shouldRefuse: true},
			{name: "weekly 5 remaining", kind: "weekly", used: "95", remaining: "5", shouldRefuse: true},
			{name: "weekly 5.01 remaining", kind: "weekly", used: "94.99", remaining: "5.01"},
			{name: "session only", kind: "session", used: "98", remaining: "2"},
			{name: "weekly use unknown", kind: "weekly", used: `"unknown"`, remaining: "2"},
			{name: "stale provider", kind: "weekly", used: "98", remaining: "2", isStale: true},
		} {
			t.Run(fmt.Sprintf("%s explicit %v", testCase.name, isExplicit), func(t *testing.T) {
				_, deps := routedRuntime(t, `{"rules":[],"default_lane":"build","lanes":{"build":{"harness":"codex","model":"weekly-model","effort":"high"}}}`)
				got := captureSpawn(&deps, "spawned weekly-task")
				now := time.Now().UTC().Truncate(time.Second)
				reset := now.Add(7 * 24 * time.Hour)
				seconds := 604800
				if testCase.kind == "session" {
					seconds = 18000
				}
				data := fmt.Sprintf(`{"generatedAt":%q,"providers":[{"provider":"codex","state":{"stale":%t},
					"windows":[{"id":"window","kind":%q,"windowSeconds":%d,"percentUsed":%s,"resetsAt":%q}],
					"quotaSemantics":{"status":"known","effectiveAvailability":[{"scope":"all_models","status":"known",
						"effectivePercentRemaining":%s,"boundedBy":["window"],"runway":{"limitingWindowId":"window"}}]}}]}`,
					now.Format(time.RFC3339), testCase.isStale, testCase.kind, seconds, testCase.used, reset.Format(time.RFC3339), testCase.remaining)
				report, err := quota.Parse([]byte(data), now)
				if err != nil {
					t.Fatal(err)
				}
				deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
				args := []string{"spawn", "weekly-task", "--project", `C:\project`, "--brief", briefWith(t, "Repair the weekly allowance reserve.")}
				if isExplicit {
					args = append(args, "--harness", "codex", "--model", "weekly-model")
				}
				var stdout, stderr bytes.Buffer

				exit := runWithRuntime(args, &stdout, &stderr, deps)

				if testCase.shouldRefuse {
					if exit != 1 || got.ID != "" || !strings.Contains(stderr.String(), "5 percent weekly") || !strings.Contains(stderr.String(), reset.Format(time.RFC3339)) {
						t.Fatalf("weekly reserve refusal exit=%d spawn=%+v stderr=%s", exit, *got, stderr.String())
					}
				} else if exit != 0 || got.ID != "weekly-task" {
					t.Fatalf("usable or unknown quota prevented spawn: exit=%d spawn=%+v stderr=%s", exit, *got, stderr.String())
				}
			})
		}
	}
}

// The weekly floor is the home's setting, one for each provider: the spawn
// refusal and the lane choice read it and name the percent they used, a floor
// of 0 starts a goblin with 1 percent of the week left, and a setting that
// cannot be read starts nothing.
func TestRunSpawnFollowsTheHomesWeeklyFloor(t *testing.T) {
	for _, isExplicit := range []bool{false, true} {
		for _, testCase := range []struct {
			name, settings, used, wantRefusal string
			isAtFloor                         bool
		}{
			{name: "the default at 5 percent left", used: "95", wantRefusal: "at its 5 percent weekly", isAtFloor: true},
			{name: "a floor of 0 at 1 percent left", settings: `{"weekly_floor_percent":{"codex":0}}`, used: "99"},
			{name: "a floor of 0 for claude leaves codex at its own", settings: `{"weekly_floor_percent":{"claude":0}}`, used: "95", wantRefusal: "at its 5 percent weekly", isAtFloor: true},
			{name: "a floor of 10 at 8 percent left", settings: `{"weekly_floor_percent":{"codex":10}}`, used: "92", wantRefusal: "at its 10 percent weekly", isAtFloor: true},
			{name: "a floor of 10 at 11 percent left", settings: `{"weekly_floor_percent":{"codex":10}}`, used: "89"},
			{name: "a setting that cannot be read", settings: `{"weekly_floor_percent":{"codex":100}}`, used: "10", wantRefusal: "weekly_floor_percent"},
		} {
			t.Run(fmt.Sprintf("%s explicit %v", testCase.name, isExplicit), func(t *testing.T) {
				// Arrange
				h, deps := routedRuntime(t, `{"rules":[],"default_lane":"build","lanes":{"build":{"harness":"codex","model":"weekly-model","effort":"high"}}}`)
				if testCase.settings != "" {
					writeTestFile(t, filepath.Join(h.Root, "config", "fleet.json"), testCase.settings)
				}
				got := captureSpawn(&deps, "spawned weekly-task")
				now := time.Now().UTC().Truncate(time.Second)
				reset := now.Add(7 * 24 * time.Hour)
				data := fmt.Sprintf(`{"generatedAt":%q,"providers":[{"provider":"codex","state":{"stale":false},
					"windows":[{"id":"window","kind":"weekly","windowSeconds":604800,"percentUsed":%s,"resetsAt":%q}],
					"quotaSemantics":{"status":"known","effectiveAvailability":[{"scope":"all_models","status":"known",
						"effectivePercentRemaining":"unknown","boundedBy":["window"],"runway":{"limitingWindowId":"window"}}]}}]}`,
					now.Format(time.RFC3339), testCase.used, reset.Format(time.RFC3339))
				report, err := quota.Parse([]byte(data), now)
				if err != nil {
					t.Fatal(err)
				}
				deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
				args := []string{"spawn", "weekly-task", "--project", `C:\project`, "--brief", briefWith(t, "Repair the weekly allowance reserve.")}
				if isExplicit {
					args = append(args, "--harness", "codex", "--model", "weekly-model")
				}
				var stdout, stderr bytes.Buffer

				// Act
				exit := runWithRuntime(args, &stdout, &stderr, deps)

				// Assert
				if testCase.wantRefusal == "" {
					if exit != 0 || got.ID != "weekly-task" {
						t.Fatalf("the floor stopped a spawn above it: exit=%d spawn=%+v stderr=%s", exit, *got, stderr.String())
					}
					return
				}
				if exit != 1 || got.ID != "" || !strings.Contains(stderr.String(), testCase.wantRefusal) || testCase.isAtFloor && !strings.Contains(stderr.String(), reset.Format(time.RFC3339)) {
					t.Fatalf("exit=%d spawn=%+v stderr=%s, want a refusal saying %q", exit, *got, stderr.String(), testCase.wantRefusal)
				}
			})
		}
	}
}

// goblins route previews the lane a spawn would take, so it reads the same floor.
func TestRunRoutePassesOverALaneAtTheHomesWeeklyFloor(t *testing.T) {
	for _, testCase := range []struct {
		name, settings, wantHarness, wantNote string
	}{
		{name: "the default", wantHarness: `"Harness": "claude"`},
		{name: "a floor of 10", settings: `{"weekly_floor_percent":{"claude":10}}`, wantHarness: `"Harness": "codex"`, wantNote: "claude at its 10 percent weekly allowance floor"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			h, deps := routedRuntime(t, codexDeepTable)
			if testCase.settings != "" {
				writeTestFile(t, filepath.Join(h.Root, "config", "fleet.json"), testCase.settings)
			}
			now := time.Now().UTC().Truncate(time.Second)
			report := quota.Report{Providers: map[string]quota.Provider{"claude": {Known: true, Windows: []quota.Window{
				{ID: "seven_day", Kind: "weekly", WindowSeconds: 604800, PercentUsed: 92, ResetsAt: now.Add(time.Hour)},
			}, Scopes: map[string]quota.Scope{"all_models": {Name: "all_models", Known: true, PercentRemaining: 8, ResetsAt: now.Add(time.Hour), BoundedBy: []string{"seven_day"}}}}}}
			deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime([]string{"route", "--project", `C:\project`, "Add a dark-mode toggle to the settings page."}, &stdout, &stderr, deps)

			// Assert
			if exit != 0 || !strings.Contains(stdout.String(), testCase.wantHarness) || !strings.Contains(stdout.String(), testCase.wantNote) {
				t.Fatalf("exit %d, stdout %s, stderr %s; want %s and %q", exit, stdout.String(), stderr.String(), testCase.wantHarness, testCase.wantNote)
			}
		})
	}
}

type routedRole struct {
	Role    string
	Wanted  string
	Refused string
	Notes   []string
	Lane    routing.ExecutionLane
}

func routedRoles(t *testing.T, stdout string) map[string]routedRole {
	t.Helper()
	var preview struct{ Roles []routedRole }
	if err := json.Unmarshal([]byte(stdout), &preview); err != nil {
		t.Fatalf("route printed %q: %v", stdout, err)
	}
	roles := map[string]routedRole{}
	for _, role := range preview.Roles {
		roles[role.Role] = role
	}
	return roles
}

func TestRunRoutePreviewsEachRolesModel(t *testing.T) {
	// Arrange
	_, deps := routedRuntime(t, shippedRoutingJSON(t))
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"route", "--project", `C:\project`, "Add a dark-mode toggle to the settings page."}, &stdout, &stderr, deps)

	// Assert
	if exit != 0 {
		t.Fatalf("exit %d, stderr %s", exit, stderr.String())
	}
	roles := routedRoles(t, stdout.String())
	for role, want := range map[string]string{"lead": "gpt-6-astra", "implement": "gpt-6.1-sol", "review": "gpt-6-astra", "verify": "gpt-6-sol", "fix": "gpt-6-astra"} {
		if got := roles[role]; got.Lane.Model != want || got.Lane.Harness != "codex" || got.Refused != "" {
			t.Errorf("%s = %+v, want codex %s", role, got, want)
		}
	}
}

func TestRunRouteShowsARoleRefusedRatherThanRunOnTheLeadsModel(t *testing.T) {
	// Arrange
	_, deps := routedRuntime(t, `{"rules":[],"default_lane":"build","lanes":{
		"build":{"harness":"claude","model":"claude-opus-5-5","effort":"xhigh"},
		"fable":{"harness":"claude","model":"claude-fable-5-2","effort":"xhigh"}},
		"roles":{"build":{"review":["fable","build"]}}}`)
	report := quota.Report{Providers: map[string]quota.Provider{"claude": {Known: true, Scopes: map[string]quota.Scope{
		"model:claude-fable-5-2": {Name: "claude-fable-5-2", Known: true, PercentRemaining: 0, Runway: "exhausted_now"},
	}}}}
	deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"route", "--project", `C:\project`, "Add a dark-mode toggle to the settings page."}, &stdout, &stderr, deps)

	// Assert
	if exit != 0 {
		t.Fatalf("exit %d, stderr %s", exit, stderr.String())
	}
	review := routedRoles(t, stdout.String())["review"]
	if review.Wanted != "fable" || review.Lane.Name != "" || !strings.Contains(review.Refused, "build: review is kept off the lead's own model claude-opus-5-5") || !strings.Contains(review.Refused, "fable: claude claude-fable-5-2 exhausted_now") {
		t.Errorf("review = %+v, want it refused with why", review)
	}
	if notes := strings.Join(review.Notes, "; "); !strings.Contains(notes, "build: review is kept off the lead's own model claude-opus-5-5") || !strings.Contains(notes, "fable: claude claude-fable-5-2 exhausted_now") {
		t.Errorf("review notes = %q, want each lane it passed over", review.Notes)
	}
}

// Each role is chosen for the lead that would run, so a Codex lead that falls
// back to Claude previews the Claude lead's roles.
func TestRunRoutePreviewsTheRolesOfTheLeadItFallsBackTo(t *testing.T) {
	// Arrange
	_, deps := routedRuntime(t, shippedRoutingJSON(t))
	report := quota.Report{Providers: map[string]quota.Provider{"codex": {Known: true, Scopes: map[string]quota.Scope{
		"all_models": {Name: "all_models", Known: true, PercentRemaining: 0, Runway: "exhausted_now"},
	}}}}
	deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"route", "--project", `C:\project`, "Add a dark-mode toggle to the settings page."}, &stdout, &stderr, deps)

	// Assert
	if exit != 0 {
		t.Fatalf("exit %d, stderr %s", exit, stderr.String())
	}
	roles := routedRoles(t, stdout.String())
	if lead := roles["lead"]; lead.Lane.Name != "strong-claude" || lead.Wanted != "build" {
		t.Errorf("lead = %+v, want strong-claude after build", lead)
	}
	for role, want := range map[string]string{"lead": "claude-opus-5-5", "implement": "claude-sonnet-5-5", "review": "claude-fable-5-2", "verify": "claude-fable-5-2", "fix": "claude-opus-5-5"} {
		if got := roles[role]; got.Lane.Model != want || got.Lane.Harness != "claude" || got.Refused != "" {
			t.Errorf("%s = %+v, want claude %s", role, got, want)
		}
	}
}

func TestRunSpawnRoutesFromTheFleetTableWithoutHarness(t *testing.T) {
	h, deps := routedRuntime(t, shippedRoutingJSON(t))
	got := captureSpawn(&deps, "spawned g10")
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")

	var stdout, stderr bytes.Buffer
	exit := runWithRuntime([]string{"spawn", "g10", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps)
	if exit != 0 {
		t.Fatalf("exit = %d, want 0; stderr=%s", exit, stderr.String())
	}
	if string(got.Harness) != "codex" || got.Model != "gpt-6-astra" || got.Effort != "xhigh" {
		t.Errorf("request = %+v, want the build lane (codex/gpt-6-astra/xhigh)", *got)
	}
	if got.BriefPath != brief || got.Capsule != nil {
		t.Errorf("brief = %q capsule = %v, want the original brief and no capsule when the project has no manifest", got.BriefPath, got.Capsule != nil)
	}
	want := "spawned g10\nrouted lane=build class=implementation class_by=rules risk=normal source=fleet table " + filepath.Join(h.Data, "routing.json") + " quota=check skipped (no quota reader in this runtime) implement=light-codex verify=verification\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

// A routed lead hands bounded implementation slices to its lane's implement
// role, chosen once at spawn after the same quota check as the lead. A lead
// whose lane names no implement role, an explicit harness, model or effort
// and an implement role whose lanes cannot run all leave the goblin
// implementing its own work.
func TestRunSpawnHandsImplementationToTheLanesImplementRole(t *testing.T) {
	lightSolExhausted := quota.Report{Providers: map[string]quota.Provider{"codex": {Known: true, Scopes: map[string]quota.Scope{
		"model:gpt-6.1-sol": {Name: "gpt-6.1-sol", Known: true, PercentRemaining: 0, Runway: "exhausted_now"},
	}}}}
	for _, test := range []struct {
		name, task    string
		extra         []string
		report        *quota.Report
		wantImplement routing.ExecutionLane
		wantRoute     string
	}{
		{name: "ordinary work on build", task: "Add a dark-mode toggle to the settings page.", wantImplement: routing.ExecutionLane{Name: "light-codex", Harness: "codex", Model: "gpt-6.1-sol", Effort: "high"}, wantRoute: " implement=light-codex"},
		{name: "high-risk work on deep", task: "Security review of the session cookie signing before launch."},
		{name: "an explicit harness", task: "Add a dark-mode toggle to the settings page.", extra: []string{"--harness", "codex", "--model", "gpt-6-astra"}},
		{name: "an explicit model", task: "Add a dark-mode toggle to the settings page.", extra: []string{"--model", "gpt-6-luna"}, wantRoute: " overrides=--model gpt-6-luna"},
		{name: "an explicit effort", task: "Add a dark-mode toggle to the settings page.", extra: []string{"--effort", "low"}, wantRoute: " overrides=--effort low"},
		{name: "an implement model at its limit", task: "Add a dark-mode toggle to the settings page.", report: &lightSolExhausted, wantRoute: " implement=build implement_wanted=light-codex implement_quota=light-codex: codex gpt-6.1-sol exhausted_now"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			_, deps := routedRuntime(t, shippedRoutingJSON(t))
			if test.report != nil {
				report := *test.report
				deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
			}
			got := captureSpawn(&deps, "spawned g13")
			args := append([]string{"spawn", "g13", "--project", `C:\project`, "--brief", briefWith(t, test.task)}, test.extra...)
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(args, &stdout, &stderr, deps)

			// Assert
			if exit != 0 {
				t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
			}
			implement := got.Implement
			implement.Note = ""
			if implement != test.wantImplement {
				t.Errorf("implement = %+v, want %+v", got.Implement, test.wantImplement)
			}
			if !strings.Contains(stdout.String(), test.wantRoute) || strings.Contains(stdout.String(), " implement=") != strings.Contains(test.wantRoute, " implement=") {
				t.Errorf("stdout = %q, want the route line to say %q", stdout.String(), test.wantRoute)
			}
		})
	}
}

// A routed spawn chooses the lanes its gate reviews, verifies and fixes on
// from its lead's roles, after the same quota check as the lead, and hands
// them to the task's record. A role its lead's lane does not name, and every
// role under an explicit model, stays on the goblin's own model, and a
// verify role with no usable lane apart from the lead's model refuses the
// spawn rather than verify on it.
func TestRunSpawnChoosesTheLanesItsGateRolesRunOn(t *testing.T) {
	codexExhausted := quota.Report{Providers: map[string]quota.Provider{"codex": {Known: true, Scopes: map[string]quota.Scope{
		"all_models": {Name: "all_models", Known: true, PercentRemaining: 0, Runway: "exhausted_now"},
	}}}}
	solExhausted := quota.Report{Providers: map[string]quota.Provider{"codex": {Known: true, Scopes: map[string]quota.Scope{
		"model:gpt-6-sol": {Name: "gpt-6-sol", Known: true, PercentRemaining: 0, Runway: "exhausted_now"},
	}}}}
	fable := routing.ExecutionLane{Name: "fable-claude", Harness: "claude", Model: "claude-fable-5-2", Effort: "xhigh"}
	for _, test := range []struct {
		name                   string
		extra                  []string
		report                 *quota.Report
		wantReview, wantVerify routing.ExecutionLane
		wantRoute, wantRefusal string
	}{
		{name: "a Codex lead verified on Sol", wantVerify: routing.ExecutionLane{Name: "verification", Harness: "codex", Model: "gpt-6-sol", Effort: "high"}, wantRoute: " verify=verification"},
		{name: "a Claude lead reviewed and verified on Fable", report: &codexExhausted, wantReview: fable, wantVerify: fable, wantRoute: " review=fable-claude verify=fable-claude"},
		{name: "an explicit model", extra: []string{"--model", "gpt-6-luna"}, wantRoute: " overrides=--model gpt-6-luna"},
		{name: "a verify lane at its limit", report: &solExhausted, wantRefusal: "no usable verify lane"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			_, deps := routedRuntime(t, shippedRoutingJSON(t))
			if test.report != nil {
				report := *test.report
				deps.quota = func(context.Context) (quota.Report, string) { return report, "" }
			}
			got := captureSpawn(&deps, "spawned g14")
			args := append([]string{"spawn", "g14", "--project", `C:\project`, "--brief", briefWith(t, "Add a dark-mode toggle to the settings page.")}, test.extra...)
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(args, &stdout, &stderr, deps)

			// Assert
			if test.wantRefusal != "" {
				if exit != 1 || !strings.Contains(stderr.String(), test.wantRefusal) || got.ID != "" {
					t.Fatalf("exit = %d, stderr = %q, request = %+v; want the spawn refused with %q", exit, stderr.String(), *got, test.wantRefusal)
				}
				return
			}
			if exit != 0 {
				t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
			}
			review, verify, fix := got.Review, got.Verify, got.Fix
			review.Note, verify.Note, fix.Note = "", "", ""
			if review != test.wantReview || verify != test.wantVerify || fix != (routing.ExecutionLane{}) {
				t.Errorf("review = %+v, verify = %+v, fix = %+v; want review %+v, verify %+v and no fix lane", got.Review, got.Verify, got.Fix, test.wantReview, test.wantVerify)
			}
			if !strings.Contains(stdout.String(), test.wantRoute) {
				t.Errorf("stdout = %q, want the route line to say %q", stdout.String(), test.wantRoute)
			}
		})
	}
}

func TestRunSpawnRoutesHighRiskWorkToTheDeepLane(t *testing.T) {
	_, deps := routedRuntime(t, shippedRoutingJSON(t))
	got := captureSpawn(&deps, "spawned g11")
	brief := briefWith(t, "Security review of the session cookie signing before launch.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g11", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps); exit != 0 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if string(got.Harness) != "codex" || got.Model != "gpt-6-astra" || got.Effort != "xhigh" {
		t.Errorf("request = %+v, want the deep lane (codex/gpt-6-astra/xhigh)", *got)
	}
	if !strings.Contains(stdout.String(), "routed lane=deep class=security class_by=rules risk=high source=fleet table ") {
		t.Errorf("stdout = %q, want the deep lane reported", stdout.String())
	}
}

func TestRunSpawnAutoIsAnAliasForTheDefaultRouting(t *testing.T) {
	_, deps := routedRuntime(t, shippedRoutingJSON(t))
	got := captureSpawn(&deps, "spawned g12")
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g12", "--project", `C:\project`, "--brief", brief, "--auto"}, &stdout, &stderr, deps); exit != 0 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if string(got.Harness) != "codex" || got.Model != "gpt-6-astra" || !strings.Contains(stdout.String(), "routed lane=build class=implementation") {
		t.Errorf("request = %+v stdout = %q, want --auto to route exactly as the default does", *got, stdout.String())
	}
}

func TestRunSpawnAppliesAModelFlagOverTheRoutedLaneAndSaysSo(t *testing.T) {
	_, deps := routedRuntime(t, shippedRoutingJSON(t))
	got := captureSpawn(&deps, "spawned g22")
	brief := briefWith(t, "Security review of the session cookie signing before launch.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g22", "--project", `C:\project`, "--brief", brief, "--model", "gpt-6-sol"}, &stdout, &stderr, deps); exit != 0 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if string(got.Harness) != "codex" || got.Model != "gpt-6-sol" || got.Effort != "xhigh" {
		t.Errorf("request = %+v, want the deep lane with the given model (codex/gpt-6-sol/xhigh)", *got)
	}
	if !strings.Contains(stdout.String(), "routed lane=deep class=security class_by=rules risk=high ") || !strings.HasSuffix(stdout.String(), " overrides=--model gpt-6-sol\n") {
		t.Errorf("stdout = %q, want the routed line to end with the override", stdout.String())
	}
}

func TestRunSpawnRefusesCrossHarnessFallbackForAnExplicitModel(t *testing.T) {
	_, deps := routedRuntime(t, `{"rules":[],"default_lane":"build","escalate_to":"deep","lanes":{
	"build":{"harness":"codex","model":"gpt-5.5","effort":"high","note":"ordinary"},
	"deep":{"harness":"claude","model":"opus","effort":"xhigh","note":"escalation"}}}`)
	fixtureQuota(t, &deps, "exhausted")
	got := captureSpawn(&deps, "spawned g23")
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g23", "--project", `C:\project`, "--brief", brief, "--model", "gpt-6-sol", "--effort", "low"}, &stdout, &stderr, deps); exit != 1 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if got.Harness != "" {
		t.Errorf("request = %+v, want no start on an incompatible harness", *got)
	}
	if !strings.Contains(stderr.String(), "an explicit model stays on codex") {
		t.Errorf("stderr = %q, want the incompatible fallback explained", stderr.String())
	}
}

func TestRunSpawnRoutedFailsOnAnInvalidLaneTableButAnExplicitHarnessDoesNot(t *testing.T) {
	_, deps := routedRuntime(t, `{"rules":[],"default_lane":"buld","lanes":{"build":{"harness":"claude"}}}`)
	captureSpawn(&deps, "spawned g24")
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g24", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps); exit != 1 || !strings.Contains(stderr.String(), `default_lane "buld" is not a defined lane`) {
		t.Errorf("routed: exit = %d stderr = %q, want the lane table refused", exit, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if exit := runWithRuntime([]string{"spawn", "g24", "--project", `C:\project`, "--brief", brief, "--harness", "codex"}, &stdout, &stderr, deps); exit != 0 {
		t.Errorf("explicit: exit = %d stderr = %q, want a spawn that never routes to ignore the lane table", exit, stderr.String())
	}
}

func TestRunSpawnExplicitHarnessWinsOverTheTableAndSaysSo(t *testing.T) {
	_, deps := routedRuntime(t, shippedRoutingJSON(t))
	got := captureSpawn(&deps, "spawned g13")
	brief := briefWith(t, "Security review of the session cookie signing before launch.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g13", "--project", `C:\project`, "--brief", brief, "--harness", "codex", "--model", "gpt-5", "--effort", "low"}, &stdout, &stderr, deps); exit != 0 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if string(got.Harness) != "codex" || got.Model != "gpt-5" || got.Effort != "low" || got.BriefPath != brief {
		t.Errorf("request = %+v, want the explicit flags untouched", *got)
	}
	if want := "spawned g13\nrouted lane=explicit class=security risk=high source=--harness flag\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestRunSpawnProjectManifestOverridesTheFleetTable(t *testing.T) {
	h, deps := routedRuntime(t, shippedRoutingJSON(t))
	manifestPath := filepath.Join(h.Data, "projects", "project", "project.json")
	if err := os.MkdirAll(filepath.Dir(manifestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"project":"project","routing":{"default_lane":"open","escalate_to":"open","lanes":{"open":{"harness":"pi","model":"open-model","effort":"low"}}},"budgets":{"implementation":{"max_repair_rounds":4}}}`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	got := captureSpawn(&deps, "spawned g14")
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")
	project := filepath.Join(t.TempDir(), "project")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g14", "--project", project, "--brief", brief}, &stdout, &stderr, deps); exit != 0 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if string(got.Harness) != "pi" || got.Model != "open-model" || got.Effort != "low" {
		t.Errorf("request = %+v, want the project's own lane", *got)
	}
	if !strings.Contains(stdout.String(), "routed lane=open class=implementation class_by=rules risk=normal source=project override "+manifestPath) {
		t.Errorf("stdout = %q, want the override named with its manifest", stdout.String())
	}
	if got.Capsule == nil {
		t.Error("capsule = nil, want the manifest's capsule handed to the spawn")
	}
}

// A routed spawn for a project with a manifest once wrote its capsule into
// state/tasktmp/<id> before the service ran, and the service's alias check
// refuses any existing directory of the id, so the spawn was refused and the
// directory it left behind refused every retry too. The command now hands the
// service a capsule to write once the id is proven free, which the spawn
// package's capsule tests prove it does; here the capsule is written where
// the service would, and holds the brief, the frozen class, lane and budget,
// and the rule for writing evidence that keeps file text plain and bounded.
func TestRunSpawnWritesTheManifestCapsuleAndDispatches(t *testing.T) {
	fixture := newFleetE2EFixture(t)
	manifestPath := filepath.Join(fixture.home.Data, "projects", filepath.Base(fixture.project), "project.json")
	if err := os.MkdirAll(filepath.Dir(manifestPath), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"project":"disposable-project","delivery":{"posture":"local-only"},"verification":{"fast":[["git","status"]]},"routing":{"default_lane":"open","escalate_to":"open","lanes":{"open":{"harness":"claude","model":"open-model","effort":"low"}}},"budgets":{"implementation":{"max_repair_rounds":4}}}`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	brief := filepath.Join(fixture.home.Root, "g-fresh1.brief.md")
	if err := os.WriteFile(brief, []byte(strings.ReplaceAll(strings.ReplaceAll(completedCommandBrief, "do the work", "Add a dark-mode toggle to the settings page."), "mode: no-mistakes", "mode: local-only\nsurface: product\nrisk: low\nreason: change the approved settings toggle")), 0o644); err != nil {
		t.Fatal(err)
	}

	taskTmp := filepath.Join(fixture.home.State, "tasktmp", "g-fresh1")
	var capsuleBrief string
	fixture.runtime.spawn = func(_ context.Context, _ home.Home, request spawn.Request) (spawn.Result, error) {
		if request.Capsule == nil || request.Model != "open-model" {
			return spawn.Result{}, fmt.Errorf("request = %+v, want a capsule on the project's lane", request)
		}
		var err error
		capsuleBrief, err = request.Capsule(taskTmp)
		return spawn.Result{Output: "spawned g-fresh1 window=native"}, err
	}

	stdout, _ := runFleetCommand(t, fixture.runtime, "spawn", "g-fresh1", "--project", fixture.project, "--brief", brief, "--mode", "local-only")
	if !strings.Contains(stdout, "spawned g-fresh1 ") || !strings.Contains(stdout, "routed lane=open class=implementation class_by=rules risk=normal source=project override "+manifestPath) {
		t.Errorf("stdout = %q, want the goblin spawned on the project's own lane", stdout)
	}
	if capsuleBrief != filepath.Join(taskTmp, "brief.md") {
		t.Errorf("capsule brief = %q, want the capsule-augmented brief in the task's own directory", capsuleBrief)
	}
	capsule, err := os.ReadFile(filepath.Join(taskTmp, "task-capsule.json"))
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		TaskClass string `json:"task_class"`
		RouteLane string `json:"route_lane"`
		Budget    struct {
			MaxRepairRounds int `json:"max_repair_rounds"`
		} `json:"budget"`
	}
	if err := json.Unmarshal(capsule, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.TaskClass != "implementation" || frozen.RouteLane != "open" || frozen.Budget.MaxRepairRounds != 4 {
		t.Errorf("capsule = %+v, want the frozen class, lane, and repair budget", frozen)
	}
	augmented, err := os.ReadFile(capsuleBrief)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"explicit string, number and boolean fields", "under 256 KB", "ends within a minute", evidenceFileText + "(<path>), never with Get-Content", "never put a provider, process or other PowerShell object in it"} {
		if !strings.Contains(string(augmented), rule) {
			t.Errorf("brief = %q, want the evidence rule %q", augmented, rule)
		}
	}
}

const codexDeepTable = `{"rules":[],"default_lane":"build","escalate_to":"deep","lanes":{
	"deep":{"harness":"codex","model":"gpt-5.5","effort":"xhigh","note":"high risk"},
	"build":{"harness":"claude","model":"opus","effort":"high","note":"ordinary"}}}`

func TestRunSpawnRefusesAnExhaustedHighRiskLaneDespiteAvailableOrdinaryQuota(t *testing.T) {
	// Arrange
	h, deps := routedRuntime(t, codexDeepTable)
	fixtureQuota(t, &deps, "exhausted")
	isCalled := false
	deps.spawn = func(context.Context, home.Home, spawn.Request) (spawn.Result, error) {
		isCalled = true
		return spawn.Result{}, nil
	}
	brief := briefWith(t, "Security review of the session cookie signing before launch.")
	var stdout, stderr bytes.Buffer
	// Act
	exit := runWithRuntime([]string{"spawn", "g15", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps)
	// Assert
	if exit != 1 || isCalled || stdout.Len() != 0 {
		t.Fatalf("exit=%d called=%v stdout=%q, want refusal before dispatch", exit, isCalled, stdout.String())
	}
	want := "goblins spawn: no usable lane: deep: codex at its 5 percent weekly allowance floor, resets 2026-09-20T12:17:37Z\n"
	if stderr.String() != want {
		t.Errorf("stderr=%q, want %q", stderr.String(), want)
	}
	if _, err := os.Stat(filepath.Join(h.State, "g15.meta")); !os.IsNotExist(err) {
		t.Errorf("refused spawn wrote metadata: %v", err)
	}
}

func TestRunSpawnRefusesWhenNoLaneIsUsable(t *testing.T) {
	_, deps := routedRuntime(t, `{"rules":[],"default_lane":"build","lanes":{"build":{"harness":"codex","model":"gpt-5.5","effort":"high"}}}`)
	fixtureQuota(t, &deps, "exhausted")
	called := false
	deps.spawn = func(context.Context, home.Home, spawn.Request) (spawn.Result, error) {
		called = true
		return spawn.Result{}, nil
	}
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")

	var stdout, stderr bytes.Buffer
	exit := runWithRuntime([]string{"spawn", "g16", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps)
	if exit != 1 || called {
		t.Fatalf("exit = %d called = %v, want a refusal before anything is spawned", exit, called)
	}
	if want := "goblins spawn: no usable lane: build: codex at its 5 percent weekly allowance floor, resets 2026-09-20T12:17:37Z\n"; stderr.String() != want || stdout.Len() != 0 {
		t.Errorf("stderr = %q stdout = %q, want %q", stderr.String(), stdout.String(), want)
	}
}

func TestRunSpawnKeepsALaneThatIsOnlyProjectedToExhaust(t *testing.T) {
	_, deps := routedRuntime(t, `{"default_lane":"deep","escalate_to":"deep","start_floor_percent":10,"lanes":{"deep":{"harness":"claude","model":"fable","effort":"xhigh"}}}`)
	fixtureQuota(t, &deps, "projected")
	got := captureSpawn(&deps, "spawned g17")
	brief := briefWith(t, "Security review of the session cookie signing before launch.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g17", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps); exit != 0 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if got.Model != "fable" {
		t.Errorf("request = %+v, want the deep lane kept: projected exhaustion is not exhausted now", *got)
	}
	if !strings.Contains(stdout.String(), "routed lane=deep class=security class_by=rules risk=high source=fleet table ") || !strings.Contains(stdout.String(), " quota=deep: claude model:fable 12% remaining, runway projected_exhaustion, projected exhausted 2026-09-17T14:05:00Z\n") {
		t.Errorf("stdout = %q, want the runway reported on the lane it applies to", stdout.String())
	}
}

func TestRunSpawnRoutesAsConfiguredWhenQuotaAxiIsMissing(t *testing.T) {
	_, deps := routedRuntime(t, codexDeepTable)
	deps.quota = func(context.Context) (quota.Report, string) {
		return quota.Report{}, `axi: quota-axi --json: exec: "quota-axi": executable file not found in %PATH%`
	}
	got := captureSpawn(&deps, "spawned g18")
	brief := briefWith(t, "Security review of the session cookie signing before launch.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g18", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps); exit != 0 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if string(got.Harness) != "codex" {
		t.Errorf("request = %+v, want the configured deep lane with no quota evidence", *got)
	}
	if !strings.Contains(stdout.String(), `routed lane=deep class=security class_by=rules risk=high source=fleet table `) || !strings.Contains(stdout.String(), ` quota=check skipped (axi: quota-axi --json: exec: "quota-axi": executable file not found in %PATH%)`) {
		t.Errorf("stdout = %q, want the skipped check said out loud", stdout.String())
	}
}

// An explicit harness whose session is spent, with its week above the
// floor, is dispatched with the exhaustion said; one at its weekly floor is
// refused (TestRunSpawnHonorsFivePercentWeeklyReserve).
func TestRunSpawnWarnsAnExplicitHarnessThatIsExhaustedWithoutBlocking(t *testing.T) {
	_, deps := routedRuntime(t, shippedRoutingJSON(t))
	fixtureQuota(t, &deps, "session-spent")
	got := captureSpawn(&deps, "spawned g19")
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")

	var stdout, stderr bytes.Buffer
	if exit := runWithRuntime([]string{"spawn", "g19", "--project", `C:\project`, "--brief", brief, "--harness", "claude"}, &stdout, &stderr, deps); exit != 0 {
		t.Fatalf("exit = %d; stderr=%s", exit, stderr.String())
	}
	if string(got.Harness) != "claude" {
		t.Errorf("request = %+v, want the explicit harness dispatched anyway", *got)
	}
	if want := "spawned g19\nrouted lane=explicit class=implementation risk=normal source=--harness flag quota=claude all_models exhausted_now, resets 2026-10-08T00:50:00Z; explicit --harness wins\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestRunSpawnRefusesToRouteWithoutLanes(t *testing.T) {
	deps := testCommandRuntime(t)
	called := false
	deps.spawn = func(context.Context, home.Home, spawn.Request) (spawn.Result, error) {
		called = true
		return spawn.Result{}, nil
	}
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")

	var stdout, stderr bytes.Buffer
	exit := runWithRuntime([]string{"spawn", "g20", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps)
	if exit != 1 || called || !strings.Contains(stderr.String(), "no execution lanes") {
		t.Errorf("exit = %d called = %v stderr = %q, want a refusal naming the missing lanes", exit, called, stderr.String())
	}
}

func TestRunSpawnRefusesALaneNamingAnUnknownHarness(t *testing.T) {
	_, deps := routedRuntime(t, `{"rules":[],"default_lane":"build","lanes":{"build":{"harness":"gemini"}}}`)
	called := false
	deps.spawn = func(context.Context, home.Home, spawn.Request) (spawn.Result, error) {
		called = true
		return spawn.Result{}, nil
	}
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")

	var stdout, stderr bytes.Buffer
	exit := runWithRuntime([]string{"spawn", "g21", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps)
	if exit != 1 || called || !strings.Contains(stderr.String(), `lane "build" names harness "gemini"`) {
		t.Errorf("exit = %d called = %v stderr = %q", exit, called, stderr.String())
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/decide"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const ordinaryBrief = "# Brief x\n\n## Task\n\nAdd a dark-mode toggle to the settings page.\n"

func decideSettings(t *testing.T, baseURL string) decide.Settings {
	t.Helper()
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	return decide.Settings{Model: "test/model", KeyEnv: "GOBLINS_DECIDE_TEST_KEY", BaseURL: baseURL, Uses: decide.Uses{Kind: true}}
}

func decideNotices(t *testing.T, h home.Home) []wake.Record {
	t.Helper()
	pending, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	var notices []wake.Record
	for _, record := range pending {
		if record.Key == "decide" {
			notices = append(notices, record)
		}
	}
	return notices
}

func TestClassifyBriefReadsTheRulesAndAsksNothingWhileDecideIsOff(t *testing.T) {
	// Arrange
	h := testHome(t)

	// Act
	assessment, classBy := classifyBrief(h, decide.Settings{}, "g1", ordinaryBrief)

	// Assert
	if assessment != routing.Classify(ordinaryBrief) || classBy != "rules" {
		t.Errorf("assessment = %+v by %q, want the rules' reading", assessment, classBy)
	}
	if _, err := os.Stat(filepath.Join(h.State, "decide")); !os.IsNotExist(err) {
		t.Errorf("state/decide: %v, want nothing recorded while off", err)
	}
}

func TestClassifyBriefReadsTheRulesAndAsksNothingWhileTheKindSwitchIsOff(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, calls := decideStub(t, "security", 0.9)
	settings := decideSettings(t, server.URL)
	settings.Uses.Kind = false

	// Act
	assessment, classBy := classifyBrief(h, settings, "g1", ordinaryBrief)

	// Assert
	if assessment != routing.Classify(ordinaryBrief) || classBy != "rules" || len(*calls) != 0 {
		t.Errorf("assessment = %+v by %q after %d calls, want the rules' reading and no call", assessment, classBy, len(*calls))
	}
}

func TestClassifyBriefReadsTheKeyFromTheHomesCredentialStoreWhenTheEnvironmentLacksIt(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, _ := decideStubKeyed(t, "security", 0.9)
	settings := decideSettings(t, server.URL)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", "")
	settings.KeyProject = "home-project"
	vault := t.TempDir()
	t.Setenv(auth.StoreDirEnv, vault)
	store, err := auth.OpenFileStore(vault)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(auth.Scoped("home-project", "GOBLINS_DECIDE_TEST_KEY"), decideTestKey); err != nil {
		t.Fatal(err)
	}

	// Act
	assessment, classBy := classifyBrief(h, settings, "g1", ordinaryBrief)
	record, readErr := os.ReadFile(filepath.Join(h.State, "decide", "calls.jsonl"))

	// Assert
	if assessment.Class != routing.Security || classBy != "test/model-served@0.90" {
		t.Errorf("assessment = %+v by %q, want the model's answer with the stored key", assessment, classBy)
	}
	if readErr != nil || strings.Contains(string(record), decideTestKey) {
		t.Errorf("record = %s, %v; want the call recorded without its key", record, readErr)
	}
}

func TestClassifyBriefFallsBackToTheRulesWhenNeitherTheEnvironmentNorTheStoreHoldsTheKey(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, calls := decideStubKeyed(t, "security", 0.9)
	settings := decideSettings(t, server.URL)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", "")
	settings.KeyProject = "home-project"
	t.Setenv(auth.StoreDirEnv, t.TempDir())

	// Act
	assessment, classBy := classifyBrief(h, settings, "g1", ordinaryBrief)

	// Assert
	if assessment != routing.Classify(ordinaryBrief) || classBy != "rules decide=no-key" || len(*calls) != 0 {
		t.Errorf("assessment = %+v by %q after %d calls, want the rules' reading for a missing key and no call", assessment, classBy, len(*calls))
	}
}

func TestClassifyBriefTakesTheModelsClassAndRecordsItUnderTheTask(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, calls := decideStub(t, "security", 0.9)

	// Act
	assessment, classBy := classifyBrief(h, decideSettings(t, server.URL), "g1", ordinaryBrief)
	record, err := os.ReadFile(filepath.Join(h.State, "decide", "calls.jsonl"))

	// Assert
	if assessment.Class != routing.Security || assessment.Risk != "high" || classBy != "test/model-served@0.90" || len(*calls) != 1 {
		t.Errorf("assessment = %+v by %q after %d calls; want the model's security", assessment, classBy, len(*calls))
	}
	if err != nil || !strings.Contains(string(record), `"item":"g1"`) || strings.Contains(string(record), decideTestKey) {
		t.Errorf("record = %s, %v; want the call under the task and no key", record, err)
	}
}

func TestClassifyBriefFallsBackToTheRulesWhenTheModelAbstains(t *testing.T) {
	for _, test := range []struct {
		name        string
		brief       string
		value       string
		certainty   float64
		wantClassBy string
	}{
		{name: "an answer below the floor", brief: ordinaryBrief, value: "debug", certainty: 0.4, wantClassBy: "rules decide=debug@0.40"},
		{name: "a scout answer for a brief of another Delivery kind", brief: ordinaryBrief + "\n## Delivery\n\nkind: ship\n", value: "scout", certainty: 0.95, wantClassBy: "rules decide=scout@0.95 (delivery kind ship)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			server, _ := decideStub(t, test.value, test.certainty)

			// Act
			assessment, classBy := classifyBrief(h, decideSettings(t, server.URL), "g1", test.brief)

			// Assert
			if assessment != routing.Classify(test.brief) || classBy != test.wantClassBy || len(decideNotices(t, h)) != 0 {
				t.Errorf("assessment = %+v by %q, want the rules' reading by %q and no notice for an abstention", assessment, classBy, test.wantClassBy)
			}
		})
	}
}

func TestClassifyBriefSaysEachOutageOnceAndFallsBackToTheRulesThroughIt(t *testing.T) {
	// Arrange
	h := testHome(t)
	down, _ := decideStub(t, "security", 0.9)
	down.Close()
	up, _ := decideStub(t, "security", 0.9)
	rules := routing.Classify(ordinaryBrief)

	// Act
	var byDuringFirst []string
	for range 3 {
		assessment, classBy := classifyBrief(h, decideSettings(t, down.URL), "g1", ordinaryBrief)
		if assessment != rules {
			t.Errorf("assessment = %+v, want the rules' reading while the model is down", assessment)
		}
		byDuringFirst = append(byDuringFirst, classBy)
	}
	afterFirst := decideNotices(t, h)
	_, byOnceUp := classifyBrief(h, decideSettings(t, up.URL), "g1", ordinaryBrief)
	_, markErr := os.Stat(filepath.Join(h.State, "decide", "down"))
	classifyBrief(h, decideSettings(t, down.URL), "g1", ordinaryBrief)
	afterSecond := decideNotices(t, h)

	// Assert
	if strings.Join(byDuringFirst, ",") != "rules decide=unreachable,rules decide=unreachable,rules decide=unreachable" {
		t.Errorf("route sources = %q, want the rules with the reason each time", byDuringFirst)
	}
	if len(afterFirst) != 1 || !strings.Contains(afterFirst[0].Detail, "test/model gave no answer (unreachable), so the keyword rules choose") {
		t.Errorf("notices after the first outage = %+v, want one that says so", afterFirst)
	}
	if byOnceUp != "test/model-served@0.90" || !os.IsNotExist(markErr) {
		t.Errorf("once up: by %q, mark %v; want the model's answer and the outage over", byOnceUp, markErr)
	}
	if len(afterSecond) != 2 {
		t.Errorf("notices after a second outage = %d, want it said once more", len(afterSecond))
	}
}

func TestClassifyBriefSaysAnOutageOnTheNextFailureWhenItsNoticeCouldNotBeQueued(t *testing.T) {
	// Arrange
	h := testHome(t)
	down, _ := decideStub(t, "security", 0.9)
	down.Close()
	queue := filepath.Join(h.State, ".wake-queue")
	if err := os.MkdirAll(queue, 0o755); err != nil {
		t.Fatal(err)
	}

	// Act
	classifyBrief(h, decideSettings(t, down.URL), "g1", ordinaryBrief)
	if err := os.Remove(queue); err != nil {
		t.Fatal(err)
	}
	classifyBrief(h, decideSettings(t, down.URL), "g2", ordinaryBrief)
	_, markErr := os.Stat(filepath.Join(h.State, "decide", "down"))

	// Assert
	if notices := decideNotices(t, h); len(notices) != 1 || !strings.Contains(notices[0].Detail, "test/model gave no answer (unreachable)") {
		t.Errorf("notices = %+v, want the outage said by the failure after the one whose notice was lost", notices)
	}
	if markErr != nil {
		t.Errorf("mark: %v, want the outage marked once its notice is queued", markErr)
	}
}

func routingWithDecide(t *testing.T, baseURL string) string {
	t.Helper()
	var table map[string]any
	if err := json.Unmarshal([]byte(shippedRoutingJSON(t)), &table); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	table["decide"] = map[string]any{"model": "test/model", "key_env": "GOBLINS_DECIDE_TEST_KEY", "base_url": baseURL, "uses": map[string]bool{"kind": true}}
	data, err := json.Marshal(table)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRunSpawnRoutesByTheDecideModelsClassAndSaysSoOnTheRouteLine(t *testing.T) {
	// Arrange
	server, _ := decideStub(t, "security", 0.9)
	h, deps := routedRuntime(t, routingWithDecide(t, server.URL))
	got := captureSpawn(&deps, "spawned g20")
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"spawn", "g20", "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps)
	records, err := decide.ReadRecords(filepath.Join(h.State, "decide", "calls.jsonl"))

	// Assert
	if exit != 0 || got.Model != "gpt-6-astra" || got.Effort != "xhigh" {
		t.Fatalf("exit = %d, request = %+v; stderr=%s; want the deep lane", exit, *got, stderr.String())
	}
	if !strings.Contains(stdout.String(), "routed lane=deep class=security class_by=test/model-served@0.90 risk=high ") {
		t.Errorf("stdout = %q, want the model named as what chose the class", stdout.String())
	}
	if err != nil || len(records) != 1 || records[0].Item != "g20" {
		t.Errorf("records = %+v, %v; want the question recorded under the spawned task", records, err)
	}
}

func TestRunRoutePreviewsTheDecideModelsClassAndNamesIt(t *testing.T) {
	// Arrange
	server, _ := decideStub(t, "security", 0.9)
	_, deps := routedRuntime(t, routingWithDecide(t, server.URL))
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"route", "--project", `C:\project`, "Add a dark-mode toggle to the settings page."}, &stdout, &stderr, deps)

	// Assert
	var preview struct {
		TaskClass string `json:"task_class"`
		ClassBy   string `json:"class_by"`
		Risk      string `json:"risk"`
		Lane      routing.ExecutionLane
	}
	if exit != 0 || json.Unmarshal(stdout.Bytes(), &preview) != nil {
		t.Fatalf("exit %d, stdout %s, stderr %s", exit, stdout.String(), stderr.String())
	}
	if preview.TaskClass != "security" || preview.ClassBy != "test/model-served@0.90" || preview.Risk != "high" || preview.Lane.Name != "deep" {
		t.Errorf("preview = %+v, want the model's security on the deep lane, named as what chose it", preview)
	}
}

func TestRunSpawnWithAnExplicitHarnessAsksTheDecideModelNothing(t *testing.T) {
	for _, flags := range [][]string{{"--harness", "codex"}, {"--harness", "codex", "--auto"}} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			// Arrange
			server, calls := decideStub(t, "security", 0.9)
			h, deps := routedRuntime(t, routingWithDecide(t, server.URL))
			captureSpawn(&deps, "spawned g23")
			brief := briefWith(t, "Add a dark-mode toggle to the settings page.")
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(append([]string{"spawn", "g23", "--project", `C:\project`, "--brief", brief}, flags...), &stdout, &stderr, deps)

			// Assert
			if exit != 0 || stdout.String() != "spawned g23\n"+explicitRouteLine {
				t.Errorf("exit = %d, stdout = %q, stderr = %s; want the explicit route line as it was", exit, stdout.String(), stderr.String())
			}
			if _, err := os.Stat(filepath.Join(h.State, "decide")); len(*calls) != 0 || !os.IsNotExist(err) {
				t.Errorf("asked %d times, state/decide: %v; want nothing asked or recorded for an explicit harness", len(*calls), err)
			}
		})
	}
}

func TestRunSpawnFallsBackToTheKeywordRulesWhileTheDecideModelIsDownAndSaysSoOnce(t *testing.T) {
	// Arrange
	server, _ := decideStub(t, "security", 0.9)
	server.Close()
	h, deps := routedRuntime(t, routingWithDecide(t, server.URL))
	brief := briefWith(t, "Add a dark-mode toggle to the settings page.")
	var outputs []string

	// Act
	for _, id := range []string{"g21", "g22"} {
		captureSpawn(&deps, "spawned "+id)
		var stdout, stderr bytes.Buffer
		if exit := runWithRuntime([]string{"spawn", id, "--project", `C:\project`, "--brief", brief}, &stdout, &stderr, deps); exit != 0 {
			t.Fatalf("spawn %s: exit = %d; stderr=%s", id, exit, stderr.String())
		}
		outputs = append(outputs, stdout.String())
	}

	// Assert
	for _, output := range outputs {
		if !strings.Contains(output, "routed lane=build class=implementation class_by=rules decide=unreachable risk=normal ") {
			t.Errorf("stdout = %q, want the rules' lane with the model's failure named", output)
		}
	}
	if notices := decideNotices(t, h); len(notices) != 1 {
		t.Errorf("notices = %+v, want the outage said once for both spawns", notices)
	}
}

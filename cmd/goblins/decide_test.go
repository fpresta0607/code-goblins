package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/decide"
	"github.com/fpresta0607/code-goblins/internal/routing"
)

const decideTestKey = "test-decide-key-not-a-real-one"

// decideStub answers every question with value at certainty, and keeps what
// each question sent about its state.
func decideStub(t *testing.T, value string, certainty float64) (*httptest.Server, *[]string) {
	t.Helper()
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		json.NewDecoder(request.Body).Decode(&body)
		asked = append(asked, body.Messages[len(body.Messages)-1].Content)
		content, _ := json.Marshal(map[string]any{"value": value, "certainty": certainty})
		reply, _ := json.Marshal(map[string]any{
			"model":   "test/model-served",
			"choices": []map[string]any{{"message": map[string]string{"content": string(content)}}},
			"usage":   map[string]any{"prompt_tokens": 80, "completion_tokens": 6, "cost": 0.25},
		})
		io.WriteString(writer, string(reply))
	}))
	t.Cleanup(server.Close)
	return server, &asked
}

// decideStubKeyed is decideStub that answers only a request carrying the
// test key, and refuses any other as OpenRouter refuses a wrong key.
func decideStubKeyed(t *testing.T, value string, certainty float64) (*httptest.Server, *[]string) {
	t.Helper()
	inner, asked := decideStub(t, value, certainty)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer "+decideTestKey {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		inner.Config.Handler.ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)
	return server, asked
}

func runDecideCommand(t *testing.T, runtime commandRuntime, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	exit := runWithRuntime(append([]string{"decide"}, args...), &stdout, &stderr, runtime)
	return exit, stdout.String(), stderr.String()
}

func TestDecideKindIsOffUntilTheHomesRoutingNamesAModel(t *testing.T) {
	// Arrange
	h := testHome(t)
	brief := filepath.Join(h.Root, "brief.md")
	writeTestFile(t, brief, "Fix the crash when the board starts.\n")

	// Act
	exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "kind", "--brief", brief)

	// Assert
	if exit != 1 || stdout != "" || !strings.Contains(stderr, "goblins decide: off: name a model") {
		t.Errorf("exit %d, stdout %q, stderr %q; want off", exit, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(h.State, "decide")); !os.IsNotExist(err) {
		t.Errorf("state/decide: %v, want nothing recorded while off", err)
	}
}

func TestDecideKindAsksAboutTheWordsTheRulesReadAndRecordsTheirHashButNeverTheBriefOrTheKey(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, asked := decideStub(t, "debug", 0.9)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	writeTestFile(t, filepath.Join(h.Data, "routing.json"), `{"decide":{"model":"test/model","key_env":"GOBLINS_DECIDE_TEST_KEY","base_url":"`+server.URL+`"}}`)
	brief := filepath.Join(h.Root, "brief.md")
	writeTestFile(t, brief, "# Task\nFix the Crash when the Board starts.\n\n## Constraints\nKeep the Billing code untouched.\n")
	wantSent := "# task\nfix the crash when the board starts.\n"

	// Act
	exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "kind", "--brief", brief)
	record, err := os.ReadFile(filepath.Join(h.State, "decide", "calls.jsonl"))

	// Assert
	if exit != 0 || stdout != "kind: debug (test/model-served, certainty 0.90)\n" || stderr != "" || len(*asked) != 1 {
		t.Fatalf("exit %d, stdout %q, stderr %q after %d calls; want the answer", exit, stdout, stderr, len(*asked))
	}
	if (*asked)[0] != wantSent {
		t.Errorf("sent %q, want the lowercased ask without its constraints %q", (*asked)[0], wantSent)
	}
	if err != nil || !strings.Contains(string(record), `"outcome":"answered"`) || !strings.Contains(string(record), `"input_sha256":"`+decide.InputHash(routing.KindQuestion(), wantSent)+`"`) || strings.Contains(string(record), decideTestKey) || strings.Contains(strings.ToLower(string(record)), "the board starts") {
		t.Errorf("record = %s, %v; want the answer and the hash of what was sent without the key or the brief", record, err)
	}
}

func TestDecideKindSaysWhatIsWrongWithADecideBlockAndAsksNothing(t *testing.T) {
	for _, test := range []struct {
		name       string
		block      string
		wantStderr string
	}{
		{name: "no key variable", block: `"model":"test/model"`, wantStderr: `decide names model "test/model" but no key_env`},
		{name: "a percent floor", block: `"model":"test/model","key_env":"GOBLINS_DECIDE_TEST_KEY","floor":60`, wantStderr: "decide floor 60 is not at least 0 and below 1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			server, asked := decideStub(t, "debug", 0.9)
			t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
			table := filepath.Join(h.Data, "routing.json")
			writeTestFile(t, table, `{"decide":{`+test.block+`,"base_url":"`+server.URL+`"}}`)
			brief := filepath.Join(h.Root, "brief.md")
			writeTestFile(t, brief, "Fix the crash when the board starts.\n")

			// Act
			exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "kind", "--brief", brief)

			// Assert
			if exit != 1 || stdout != "" || !strings.Contains(stderr, "goblins decide: "+table+": "+test.wantStderr) || len(*asked) != 0 {
				t.Errorf("exit %d, stdout %q, stderr %q after %d calls; want 1 and %q with no call", exit, stdout, stderr, len(*asked), test.wantStderr)
			}
			if _, err := os.Stat(filepath.Join(h.State, "decide")); !os.IsNotExist(err) {
				t.Errorf("state/decide: %v, want nothing recorded", err)
			}
		})
	}
}

func TestDecideKindSaysNoneWhenTheModelIsDownOrUnsure(t *testing.T) {
	for _, test := range []struct {
		name       string
		isDown     bool
		certainty  float64
		wantOutput string
	}{
		{name: "down", isDown: true, certainty: 0.9, wantOutput: "kind: none, test/model gave no answer: unreachable\n"},
		{name: "unsure", certainty: 0.4, wantOutput: "kind: none, test/model-served's debug at certainty 0.40 is below 0.60\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			server, _ := decideStub(t, "debug", test.certainty)
			if test.isDown {
				server.Close()
			}
			t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
			writeTestFile(t, filepath.Join(h.Data, "routing.json"), `{"decide":{"model":"test/model","key_env":"GOBLINS_DECIDE_TEST_KEY","base_url":"`+server.URL+`"}}`)
			brief := filepath.Join(h.Root, "brief.md")
			writeTestFile(t, brief, "Fix the crash when the board starts.\n")

			// Act
			exit, stdout, _ := runDecideCommand(t, testCommandRuntimeForHome(h), "kind", "--brief", brief)

			// Assert
			if exit != 3 || stdout != test.wantOutput {
				t.Errorf("exit %d, stdout %q; want 3 and %q", exit, stdout, test.wantOutput)
			}
		})
	}
}

func TestDecideScoreReportsHowOftenTheModelWasRightAndWhatItSpent(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, asked := decideStub(t, "debug", 0.9)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	set := filepath.Join(h.Root, "kind.jsonl")
	writeTestFile(t, set, `{"id":"1","input":"Fix the crash when the board starts.","label":"debug"}
{"id":"2","input":"Audit the gate's records and report.","label":"scout"}
`)
	record := filepath.Join(h.Root, "calls.jsonl")

	// Act
	exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "score", "kind", "--set", set, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--budget-usd", "1", "--worst-usd", "0.25", "--base-url", server.URL)

	// Assert
	if exit != 0 || stderr != "" || len(*asked) != 2 {
		t.Fatalf("exit %d, stderr %q after %d calls; want both items asked", exit, stderr, len(*asked))
	}
	for _, want := range []string{"kind, test/model, 2 items\n", "answered 2 (right 1, 50%), abstained 0, failed 0\n", "spent $0.5000 as " + record + " counts it"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
	}
}

func TestDecideScoreStopsBeforeACallThatCouldCrossTheBudgetAndSaysSo(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, asked := decideStub(t, "debug", 0.9)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	set := filepath.Join(h.Root, "kind.jsonl")
	writeTestFile(t, set, `{"id":"1","input":"Fix the crash when the board starts.","label":"debug"}
{"id":"2","input":"Audit the gate's records and report.","label":"scout"}
`)
	record := filepath.Join(h.Root, "calls.jsonl")

	// Act
	exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "score", "kind", "--set", set, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--budget-usd", "0.3", "--worst-usd", "0.25", "--base-url", server.URL)

	// Assert
	if exit != 3 || stderr != "" || len(*asked) != 1 {
		t.Errorf("exit %d, stderr %q after %d calls; want 3 after one call", exit, stderr, len(*asked))
	}
	for _, want := range []string{"spent $0.2500 as " + record + " counts it", "stopped with 1 items unasked: the next call could cross $0.30\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
	}
}

func TestDecideScoreReusesTheRecordsAnswersAndReportsTheirMedianAndNinetiethPercentileTimes(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, asked := decideStub(t, "scout", 0.9)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	set := filepath.Join(h.Root, "kind.jsonl")
	record := filepath.Join(h.Root, "calls.jsonl")
	var items []string
	for index, milliseconds := range []int64{40, 15, 50, 20, 35} {
		input := fmt.Sprintf("fix crash %d", index)
		items = append(items, fmt.Sprintf(`{"id":"%d","input":"%s","label":"debug"}`, index, input))
		answer := decide.Answer{Outcome: decide.Answered, Value: "debug", Proposed: "debug", Certainty: 0.9, Model: "test/model", Milliseconds: milliseconds}
		if err := decide.Append(record, decide.Record{Use: "kind", Input: decide.InputHash(routing.KindQuestion(), routing.AskText(input)), Asked: "test/model", Answer: answer}); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, set, strings.Join(items, "\n")+"\n")

	// Act
	exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "score", "kind", "--set", set, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--budget-usd", "1", "--worst-usd", "0.25", "--base-url", server.URL)

	// Assert
	if exit != 0 || stderr != "" || len(*asked) != 0 {
		t.Errorf("exit %d, stderr %q after %d calls; want every item reused", exit, stderr, len(*asked))
	}
	for _, want := range []string{"answered 5 (right 5, 100%), abstained 0, failed 0\n", "spent $0.0000 as " + record + " counts it, median 35 ms, 90th percentile 50 ms\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
	}
}

func TestDecideRefusesWhatItCannotAskBeforeAnyCall(t *testing.T) {
	h := testHome(t)
	server, asked := decideStub(t, "debug", 0.9)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	writeTestFile(t, filepath.Join(h.Data, "routing.json"), `{"decide":{"model":"test/model","key_env":"GOBLINS_DECIDE_TEST_KEY","base_url":"`+server.URL+`"}}`)
	set := filepath.Join(h.Root, "kind.jsonl")
	writeTestFile(t, set, `{"id":"1","input":"Fix the crash.","label":"bugfix"}`+"\n")
	triageSet := filepath.Join(h.Root, "triage.jsonl")
	writeTestFile(t, triageSet, `{"id":"1","input":"{\"repository\":\"acme/widgets\",\"number\":7,\"title\":\"The list sorts by id\"}","label":"open"}`+"\n"+`{"id":"2","input":"Fix the crash.","label":"open"}`+"\n")
	record := filepath.Join(h.Root, "calls.jsonl")
	score := []string{"score", "kind", "--set", set, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--base-url", server.URL}
	scoreTriage := []string{"score", "triage", "--set", triageSet, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--base-url", server.URL, "--budget-usd", "1", "--worst-usd", "0.25"}
	overlapSet := filepath.Join(h.Root, "overlap.jsonl")
	writeTestFile(t, overlapSet, `{"id":"1","input":"Fix the crash.","label":"none"}`+"\n")
	scoreOverlap := []string{"score", "overlap", "--set", overlapSet, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--base-url", server.URL, "--budget-usd", "1", "--worst-usd", "0.25"}
	for _, test := range []struct {
		name       string
		args       []string
		wantExit   int
		wantStderr string
	}{
		{name: "nothing to ask", args: nil, wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "an unknown use", args: []string{"skills"}, wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "a score of an unknown use", args: []string{"score", "skills", "--set", set, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--budget-usd", "1", "--worst-usd", "0.25", "--base-url", server.URL}, wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "a triage score on an input that is no case", args: scoreTriage, wantExit: 1, wantStderr: "item 2: not a triage case"},
		{name: "an overlap score on an input that is no case", args: scoreOverlap, wantExit: 1, wantStderr: "item 1: not an overlap case"},
		{name: "kind with no brief", args: []string{"kind"}, wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "a score with no budget", args: append(score, "--worst-usd", "0.25"), wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "a score with no worst case", args: append(score, "--budget-usd", "1"), wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "a score on a label no answer can match", args: append(score, "--budget-usd", "1", "--worst-usd", "0.25"), wantExit: 1, wantStderr: `label "bugfix" is not an answer the kind question allows`},
		{name: "a score with an api it does not speak", args: append(score, "--budget-usd", "1", "--worst-usd", "0.25", "--api", "completions"), wantExit: 2, wantStderr: "decide api"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			exit, _, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), test.args...)

			// Assert
			if exit != test.wantExit || !strings.Contains(stderr, test.wantStderr) || len(*asked) != 0 {
				t.Errorf("exit %d, stderr %q after %d calls; want %d and %q with no call", exit, stderr, len(*asked), test.wantExit, test.wantStderr)
			}
		})
	}
}

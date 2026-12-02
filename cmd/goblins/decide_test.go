package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const decideTestKey = "test-decide-key-not-a-real-one"

// decideStub answers every question with value at certainty, and counts the
// questions.
func decideStub(t *testing.T, value string, certainty float64) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		content, _ := json.Marshal(map[string]any{"value": value, "certainty": certainty})
		reply, _ := json.Marshal(map[string]any{
			"model":   "test/model-served",
			"choices": []map[string]any{{"message": map[string]string{"content": string(content)}}},
			"usage":   map[string]any{"prompt_tokens": 80, "completion_tokens": 6, "cost": 0.25},
		})
		io.WriteString(writer, string(reply))
	}))
	t.Cleanup(server.Close)
	return server, &calls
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

func TestDecideKindPrintsTheAnswerAndRecordsItsHashButNeverTheBriefOrTheKey(t *testing.T) {
	// Arrange
	h := testHome(t)
	server, calls := decideStub(t, "debug", 0.9)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	writeTestFile(t, filepath.Join(h.Data, "routing.json"), `{"decide":{"model":"test/model","key_env":"GOBLINS_DECIDE_TEST_KEY","base_url":"`+server.URL+`"}}`)
	brief := filepath.Join(h.Root, "brief.md")
	writeTestFile(t, brief, "Fix the crash when the board starts.\n")

	// Act
	exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "kind", "--brief", brief)
	record, err := os.ReadFile(filepath.Join(h.State, "decide", "calls.jsonl"))

	// Assert
	if exit != 0 || stdout != "kind: debug (test/model-served, certainty 0.90)\n" || stderr != "" || *calls != 1 {
		t.Errorf("exit %d, stdout %q, stderr %q after %d calls; want the answer", exit, stdout, stderr, *calls)
	}
	if err != nil || !strings.Contains(string(record), `"outcome":"answered"`) || strings.Contains(string(record), decideTestKey) || strings.Contains(strings.ToLower(string(record)), "the board starts") {
		t.Errorf("record = %s, %v; want the answer without the key or the brief", record, err)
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
	server, calls := decideStub(t, "debug", 0.9)
	t.Setenv("GOBLINS_DECIDE_TEST_KEY", decideTestKey)
	set := filepath.Join(h.Root, "kind.jsonl")
	writeTestFile(t, set, `{"id":"1","input":"Fix the crash when the board starts.","label":"debug"}
{"id":"2","input":"Audit the gate's records and report.","label":"scout"}
`)
	record := filepath.Join(h.Root, "calls.jsonl")

	// Act
	exit, stdout, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), "score", "kind", "--set", set, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--budget-usd", "1", "--worst-usd", "0.25", "--base-url", server.URL)

	// Assert
	if exit != 0 || stderr != "" || *calls != 2 {
		t.Fatalf("exit %d, stderr %q after %d calls; want both items asked", exit, stderr, *calls)
	}
	for _, want := range []string{"kind, test/model, 2 items\n", "answered 2 (right 1, 50%), abstained 0, failed 0\n", "spent $0.5000 as " + record + " counts it"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
	}
}

func TestDecideRefusesWhatItCannotAskBeforeAnyCall(t *testing.T) {
	h := testHome(t)
	server, calls := decideStub(t, "debug", 0.9)
	set := filepath.Join(h.Root, "kind.jsonl")
	writeTestFile(t, set, `{"id":"1","input":"Fix the crash.","label":"bugfix"}`+"\n")
	record := filepath.Join(h.Root, "calls.jsonl")
	score := []string{"score", "kind", "--set", set, "--model", "test/model", "--key-env", "GOBLINS_DECIDE_TEST_KEY", "--record", record, "--base-url", server.URL}
	for _, test := range []struct {
		name       string
		args       []string
		wantExit   int
		wantStderr string
	}{
		{name: "nothing to ask", args: nil, wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "an unknown use", args: []string{"triage", "--brief", set}, wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "kind with no brief", args: []string{"kind"}, wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "a score with no budget", args: score, wantExit: 2, wantStderr: "usage: goblins decide"},
		{name: "a score on a label no answer can match", args: append(score, "--budget-usd", "1"), wantExit: 1, wantStderr: `label "bugfix" is not an answer the kind question allows`},
		{name: "a score with an api it does not speak", args: append(score, "--budget-usd", "1", "--api", "completions"), wantExit: 2, wantStderr: "decide api"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			exit, _, stderr := runDecideCommand(t, testCommandRuntimeForHome(h), test.args...)

			// Assert
			if exit != test.wantExit || !strings.Contains(stderr, test.wantStderr) || *calls != 0 {
				t.Errorf("exit %d, stderr %q after %d calls; want %d and %q with no call", exit, stderr, *calls, test.wantExit, test.wantStderr)
			}
		})
	}
}

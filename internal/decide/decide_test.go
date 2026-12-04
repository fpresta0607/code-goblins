package decide

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testKey = "test-key-not-a-real-one"

var testQuestion = Question{
	Use:          "kind",
	Instructions: "Say which kind of work this is.",
	Options:      []Option{{Value: "debug", Meaning: "find and fix a bug"}, {Value: "scout", Meaning: "investigate and report"}},
}

// stub serves one reply and keeps what each request carried.
type stub struct {
	server   *httptest.Server
	paths    []string
	auths    []string
	bodies   []string
	status   int
	response string
}

func newStub(t *testing.T, status int, response string) *stub {
	t.Helper()
	s := &stub{status: status, response: response}
	s.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		s.paths, s.auths, s.bodies = append(s.paths, request.URL.Path), append(s.auths, request.Header.Get("Authorization")), append(s.bodies, string(body))
		writer.WriteHeader(s.status)
		io.WriteString(writer, s.response)
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *stub) client(api string) Client {
	return Client{Settings: Settings{Model: "test/model", API: api, KeyEnv: "TEST_DECIDE_KEY", BaseURL: s.server.URL}, Key: func(name string) (string, error) {
		if name == "TEST_DECIDE_KEY" {
			return testKey, nil
		}
		return "", nil
	}}
}

func chatReply(value string, certainty float64) string {
	content, _ := json.Marshal(map[string]any{"value": value, "certainty": certainty})
	reply, _ := json.Marshal(map[string]any{
		"model":   "test/model-served",
		"choices": []map[string]any{{"message": map[string]string{"content": string(content)}}},
		"usage":   map[string]any{"prompt_tokens": 120, "completion_tokens": 9, "cost": 0.0002},
	})
	return string(reply)
}

func systemOneReply(choice string, confidence float64) string {
	reply, _ := json.Marshal(map[string]any{
		"model":   "test/model-served",
		"answers": map[string]any{"kind": map[string]any{"type": "choice", "choice": choice, "confidence": confidence}},
		"usage":   map[string]any{"input_tokens": 120, "output_tokens": 9, "cost": 0.0002},
	})
	return string(reply)
}

func TestAskReturnsTheModelsOptionWithItsCertaintyTokensAndCost(t *testing.T) {
	for _, test := range []struct {
		api, reply, path string
	}{
		{APIChat, chatReply("debug", 0.9), "/chat/completions"},
		{APISystemOne, systemOneReply("debug", 0.9), "/systemone"},
	} {
		t.Run(test.api, func(t *testing.T) {
			// Arrange
			server := newStub(t, http.StatusOK, test.reply)

			// Act
			answer := server.client(test.api).Ask(context.Background(), testQuestion, "the board crashes on start")

			// Assert
			want := Answer{Outcome: Answered, Value: "debug", Proposed: "debug", Certainty: 0.9, Model: "test/model-served", InputTokens: 120, OutputTokens: 9, CostUSD: 0.0002, IsCostReported: true}
			answer.Milliseconds = 0
			if answer != want {
				t.Errorf("answer = %+v, want %+v", answer, want)
			}
			if len(server.paths) != 1 || server.paths[0] != test.path || server.auths[0] != "Bearer "+testKey {
				t.Errorf("requests went to %v with %d authorizations, want one to %s with the key", server.paths, len(server.auths), test.path)
			}
			if strings.Contains(server.bodies[0], testKey) || !strings.Contains(server.bodies[0], "the board crashes on start") || !strings.Contains(server.bodies[0], "find and fix a bug") {
				t.Errorf("body = %s, want the state and the options and never the key", server.bodies[0])
			}
		})
	}
}

func TestAskSendsTheChatModelTheOptionsAsAStrictClosedSet(t *testing.T) {
	// Arrange
	server := newStub(t, http.StatusOK, chatReply("scout", 0.8))

	// Act
	server.client(APIChat).Ask(context.Background(), testQuestion, "audit the gate")

	// Assert
	var request struct {
		ResponseFormat struct {
			JSONSchema struct {
				Strict bool `json:"strict"`
				Schema struct {
					Properties struct {
						Value struct {
							Enum []string `json:"enum"`
						} `json:"value"`
					} `json:"properties"`
				} `json:"schema"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}
	if err := json.Unmarshal([]byte(server.bodies[0]), &request); err != nil {
		t.Fatal(err)
	}
	schema := request.ResponseFormat.JSONSchema
	if !schema.Strict || strings.Join(schema.Schema.Properties.Value.Enum, ",") != "debug,scout" {
		t.Errorf("schema = %+v, want a strict enum of debug and scout", schema)
	}
}

func TestAskAbstainsBelowTheFloorAndKeepsWhatTheModelProposed(t *testing.T) {
	for _, test := range []struct {
		name        string
		floor       float64
		certainty   float64
		wantOutcome Outcome
		wantReason  string
		isValueKept bool
	}{
		{name: "under the default floor", certainty: 0.59, wantOutcome: Abstained, wantReason: "below 0.60"},
		{name: "at the default floor", certainty: 0.6, wantOutcome: Answered, isValueKept: true},
		{name: "under a floor the settings raise", floor: 0.8, certainty: 0.79, wantOutcome: Abstained, wantReason: "below 0.80"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			server := newStub(t, http.StatusOK, chatReply("scout", test.certainty))
			client := server.client(APIChat)
			client.Settings.Floor = test.floor

			// Act
			answer := client.Ask(context.Background(), testQuestion, "audit the gate")

			// Assert
			if answer.Outcome != test.wantOutcome || answer.Reason != test.wantReason || answer.Proposed != "scout" || (answer.Value == "scout") != test.isValueKept {
				t.Errorf("answer = %+v, want %s with reason %q and scout proposed", answer, test.wantOutcome, test.wantReason)
			}
		})
	}
}

func TestAskFailsWithAReasonAndNoValueOnAnyBadReply(t *testing.T) {
	for _, test := range []struct {
		name       string
		api        string
		status     int
		reply      string
		wantReason string
	}{
		{name: "key rejected", api: APIChat, status: http.StatusUnauthorized, reply: `{}`, wantReason: "key-rejected"},
		{name: "no credit", api: APIChat, status: http.StatusPaymentRequired, reply: `{}`, wantReason: "no-credit"},
		{name: "rate limited", api: APISystemOne, status: http.StatusTooManyRequests, reply: `{}`, wantReason: "rate-limited"},
		{name: "server error", api: APIChat, status: http.StatusBadGateway, reply: `{}`, wantReason: "http-502"},
		{name: "not json", api: APIChat, status: http.StatusOK, reply: `<html>`, wantReason: "schema"},
		{name: "no choices", api: APIChat, status: http.StatusOK, reply: `{"choices":[]}`, wantReason: "schema"},
		{name: "a value outside the set", api: APIChat, status: http.StatusOK, reply: chatReply("security", 0.95), wantReason: "schema"},
		{name: "a certainty above one", api: APIChat, status: http.StatusOK, reply: chatReply("debug", 1.5), wantReason: "schema"},
		{name: "a certainty below zero", api: APISystemOne, status: http.StatusOK, reply: systemOneReply("debug", -0.1), wantReason: "schema"},
		{name: "no answer to the question", api: APISystemOne, status: http.StatusOK, reply: `{"answers":{}}`, wantReason: "schema"},
		{name: "a choice outside the set", api: APISystemOne, status: http.StatusOK, reply: systemOneReply("security", 0.95), wantReason: "schema"},
		{name: "a reply too long", api: APIChat, status: http.StatusOK, reply: strings.Repeat(" ", maxReplyBytes+1), wantReason: "too-long"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			server := newStub(t, test.status, test.reply)

			// Act
			answer := server.client(test.api).Ask(context.Background(), testQuestion, "the board crashes on start")

			// Assert
			if answer.Outcome != Failed || answer.Reason != test.wantReason || answer.Value != "" {
				t.Errorf("answer = %+v, want failed with reason %q and no value", answer, test.wantReason)
			}
		})
	}
}

func TestAskFailsWithoutARequestWhenItHasNoKeyOrNoModel(t *testing.T) {
	for _, test := range []struct {
		name       string
		settings   func(*Settings)
		key        func(string) (string, error)
		wantReason string
	}{
		{name: "the key variable is empty", settings: func(*Settings) {}, key: func(string) (string, error) { return "", nil }, wantReason: "no-key"},
		{name: "the key store cannot be read", settings: func(*Settings) {}, key: func(string) (string, error) { return "", errors.New("vault locked") }, wantReason: "key-store"},
		{name: "no model", settings: func(settings *Settings) { settings.Model = "" }, wantReason: "settings"},
		{name: "a plain http address off this machine", settings: func(settings *Settings) { settings.BaseURL = "http://example.com" }, wantReason: "settings"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			server := newStub(t, http.StatusOK, chatReply("debug", 0.9))
			client := server.client(APIChat)
			test.settings(&client.Settings)
			if test.key != nil {
				client.Key = test.key
			}

			// Act
			answer := client.Ask(context.Background(), testQuestion, "the board crashes on start")

			// Assert
			if answer.Outcome != Failed || answer.Reason != test.wantReason || len(server.paths) != 0 {
				t.Errorf("answer = %+v after %d requests, want failed with reason %q and no request", answer, len(server.paths), test.wantReason)
			}
		})
	}
}

func TestAskFailsAsUnreachableWhenNothingAnswersAndAsCancelledWhenItsCallerStops(t *testing.T) {
	// Arrange
	down := newStub(t, http.StatusOK, chatReply("debug", 0.9))
	down.server.Close()
	up := newStub(t, http.StatusOK, chatReply("debug", 0.9))
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	unreachable := down.client(APIChat).Ask(context.Background(), testQuestion, "state")
	stopped := up.client(APIChat).Ask(cancelled, testQuestion, "state")

	// Assert
	if unreachable.Outcome != Failed || unreachable.Reason != "unreachable" || unreachable.Model != "test/model" {
		t.Errorf("model down: %+v, want failed as unreachable naming the model asked", unreachable)
	}
	if stopped.Outcome != Failed || stopped.Reason != "cancelled" {
		t.Errorf("caller stopped: %+v, want failed as cancelled", stopped)
	}
}

func TestAskFailsAsTimeoutWhenItsCallersDeadlinePassesFirst(t *testing.T) {
	// Arrange
	unreached := &stub{server: httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		t.Error("a request reached the server after its caller's deadline had passed")
	}))}
	t.Cleanup(unreached.server.Close)
	deadline, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	// Act
	answer := unreached.client(APIChat).Ask(deadline, testQuestion, "state")

	// Assert
	if answer.Outcome != Failed || answer.Reason != "timeout" || answer.Value != "" {
		t.Errorf("answer = %+v, want failed as timeout with no value", answer)
	}
}

func TestSettingsCheckRefusesWhatNoQuestionCouldBeAskedWith(t *testing.T) {
	for _, test := range []struct {
		name      string
		settings  Settings
		wantError string
	}{
		{name: "off", settings: Settings{}},
		{name: "on", settings: Settings{Model: "m", KeyEnv: "K", API: APISystemOne, Floor: 0.8, BaseURL: "https://openrouter.ai/api/v1"}},
		{name: "a loopback address", settings: Settings{Model: "m", KeyEnv: "K", BaseURL: "http://127.0.0.1:8080"}},
		{name: "no key variable", settings: Settings{Model: "m"}, wantError: "no key_env"},
		{name: "an unknown api", settings: Settings{Model: "m", KeyEnv: "K", API: "completions"}, wantError: "api"},
		{name: "a floor of one", settings: Settings{Model: "m", KeyEnv: "K", Floor: 1}, wantError: "floor"},
		{name: "a negative floor", settings: Settings{Model: "m", KeyEnv: "K", Floor: -0.1}, wantError: "floor"},
		{name: "plain http", settings: Settings{Model: "m", KeyEnv: "K", BaseURL: "http://openrouter.ai/api/v1"}, wantError: "base_url"},
		{name: "no host", settings: Settings{Model: "m", KeyEnv: "K", BaseURL: "https://"}, wantError: "base_url"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			err := test.settings.Check()

			// Assert
			if test.wantError == "" && err != nil || test.wantError != "" && (err == nil || !strings.Contains(err.Error(), test.wantError)) {
				t.Errorf("Check() = %v, want an error naming %q", err, test.wantError)
			}
		})
	}
}

func TestAskTakesTheHigherOfTheSettingsFloorAndTheQuestionsOwn(t *testing.T) {
	for _, test := range []struct {
		name          string
		settingsFloor float64
		questionFloor float64
		wantOutcome   Outcome
		wantReason    string
	}{
		{name: "the question's floor over the default", questionFloor: 0.8, wantOutcome: Abstained, wantReason: "below 0.80"},
		{name: "the settings' floor over the question's", settingsFloor: 0.9, questionFloor: 0.8, wantOutcome: Abstained, wantReason: "below 0.90"},
		{name: "the default over a lower question floor", questionFloor: 0.5, wantOutcome: Answered},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			server := newStub(t, http.StatusOK, chatReply("scout", 0.75))
			client := server.client(APIChat)
			client.Settings.Floor = test.settingsFloor
			question := testQuestion
			question.Floor = test.questionFloor

			// Act
			answer := client.Ask(context.Background(), question, "audit the gate")

			// Assert
			if answer.Outcome != test.wantOutcome || answer.Reason != test.wantReason {
				t.Errorf("answer = %+v, want %s with reason %q", answer, test.wantOutcome, test.wantReason)
			}
		})
	}
}

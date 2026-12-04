// Package decide asks a small model one closed-set question and returns one
// of the question's own answers with the model's certainty, or an abstention:
// below the floor, and on any failure, it abstains, so its caller goes on by
// its own rules (#3034). It is off until the home's routing.json names a
// model and the environment variable that holds the user's own key: no key
// ships with the product, and none is read from anywhere else.
package decide

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is OpenRouter's API, which serves chat models and
	// TypeSafe's System One decision models under one key.
	DefaultBaseURL = "https://openrouter.ai/api/v1"
	// DefaultFloor is the certainty below which an answer is an abstention,
	// the floor Infinitary's decision models use.
	DefaultFloor = 0.6
	// APIChat asks a chat model through chat completions with a strict JSON
	// schema whose answer field is the question's closed set.
	APIChat = "chat"
	// APISystemOne asks a decision model through TypeSafe's System One
	// protocol, which OpenRouter serves at /systemone.
	APISystemOne = "system-one"
	// Timeout bounds one question, connection and answer together. A spawn
	// waits on it, and a decision takes about a second at most.
	Timeout = 10 * time.Second
	// maxReplyBytes bounds a reply read: a decision is a few hundred bytes.
	maxReplyBytes = 64 << 10
	// maxOutputTokens bounds a chat model's answer and its low reasoning.
	maxOutputTokens = 2000
)

var errReplyTooLong = errors.New("reply too long")

// Settings is the decide block of the home's routing.json. With no model it
// is off.
type Settings struct {
	Model  string `json:"model"`
	API    string `json:"api,omitempty"`
	KeyEnv string `json:"key_env,omitempty"`
	// KeyProject is the project whose scope in the home's credential store
	// holds the key, read when the environment does not hold KeyEnv.
	KeyProject string  `json:"key_project,omitempty"`
	Floor      float64 `json:"floor,omitempty"`
	BaseURL    string  `json:"base_url,omitempty"`
	// Uses switches each use of the model on by itself; each is off until
	// its switch is on.
	Uses Uses `json:"uses,omitzero"`
	// Projects names the projects whose text may be sent to the model; with
	// none named, every project's may.
	Projects []string `json:"projects,omitempty"`
}

// Uses holds one switch for each use the fleet asks the model on its own.
type Uses struct {
	// Kind asks a brief's class before a spawn, a route and a resume's
	// reroute choose its lane.
	Kind bool `json:"kind,omitempty"`
	// Overlap asks, while goblins run, whether two live goblins of one
	// repository overlap, once their branches share a file or an issue.
	Overlap bool `json:"overlap,omitempty"`
}

// IsOn says whether the settings name a model to ask.
func (s Settings) IsOn() bool { return s.Model != "" }

// Check refuses settings a question could not be asked with.
func (s Settings) Check() error {
	if !s.IsOn() {
		return nil
	}
	if s.KeyEnv == "" {
		return fmt.Errorf("decide names model %q but no key_env, the environment variable that holds the user's own key", s.Model)
	}
	if s.API != "" && s.API != APIChat && s.API != APISystemOne {
		return fmt.Errorf("decide api %q is neither %q nor %q", s.API, APIChat, APISystemOne)
	}
	if s.Floor < 0 || s.Floor >= 1 {
		return fmt.Errorf("decide floor %v is not at least 0 and below 1", s.Floor)
	}
	if s.BaseURL != "" {
		base, err := url.Parse(s.BaseURL)
		if err != nil || base.Host == "" || base.Scheme != "https" && !(base.Scheme == "http" && isLoopback(base.Hostname())) {
			return fmt.Errorf("decide base_url %q is not an https address", s.BaseURL)
		}
	}
	return nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func (s Settings) api() string {
	if s.API == "" {
		return APIChat
	}
	return s.API
}

func (s Settings) floor() float64 {
	if s.Floor == 0 {
		return DefaultFloor
	}
	return s.Floor
}

func (s Settings) baseURL() string {
	if s.BaseURL == "" {
		return DefaultBaseURL
	}
	return strings.TrimRight(s.BaseURL, "/")
}

// Option is one answer a question allows, with what it means.
type Option struct {
	Value   string
	Meaning string
}

// Question is one closed-set question: its use names it in the record.
type Question struct {
	Use          string
	Instructions string
	Options      []Option
	// Floor is the certainty this question's answer needs when it asks more
	// than the settings' floor.
	Floor float64
}

func (q Question) allows(value string) bool {
	for _, option := range q.Options {
		if option.Value == value {
			return true
		}
	}
	return false
}

// Outcome says whether a question was answered.
type Outcome string

const (
	// Answered is an answer at or above the floor.
	Answered Outcome = "answered"
	// Abstained is an answer below the floor, which its caller does not use.
	Abstained Outcome = "abstained"
	// Failed is a question no answer came back for, which abstains too.
	Failed Outcome = "failed"
)

// Answer is what one question got back. Only an answered one has a Value.
type Answer struct {
	Outcome Outcome `json:"outcome"`
	Value   string  `json:"value,omitempty"`
	// Proposed is the option the model chose, also when it abstained.
	Proposed  string  `json:"proposed,omitempty"`
	Certainty float64 `json:"certainty"`
	// Reason is one short word for a failure, or the floor an abstention
	// was under.
	Reason string `json:"reason,omitempty"`
	// Model is the model that answered, as its reply names it, else the one
	// asked.
	Model        string `json:"model"`
	InputTokens  int    `json:"input_tokens,omitempty"`
	OutputTokens int    `json:"output_tokens,omitempty"`
	// CostUSD is the cost the reply reports, when IsCostReported.
	CostUSD        float64 `json:"cost_usd"`
	IsCostReported bool    `json:"cost_reported"`
	Milliseconds   int64   `json:"ms"`
}

// Client asks questions with one model's settings.
type Client struct {
	Settings Settings
	// Key reads the key from the variable Settings.KeyEnv names.
	Key func(string) (string, error)
	// HTTP makes the call; nil uses http.DefaultClient under Timeout.
	HTTP *http.Client
}

// Ask asks one question about state and returns its answer. It never
// returns an error: a question that got no usable answer is Failed, with a
// reason, and its caller goes on without it.
func (c Client) Ask(ctx context.Context, question Question, state string) Answer {
	started := time.Now()
	answer := c.ask(ctx, question, state)
	answer.Milliseconds = time.Since(started).Milliseconds()
	if answer.Model == "" {
		answer.Model = c.Settings.Model
	}
	return answer
}

func (c Client) ask(ctx context.Context, question Question, state string) Answer {
	if err := c.Settings.Check(); err != nil || !c.Settings.IsOn() {
		return Answer{Outcome: Failed, Reason: "settings"}
	}
	key, err := c.Key(c.Settings.KeyEnv)
	if err != nil {
		return Answer{Outcome: Failed, Reason: "key-store"}
	}
	if key == "" {
		return Answer{Outcome: Failed, Reason: "no-key"}
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	address, request := c.Settings.baseURL()+"/chat/completions", chatRequest(c.Settings.Model, question, state)
	if c.Settings.api() == APISystemOne {
		address, request = c.Settings.baseURL()+"/systemone", systemOneRequest(c.Settings.Model, question, state)
	}
	reply, status, err := c.post(ctx, address, key, request)
	switch {
	case err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Answer{Outcome: Failed, Reason: "timeout"}
	case err != nil && ctx.Err() != nil:
		return Answer{Outcome: Failed, Reason: "cancelled"}
	case errors.Is(err, errReplyTooLong):
		return Answer{Outcome: Failed, Reason: "too-long"}
	case err != nil:
		return Answer{Outcome: Failed, Reason: "unreachable"}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return Answer{Outcome: Failed, Reason: "key-rejected"}
	case status == http.StatusPaymentRequired:
		return Answer{Outcome: Failed, Reason: "no-credit"}
	case status == http.StatusTooManyRequests:
		return Answer{Outcome: Failed, Reason: "rate-limited"}
	case status < 200 || status > 299:
		return Answer{Outcome: Failed, Reason: fmt.Sprintf("http-%d", status)}
	}
	var answer Answer
	if c.Settings.api() == APISystemOne {
		answer = readSystemOne(reply, question.Use)
	} else {
		answer = readChat(reply)
	}
	if answer.Outcome == Failed {
		return answer
	}
	if !question.allows(answer.Proposed) || answer.Certainty < 0 || answer.Certainty > 1 {
		return Answer{Outcome: Failed, Reason: "schema", Model: answer.Model, InputTokens: answer.InputTokens, OutputTokens: answer.OutputTokens, CostUSD: answer.CostUSD, IsCostReported: answer.IsCostReported}
	}
	return c.Settings.settle(answer, question)
}

// settle makes the model's proposal an answer at or above the floor, the
// settings' or the question's whichever is higher, and an abstention below
// it.
func (s Settings) settle(answer Answer, question Question) Answer {
	answer.Value, answer.Reason = "", ""
	if floor := max(s.floor(), question.Floor); answer.Certainty < floor {
		answer.Outcome, answer.Reason = Abstained, fmt.Sprintf("below %.2f", floor)
		return answer
	}
	answer.Outcome, answer.Value = Answered, answer.Proposed
	return answer
}

// post sends one request and reads its reply, bounded. The key goes only in
// the Authorization header.
func (c Client) post(ctx context.Context, address, key string, request any) ([]byte, int, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, 0, err
	}
	call, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	call.Header.Set("Authorization", "Bearer "+key)
	call.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(call)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(response.Body, maxReplyBytes+1))
	if err != nil {
		return nil, response.StatusCode, err
	}
	if len(reply) > maxReplyBytes {
		return nil, response.StatusCode, errReplyTooLong
	}
	return reply, response.StatusCode, nil
}

// usage is the token and cost part of a reply, in either protocol's names.
type usage struct {
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
	InputTokens      int      `json:"input_tokens"`
	OutputTokens     int      `json:"output_tokens"`
	Cost             *float64 `json:"cost"`
}

func (u usage) fill(answer *Answer) {
	answer.InputTokens, answer.OutputTokens = max(u.PromptTokens, u.InputTokens), max(u.CompletionTokens, u.OutputTokens)
	if u.Cost != nil {
		answer.CostUSD, answer.IsCostReported = *u.Cost, true
	}
}

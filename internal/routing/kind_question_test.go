package routing

import (
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/decide"
)

func TestKindQuestionOffersEveryClassTheKeywordRulesChooseOnceEach(t *testing.T) {
	// Arrange
	classes := []TaskClass{Scout, Mechanical, Implementation, Architecture, Review, Verification, Debug, Migration, Deployment, Security, Rescue}

	// Act
	question := KindQuestion()

	// Assert
	seen := map[string]int{}
	for _, option := range question.Options {
		seen[option.Value]++
		if option.Meaning == "" {
			t.Errorf("option %s says nothing of what it means", option.Value)
		}
	}
	for _, class := range classes {
		if seen[string(class)] != 1 {
			t.Errorf("class %s is offered %d times, want once", class, seen[string(class)])
		}
	}
	if len(question.Options) != len(classes) || question.Use != "kind" {
		t.Errorf("question = %s with %d options, want kind with the %d classes only", question.Use, len(question.Options), len(classes))
	}
}

func TestLoadReadsTheDecideBlockAndKeepsTheRulesWhenNoQuestionCouldBeAskedWithIt(t *testing.T) {
	for _, test := range []struct {
		name      string
		block     string
		want      decide.Settings
		wantError string
	}{
		{name: "no block is off"},
		{name: "a model and its key variable", block: `{"model":"anthropic/claude-haiku-5.5","key_env":"OPENROUTER_API_KEY","floor":0.8}`, want: decide.Settings{Model: "anthropic/claude-haiku-5.5", KeyEnv: "OPENROUTER_API_KEY", Floor: 0.8}},
		{name: "a model with no key variable", block: `{"model":"m"}`, want: decide.Settings{Model: "m"}, wantError: "no key_env"},
		{name: "a percent floor", block: `{"model":"m","key_env":"K","floor":60}`, want: decide.Settings{Model: "m", KeyEnv: "K", Floor: 60}, wantError: "floor"},
		{name: "an api it does not speak", block: `{"model":"m","key_env":"K","api":"systemone"}`, want: decide.Settings{Model: "m", KeyEnv: "K", API: "systemone"}, wantError: "api"},
		{name: "a plain http address off this machine", block: `{"model":"m","key_env":"K","base_url":"http://192.168.1.5:8080"}`, want: decide.Settings{Model: "m", KeyEnv: "K", BaseURL: "http://192.168.1.5:8080"}, wantError: "base_url"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			policy := `{"rules":[{"fault":"rate-limit","switch":{"harness":"codex"}}]`
			if test.block != "" {
				policy += `,"decide":` + test.block
			}
			write(t, dir, policy+"}")

			// Act
			loaded, err := Load(dir)
			checkErr := loaded.Decide.Check()

			// Assert
			if err != nil || len(loaded.Rules) != 1 || loaded.Decide != test.want {
				t.Errorf("Load = %d rules, decide %+v, %v; want the rule kept and decide %+v", len(loaded.Rules), loaded.Decide, err, test.want)
			}
			if test.wantError == "" && checkErr != nil || test.wantError != "" && (checkErr == nil || !strings.Contains(checkErr.Error(), test.wantError)) {
				t.Errorf("Check() = %v, want an error naming %q", checkErr, test.wantError)
			}
		})
	}
}

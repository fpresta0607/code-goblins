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

func TestLoadReadsTheDecideBlockAndRefusesOneThatNamesNoKeyVariable(t *testing.T) {
	for _, test := range []struct {
		name      string
		policy    string
		want      decide.Settings
		wantError string
	}{
		{name: "no block is off", policy: `{"rules":[]}`},
		{name: "a model and its key variable", policy: `{"decide":{"model":"anthropic/claude-haiku-5.5","key_env":"OPENROUTER_API_KEY","floor":0.8}}`, want: decide.Settings{Model: "anthropic/claude-haiku-5.5", KeyEnv: "OPENROUTER_API_KEY", Floor: 0.8}},
		{name: "a model with no key variable", policy: `{"decide":{"model":"anthropic/claude-haiku-5.5"}}`, wantError: "no key_env"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			write(t, dir, test.policy)

			// Act
			policy, err := Load(dir)

			// Assert
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Errorf("err = %v, want a refusal naming %q", err, test.wantError)
				}
				return
			}
			if err != nil || policy.Decide != test.want || policy.Decide.IsOn() != (test.want.Model != "") {
				t.Errorf("decide = %+v, %v; want %+v", policy.Decide, err, test.want)
			}
		})
	}
}

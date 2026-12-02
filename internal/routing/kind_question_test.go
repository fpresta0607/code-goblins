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

func TestClassifyAskingTakesAnAnswerWithItsRiskAndKeepsTheRulesOtherwise(t *testing.T) {
	const ordinary = "# Brief x\n\n## Task\n\nAdd a dark-mode toggle to the settings page.\n"
	const payment = "# Brief x\n\n## Task\n\nAdd Apple Pay to the Stripe checkout flow.\n"
	for _, test := range []struct {
		name      string
		brief     string
		answer    decide.Answer
		wantClass TaskClass
		wantRisk  string
	}{
		{name: "an answer of a high-risk class", brief: ordinary, answer: decide.Answer{Outcome: decide.Answered, Value: "security", Proposed: "security", Certainty: 0.9}, wantClass: Security, wantRisk: "high"},
		{name: "an answer of an ordinary class over the rules' high-risk one", brief: payment, answer: decide.Answer{Outcome: decide.Answered, Value: "implementation", Proposed: "implementation", Certainty: 0.9}, wantClass: Implementation, wantRisk: "normal"},
		{name: "an abstention", brief: payment, answer: decide.Answer{Outcome: decide.Abstained, Proposed: "implementation", Certainty: 0.4}, wantClass: Security, wantRisk: "high"},
		{name: "a failure", brief: ordinary, answer: decide.Answer{Outcome: decide.Failed, Reason: "unreachable"}, wantClass: Implementation, wantRisk: "normal"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			var asked []string
			ask := func(question decide.Question, state string) decide.Answer {
				asked = append(asked, question.Use+": "+state)
				return test.answer
			}

			// Act
			assessment, answer := ClassifyAsking(test.brief, ask)

			// Assert
			rules := Classify(test.brief)
			if assessment.Class != test.wantClass || assessment.Risk != test.wantRisk || answer != test.answer {
				t.Errorf("assessment = %+v, answer %+v; want %s/%s", assessment, answer, test.wantClass, test.wantRisk)
			}
			if assessment.Complexity != rules.Complexity || assessment.IsVerification != rules.IsVerification {
				t.Errorf("assessment = %+v, want the rules' complexity and verification reading %+v", assessment, rules)
			}
			if len(asked) != 1 || asked[0] != "kind: "+AskText(test.brief) {
				t.Errorf("asked %q, want the kind question once about the brief's ask", asked)
			}
		})
	}
}

func TestClassifyAskingLetsTheDeliveryKindDecideScoutWithoutAsking(t *testing.T) {
	// Arrange
	brief := "# Brief x\n\n## Task\n\nAdd a dark-mode toggle to the settings page.\n\n## Delivery\n\nkind: scout\n"
	isAsked := false

	// Act
	assessment, answer := ClassifyAsking(brief, func(decide.Question, string) decide.Answer {
		isAsked = true
		return decide.Answer{Outcome: decide.Answered, Value: "implementation"}
	})

	// Assert
	if isAsked || assessment.Class != Scout || answer.Outcome != "" {
		t.Errorf("assessment = %+v, answer %+v, asked %v; want scout with nothing asked", assessment, answer, isAsked)
	}
}

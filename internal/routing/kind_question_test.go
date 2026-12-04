package routing

import (
	"reflect"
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
		{name: "a key project and the kind switch", block: `{"model":"typesafe/jev-1.14","api":"system-one","key_env":"OPENROUTER_API_KEY","key_project":"home","uses":{"kind":true},"projects":["home"]}`, want: decide.Settings{Model: "typesafe/jev-1.14", API: "system-one", KeyEnv: "OPENROUTER_API_KEY", KeyProject: "home", Uses: decide.Uses{Kind: true}, Projects: []string{"home"}}},
		{name: "the overlap switch", block: `{"model":"m","key_env":"K","uses":{"overlap":true}}`, want: decide.Settings{Model: "m", KeyEnv: "K", Uses: decide.Uses{Overlap: true}}},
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
			if err != nil || len(loaded.Rules) != 1 || !reflect.DeepEqual(loaded.Decide, test.want) {
				t.Errorf("Load = %d rules, decide %+v, %v; want the rule kept and decide %+v", len(loaded.Rules), loaded.Decide, err, test.want)
			}
			if test.wantError == "" && checkErr != nil || test.wantError != "" && (checkErr == nil || !strings.Contains(checkErr.Error(), test.wantError)) {
				t.Errorf("Check() = %v, want an error naming %q", checkErr, test.wantError)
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

// A brief whose Delivery names a kind other than scout never becomes a scout
// by its words in the rules, so a scout answer is not taken for it either,
// while any other answer is (#3034's review).
func TestClassifyAskingTakesNoScoutAnswerForABriefWhoseDeliveryNamesAnotherKind(t *testing.T) {
	const ship = "# Brief x\n\n## Task\n\nInvestigate why the export drops rows, and fix it.\n\n## Delivery\n\nkind: ship\n"
	for _, test := range []struct {
		name        string
		answer      decide.Answer
		wantClass   TaskClass
		wantOutcome decide.Outcome
	}{
		{name: "a scout answer", answer: decide.Answer{Outcome: decide.Answered, Value: "scout", Proposed: "scout", Certainty: 0.95}, wantClass: Classify(ship).Class, wantOutcome: decide.Abstained},
		{name: "another answer", answer: decide.Answer{Outcome: decide.Answered, Value: "mechanical", Proposed: "mechanical", Certainty: 0.95}, wantClass: Mechanical, wantOutcome: decide.Answered},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			assessment, answer := ClassifyAsking(ship, func(decide.Question, string) decide.Answer { return test.answer })

			// Assert
			if assessment.Class != test.wantClass || answer.Outcome != test.wantOutcome || answer.Proposed != test.answer.Proposed || answer.Certainty != test.answer.Certainty {
				t.Errorf("assessment = %+v, answer %+v; want %s, %s", assessment, answer, test.wantClass, test.wantOutcome)
			}
			if test.wantOutcome == decide.Abstained && (answer.Value != "" || answer.Reason != "delivery kind ship") {
				t.Errorf("answer = %+v, want no value and the Delivery kind as its reason", answer)
			}
		})
	}
}

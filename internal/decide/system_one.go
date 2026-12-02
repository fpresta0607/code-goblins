package decide

import "encoding/json"

// systemOneRequest asks a decision model the question in TypeSafe's System
// One protocol: the state, and one choice question named by its use whose
// criteria are the options and what each means. The model answers only with
// one of them, with its confidence.
func systemOneRequest(model string, question Question, state string) map[string]any {
	criteria := make(map[string]string, len(question.Options))
	for _, option := range question.Options {
		criteria[option.Value] = option.Meaning
	}
	return map[string]any{
		"model": model,
		"state": state,
		"questions": map[string]any{
			question.Use: map[string]any{"type": "choice", "instructions": question.Instructions, "criteria": criteria},
		},
	}
}

// readSystemOne reads the answer to the question named use from a System One
// reply: its choice and confidence, the model that served it, and its tokens
// and cost.
func readSystemOne(reply []byte, use string) Answer {
	var result struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type       string   `json:"type"`
			Choice     *string  `json:"choice"`
			Confidence *float64 `json:"confidence"`
		} `json:"answers"`
		Usage usage `json:"usage"`
	}
	if err := json.Unmarshal(reply, &result); err != nil {
		return Answer{Outcome: Failed, Reason: "schema"}
	}
	answer := Answer{Model: result.Model}
	result.Usage.fill(&answer)
	choice, ok := result.Answers[use]
	if !ok || choice.Type != "choice" || choice.Choice == nil || choice.Confidence == nil {
		answer.Outcome, answer.Reason = Failed, "schema"
		return answer
	}
	answer.Proposed, answer.Certainty = *choice.Choice, *choice.Confidence
	return answer
}

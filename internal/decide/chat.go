package decide

import (
	"encoding/json"
	"strings"
)

// chatRequest asks a chat model the question through chat completions: the
// instructions and options as the system message, the state as the user's,
// and a strict JSON schema whose value field is the question's closed set.
// Reasoning is low and left out of the reply, and the reply reports its cost.
func chatRequest(model string, question Question, state string) map[string]any {
	values := make([]string, 0, len(question.Options))
	var system strings.Builder
	system.WriteString(question.Instructions)
	system.WriteString("\n\nAnswer with exactly one value:\n")
	for _, option := range question.Options {
		values = append(values, option.Value)
		system.WriteString("- " + option.Value + ": " + option.Meaning + "\n")
	}
	system.WriteString("\ncertainty is your probability from 0 to 1 that your value is right.")
	return map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": system.String()},
			{"role": "user", "content": state},
		},
		"response_format": map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "decision",
				"strict": true,
				"schema": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"value", "certainty"},
					"properties": map[string]any{
						"value":     map[string]any{"type": "string", "enum": values},
						"certainty": map[string]any{"type": "number"},
					},
				},
			},
		},
		"max_tokens": maxOutputTokens,
		"reasoning":  map[string]any{"effort": "low", "exclude": true},
		"usage":      map[string]bool{"include": true},
		"provider":   map[string]bool{"require_parameters": true},
	}
}

// readChat reads a chat completion's answer: its value and certainty, the
// model that served it, and its tokens and cost.
func readChat(reply []byte) Answer {
	var completion struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage usage `json:"usage"`
	}
	if err := json.Unmarshal(reply, &completion); err != nil {
		return Answer{Outcome: Failed, Reason: "schema"}
	}
	answer := Answer{Model: completion.Model}
	completion.Usage.fill(&answer)
	var decision struct {
		Value     *string  `json:"value"`
		Certainty *float64 `json:"certainty"`
	}
	if len(completion.Choices) == 0 || json.Unmarshal([]byte(completion.Choices[0].Message.Content), &decision) != nil || decision.Value == nil || decision.Certainty == nil {
		answer.Outcome, answer.Reason = Failed, "schema"
		return answer
	}
	answer.Proposed, answer.Certainty = *decision.Value, *decision.Certainty
	return answer
}

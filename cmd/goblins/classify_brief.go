package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/decide"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// classifyBrief is a brief's assessment as a spawn, a route and a resume's
// reroute read it, and what chose its class, for the route line: the small
// model the routing table's decide block names, while it is on and answers,
// else the keyword rules (#3034). Each question is recorded in the home's
// state/decide/calls.jsonl under task, and an outage is said once (sayDecideDown).
func classifyBrief(h home.Home, settings decide.Settings, task, brief string) (routing.Assessment, string) {
	if !settings.IsOn() || !settings.Uses.Kind {
		return routing.Classify(brief), "rules"
	}
	assessment, answer := routing.ClassifyAsking(brief, func(question decide.Question, state string) decide.Answer {
		answer := decide.Client{Settings: settings, Key: auth.KeyReader(settings.KeyProject)}.Ask(context.Background(), question, state)
		// A record that cannot be written costs the fleet only its history,
		// so the spawn goes on.
		_ = decide.Append(filepath.Join(h.State, "decide", "calls.jsonl"), decide.Record{At: time.Now().UTC(), Use: question.Use, Input: decide.InputHash(question, state), Item: task, Asked: settings.Model, Answer: answer})
		return answer
	})
	switch answer.Outcome {
	case "":
		return assessment, "rules"
	case decide.Answered:
		sayDecideUp(h.State)
		return assessment, fmt.Sprintf("%s@%.2f", answer.Model, answer.Certainty)
	case decide.Abstained:
		sayDecideUp(h.State)
		classBy := fmt.Sprintf("rules decide=%s@%.2f", answer.Proposed, answer.Certainty)
		if !strings.HasPrefix(answer.Reason, "below ") {
			classBy += " (" + answer.Reason + ")"
		}
		return assessment, classBy
	default:
		sayDecideDown(h.State, answer)
		return assessment, "rules decide=" + answer.Reason
	}
}

// decideDownFile marks an outage of the decide model, from the first
// question it gave no answer until one it answers.
func decideDownFile(stateDir string) string {
	return filepath.Join(stateDir, "decide", "down")
}

// sayDecideDown tells the CEO once that the decide model gives no answer and
// the keyword rules route meanwhile: only the call that makes the outage's
// mark says so, however many spawns fall back during it.
func sayDecideDown(stateDir string, answer decide.Answer) {
	if err := os.MkdirAll(filepath.Join(stateDir, "decide"), 0o755); err != nil {
		return
	}
	mark, err := fsx.CreateNew(decideDownFile(stateDir), 0o644)
	if err != nil {
		return
	}
	started := time.Now().UTC().Format(time.RFC3339Nano)
	_, writeErr := mark.WriteString(started + " " + answer.Reason + "\n")
	detail := fmt.Sprintf("goblins decide: %s gave no answer (%s), so the keyword rules choose each task's class until it answers again", answer.Model, answer.Reason)
	if errors.Join(writeErr, mark.Close()) != nil || wake.AppendFirstAndPublish(stateDir, "decide-down/"+started, "check", "decide", detail) != nil {
		_ = fsx.Remove(decideDownFile(stateDir))
	}
}

// sayDecideUp ends an outage's mark once the decide model answers again, so
// the next outage is said once too.
func sayDecideUp(stateDir string) {
	// No mark is the usual case, and one that cannot be removed now is
	// removed by the next answer.
	_ = fsx.Remove(decideDownFile(stateDir))
}

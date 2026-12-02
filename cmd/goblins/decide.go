package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/fpresta0607/code-goblins/internal/decide"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/routing"
)

const decideUsage = "usage: goblins decide kind --brief <file> | goblins decide score kind --set <file> --model <id> --key-env <variable> --record <file> --budget-usd <dollars> --worst-usd <dollars> [--api chat|system-one] [--floor <certainty>] [--base-url <address>]"

// decideUse is one question goblins decide asks, with what it sends for its
// input: the same text its caller sends.
type decideUse struct {
	question func() decide.Question
	state    func(input string) string
}

var decideUses = map[string]decideUse{
	"kind": {question: routing.KindQuestion, state: routing.AskText},
}

// runDecide asks the home's small model one closed-set question, or scores a
// model on a labelled set (#3034).
func runDecide(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, decideUsage)
		return 2
	}
	if args[0] == "score" {
		return runDecideScore(args[1:], stdout, stderr)
	}
	use, ok := decideUses[args[0]]
	if !ok {
		fmt.Fprintln(stderr, decideUsage)
		return 2
	}
	f := flag.NewFlagSet("decide", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() { fmt.Fprintln(stderr, decideUsage) }
	brief := f.String("brief", "", "the brief whose ask the question is about")
	if err := f.Parse(args[1:]); err != nil || *brief == "" || f.NArg() > 0 {
		f.Usage()
		return 2
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	policy, err := routing.Load(h.Data)
	if err != nil {
		fmt.Fprintf(stderr, "goblins decide: %v\n", err)
		return 1
	}
	if !policy.Decide.IsOn() {
		fmt.Fprintf(stderr, "goblins decide: off: name a model and the environment variable of its key under decide in %s\n", policy.Path)
		return 1
	}
	if err := policy.Decide.Check(); err != nil {
		fmt.Fprintf(stderr, "goblins decide: %s: %v\n", policy.Path, err)
		return 1
	}
	text, err := fsx.ReadFile(*brief)
	if err != nil {
		fmt.Fprintf(stderr, "goblins decide: %v\n", err)
		return 1
	}
	question, state := use.question(), use.state(string(text))
	answer := decide.Client{Settings: policy.Decide, Getenv: os.Getenv}.Ask(context.Background(), question, state)
	record := filepath.Join(h.State, "decide", "calls.jsonl")
	if err := decide.Append(record, decide.Record{At: time.Now().UTC(), Use: question.Use, Input: decide.InputHash(question.Use, state), Asked: policy.Decide.Model, Answer: answer}); err != nil {
		fmt.Fprintf(stderr, "goblins decide: the answer could not be recorded in %s: %v\n", record, err)
	}
	fmt.Fprintln(stdout, sayAnswer(question.Use, answer))
	if answer.Outcome != decide.Answered {
		return 3
	}
	return 0
}

// sayAnswer is one answer as goblins decide prints it.
func sayAnswer(use string, answer decide.Answer) string {
	switch answer.Outcome {
	case decide.Answered:
		return fmt.Sprintf("%s: %s (%s, certainty %.2f)", use, answer.Value, answer.Model, answer.Certainty)
	case decide.Abstained:
		return fmt.Sprintf("%s: none, %s's %s at certainty %.2f is %s", use, answer.Model, answer.Proposed, answer.Certainty, answer.Reason)
	default:
		return fmt.Sprintf("%s: none, %s gave no answer: %s", use, answer.Model, answer.Reason)
	}
}

// runDecideScore asks one question of every item of a labelled set with one
// model, within a budget its record keeps across runs, and prints how often
// the model was right and how much its certainty means.
func runDecideScore(args []string, stdout, stderr io.Writer) int {
	f := flag.NewFlagSet("decide score", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() { fmt.Fprintln(stderr, decideUsage) }
	set := f.String("set", "", "the labelled set: JSON lines of id, input and label")
	model := f.String("model", "", "the model to score")
	keyEnv := f.String("key-env", "", "the environment variable that holds the key")
	record := f.String("record", "", "the run's record, which a later run continues")
	budget := f.Float64("budget-usd", 0, "the most the record may count, all runs together")
	api := f.String("api", decide.APIChat, "chat or system-one")
	floor := f.Float64("floor", 0, "the certainty below which an answer is an abstention")
	worst := f.Float64("worst-usd", 0, "what one call may cost at most")
	baseURL := f.String("base-url", "", "another address serving the same protocol")
	if len(args) == 0 {
		f.Usage()
		return 2
	}
	use, ok := decideUses[args[0]]
	if err := f.Parse(args[1:]); !ok || err != nil || *set == "" || *model == "" || *keyEnv == "" || *record == "" || *budget <= 0 || *worst <= 0 || f.NArg() > 0 {
		f.Usage()
		return 2
	}
	settings := decide.Settings{Model: *model, API: *api, KeyEnv: *keyEnv, Floor: *floor, BaseURL: *baseURL}
	if err := settings.Check(); err != nil {
		fmt.Fprintf(stderr, "goblins decide score: %v\n", err)
		return 2
	}
	question := use.question()
	items, err := readDecideSet(*set, question)
	if err != nil {
		fmt.Fprintf(stderr, "goblins decide score: %v\n", err)
		return 1
	}
	report, err := decide.Scoring{Client: decide.Client{Settings: settings, Getenv: os.Getenv}, Question: question, State: use.state, Record: *record, BudgetUSD: *budget, WorstUSD: *worst}.Run(context.Background(), items)
	if err != nil {
		fmt.Fprintf(stderr, "goblins decide score: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s, %s, %d items\n", question.Use, report.Model, report.Items)
	fmt.Fprintf(stdout, "answered %d (right %d, %s), abstained %d, failed %d\n", report.Answered, report.RightAnswered, percent(report.RightAnswered, report.Answered), report.Abstained, report.Failed)
	fmt.Fprintf(stdout, "right of every choice it made, below the floor too: %d of %d (%s), Brier %.3f\n", report.RightProposed, report.Proposed, percent(report.RightProposed, report.Proposed), report.Brier)
	fmt.Fprintf(stdout, "spent $%.4f as %s counts it, median %d ms, 90th percentile %d ms\n", report.SpentUSD, *record, report.MedianMS, report.P90MS)
	if report.IsStoppedAtLimit {
		fmt.Fprintf(stdout, "stopped with %d items unasked: the next call could cross $%.2f\n", report.Unasked, *budget)
		return 3
	}
	return 0
}

// readDecideSet reads a labelled set, refusing a label the question does not
// allow, since no answer could ever be right on it.
func readDecideSet(path string, question decide.Question) ([]decide.Item, error) {
	file, err := fsx.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var items []decide.Item
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for number := 1; lines.Scan(); number++ {
		var item decide.Item
		if err := json.Unmarshal(lines.Bytes(), &item); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, number, err)
		}
		if !slices.ContainsFunc(question.Options, func(option decide.Option) bool { return option.Value == item.Label }) {
			return nil, fmt.Errorf("%s:%d: label %q is not an answer the %s question allows", path, number, item.Label, question.Use)
		}
		items = append(items, item)
	}
	return items, lines.Err()
}

func percent(part, whole int) string {
	if whole == 0 {
		return "none"
	}
	return fmt.Sprintf("%d%%", part*100/whole)
}

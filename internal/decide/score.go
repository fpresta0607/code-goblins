package decide

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Item is one labelled input of a scoring set: what is sent, and the answer
// its real outcome says is right.
type Item struct {
	ID    string `json:"id"`
	Input string `json:"input"`
	Label string `json:"label"`
}

// Scoring asks one question of every item of a set with one model and keeps
// what it spends inside a budget, so a model is chosen by measurement.
type Scoring struct {
	Client   Client
	Question Question
	// State is what is sent for an item's input, as the question's caller
	// sends it, or why the input is not one the question can be asked about.
	State func(input string) (string, error)
	// Record is the run's record, read first: an item already answered by
	// the same model is not asked again but judged again against this run's
	// floor, and every call it holds, of any model, is spent from the budget.
	Record string
	// BudgetUSD is the most the record may count, all runs together.
	BudgetUSD float64
	// WorstUSD is what one call may cost at most: reserved before each call
	// and counted for one whose reply reports no cost.
	WorstUSD float64
	Now      func() time.Time
}

// Report sums one scoring run.
type Report struct {
	Model                        string
	Items                        int
	Answered, Abstained, Failed  int
	RightAnswered, RightProposed int
	// Proposed counts the items the model chose an option for, answered or
	// below the floor, over which Brier is the mean squared distance between
	// its certainty and being right.
	Proposed int
	Brier    float64
	// SpentUSD is what the whole record counts after the run.
	SpentUSD         float64
	MedianMS, P90MS  int64
	Unasked          int
	IsStoppedAtLimit bool
}

// Run asks the question of each item, in order, until the set ends or the
// next call could cross the budget.
func (s Scoring) Run(ctx context.Context, items []Item) (Report, error) {
	if s.WorstUSD <= 0 || s.BudgetUSD <= 0 {
		return Report{}, errors.New("a scoring run needs a budget and a worst case above zero")
	}
	records, err := ReadRecords(s.Record)
	if err != nil {
		return Report{}, err
	}
	report := Report{Model: s.Client.Settings.Model, Items: len(items)}
	known := map[string]Answer{}
	for _, record := range records {
		report.SpentUSD += record.CountedUSD
		if record.Use == s.Question.Use && record.Asked == s.Client.Settings.Model && record.Outcome != Failed {
			known[record.Input] = record.Answer
		}
	}
	states := make([]string, len(items))
	for index, item := range items {
		if states[index], err = s.State(item.Input); err != nil {
			return Report{}, fmt.Errorf("item %s: %w", item.ID, err)
		}
	}
	var times []int64
	for index, item := range items {
		state := states[index]
		input := InputHash(s.Question, state)
		answer, ok := known[input]
		if ok {
			answer = s.Client.Settings.settle(answer, s.Question)
		} else {
			if report.SpentUSD+s.WorstUSD > s.BudgetUSD {
				report.Unasked, report.IsStoppedAtLimit = len(items)-index, true
				break
			}
			answer = s.Client.Ask(ctx, s.Question, state)
			counted := answer.CostUSD
			if !answer.IsCostReported && answer.Reason != "no-key" {
				counted = s.WorstUSD
			}
			report.SpentUSD += counted
			if err := Append(s.Record, Record{At: s.now(), Use: s.Question.Use, Input: input, Item: item.ID, Asked: s.Client.Settings.Model, CountedUSD: counted, Answer: answer}); err != nil {
				return report, err
			}
		}
		times = append(times, answer.Milliseconds)
		report.add(answer, item.Label)
	}
	if report.Proposed > 0 {
		report.Brier /= float64(report.Proposed)
	}
	report.MedianMS, report.P90MS = percentile(times, 50), percentile(times, 90)
	return report, nil
}

func (r *Report) add(answer Answer, label string) {
	switch answer.Outcome {
	case Answered:
		r.Answered++
		if answer.Value == label {
			r.RightAnswered++
		}
	case Abstained:
		r.Abstained++
	default:
		r.Failed++
		return
	}
	r.Proposed++
	right := 0.0
	if answer.Proposed == label {
		r.RightProposed++
		right = 1
	}
	r.Brier += (answer.Certainty - right) * (answer.Certainty - right)
}

func (s Scoring) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now()
}

// percentile is the nearest-rank percentile of values, or 0 with none.
func percentile(values []int64, rank int) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	return sorted[max(0, (len(sorted)*rank+99)/100-1)]
}

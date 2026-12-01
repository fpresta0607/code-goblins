package main

import (
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

func runQuestion(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	f := flag.NewFlagSet("question", flag.ContinueOnError)
	f.SetOutput(stderr)
	id := f.String("id", "", "stable ID for this CEO question")
	text := f.String("text", "", "the question deliberately escalated to the user: one short sentence that is the question, details on lines starting with \"- \" that give the recommendation and what each choice does, **bold** only on the verdict or the blocking item, and run IDs, findings and other evidence after a line that reads only Details:, which his card folds away")
	recommended := f.String("recommend", "", "exact supplied choice to recommend; omit when there is no recommendation")
	forTask := f.String("for", "", "the goblin's task ID when this puts that goblin's decision to the user; while this question waits, that goblin's waits on the user must declare whether they are this decision, and one it declares with goblins notify --follows <this question's ID> is hidden while this question waits and closed by its answer")
	messageFile := f.String("message-file", "", messageFileUsage)
	var options []string
	f.Func("option", "one real choice; repeat for each choice; omit for written answers", func(value string) error { options = append(options, value); return nil })
	if !parseFlags(f, args) {
		return 2
	}
	if err := choicesAreAnswers(options); err != nil {
		fmt.Fprintln(stderr, "goblins question: "+err.Error())
		return 2
	}
	if err := questionFitsCard(*text); err != nil {
		fmt.Fprintln(stderr, "goblins question: "+err.Error())
		return 2
	}
	var mail *supervisor.Mail
	if *messageFile != "" {
		var err error
		if mail, err = supervisor.ReadMail(*messageFile); err != nil {
			fmt.Fprintln(stderr, "goblins question: --message-file "+err.Error())
			return 2
		}
	}
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// AFK mode is complete autopilot: while it is on nothing is asked of the
	// Overlord. The CEO answers it, and a step only he can take is a line of
	// his Command Center with a backlog row.
	if switched, err := afk.Read(h.State); err == nil && switched.On {
		fmt.Fprintln(stderr, "goblins question: AFK mode is on, so nothing is asked of the Overlord. Answer it yourself with your recommendation, act on it and log it with goblins afk log --kind left ... --answer \"<your choice>\". If it is a step only he can take, such as his own sign-in or a step a tool refuses, give it a backlog row in data/backlog.md, log it with goblins afk log --kind his --what \"<the step he must take>\" --evidence \"<why you cannot take it, and its backlog row>\" with --run <command.ps1|command.sh> [--admin] for a command he runs, or two or more --option \"<choice>\" and --recommend \"<choice>\" for any other step, and work around it.")
		return 2
	}
	c := supervisor.CEOConnection{State: h.State}
	if err := c.PublishQuestion(*id, *text, options, *recommended, *forTask, mail); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, "User question published:", *id)
	return 0
}

// A letter or number alone, as in a, B), (c) or 2.
var bareChoice = regexp.MustCompile(`^\(?([A-Za-z]|[0-9]+)[).:]?$`)

// choicesAreAnswers refuses a choice that names no answer. The Overlord picks
// from a plain list of the answers themselves, so a choice that is only a
// letter or number tells him nothing; a goblin's "(Recommended)" mark is not
// part of the answer.
func choicesAreAnswers(options []string) error {
	for _, option := range options {
		choice, _ := strings.CutSuffix(strings.TrimSpace(option), "(Recommended)")
		if bareChoice.MatchString(strings.TrimSpace(choice)) {
			return fmt.Errorf("choice %q is only a letter or number; write the answer itself as the choice, a short phrase such as Fix it next or Keep 300 s, and keep details in the question's \"- \" lines", strings.TrimSpace(option))
		}
	}
	return nil
}

// What his card shows of a question in the open: its first line as the
// title, and the lines before a line that reads only Details:, which the card
// folds under Technical details.
const (
	questionTitleLimit = 80
	questionLineLimit  = 3
	questionWordLimit  = 60
)

// detailsLine is the line that folds a question's evidence on his card, as
// the board reads it: trailing spaces or tabs on it still count.
var detailsLine = regexp.MustCompile(`(?m)^Details:[ \t]*$`)

// questionFitsCard refuses a question longer than his card shows in the open,
// so he reads a short title and at most three short lines and opens the rest
// only when he wants it. Like the board, it folds only when the question has
// words both before and after its Details: line.
func questionFitsCard(question string) error {
	const moveTheRest = "move the rest under a line that reads only Details:, which his card folds away"
	open := strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(question))
	if at := detailsLine.FindStringIndex(open); at != nil && strings.TrimSpace(open[:at[0]]) != "" && strings.TrimSpace(open[at[1]:]) != "" {
		open = strings.TrimSpace(open[:at[0]])
	}
	lines := strings.Split(open, "\n")
	if length := utf8.RuneCountInString(strings.TrimSpace(lines[0])); length > questionTitleLimit {
		return fmt.Errorf("the question's first line is %d characters, over the %d a card's title holds: make it one short question and %s", length, questionTitleLimit, moveTheRest)
	}
	listed := 0
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "- ") {
			listed++
		}
	}
	if listed > questionLineLimit {
		return fmt.Errorf("the question has %d \"- \" lines before Details:, over the %d a card shows in the open: keep the recommendation and what each choice does, and %s", listed, questionLineLimit, moveTheRest)
	}
	words := 0
	for _, word := range strings.Fields(open) {
		if strings.ContainsFunc(word, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			words++
		}
	}
	if words > questionWordLimit {
		return fmt.Errorf("the question has %d words before Details:, over the %d a card shows in the open: keep the recommendation and what each choice does, and %s", words, questionWordLimit, moveTheRest)
	}
	return nil
}

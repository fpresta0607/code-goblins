package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/memory"
)

// runRulings is the shared log of the answers given to goblins' questions
// (#3173): a goblin looks up the rulings that match its case before it asks,
// the CEO lists them all, and the CEO retires one that no longer holds.
//
//	goblins rulings "<question>"
//	goblins rulings --all
//	goblins rulings --retire <id> --reason "<why>"
func runRulings(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("goblins rulings", flag.ContinueOnError)
	flags.SetOutput(stderr)
	isAll := flags.Bool("all", false, "list every ruling kept, the newest first, a retired one and one that never settles a question included")
	retire := flags.String("retire", "", "the id of a ruling that no longer holds, which then settles no question; the CEO's alone")
	reason := flags.String("reason", "", "with --retire, why it no longer holds")
	question := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		question, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	usage := "goblins rulings: give the question to look up, --all, or --retire <id> --reason \"<why>\""
	modes := 0
	for _, set := range []bool{strings.TrimSpace(question) != "", *isAll, *retire != ""} {
		if set {
			modes++
		}
	}
	if flags.NArg() != 0 || modes != 1 || *reason != "" && *retire == "" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	h, err := home.Resolve()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *retire != "" {
		// A goblin that retired a ruling could unsettle the CEO's word.
		if os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "" {
			fmt.Fprintln(stderr, "goblins rulings: a ruling is the CEO's to retire, never a goblin's or a gate agent's")
			return 2
		}
		if err := memory.RetireRuling(h.State, *retire, *reason, time.Now()); err != nil {
			fmt.Fprintln(stderr, "goblins rulings --retire: "+err.Error())
			return 1
		}
		fmt.Fprintf(stdout, "retired %s: %s\n", *retire, strings.TrimSpace(*reason))
		return 0
	}
	var rulings []memory.Ruling
	if *isAll {
		rulings, err = memory.Rulings(h.State)
	} else {
		rulings, err = memory.MatchRulings(h.State, question)
	}
	if err != nil {
		fmt.Fprintln(stderr, "goblins rulings: "+err.Error())
		return 1
	}
	if len(rulings) == 0 {
		if *isAll {
			fmt.Fprintln(stdout, "No ruling is kept yet.")
		} else {
			fmt.Fprintln(stdout, "No ruling matches; ask your question with goblins notify --blocked.")
		}
		return 0
	}
	for _, ruling := range rulings {
		printRuling(stdout, ruling)
	}
	if !*isAll {
		fmt.Fprintln(stdout, "A ruling that settles your case: ask with goblins notify <id> --blocked \"<question> options: ...\" --ruling <ruling id>, and its choice among your options. A defect, a wider change, spending or production always waits for the CEO.")
	}
	return 0
}

func printRuling(stdout io.Writer, ruling memory.Ruling) {
	fmt.Fprintf(stdout, "%s  answered %s by %s in %s\n", ruling.ID, memory.FormatDate(ruling.AnsweredAt), ruling.By, ruling.QuestionID)
	fmt.Fprintf(stdout, "  question: %s\n", ruling.Question)
	fmt.Fprintf(stdout, "  choice:   %s\n", ruling.Choice)
	if ruling.Reason != "" {
		fmt.Fprintf(stdout, "  reason:   %s\n", ruling.Reason)
	}
	switch {
	case !ruling.RetiredAt.IsZero():
		fmt.Fprintf(stdout, "  retired %s: %s\n", memory.FormatDate(ruling.RetiredAt), ruling.RetiredReason)
	case ruling.Kind != memory.RoutineKind:
		fmt.Fprintf(stdout, "  never settles a question: it was about %s, which always waits for the CEO\n", ruling.Kind)
	}
}

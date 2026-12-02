package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/home"
)

// The CEO's question is held to the same rule as a goblin's: a choice that
// is only a letter or number is refused before the command reaches a home.
func TestQuestionRefusesAChoiceThatIsOnlyALetterOrNumber(t *testing.T) {
	resolved := 0
	runtime := commandRuntime{resolveHome: func() (home.Home, error) {
		resolved++
		return home.Home{}, errors.New("no home in this test")
	}}
	ask := func(options ...string) (int, string) {
		args := []string{"--id", "question-letters", "--text", "Merge now?"}
		for _, option := range options {
			args = append(args, "--option", option)
		}
		var stdout, stderr bytes.Buffer
		return runQuestion(args, &stdout, &stderr, runtime), stderr.String()
	}
	for _, options := range [][]string{{"a", "b"}, {"Merge now", "2"}, {"(c)", "Wait"}} {
		if exit, stderr := ask(options...); exit != 2 || !strings.Contains(stderr, "write the answer itself") {
			t.Fatalf("%q: exit=%d stderr=%q, want it refused with how to write the answer", options, exit, stderr)
		}
	}
	if resolved != 0 {
		t.Fatalf("a refused question reached the home %d times", resolved)
	}
	if exit, stderr := ask("Fix it next", "Keep 300 s", "A plan"); exit != 1 || resolved != 1 {
		t.Fatalf("exit=%d resolved=%d stderr=%q, want answers written as phrases past the check and on to the home", exit, resolved, stderr)
	}
}

// AFK mode is complete autopilot: while it is on nothing is asked of the
// Overlord, so every question is refused before it reaches the supervisor, with
// what to do instead. While it is off the question goes on to the supervisor,
// which this test has none of.
func TestQuestionWhileAFKModeIsOnIsRefusedAndSaysToLeaveItForHim(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	h := home.Home{Root: dir, State: filepath.Join(dir, "state"), Data: filepath.Join(dir, "data")}
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		t.Fatal(err)
	}
	runtime := commandRuntime{resolveHome: func() (home.Home, error) { return h, nil }}
	ask := func(args ...string) (int, string) {
		var stdout, stderr bytes.Buffer
		args = append([]string{"--id", "drop-legacy-invoices", "--text", "Migration 0042 drops legacy_invoices. Apply it?"}, args...)
		return runQuestion(args, &stdout, &stderr, runtime), stderr.String()
	}
	choices := []string{"--option", "Apply it", "--option", "Keep it held"}
	offExit, off := ask(choices...)
	if _, _, err := afk.TurnOn(h.State, "his own terminal (powershell.exe pid 4242)", nil, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Act
	refusals := map[string][]string{
		"with choices":          choices,
		"with a recommendation": append(choices, "--recommend", "Keep it held"),
		"written":               nil,
	}

	// Assert
	for name, args := range refusals {
		exit, stderr := ask(args...)
		if exit != 2 || !strings.Contains(stderr, "AFK mode is on") || !strings.Contains(stderr, "backlog row") || !strings.Contains(stderr, "goblins afk log --kind left") || !strings.Contains(stderr, "goblins afk log --kind his") {
			t.Errorf("a question %s while AFK mode is on: exit=%d stderr=%q, want it refused, saying to answer it or log his step", name, exit, stderr)
		}
	}
	if offExit != 1 || strings.Contains(off, "AFK mode is on") {
		t.Errorf("a question with AFK mode off: exit=%d stderr=%q, want it past the check and refused only by the missing supervisor", offExit, off)
	}
}

// fitsCardQuestions are questions as he reads them on his card: a title on
// the first line, at most three "- " lines and 60 words before Details:, and
// any evidence after it, which the card folds away.
var fitsCardQuestions = map[string]struct {
	text    string
	refusal string
}{
	"a title over 80 characters": {
		text:    "May I restart my capped poll of the PR 1564 deploy, so I merge PR 1565 right after it ends?",
		refusal: "first line is 91 characters, over the 80",
	},
	"four lines before Details": {
		text:    "Merge the fix now?\n- **Recommended: merge it.** CI is green.\n- Merge it: the fix ships tonight.\n- Hold it: nothing changes.\n- Not known yet: the deploy time.",
		refusal: `4 "- " lines before Details:, over the 3`,
	},
	"61 words before Details": {
		text:    "Merge the fix now?\n- " + strings.Repeat("word ", 57),
		refusal: "61 words before Details:, over the 60",
	},
	"a title of 80 characters": {
		text: strings.Repeat("a", 79) + "?",
	},
	"three lines before Details": {
		text: "Merge the fix now?\n- **Recommended: merge it.** CI is green.\n- Merge it: the fix ships tonight.\n- Hold it: nothing changes.",
	},
	"60 words, marks and dashes uncounted": {
		text: "Merge the fix now?\n- " + strings.Repeat("word ", 56) + "-- | **",
	},
	"long evidence after Details": {
		text: "Merge the fix now?\n- **Recommended: merge it.** CI is green.\n- Merge it: the fix ships tonight.\n- Hold it: nothing changes.\nDetails:\n" +
			strings.Repeat("- run 01M6EASKNZ3NNDFC6PWCBFHY7R on head f77bd7ee awaits approval with one error and two warnings.\n", 12),
	},
	"a Details line with trailing spaces": {
		text: "Merge the fix now?\r\n- Hold it: nothing changes.\r\nDetails:  \t\r\n" + strings.Repeat("- evidence line\r\n", 8),
	},
}

// The CEO's question shows on his card in the open up to a short title and
// three short lines, and one longer is refused before it reaches a home, with
// the limit it broke and where the rest goes.
func TestQuestionRefusesAQuestionLongerThanItsCardShowsInTheOpen(t *testing.T) {
	for name, c := range fitsCardQuestions {
		t.Run(name, func(t *testing.T) {
			// Arrange
			resolved := 0
			runtime := commandRuntime{resolveHome: func() (home.Home, error) {
				resolved++
				return home.Home{}, errors.New("no home in this test")
			}}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runQuestion([]string{"--id", "fits-card", "--text", c.text, "--option", "Merge it", "--option", "Hold it"}, &stdout, &stderr, runtime)

			// Assert
			if c.refusal == "" {
				if exit != 1 || resolved != 1 {
					t.Fatalf("exit=%d resolved=%d stderr=%q, want it past the check and on to the home", exit, resolved, stderr.String())
				}
				return
			}
			if exit != 2 || resolved != 0 || !strings.Contains(stderr.String(), c.refusal) || !strings.Contains(stderr.String(), "under a line that reads only Details:") {
				t.Fatalf("exit=%d resolved=%d stderr=%q, want it refused naming %q and where the rest goes", exit, resolved, stderr.String(), c.refusal)
			}
		})
	}
}

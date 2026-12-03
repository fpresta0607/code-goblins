package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/axi"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/memory"
	"github.com/fpresta0607/code-goblins/internal/startwatch"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const PREPARED_NOTIFY_TIMEOUT = 10 * time.Second

// runNotify is the goblin-to-CEO direct ping: it writes a task's outcome
// straight into the wake queue with the actual payload (PR URL, question, or
// failure reason), so the CEO is woken with the real thing instead of the
// watcher guessing from pane text. Identical for claude, codex, and pi.
//
//	goblins notify <task-id> --done --pr <url>
//	goblins notify <task-id> --done --pr <url> --lesson "<one line>" --cites "<stamp or words of a status line>"
//	goblins notify <task-id> --done --closed <issue-url> --decision <sequence>
//	goblins notify <task-id> --done --report <file>
//	goblins notify <task-id> --blocked "<question>"
//	goblins notify <task-id> --blocked "<question> options: <answer> (Recommended) | <answer>" --image a.png --image b.png
//	goblins notify <task-id> --failed "<reason>"
//	goblins notify <task-id> --working "<what>"
//	goblins notify <task-id> --prepared-wait task:<id>|pr:<URL> --generation <generation> --handoff <data/task/handoff.md>
//	goblins notify <task-id> --waiting-on <task-id|run-id|overlord|ci|deploy|memory|gate-daemon|docker> "<why>"
//	goblins notify <task-id> --waiting-on overlord "<why>" --lavish <html-file>
//	goblins notify <task-id> --waiting-on overlord "<why>" --link <https-url>
//	goblins notify <task-id> --waiting-on overlord "<why>" --run <command.ps1|command.sh>
//	goblins notify <task-id> --waiting-on overlord "<why>" --follows <question-id> | --separate
//	goblins notify <task-id> --blocked "<question> options: <answer> | <answer>" --message-file <message.txt>
//
// While a decision for the goblin is open, its own question with choices or
// the CEO's question for it (goblins question --for), a wait on the Overlord
// declares what it is: --follows <question-id> when it is that decision, so it
// is hidden while the decision is open and closed by its answer, or
// --separate when it is a card of its own, as a wait that opens a page, a
// link, a file it delivered or a command always is. One that declares
// neither is refused, recording nothing, and names each open decision;
// nothing ever guesses it.
//
// A wait or a question whose answer is a command the Overlord must run, such
// as a sign-in, names the command's file with --run: his Command Center shows
// the exact command on a run card named for the goblin, and one click runs it
// in a terminal on that card, where he types into it. A .ps1 file runs in
// Windows PowerShell and a .sh file in Git Bash, in the goblin's worktree,
// never elevated; the goblin is told how it ended.
//
// A question with choices, or a command, can also carry a message the
// Overlord sends himself, such as an email, read from --message-file: its
// card shows the body with Copy, so he never opens a file. A question
// with choices carries it; a command's run card carries it otherwise.
//
// A wait on the Overlord leads with one sentence, and the values he must
// enter somewhere follow it as a Markdown table, each value in backticks:
//
//	goblins notify <task-id> --waiting-on overlord "Add these DNS records in **Cloudflare**, then tell me
//	| Type | Name | Content |
//	| --- | --- | --- |
//	| CNAME | `mcp` | `mcp-precisiondocs.fly.dev` |" --link https://dash.cloudflare.com
//
// Only a question and a wait on the Overlord wake the CEO: working, and a
// wait on another task, a gate run, CI, a deploy or memory, are status for
// the board. A wait on a gate run's ID makes that no-mistakes run the
// goblin's gate, such as one it started outside its worktree, whose running
// step is its work. A wait that names a Lavish page puts the page on its
// card, and the supervisor polls it: the Overlord's feedback there goes to
// the CEO, never to a poll of the goblin's own. While AFK mode is on the same
// wait is the goblin's question to the CEO, which answers the page in his
// place with goblins answer; the goblin waits for its answer as for his.
//
// A helper reports to its parent instead: its done, which needs no pull
// request, its question and its failure are typed into its parent's
// terminal, and wake the CEO only when that terminal cannot take them.
//
// A task a decision ruled finished with no pull request, such as one whose
// issue closes as no defect, a duplicate or already fixed, reports done with
// the issue it closed in its place and the decision that ruled it so. The
// decision is read from its record, and the report quotes the recorded answer
// rather than the goblin's account of it, so whoever reads the report sees
// what was decided: the record proves an answer was given, and only its words
// say that it approved this.
//
// A task spawned local-only opens no pull request, such as a scout or an
// operations task with no commit, so it reports done with its report, which
// the home keeps as data/<id>/report.md, where cleanup reads it as the task's
// delivery.
func runNotify(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "goblins notify: task ID is required")
		return 2
	}
	id := args[0]
	if err := state.ValidTaskID(id); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}

	fs := flag.NewFlagSet("notify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	done := fs.Bool("done", false, "report completion")
	pr := fs.String("pr", "", "PR URL, required with --done unless --closed says what you closed in its place or --report gives a local-only task's report")
	closed := fs.String("closed", "", "with --done and --decision, the https link of the GitHub issue you closed in place of a pull request")
	decision := fs.String("decision", "", "with --closed, the wake sequence of your answered question that ruled the task finished with no pull request, which its --blocked notify printed")
	report := fs.String("report", "", "with --done, for a task spawned local-only, which opens no pull request, the file of its report, which the home keeps as data/<id>/report.md")
	blocked := fs.String("blocked", "", "report a question the goblin is blocked on: one short sentence that is the question, details on lines starting with \"- \" that give the recommendation and what each choice does, **bold** only on the verdict or the blocking item, and run IDs, findings and other evidence after a line that reads only Details:, which the board folds away")
	failed := fs.String("failed", "", "report a failure reason")
	working := fs.String("working", "", "report what you are working on now")
	waitingOn := fs.String("waiting-on", "", "report what you wait on, another task's ID, a gate run's ID, overlord, ci, deploy, memory, gate-daemon or docker (the last three as goblins shared names them), followed by why. For overlord, lead with one sentence; values he must enter somewhere go in a Markdown table on the lines after it, a header row, a separator row and one row each (\"| Type | Name |\", \"| --- | --- |\", \"| CNAME | `mcp` |\"), each value in backticks so his card copies it with one click")
	preparedWait := fs.String("prepared-wait", "", "authorize one dependency pause: task:<id> delivery or pr:<URL> merge; preparation is complete and no worker-owned work remains")
	preparedGeneration := fs.String("generation", "", "with --prepared-wait, the exact current spawn generation")
	preparedHandoff := fs.String("handoff", "", "with --prepared-wait, the saved data/<task>/handoff.md file")
	lavish := fs.String("lavish", "", "with --waiting-on overlord, the HTML file of the Scrawl page the Overlord answers on")
	link := fs.String("link", "", "with --waiting-on overlord, the https link the Overlord goes to, which his card opens; an address only named in the text is never opened")
	run := fs.String("run", "", "with --waiting-on overlord or --blocked, a .ps1 or .sh file holding a command the Overlord must run, such as a sign-in: his card shows the exact command and runs it with one click in a terminal on his card, where he types into it")
	follows := fs.String("follows", "", "with --waiting-on overlord, the question ID of a decision open for you, your own question with choices or the CEO's question for you, when this wait is that decision: it is hidden while the decision is open and closed by its answer; one of --follows or --separate is required while a decision for you is open")
	separate := fs.Bool("separate", false, "with --waiting-on overlord, this wait is a card of its own, not a decision open for you, as a wait with --lavish, --link or --run, or one beside a file you delivered, always is; one of --follows or --separate is required while a decision for you is open")
	ruling := fs.String("ruling", "", "with --blocked, the id of a ruling goblins rulings showed that settles your case, whose choice is one of your options: the supervisor answers with that choice at once, the CEO hears of it and may overrule it, and a question about a defect, a wider change, spending or production waits for the CEO all the same")
	messageFile := fs.String("message-file", "", "with a --blocked question with choices or with --run, "+messageFileUsage)
	var images []string
	fs.Func("image", "a review image for a --blocked question's choice; repeat it once for each choice, in order", func(v string) error {
		images = append(images, v)
		return nil
	})
	var lessons []memory.Lesson
	fs.Func("lesson", fmt.Sprintf("with --done, one line this task taught that the next goblin in its repository should know, followed by its --cites; up to %d. The CEO accepts or rejects each at the drain", memory.MaxLessons), func(v string) error {
		lessons = append(lessons, memory.Lesson{Text: v})
		return nil
	})
	fs.Func("cites", "after a --lesson, a status line of this task the lesson stands on: the line's stamp, or words that line holds; repeat it for each line", func(v string) error {
		if len(lessons) == 0 {
			return errors.New("--cites follows the --lesson it supports")
		}
		lessons[len(lessons)-1].Cites = append(lessons[len(lessons)-1].Cites, v)
		return nil
	})
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *preparedWait != "" || *preparedGeneration != "" || *preparedHandoff != "" {
		if *preparedWait == "" || *preparedGeneration == "" || *preparedHandoff == "" || fs.NArg() != 0 || fs.NFlag() != 3 {
			fmt.Fprintln(stderr, "goblins notify: --prepared-wait requires only --generation and --handoff; it declares preparation complete with no worker-owned work remaining")
			return 2
		}
		h, err := runtime.resolveHome()
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), PREPARED_NOTIFY_TIMEOUT)
			defer cancel()
			err = supervisor.PublishPreparedWait(ctx, h, id, *preparedGeneration, *preparedWait, *preparedHandoff, execx.OSRunner{})
		}
		if err != nil {
			fmt.Fprintln(stderr, "goblins notify: prepared wait: "+err.Error())
			return 1
		}
		fmt.Fprintf(stdout, "notified %s prepared for %s\n", id, *preparedWait)
		return 0
	}
	// A wait's reason is its one plain argument, and flags may follow it.
	positional := fs.Args()
	if len(positional) > 0 {
		if err := fs.Parse(positional[1:]); err != nil {
			return 2
		}
		positional = append([]string{positional[0]}, fs.Args()...)
	}
	if len(positional) != 0 && (*waitingOn == "" || len(positional) != 1) {
		fmt.Fprintln(stderr, "goblins notify: unexpected arguments")
		return 2
	}
	outcomes := 0
	for _, set := range []bool{*done, *blocked != "", *failed != "", *working != "", *waitingOn != ""} {
		if set {
			outcomes++
		}
	}

	var verb, detail string
	switch {
	case outcomes != 1:
		fmt.Fprintln(stderr, "goblins notify: exactly one of --done, --blocked, --failed, --working or --waiting-on is required")
		return 2
	case *done:
		// A done names its pull request, unless this task is a helper or a
		// decision ruled it finished without one, which its record says below.
		verb = "done"
		if *pr != "" {
			detail = "PR " + *pr
		}
	case *blocked != "":
		verb, detail = "blocked", *blocked
	case *failed != "":
		verb, detail = "failed", *failed
	case *working != "":
		verb, detail = "working", *working
	default:
		target := *waitingOn
		if len(positional) != 1 || strings.TrimSpace(positional[0]) == "" || target != "overlord" && target != "ci" && target != "deploy" && target != "memory" && (state.ValidTaskID(target) != nil || target == id) {
			fmt.Fprintln(stderr, "goblins notify: --waiting-on takes another task's ID, a gate run's ID, overlord, ci, deploy, memory, gate-daemon or docker, then why: --waiting-on <task-id|run-id|overlord|ci|deploy|memory|gate-daemon|docker> \"<why>\"")
			return 2
		}
		verb, detail = "waiting on "+target, positional[0]
	}
	if len(lessons) > 0 && !*done {
		fmt.Fprintln(stderr, "goblins notify: --lesson goes with --done: a done report carries what the task taught")
		return 2
	}
	// A local-only task's report is read before anything is recorded, so a
	// report that is not there fails the notify instead of a done that
	// delivers nothing.
	var reportContent []byte
	if *report != "" {
		if !*done || *pr != "" || *closed != "" || *decision != "" {
			fmt.Fprintf(stderr, "goblins notify: --report goes alone with --done, on the done of a task spawned local-only: goblins notify %s --done --report <file>\n", id)
			return 2
		}
		info, err := os.Stat(*report)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "goblins notify: --report %v\n", err)
			return 2
		case !info.Mode().IsRegular():
			fmt.Fprintf(stderr, "goblins notify: --report %s is not a file\n", *report)
			return 2
		case info.Size() == 0:
			fmt.Fprintf(stderr, "goblins notify: --report %s is empty\n", *report)
			return 2
		}
		if reportContent, err = fsx.ReadFile(*report); err != nil {
			fmt.Fprintf(stderr, "goblins notify: --report %v\n", err)
			return 2
		}
	}
	decisionSeq := 0
	if *closed != "" || *decision != "" {
		if !*done || *pr != "" || *closed == "" || *decision == "" {
			fmt.Fprintf(stderr, "goblins notify: --closed and --decision go together on a done with no --pr: goblins notify %s --done --closed <issue-url> --decision <sequence>\n", id)
			return 2
		}
		if !state.IsIssueLink(*closed) {
			fmt.Fprintf(stderr, "goblins notify: --closed takes the link of a GitHub issue, such as https://github.com/<owner>/<repository>/issues/<number>, not %s\n", *closed)
			return 2
		}
		var err error
		if decisionSeq, err = supervisor.QuestionSeq(*decision); err != nil {
			fmt.Fprintf(stderr, "goblins notify: --decision %v\n", err)
			return 2
		}
	}
	// Only a question, a failure and a wait on the Overlord wake the CEO, so
	// a question with choices in any other report reaches nobody, and the
	// goblin waits on it unseen (#984).
	if (verb == "working" || strings.HasPrefix(verb, "waiting on ") && verb != "waiting on overlord") && wake.OffersChoices(detail) {
		fmt.Fprintf(stderr, "goblins notify: this report asks a question with choices, and %s wakes nobody; ask it as goblins notify %s --blocked \"<one short question> options: <answer> (Recommended) | <answer>\", or, for a choice you can undo, take it and say which with --working\n", verb, id)
		return 2
	}
	// The record joins the question's lines, so its choices are put last
	// while its line breaks still show where they end.
	if verb == "blocked" || verb == "failed" {
		var err error
		if detail, err = wake.ChoicesLast(detail); err != nil {
			fmt.Fprintf(stderr, "goblins notify: %v, as in: goblins notify %s --%s \"<one short question> options: <answer> (Recommended) | <answer>\"\n", err, id, verb)
			return 2
		}
	}
	if _, options, asked := wake.Question(wake.Record{Kind: "notify", Detail: verb + ": " + detail}); asked {
		if err := choicesAreAnswers(options); err != nil {
			fmt.Fprintln(stderr, "goblins notify: "+err.Error())
			return 2
		}
	}
	// Only a wait on the Overlord says whether it is a decision open for him,
	// and only one that opens nothing can be that decision.
	if *follows != "" || *separate {
		switch {
		case verb != "waiting on overlord":
			fmt.Fprintln(stderr, "goblins notify: --follows and --separate go with --waiting-on overlord: they say whether the wait is a decision open for him or a card of its own")
			return 2
		case *follows != "" && *separate:
			fmt.Fprintln(stderr, "goblins notify: --follows and --separate do not go together: the wait is that decision or a card of its own")
			return 2
		case *follows != "" && (*lavish != "" || *link != "" || *run != ""):
			fmt.Fprintln(stderr, "goblins notify: --follows goes with a wait that opens nothing: a wait with --lavish, --link or --run is a card of its own, so give --separate instead")
			return 2
		}
	}
	// The page is checked and opened before anything is recorded, so a page
	// that cannot be shown fails the notify instead of leaving a wait on a
	// card the Overlord cannot answer.
	if *link != "" {
		if verb != "waiting on overlord" {
			fmt.Fprintln(stderr, "goblins notify: --link goes with --waiting-on overlord: it names where the Overlord goes")
			return 2
		}
		if problem := supervisor.PresentationURLProblem(*link); problem != "" {
			fmt.Fprintf(stderr, "goblins notify: --link %s\n", problem)
			return 2
		}
	}
	// The command is read before anything is recorded, so a file that
	// cannot be run fails the notify instead of leaving a wait on a card
	// with nothing to run.
	var runShell, runCommand string
	if *run != "" {
		switch {
		case verb != "waiting on overlord" && verb != "blocked":
			fmt.Fprintln(stderr, "goblins notify: --run goes with --waiting-on overlord or --blocked: it names a command the Overlord runs")
			return 2
		case *lavish != "":
			fmt.Fprintln(stderr, "goblins notify: --run and --lavish do not go together: he answers on the page or runs the command")
			return 2
		}
		switch strings.ToLower(filepath.Ext(*run)) {
		case ".ps1":
			runShell = "powershell"
		case ".sh":
			runShell = "bash"
		default:
			fmt.Fprintln(stderr, "goblins notify: --run takes a .ps1 file, which runs in Windows PowerShell, or a .sh file, which runs in Git Bash")
			return 2
		}
		var err error
		if runCommand, err = supervisor.ReadRunCommand(*run); err != nil {
			fmt.Fprintf(stderr, "goblins notify: --run %v\n", err)
			return 2
		}
		if strings.TrimSpace(runCommand) == "" {
			fmt.Fprintf(stderr, "goblins notify: --run %s is empty\n", *run)
			return 2
		}
		if err := supervisor.CheckRunCommand(runShell, runCommand); err != nil {
			fmt.Fprintf(stderr, "goblins notify: --run %s: %v\n", *run, err)
			return 2
		}
	}
	// The message is read before anything is recorded, for the card that
	// shows it: the question's when it offers choices, else the run card's.
	var questionMail, runMail *supervisor.Mail
	if *messageFile != "" {
		_, options, _ := wake.Question(wake.Record{Kind: "notify", Detail: verb + ": " + detail})
		isQuestionCard := verb == "blocked" && len(options) > 0
		if !isQuestionCard && runCommand == "" {
			fmt.Fprintln(stderr, "goblins notify: --message-file goes with a --blocked question with choices or with --run: it puts the message on that card. For a step only he takes, such as sending an email, file goblins auth request --message-file")
			return 2
		}
		mail, err := supervisor.ReadMail(*messageFile)
		if err != nil {
			fmt.Fprintf(stderr, "goblins notify: --message-file %v\n", err)
			return 2
		}
		if isQuestionCard {
			questionMail = mail
		} else {
			runMail = mail
		}
	}
	var page, pageURL string
	if *lavish != "" {
		if verb != "waiting on overlord" {
			fmt.Fprintln(stderr, "goblins notify: --lavish goes with --waiting-on overlord: it names the page the Overlord answers on")
			return 2
		}
		var err error
		if page, err = lavishPageFile(*lavish); err != nil {
			fmt.Fprintf(stderr, "goblins notify: --lavish %v\n", err)
			return 2
		}
		ctx, cancel := context.WithTimeout(context.Background(), pageOpenTimeout)
		pageURL, err = (axi.Lavish{Commands: execx.OSRunner{}}).Open(ctx, page)
		cancel()
		if err != nil {
			fmt.Fprintf(stderr, "goblins notify: lavish-axi cannot show %s (%v); ask in text with --blocked instead\n", page, err)
			return 1
		}
		detail += " (page " + pageURL + ")"
	}

	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// While a decision for the goblin is open the Overlord sees only that
	// decision, so a wait on him declares whether it is that decision before
	// anything is recorded: a need he never sees stalls the goblin, and an
	// extra card does not, so nothing guesses it.
	if verb == "waiting on overlord" {
		decisions, err := supervisor.OpenDecisions(h.State, id)
		if err != nil {
			fmt.Fprintln(stderr, "goblins notify: the decisions open for you cannot be read, so this wait gets a card of its own: "+err.Error())
			*follows = ""
		}
		var open strings.Builder
		for _, q := range decisions {
			first, _, _ := strings.Cut(q.Text, "\n")
			fmt.Fprintf(&open, "  %s: %s\n", q.ID, strings.TrimSpace(first))
		}
		switch isOpen := slices.ContainsFunc(decisions, func(q supervisor.Question) bool { return q.ID == *follows }); {
		case *follows != "" && !isOpen && len(decisions) == 0:
			fmt.Fprintf(stderr, "goblins notify: --follows %s names no decision open for %s, and none is, so this wait is a card of its own: leave --follows out\n", *follows, id)
			return 2
		case *follows != "" && !isOpen:
			fmt.Fprintf(stderr, "goblins notify: --follows %s names no decision open for %s. The open ones are:\n%sGive --follows with one of those IDs if this wait is that decision, or --separate if it is a card of its own.\n", *follows, id, open.String())
			return 2
		case *follows == "" && !*separate && len(decisions) > 0:
			fmt.Fprintf(stderr, "goblins notify: a decision for %s is open for the Overlord, so say what this wait is:\n%sGive --follows <id> if this wait is that decision: it is hidden while the decision is open and closed by its answer. Give --separate if it is a card of its own.\n", id, open.String())
			return 2
		}
		// A wait beside a file the goblin delivered opens that file, as a
		// page or a link does, so it is a card of its own.
		if *follows != "" {
			file, err := supervisor.OpenDeliveredFile(h.State, id)
			if err != nil {
				fmt.Fprintln(stderr, "goblins notify: your delivered files cannot be read, so this wait gets a card of its own: "+err.Error())
				*follows = ""
			} else if file != "" {
				fmt.Fprintf(stderr, "goblins notify: your delivered file %s is open, and a wait beside it opens that file, so it is a card of its own: give --separate instead of --follows\n", file)
				return 2
			}
		}
	}
	// While AFK mode is on the CEO answers a goblin's page in the Overlord's
	// place: the wait is the goblin's question to the CEO, with the choices
	// the page declares, and never an item that waits on him.
	if switched, err := afk.Read(h.State); page != "" && err == nil && switched.On {
		verb, detail = "blocked", detail+supervisor.PageOptions(page)
	}
	parent, reportToKeep := "", ""
	meta, metaErr := state.ReadTaskMeta(h.State, id)
	if metaErr == nil {
		parent = meta.Parent
	}
	// Only a goblin's own blocked question with choices or a page becomes his
	// card, so only it is held to what his card shows in the open: a helper's
	// goes to its parent's terminal, and one with neither stays the CEO's.
	if question, options, asked := wake.Question(wake.Record{Kind: "notify", Detail: verb + ": " + detail}); *blocked != "" && parent == "" && asked && (len(options) > 0 || wake.Page(question) != "") {
		if err := questionFitsCard(question); err != nil {
			fmt.Fprintln(stderr, "goblins notify: "+err.Error())
			return 2
		}
	}
	// The ruling's line joins the question once the card has held the
	// goblin's own words to its limits, which never count the line it adds.
	if *ruling != "" {
		if parent != "" {
			fmt.Fprintf(stderr, "goblins notify: --ruling goes with a question to the CEO, and a helper's goes to its parent %s, which answers it\n", parent)
			return 2
		}
		if detail, err = withRuling(h.State, verb, detail, *ruling); err != nil {
			fmt.Fprintln(stderr, "goblins notify: --ruling "+err.Error())
			return 2
		}
	}
	switch {
	case *closed != "" && metaErr != nil:
		fmt.Fprintf(stderr, "goblins notify: --decision cannot be checked, since %s's task record cannot be read: %v\n", id, metaErr)
		return 1
	case *closed != "" && parent != "":
		fmt.Fprintf(stderr, "goblins notify: a helper's done goes to its parent %s and needs no --closed: report the issue to %s, whose task it closes\n", parent, parent)
		return 2
	case *closed != "":
		answer, err := supervisor.DecisionAnswer(h.State, meta, decisionSeq)
		if err != nil {
			fmt.Fprintf(stderr, "goblins notify: %v. A done with no pull request rests on your own answered question: ask it with goblins notify %s --blocked \"<one short question> options: <answer> (Recommended) | <answer>\", and give --decision the sequence that notify prints\n", err, id)
			return 2
		}
		detail = fmt.Sprintf("closed %s (decision %d: %s)", *closed, decisionSeq, answer)
	case *report != "" && metaErr != nil:
		fmt.Fprintf(stderr, "goblins notify: --report cannot be checked, since %s's task record cannot be read: %v\n", id, metaErr)
		return 1
	case *report != "" && parent != "":
		fmt.Fprintf(stderr, "goblins notify: a helper's done goes to its parent %s and needs no --report: run goblins notify %s --done\n", parent, id)
		return 2
	case *report != "" && meta.Mode != "local-only":
		fmt.Fprintf(stderr, "goblins notify: --report is the done of a task spawned local-only, which opens no pull request, and %s's record says mode %q: report its pull request with --pr <url>\n", id, meta.Mode)
		return 2
	case *report != "":
		// Cleanup reads the report the home keeps for the task, so a report
		// written elsewhere is kept there, and one kept there already is never
		// replaced by a different one.
		kept := filepath.Join(h.Data, id, "report.md")
		if !fsx.SamePath(*report, kept) {
			existing, err := fsx.ReadFile(kept)
			switch {
			case err == nil && !bytes.Equal(existing, reportContent):
				fmt.Fprintf(stderr, "goblins notify: the home already keeps a different report for %s at %s: give --report %s if it is yours, or write yours there first\n", id, kept, kept)
				return 2
			case err != nil && !errors.Is(err, os.ErrNotExist):
				fmt.Fprintf(stderr, "goblins notify: the report the home keeps for %s cannot be read: %v\n", id, err)
				return 1
			case err != nil:
				reportToKeep = kept
			}
		}
		detail = "report " + kept
	case verb == "done" && *pr == "" && parent == "":
		fmt.Fprintln(stderr, "goblins notify: --done requires --pr <url>, or, once your answered question ruled the task finished with no pull request, --closed <issue-url> --decision <sequence>, or, for a task spawned local-only, which opens no pull request, --report <file>")
		return 2
	case verb == "done" && *pr == "":
		detail = "ready for " + parent + " to merge"
	}
	line := verb + ": " + state.NormalizeStatusDetail(detail)
	if *link != "" {
		line += " (link " + *link + ")"
	}
	if *run != "" {
		line += " (runs " + filepath.Base(*run) + ")"
	}
	// A done or failed report names what the goblin left running, so the
	// CEO reads it where it learns the goblin finished, and the goblin is
	// told to end what it no longer needs.
	if (verb == "done" || verb == "failed") && runtime.leftRunning != nil {
		switch left, err := runtime.leftRunning(h, id); {
		case err != nil:
			line += " (what it left running could not be read: " + state.NormalizeStatusDetail(err.Error()) + ")"
		case len(left) > 0:
			named := state.NormalizeStatusDetail(startwatch.Named(left))
			line += " (left running: " + named + ")"
			defer fmt.Fprintf(stdout, "You left running %s. End each you no longer need by its pid now, with Stop-Process -Id <pid>, or taskkill /PID <pid> /T /F to end one with what runs under it, and never by its name.\n", named)
		}
	}
	// A helper's question goes to its parent's terminal, where no card shows
	// a message.
	if *messageFile != "" && page == "" && helperReport(id, parent, verb, line) != "" {
		fmt.Fprintf(stderr, "goblins notify: --message-file puts a message on a card, and %s's report goes to its parent %s's terminal instead\n", id, parent)
		return 2
	}
	// Images are checked before anything is recorded, so a bad path fails the
	// whole notify instead of waking the CEO with a question the Overlord
	// cannot see.
	if len(images) > 0 {
		_, options, _ := wake.Question(wake.Record{Kind: "notify", Detail: line})
		if *blocked == "" || len(images) != len(options) {
			fmt.Fprintf(stderr, "goblins notify: --image needs a --blocked question with choices, one image for each choice in order (%d images, %d choices)\n", len(images), len(options))
			return 2
		}
		if images, err = supervisor.ReviewImages(h, id, images); err != nil {
			fmt.Fprintln(stderr, "goblins notify: "+err.Error())
			return 1
		}
	}
	// A wait beside the goblin's own open step card is that card, whose close
	// the goblin hears through its own wait on it: a second card would ask him
	// for the same step again. A wait on a page is its own card, since only its
	// card gets the page polled.
	stepCard := ""
	if verb == "waiting on overlord" && runCommand == "" && page == "" {
		if stepCard, err = supervisor.OpenStepCard(h.State, id); err != nil {
			fmt.Fprintln(stderr, "goblins notify: your open step cards cannot be read, so none stands for this wait: "+err.Error())
		}
	}
	// A card in his Command Center asks him something or lets him act, so a
	// wait on him that names nothing he acts on, no page, link, command, step
	// card, delivered file or open decision, gets none: it reaches the CEO
	// alone, which says so on its line. On 2026-10-18 he met such waits as
	// cards with nothing to press but Skip.
	isBare := false
	if verb == "waiting on overlord" && runCommand == "" && page == "" && *link == "" && *follows == "" && stepCard == "" {
		file, err := supervisor.OpenDeliveredFile(h.State, id)
		if err != nil {
			fmt.Fprintln(stderr, "goblins notify: your delivered files cannot be read, so none stands for this wait: "+err.Error())
		}
		isBare = file == ""
	}
	if isBare {
		line += " (no card: it names nothing he acts on)"
	}
	// Lessons are checked against the task's own status lines and recorded
	// as candidates before the done, so a lesson that cites nothing fails
	// the whole report and the goblin can give it again.
	if len(lessons) > 0 {
		if metaErr != nil {
			fmt.Fprintf(stderr, "goblins notify: your lessons cannot be scoped to a repository, since %s's task record cannot be read: %v\n", id, metaErr)
			return 1
		}
		statusLines, err := fsx.ReadLines(state.StatusPath(h.State, id))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(stderr, "goblins notify: your status lines cannot be read to check your lessons' cites: "+err.Error())
			return 1
		}
		resolved, err := memory.ResolveLessons(lessons, statusLines)
		if err != nil {
			fmt.Fprintln(stderr, "goblins notify: "+err.Error())
			return 2
		}
		prURL, _, _ := strings.Cut(strings.TrimSpace(*pr), " ")
		ids, err := memory.ProposeLessons(h.State, memory.LessonCandidate{Task: id, Goblin: meta.GoblinName, Project: filepath.Base(meta.Project), PR: prURL, ProposedAt: time.Now().UTC()}, resolved)
		if err != nil {
			fmt.Fprintln(stderr, "goblins notify: your lessons could not be recorded, so nothing was reported; report again: "+err.Error())
			return 1
		}
		defer fmt.Fprintf(stdout, "Your lessons wait for the CEO's word at the drain as %s.\n", strings.Join(ids, ", "))
	}
	// The report is kept once nothing can refuse the notify, so a refused
	// one leaves the home keeping nothing a later report must match.
	if reportToKeep != "" {
		if err := os.MkdirAll(filepath.Dir(reportToKeep), 0o700); err != nil {
			fmt.Fprintf(stderr, "goblins notify: keep your report: %v\n", err)
			return 1
		}
		if err := fsx.AtomicWriteFile(reportToKeep, reportContent); err != nil {
			fmt.Fprintf(stderr, "goblins notify: keep your report: %v\n", err)
			return 1
		}
	}
	if err := state.AppendStatus(h.State, id, line); err != nil {
		fmt.Fprintln(stderr, "goblins notify: record status: "+err.Error())
		return 1
	}
	if verb == "working" || strings.HasPrefix(verb, "waiting on ") && verb != "waiting on overlord" {
		supervisor.Reported(h.State)
		fmt.Fprintf(stdout, "notified %s %s\n", id, line)
		return 0
	}
	// A helper's page is the Overlord's, or the CEO's in his place, never its
	// parent's to answer.
	if report := helperReport(id, parent, verb, line); report != "" && page == "" {
		err := runtime.sendText(context.Background(), h, parent, report)
		if err == nil || errors.Is(err, fleet.ErrQueuedForToolCall) {
			supervisor.Reported(h.State)
			fmt.Fprintf(stdout, "notified %s's parent %s %s\n", id, parent, line)
			if verb == "done" || verb == "failed" {
				reportMeasurement(runtime, h, meta, verb, *pr, stdout, stderr)
			}
			return 0
		}
		fmt.Fprintf(stderr, "goblins notify: %s's terminal did not take the report, so the CEO is told instead: %v\n", parent, err)
		line += "; it could not reach its parent " + parent + ": " + state.NormalizeStatusDetail(err.Error())
	}
	// A pull request's head is reported done once: a goblin asked to wrap up
	// often reports the same finished head again, sometimes with more words
	// after its link. The head is the pull request's own, read from GitHub,
	// never the task worktree's HEAD: a task's worktree holds one branch, so
	// its HEAD stays put while a pull request from another branch or worktree
	// is pushed, and every later report of it would look like a repeat.
	var record wake.Record
	isNew := true
	head, prLink := "", ""
	if verb == "done" && *pr != "" {
		prLink, _, _ = strings.Cut(strings.TrimSpace(*pr), " ")
		var headErr error
		if head, headErr = notifyPRHead(runtime, prLink); headErr != nil {
			fmt.Fprintf(stderr, "goblins notify: %s's pull request head could not be read (%v), so this done is reported without deduplication\n", prLink, headErr)
		}
	}
	switch {
	case head != "":
		record, isNew, err = wake.AppendFirst(h.State, "done/"+id+"/"+prLink+"@"+head, "notify", id, line)
	case *closed != "":
		record, isNew, err = wake.AppendFirst(h.State, "done/"+id+"/"+*closed, "notify", id, line)
	case *report != "":
		record, isNew, err = wake.AppendFirst(h.State, fmt.Sprintf("done/%s/report@%x", id, sha256.Sum256(reportContent)), "notify", id, line)
	case verb == "blocked" || verb == "failed":
		record, isNew, err = wake.AppendDecision(h.State, id, line)
	default:
		record, err = wake.Append(h.State, "notify", id, line)
	}
	if err != nil {
		fmt.Fprintln(stderr, "goblins notify: wake the CEO: "+err.Error())
		return 1
	}
	if !isNew && *closed != "" {
		fmt.Fprintf(stdout, "%s already reported %s closed, so the CEO was not woken again\n", id, *closed)
		return 0
	}
	if !isNew && *report != "" {
		fmt.Fprintf(stdout, "%s already reported this report done, so the CEO was not woken again\n", id)
		return 0
	}
	if !isNew && verb == "done" {
		fmt.Fprintf(stdout, "%s already reported %s done at %s, so the CEO was not woken again\n", id, *pr, head)
		return 0
	}
	if !isNew {
		fmt.Fprintf(stdout, "%s already asked this as notify %d, which still waits for the CEO, so the CEO was not woken again\n", id, record.Seq)
		return 0
	}
	if _, err := wake.PublishEpisode(h.State); err != nil {
		fmt.Fprintln(stderr, "goblins notify: publish recovery episode: "+err.Error())
		return 1
	}
	// The CEO is already woken; the Command Center copy is a second route
	// to the Overlord, so its failure is reported and never fails the notify,
	// except for a page: only its item gets the page polled.
	// A command rides on its own card, the run card: a wait that carries one
	// is that card alone, and a question keeps its card beside it.
	if runCommand != "" {
		why, _, _ := strings.Cut(strings.TrimSpace(detail), "\n")
		if err := supervisor.PublishGoblinRun(h, id, record.Seq, why, runShell, runCommand, runMail); err != nil {
			fmt.Fprintln(stderr, "goblins notify: the Command Center cannot show this command, the CEO still has it: "+err.Error())
		}
	}
	switch {
	case verb == "waiting on overlord" && runCommand != "":
		// Its run card is the wait.
	case verb == "waiting on overlord" && stepCard != "":
		// Its step card is the wait.
	case verb == "waiting on overlord" && isBare:
		// The CEO has it, and nothing goes to his Command Center.
	case verb == "waiting on overlord":
		if err := supervisor.PublishWait(h, id, record.Seq, strings.TrimSpace(detail), pageURL, page, *link, *follows); err != nil {
			if errors.Is(err, supervisor.ErrPageHeld) {
				fmt.Fprintf(stderr, "goblins notify: the Command Center cannot show this wait (%v); the CEO has the wait, so wait on the CEO for his answer\n", err)
				return 1
			}
			if page != "" {
				fmt.Fprintf(stderr, "goblins notify: the Command Center cannot show this wait (%v), so nothing watches the page %s and the Overlord's answer on it reaches nobody; the CEO has the wait, ask in text with --blocked instead\n", err, page)
				return 1
			}
			fmt.Fprintln(stderr, "goblins notify: the Command Center cannot show this wait, the CEO still has it: "+err.Error())
		}
	default:
		if err := supervisor.SurfaceNotify(h.State, id, record, verb+": "+strings.TrimSpace(detail), pageURL, page, images, questionMail); err != nil {
			fmt.Fprintln(stderr, "goblins notify: the Command Center cannot show this question, the CEO still has it: "+err.Error())
		}
	}
	// The board shows the report now, not at its next refresh.
	supervisor.Reported(h.State)
	fmt.Fprintf(stdout, "notified %s %s\n", id, line)
	if verb == "blocked" && parent == "" {
		fmt.Fprintf(stdout, "Asked as notify %d: if this question has choices and its answer rules the task finished with no pull request, give --decision %d on your done.\n", record.Seq, record.Seq)
	}
	if stepCard != "" {
		fmt.Fprintf(stdout, "Your step card %s is open, so it stands for this wait in the Command Center and no second card was opened. Wait on it in the background with goblins auth request --wait-on %s --task %s, which ends when the card closes. If you wait on him for something that card does not ask, ask it once the card closes.\n", stepCard, stepCard, id)
	}
	if isBare {
		fmt.Fprintf(stdout, "No card went to the Overlord's Command Center: this wait names nothing he acts on there, so the CEO alone has it. To put the step itself in front of him, notify again with --run <command.ps1|command.sh> for a command he runs, --lavish <page.html> for a page he answers, or --link <https-url> for the page he takes it on, or file goblins auth request for a sign-in, a value or another step only he takes. A decision goes to the CEO: goblins notify %s --blocked \"<question>\".\n", id)
	}
	// While AFK mode is on nothing prompts the Overlord, so a goblin that
	// waits on him is told to move to what does not depend on him.
	if switched, err := afk.Read(h.State); verb == "waiting on overlord" && err == nil && switched.On {
		fmt.Fprintf(stdout, "AFK mode is on: the Overlord is away until he turns it off and nothing is asked of him, so the CEO leaves this for him in the backlog. If any of your work does not depend on it, move to that next piece now and report it with goblins notify %s --working \"<what>\".\n", id)
	}
	// A run is measured once its report is new, so a report made again
	// measures nothing twice.
	if (verb == "done" || verb == "failed") && metaErr == nil {
		reportMeasurement(runtime, h, meta, verb, *pr, stdout, stderr)
	}
	return 0
}

// helperReport is what a helper's report says in its parent's terminal,
// with the command that acts on it, on one line so the terminal takes it
// whole; empty for a task that is no helper and for a report only the
// board shows.
func helperReport(id, parent, verb, line string) string {
	_, said, _ := strings.Cut(line, ": ")
	switch {
	case parent == "":
		return ""
	case verb == "done":
		return "Your helper " + id + " is done: its work is committed on its branch, " + said + ". Merge it into your branch with: goblins helper merge " + parent
	case verb == "blocked":
		return "Your helper " + id + " asks: " + said + " Answer it with: goblins send " + id + " \"<answer>\""
	case verb == "failed":
		return "Your helper " + id + " failed: " + said + ". Tell it what to do with: goblins send " + id + " \"<what>\", or stop it with: goblins kill " + id + " --reason \"<why>\""
	}
	return ""
}

// notifyHeadReadTimeout bounds reading a pull request's head from GitHub, so
// an unreachable gh wakes the CEO without deduplication instead of holding the
// report up.
const notifyHeadReadTimeout = 20 * time.Second

// notifyPRHead reads a pull request's own head commit with the runtime's gh
// runner, so a done report is keyed by the head that was pushed rather than by
// the task worktree's HEAD.
func notifyPRHead(runtime commandRuntime, url string) (string, error) {
	commands := runtime.github
	if commands == nil {
		commands = execx.OSRunner{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyHeadReadTimeout)
	defer cancel()
	return readPRHead(ctx, commands, url)
}

// pageOpenTimeout bounds opening a Lavish page, which starts lavish-axi's
// server on its first run, apart from the budget of whatever follows.
var pageOpenTimeout = 30 * time.Second

// lavishPageFile returns the absolute path of a Lavish page the supervisor can
// poll: an existing HTML file.
func lavishPageFile(file string) (string, error) {
	page, err := filepath.Abs(file)
	if err != nil {
		return "", fmt.Errorf("%s cannot be resolved: %w", file, err)
	}
	extension := strings.ToLower(filepath.Ext(page))
	if info, err := os.Stat(page); err != nil || !info.Mode().IsRegular() || extension != ".html" && extension != ".htm" {
		return "", fmt.Errorf("%s is not an HTML file", page)
	}
	return page, nil
}

// withRuling is a goblin's question detail with the line that names the
// ruling it relies on, after its first line, where its status line and every
// reader of the question show it (#3173). The ruling must be live, its
// choice one of the question's, its question one that shares words with this
// one, and this question one a ruling may settle.
func withRuling(stateDir, verb, detail, id string) (string, error) {
	if verb != "blocked" {
		return "", errors.New("goes with --blocked: it names the ruling that answers your question")
	}
	ruling, err := memory.ReadRuling(stateDir, id)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%s names no ruling kept; goblins rulings \"<question>\" shows the ones that match", id)
	}
	if err != nil {
		return "", err
	}
	asked, options, _ := wake.Question(wake.Record{Kind: "notify", Detail: verb + ": " + detail})
	choices := make([]string, len(options))
	for i, option := range options {
		choices[i] = strings.TrimSpace(strings.TrimSuffix(option, "(Recommended)"))
	}
	switch {
	case !ruling.RetiredAt.IsZero():
		return "", fmt.Errorf("%s was retired on %s: %s; ask the CEO instead", id, memory.FormatDate(ruling.RetiredAt), ruling.RetiredReason)
	case ruling.Kind != memory.RoutineKind:
		return "", fmt.Errorf("%s was about %s, which always waits for the CEO, so it settles no question", id, ruling.Kind)
	case !slices.Contains(choices, ruling.Choice):
		return "", fmt.Errorf("%s chose %q, which is none of your options; give that choice as one of them, or ask the CEO without --ruling", id, ruling.Choice)
	}
	if isFit, err := memory.RulingFits(stateDir, id, asked); err != nil {
		return "", err
	} else if !isFit {
		return "", fmt.Errorf("%s answered %q, which shares no words with your question, so it is about another case; ask the CEO without --ruling", id, ruling.Question)
	}
	if kind := supervisor.QuestionKind(asked, options); kind != memory.RoutineKind {
		return "", fmt.Errorf("your question is about %s, which always waits for the CEO; ask it without --ruling", kind)
	}
	at := strings.LastIndex(detail, " options: ")
	first, rest, hasRest := strings.Cut(detail[:at], "\n")
	named := first + "\n" + memory.RulingLine(ruling)
	if hasRest {
		named += "\n" + rest
	}
	return named + detail[at:], nil
}

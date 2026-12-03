package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/goblinname"
	"github.com/fpresta0607/code-goblins/internal/memory"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// The Overlord, 2026-12-02, answering the card on the next speedups: "1, 2
// and 4 now" (#3172). A goblin that asks the CEO a question stops until it is
// answered, and most such questions end with the CEO choosing the option the
// goblin recommended. So a goblin's low-stakes question that names its
// recommended option and waited for the CEO as long as config/fleet.json's
// default_answer_minutes allows is answered with that option on the CEO's
// behalf: the goblin carries on, the answer reads as taken by default, and the
// CEO hears of it at once with the goblins answer command that changes it.
// Whether a question is low-stakes is decided here, from its words and its
// task's gate run, never from the goblin's own say. The Overlord's own
// questions, raised with goblins question, are no goblin's notify and never
// reach this.

// defaultAnswerKey is the fleet wakes' record that the CEO heard of the
// default answer to the notify it names.
const defaultAnswerKey = "default-answer:"

// defaultAnswerFailedKey is the fleet wakes' record that an answer taken for
// the CEO to the notify it names failed and the CEO heard so. Some of it may have been
// typed before it failed, so it is never tried again.
const defaultAnswerFailedKey = "default-answer-failed:"

// The kinds of question that always wait for the CEO, each read from the
// question and its choices: one that would accept a defect, widen the change
// beyond its brief, spend money or credits, or touch production or what
// cannot be undone, which is a deploy, production data, a credential, a
// merge, a push, or deleting, resetting or rewriting something. No default
// answer and no ruling settles one (#3172, #3173).
var mustAsk = []struct {
	kind  string
	words *regexp.Regexp
}{
	{"defect", regexp.MustCompile(`(?i)\b(findings?|defects?|bugs?|regressions?|security|vulnerab\w*|correctness|fail\w*|errors?|flaky|broken)\b`)},
	{"widening", regexp.MustCompile(`(?i)\b(scope|brief|widen\w*|beyond|outside)\b`)},
	{"spending", regexp.MustCompile(`(?i)(\$\s?\d|\b(spend\w*|cost\w*|credits?|billing|bills?|pay\w*|purchas\w*|buy\w*|subscri\w*|usd|dollars?|budget\w*)\b)`)},
	{"production", regexp.MustCompile(`(?i)\b(deploy\w*|production|prod|database|credentials?|secrets?|tokens?|passwords?|keys?|sign[- ]?ins?|merg\w*|releas\w*|publish\w*|push\w*|force\w*|main|master|delet\w*|drop\w*|reset\w*|rewrit\w*|destr\w*|purg\w*|wipe\w*|truncat\w*|irreversib\w*)\b`)},
}

// defectCategories are the gate finding categories that are defects whatever
// their severity.
var defectCategories = []string{"correctness", "security", "regression"}

// checkDefaultAnswers answers each goblin question that waited for the CEO
// as long as the setting allows with the goblin's own recommendation, unless
// it must wait for the CEO, and tells the CEO of every answer it took. The
// wait runs from the notify's own time, which the queue keeps, so a
// supervisor that restarts during it answers on time and never twice.
func (s *Service) checkDefaultAnswers(ctx context.Context, w *fleetWakes, now time.Time) error {
	if s.Options.CEO == nil {
		return nil
	}
	settings, err := fleetconfig.Read(s.Store.Home.Root)
	if err != nil {
		return err
	}
	wait := time.Duration(settings.DefaultAnswerMinutes) * time.Minute
	pending, err := wake.Pending(s.Store.Home.State)
	if err != nil {
		return err
	}
	var problems error
	for i, record := range pending {
		key := defaultAnswerKey + strconv.Itoa(record.Seq)
		if wake.IsTakenForCEO(record.AnsweredBy) {
			if _, told := w.Woke[key]; !told {
				problems = errors.Join(problems, s.tellTakenAnswer(w, record, now))
			}
			continue
		}
		if _, failed := w.Woke[defaultAnswerFailedKey+strconv.Itoa(record.Seq)]; failed || record.Answered != "" {
			continue
		}
		if verb, ok := wake.BlockingNotify(record); !ok || verb != "blocked" {
			continue
		}
		// A goblin that reported again since it asked has moved past the
		// question, so only its newest is answered.
		if slices.ContainsFunc(pending[i+1:], func(later wake.Record) bool { return later.Kind == record.Kind && later.Key == record.Key }) {
			continue
		}
		asked, options, ok := wake.Question(record)
		if !ok {
			continue
		}
		by, choice, explain, ruling, err := s.takenAnswer(record, asked, options, wait, now)
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("answer to notify %d: %w", record.Seq, err))
			continue
		}
		if by == "" || s.mustWaitForCEO(ctx, record.Key, asked, options) {
			continue
		}
		isAnswerable, err := s.isAnswerable(record)
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("default answer to notify %d: %w", record.Seq, err))
			continue
		}
		if !isAnswerable {
			continue
		}
		_, _, err = s.Options.CEO.answerGoblin(ctx, strconv.Itoa(record.Seq), choice, "", by, explain, func(q Question, id, chosen, answer string, awaiting *Awaiting) error {
			return s.Store.recordCEOAnswer(ceoAnswer{QuestionID: id, Option: answeredOption(q, chosen), Answer: answer, Awaiting: awaiting, At: now, ByDefault: by == wake.AnsweredByDefault, Ruling: ruling})
		})
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("answer to notify %d: %w", record.Seq, err), s.tellAnswerFailed(w, record, by, err, now))
			continue
		}
		record.Answered, record.AnsweredBy = choice, by
		problems = errors.Join(problems, s.tellTakenAnswer(w, record, now))
	}
	return problems
}

// takenAnswer is the answer the supervisor takes in the CEO's place for the
// question record asks, with what the goblin reads beside it: the choice of
// the ruling the question names, at once, while that ruling is live, its
// question shares words with the goblin's own and its choice is one of the
// question's, or else the goblin's own recommendation once the question
// waited for the CEO as long as wait. A ruling the CEO or the Overlord gave
// applies whatever the wait, and one kept from an answer taken by default
// only while wait is not 0.
// by is empty for a question left to the CEO.
func (s *Service) takenAnswer(record wake.Record, asked string, options []string, wait time.Duration, now time.Time) (by, choice, explain, ruling string, err error) {
	choices, recommended := questionChoices(options)
	if id := memory.NamedRuling(asked); id != "" {
		named, err := memory.ReadRuling(s.Store.Home.State, id)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return "", "", "", "", err
		// A ruling kept from an answer taken by default is the goblin's own
		// recommendation, which settles nothing while default answers are off.
		case named.By == wake.AnsweredByDefault && wait == 0:
		case named.IsLive() && slices.Contains(choices, named.Choice):
			isFit, err := memory.RulingFits(s.Store.Home.State, id, memory.OwnWords(asked))
			if err != nil {
				return "", "", "", "", err
			}
			if !isFit {
				break
			}
			explain = fmt.Sprintf("By ruling %s, the answer given on %s to the same case: %s Carry on with it. The CEO may still change it.", id, memory.FormatDate(named.AnsweredAt), named.Question)
			return wake.AnsweredByRuling, named.Choice, explain, id, nil
		}
	}
	if wait == 0 || recommended == "" || now.Sub(record.Time) < wait {
		return "", "", "", "", nil
	}
	explain = fmt.Sprintf("Taken by default: the CEO left your question unanswered for %d minutes, so carry on with your own recommendation. The CEO may still change it.", int(now.Sub(record.Time)/time.Minute))
	return wake.AnsweredByDefault, recommended, explain, "", nil
}

// tellTakenAnswer wakes the CEO once about the answer the supervisor took
// for record in the CEO's place, by default or by a ruling, with the command
// that changes it.
func (s *Service) tellTakenAnswer(w *fleetWakes, record wake.Record, now time.Time) error {
	asked, _, _ := wake.Question(record)
	id := fmt.Sprintf("notify-%s-%d", record.Key, record.Seq)
	kind, how, retire := "default_answer", "waited for you, so it took its own recommended option", ""
	if record.AnsweredBy == wake.AnsweredByRuling {
		ruling := memory.NamedRuling(asked)
		kind, how = "ruling_applied", "named ruling "+ruling+", so it took that ruling's choice"
		retire = " Retire the ruling with goblins rulings --retire " + ruling + " --reason \"<why>\"."
	}
	detail := fmt.Sprintf("%s: %s's question %s %s: %s. Question: %s Change it with goblins answer %s --option \"<another choice>\", which the goblin hears as any answer.%s",
		kind, goblinname.Called(record.Goblin, record.Key), id, how, record.Answered, asked, id, retire)
	key := defaultAnswerKey + strconv.Itoa(record.Seq)
	if err := wake.AppendFirstAndPublish(s.Store.Home.State, key, "check", "default-answer:"+record.Key, detail); err != nil {
		return fmt.Errorf("tell the CEO of the answer taken for notify %d: %w", record.Seq, err)
	}
	w.woke(key, now)
	return nil
}

// QuestionKind is why a goblin's question with options always waits for
// the CEO, read from its words and choices, or memory.RoutineKind for one a
// default answer or a ruling may settle.
func QuestionKind(asked string, options []string) string {
	words := asked + "\n" + strings.Join(options, "\n")
	for _, kind := range mustAsk {
		if kind.words.MatchString(words) {
			return kind.kind
		}
	}
	return memory.RoutineKind
}

// tellAnswerFailed wakes the CEO once about the answer taken for record in
// the CEO's place, by as by default or by a ruling, that failed with
// failure, which leaves the question to the CEO.
func (s *Service) tellAnswerFailed(w *fleetWakes, record wake.Record, by string, failure error, now time.Time) error {
	id := fmt.Sprintf("notify-%s-%d", record.Key, record.Seq)
	kind, how := "default_answer_failed", "waited for you, but taking its own recommendation failed"
	if by == wake.AnsweredByRuling {
		asked, _, _ := wake.Question(record)
		kind, how = "ruling_failed", "named ruling "+memory.NamedRuling(asked)+", but answering it with that ruling's choice failed"
	}
	detail := fmt.Sprintf("%s: %s's question %s %s: %v. It waits for you now: answer it with goblins answer %s --option \"<choice>\".",
		kind, goblinname.Called(record.Goblin, record.Key), id, how, failure, id)
	key := defaultAnswerFailedKey + strconv.Itoa(record.Seq)
	if err := wake.AppendFirstAndPublish(s.Store.Home.State, key, "check", "default-answer:"+record.Key, detail); err != nil {
		return fmt.Errorf("tell the CEO the answer to notify %d failed: %w", record.Seq, err)
	}
	w.woke(key, now)
	return nil
}

// isAnswerable reports whether record's question can still be answered by
// default: the goblin that asked it runs in the generation that asked, and
// the Overlord never answered or changed it on the board, whatever became of
// his answer. One that cannot is passed
// over without an error, as an ordinary reason to leave it to the CEO.
func (s *Service) isAnswerable(record wake.Record) (bool, error) {
	q, err := readQuestion(s.Store.Home.State, fmt.Sprintf("notify-%s-%d", record.Key, record.Seq))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A question on its way to the board is answered once it is there,
		// as the CEO's answer is.
		if time.Since(record.Time) < questionArrival {
			return false, nil
		}
		if q, err = askerOf(s.Store.Home.State, record); err != nil {
			return false, nil
		}
	case err != nil:
		return false, err
	case q.Status == "superseded" || q.AnswerID != "" || q.ChangeID != "":
		return false, nil
	}
	meta, err := readAnswerRecipient(s.Store.Home.State, q.Task)
	return err == nil && goblinIdentity(meta) == q.Identity, nil
}

// mustWaitForCEO reports whether the question asked of task, with its
// options, waits for the CEO: its words name a kind that always waits, or the
// task's gate run is on a defect or cannot be read.
func (s *Service) mustWaitForCEO(ctx context.Context, task, asked string, options []string) bool {
	if QuestionKind(asked, options) != memory.RoutineKind {
		return true
	}
	isDefect, err := s.gateParkedOnDefect(ctx, task)
	return err != nil || isDefect
}

// gateParkedOnDefect reports whether a gate run of task, on its worktree or
// one of its extra worktrees, failed or is parked on a step with an error,
// correctness, security or regression finding, or a failed step: a question
// it asks then may be about accepting one.
func (s *Service) gateParkedOnDefect(ctx context.Context, task string) (bool, error) {
	meta, err := state.ReadTaskMeta(s.Store.Home.State, task)
	if err != nil {
		return false, err
	}
	if meta.Mode != "no-mistakes" {
		return false, nil
	}
	if s.Options.Gate == nil {
		return false, errors.New("no gate reader")
	}
	for _, worktree := range append([]string{meta.Worktree}, meta.Extras...) {
		if worktree != meta.Worktree {
			// An extra worktree already gone has no run left to read.
			if worktree, err = fsx.Canonical(worktree); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return false, err
			}
		}
		isDefect, err := s.runParkedOnDefect(ctx, meta.Project, worktree)
		if err != nil || isDefect {
			return isDefect, err
		}
	}
	return false, nil
}

// runParkedOnDefect reports whether the gate run on the branch worktree has
// checked out failed or is parked on a defect. A worktree on no branch, as
// each goblin's starts, holds no gate run.
func (s *Service) runParkedOnDefect(ctx context.Context, project, worktree string) (bool, error) {
	branch, err := s.Git.Branch(ctx, worktree)
	if errors.Is(err, errDetachedHead) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	p, err := s.Options.Gate.Progress(ctx, project, branch)
	if errors.Is(err, pipeline.ErrNoProgress) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if p.Status == "failed" {
		return true, nil
	}
	if p.IsTerminal() {
		return false, nil
	}
	for _, step := range p.Steps {
		if !awaitsDecision(step) {
			continue
		}
		if step.Status == "failed" {
			return true, nil
		}
		var report struct {
			Findings []struct {
				Severity string `json:"severity"`
				Category string `json:"category"`
			} `json:"findings"`
		}
		if step.Findings == "" {
			continue
		}
		if err := json.Unmarshal([]byte(step.Findings), &report); err != nil {
			return false, fmt.Errorf("the %s step's findings cannot be read: %w", step.Name, err)
		}
		for _, finding := range report.Findings {
			if strings.EqualFold(finding.Severity, "error") || slices.ContainsFunc(defectCategories, func(category string) bool { return strings.EqualFold(category, finding.Category) }) {
				return true, nil
			}
		}
	}
	return false, nil
}

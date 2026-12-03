package supervisor

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/memory"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const maxQuestions = 128

type Question struct {
	ID          string    `json:"id"`
	Identity    string    `json:"identity"`
	Text        string    `json:"text"`
	Options     []string  `json:"options"`
	Recommended string    `json:"recommended,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	AnswerID    string    `json:"answer_id,omitempty"`
	Answer      string    `json:"answer,omitempty"`
	AnswerKind  string    `json:"answer_kind,omitempty"`
	Status      string    `json:"status"`
	Message     string    `json:"message,omitempty"`
	// Task and Generation name the goblin that asked, and Seq the blocked
	// notify that told the CEO; all three are empty for the CEO's own
	// question.
	Task       string `json:"task,omitempty"`
	Generation string `json:"generation,omitempty"`
	Seq        int    `json:"seq,omitempty"`
	// Images are a goblin's review images as absolute paths, one for each
	// choice in order. goblins notify checks them before publishing and the board
	// checks them again whenever it serves one, and only ever sees ImageCount.
	Images     []string `json:"images,omitempty"`
	ImageCount int      `json:"image_count,omitempty"`
	// AnsweredOption, AnsweredBy and AnsweredAt record which choice closed
	// the question (empty for a written answer), who gave it (ceo or
	// overlord) and when, so a closed question shows its answer.
	AnsweredOption string     `json:"answered_option,omitempty"`
	AnsweredBy     string     `json:"answered_by,omitempty"`
	AnsweredAt     *time.Time `json:"answered_at,omitempty"`
	// AnsweredIn says where an answer given outside the question's own card
	// came from, such as page for the Overlord's answer on the review page
	// that carries it.
	AnsweredIn string `json:"answered_in,omitempty"`
	// AnsweredAway marks an answer the CEO gave while AFK mode was on, so the
	// board tells it from one the Overlord could have seen.
	AnsweredAway bool `json:"answered_away,omitempty"`
	// AnsweredByDefault marks a goblin's question the supervisor answered on
	// the CEO's behalf with the goblin's own recommendation, once it waited
	// as long as config/fleet.json allows (#3172). The CEO's own answer
	// replaces it at any time.
	AnsweredByDefault bool `json:"answered_by_default,omitempty"`
	// AnsweredRuling is the ruling a goblin's question named, which the
	// supervisor applied on the CEO's behalf (#3173). The CEO's own answer
	// replaces it at any time.
	AnsweredRuling string `json:"answered_ruling,omitempty"`
	// ChangeID is the Overlord's board action changing the CEO's answer to
	// his own, and ReplacedAnswer the CEO's choice it replaced once the
	// goblin has his.
	ChangeID       string `json:"change_id,omitempty"`
	ReplacedAnswer string `json:"replaced_answer,omitempty"`
	// ChangeRefused is, on a question from another machine, why that
	// machine did not take his change of its answer.
	ChangeRefused string `json:"change_refused,omitempty"`
	// AsksPage is the link of the goblin's Scrawl page that AFK mode asked of
	// the CEO as this question, so an answer to it is the answer to that page.
	// It is empty for every other question, whatever its text says.
	AsksPage string `json:"asks_page,omitempty"`
	// AsksPageFile is that page's HTML file, which the supervisor polls until
	// the review on it settles, at PageSettled, so his answer on the page
	// answers the question at once.
	AsksPageFile string     `json:"asks_page_file,omitempty"`
	PageSettled  *time.Time `json:"page_settled,omitempty"`
	// ForTask names the goblin whose decision the CEO's own question puts
	// to the Overlord: while the question is open, a wait on him that goblin
	// raises declares whether it follows it (Review.Follows). It is empty for
	// a goblin's question, whose Task names it.
	ForTask string `json:"for_task,omitempty"`
	// Mail is a message the question gives him to send himself, such as an
	// email, which his card copies with one click.
	Mail *Mail `json:"mail,omitempty"`
	// Machine is the machine working for this board whose task asked, for a
	// question it raised there; it is empty for this board's own.
	Machine string `json:"machine,omitempty"`
}

func validQuestion(q Question) error {
	if len(q.ID) < 8 || len(q.ID) > 128 || strings.ContainsAny(q.ID, "\x00\r\n") || len(q.Identity) != 64 || strings.TrimSpace(q.Text) == "" || len(q.Text) > 4000 || len(q.Options) > 8 || q.CreatedAt.IsZero() || q.CreatedAt.After(time.Now().Add(5*time.Minute)) {
		return errors.New("question requires an ID, registered CEO identity, timestamp, bounded text and at most eight choices")
	}
	if q.AsksPageFile != "" {
		extension := strings.ToLower(filepath.Ext(q.AsksPageFile))
		if q.AsksPage == "" || !filepath.IsAbs(q.AsksPageFile) || filepath.Clean(q.AsksPageFile) != q.AsksPageFile || extension != ".html" && extension != ".htm" {
			return errors.New("a question's page file is the absolute HTML file of the page it asks")
		}
	}
	seen := map[string]bool{}
	for _, option := range q.Options {
		if strings.TrimSpace(option) == "" || len(option) > 500 || seen[option] {
			return errors.New("question choices must be distinct, nonempty and bounded")
		}
		seen[option] = true
	}
	if q.Recommended != "" && !slices.Contains(q.Options, q.Recommended) {
		return errors.New("recommendation must name one of the supplied choices exactly")
	}
	if q.Task != "" && (state.ValidTaskID(q.Task) != nil || q.Generation == "" || q.Seq <= 0) {
		return errors.New("a goblin's question names its task, generation and blocked notify")
	}
	if q.ForTask != "" && (q.Task != "" || state.ValidTaskID(q.ForTask) != nil) {
		return errors.New("only the CEO's own question names a goblin it decides for, by its task ID")
	}
	if len(q.Images) > 0 && (q.Task == "" || len(q.Images) != len(q.Options)) {
		return errors.New("only a goblin's question takes images, one for each choice it offers")
	}
	for _, image := range q.Images {
		if !filepath.IsAbs(image) || filepath.Clean(image) != image {
			return errors.New("a review image must be an absolute, clean path")
		}
	}
	return mailProblem(q.Mail)
}

func sameQuestion(a, b Question) bool {
	return a.Identity == b.Identity && a.Text == b.Text && slices.Equal(a.Options, b.Options) && a.Recommended == b.Recommended && a.Task == b.Task && a.ForTask == b.ForTask && slices.Equal(a.Images, b.Images) && sameMail(a.Mail, b.Mail)
}

// goblinIdentity binds a goblin's question to the task generation and pane
// that asked, so a restarted or moved task never receives an answer meant
// for its predecessor.
func goblinIdentity(meta state.TaskMeta) string {
	sum := sha256.Sum256([]byte("goblin\x00" + meta.ID + "\x00" + meta.SpawnGen + "\x00" + meta.HerdrSession + "\x00" + meta.HerdrPaneID))
	return hex.EncodeToString(sum[:])
}

// goblinAsker proves the calling process runs under the task's own terminal,
// the same proof registration uses for the CEO: the program in its native
// terminal. No other process can ask in a goblin's name.
func goblinAsker(stateDir, taskID string) (state.TaskMeta, error) {
	meta, err := state.ReadTaskMeta(stateDir, taskID)
	if err != nil {
		return meta, fmt.Errorf("task %s has no live record: %w", taskID, err)
	}
	if meta.Backend != "native" {
		return meta, fmt.Errorf("task %s runs in no native terminal, so nothing proves who speaks in its name", taskID)
	}
	_, _, err = nativeProgram(stateDir, meta.ID)
	return meta, err
}

// goblinPipeCaller proves the pipe's peer belongs to the task it names.
// A check in the CLI alone leaves a raw pipe request free to name any task.
func goblinPipeCaller(stateDir, taskID string, pid int, connected time.Time) error {
	meta, err := state.ReadTaskMeta(stateDir, taskID)
	if err != nil {
		return err
	}
	if meta.Backend != "native" {
		return fmt.Errorf("task %s runs in no native terminal", taskID)
	}
	record, err := host.ReadRecord(stateDir, taskID)
	if err != nil {
		return err
	}
	entries, err := proc.Ancestry(pid, 32)
	if err != nil {
		return err
	}
	if len(entries) == 0 || entries[0].Start.After(connected) || record.ChildStart.IsZero() {
		return errors.New("the caller's process identity cannot be proven")
	}
	isProven := descendsFrom(entries, lock.Info{PID: record.ChildPID, Start: record.ChildStart})
	if !isProven {
		identity, err := proc.Identify(pid, entries[0].Start)
		if err != nil {
			return err
		}
		_, err = terminalProgram(record, identity.Environment)
		isProven = err == nil
	}
	if !isProven {
		return fmt.Errorf("this process does not run under task %s's terminal", taskID)
	}
	return terminalAnswers(stateDir, taskID)
}

// SurfaceNotify records a goblin's blocking notify with choices for the CEO
// to answer, labelled with the goblin. A notify without choices and a failed
// notify stay prose in the CEO's wake queue, except a goblin's Scrawl page,
// which AFK mode made the CEO's question: it is the question whether or not
// the page declares choices.
// images, one for each choice in order, must already have passed
// ReviewImages: SurfaceNotify records them without checking the files.
// detail is the notify as the goblin wrote it: the queue holds record's
// one-line form, and the question keeps its own line breaks. page is the link
// of the goblin's page AFK mode asks of the CEO as this question, and empty
// for any other question, and pageFile is its HTML file, which the supervisor
// polls for his answer on it, or empty when lavish-axi named none. mail is a
// message the question gives him to send, or nil.
func SurfaceNotify(stateDir, taskID string, record wake.Record, detail, page, pageFile string, images []string, mail *Mail) error {
	asked := record
	asked.Detail = detail
	question, options, ok := wake.Question(asked)
	if !ok || len(options) == 0 && wake.Page(question) == "" {
		return nil
	}
	options, recommended := questionChoices(options)
	meta, err := goblinAsker(stateDir, taskID)
	if err != nil {
		return err
	}
	q := Question{ID: fmt.Sprintf("notify-%s-%d", taskID, record.Seq), Identity: goblinIdentity(meta), Text: question, Options: options, Recommended: recommended, CreatedAt: time.Now().UTC(), Status: "pending", Task: taskID, Generation: meta.SpawnGen, Seq: record.Seq, Images: images, AsksPage: page, AsksPageFile: pageFile, Mail: mail}
	if err := validQuestion(q); err != nil {
		return err
	}
	return publish(stateDir, q)
}

// questionChoices is a notify's choices as the Command Center shows them: a
// goblin marks the one it recommends the way AskUserQuestion does, by ending
// it with "(Recommended)".
func questionChoices(options []string) ([]string, string) {
	choices := slices.Clone(options)
	recommended := ""
	for i, option := range choices {
		if choice, marked := strings.CutSuffix(option, "(Recommended)"); marked {
			choices[i] = strings.TrimSpace(choice)
			if recommended == "" {
				recommended = choices[i]
			}
		}
	}
	return choices, recommended
}

// SendGoblin delivers a notice to the goblin a question named, through its
// own native terminal. The delivery is pinned to the task generation that
// asked, so a restarted task never receives an answer meant for its
// predecessor. A notice is nobody's own input, so it clears the terminal's
// mark of his.
func (c *CEOConnection) SendGoblin(ctx context.Context, taskID, identity, text string) (Evaluation, error) {
	return c.sendGoblin(ctx, taskID, identity, text, false, false, false)
}

// SendGoblinHis delivers the Overlord's own board message or answer to the
// goblin a task names, so a screen its harness draws from it is his to
// answer.
func (c *CEOConnection) SendGoblinHis(ctx context.Context, taskID, identity, text string) (Evaluation, error) {
	return c.sendGoblin(ctx, taskID, identity, text, false, false, true)
}

// sendGoblin delivers text as SendGoblin does. A send that holds refuses a
// goblin in a turn as spawn.Service's ShouldRefuseTurn says, with
// spawn.ErrInTurn; one that sends now has the goblin's harness take it at once
// in a turn, where it has a key for that. One from him keeps his mark on the
// terminal the harness's next screen is bound to.
func (c *CEOConnection) sendGoblin(ctx context.Context, taskID, identity, text string, holds, sendsNow, his bool) (Evaluation, error) {
	// A message a view typed as keys holds the prompt line until the relay
	// answers its Enter, as words the line shows do (awaitEnter). The delivery
	// waits for that answer within ctx, since a notice refused for it is never
	// sent again, and only then reads the task, which may have restarted
	// meanwhile.
	if c.awaitEntersAnswered(ctx, taskID) != nil {
		return Evaluation{}, fmt.Errorf("%w: %w: a view of its terminal waits to press the Enter of a message typed there", fleet.ErrNotTyped, spawn.ErrUnsentWords)
	}
	meta, err := state.ReadTaskMeta(c.State, taskID)
	if err != nil || goblinIdentity(meta) != identity {
		return Evaluation{}, fmt.Errorf("%w: the goblin's task restarted or ended; nothing was sent", ErrRejected)
	}
	if meta.Backend != "native" {
		return Evaluation{}, fmt.Errorf("%w: the goblin's task was recorded in Herdr by an older build, which this build cannot reach; nothing was sent", ErrRejected)
	}
	if err := typeIntoGoblin(ctx, c.State, meta, goblinLine(text), holds, sendsNow, his); err != nil {
		return Evaluation{}, err
	}
	return Evaluation{Reason: "Accepted by the goblin in its native terminal."}, nil
}

// goblinLine is what SendGoblin types into a goblin's terminal for text.
func goblinLine(text string) string {
	return fleet.Stamp(oneLine(text))
}

// readAnswerRecipient reads the task metadata a CEO answer is submitted to
// and tracked against, before anything is typed. It is a variable so a test
// can prove what an answer does when that evidence is not there.
var readAnswerRecipient = state.ReadTaskMeta

// typeIntoGoblin delivers text into a goblin's native terminal, refuses a turn
// when it should, as spawn.Service's ShouldRefuseTurn says, and has the
// harness take it at once in a turn when it should send it now. It is a
// variable so a test can act while a delivery is in flight.
var typeIntoGoblin = func(ctx context.Context, stateDir string, meta state.TaskMeta, text string, shouldRefuseTurn, shouldSendNow, his bool) error {
	submitted, _ := ctx.Value(submittedKey{}).(func())
	sender := spawn.Service{StateDir: stateDir, ShouldRefuseTurn: shouldRefuseTurn, ShouldSendNow: shouldSendNow, His: his, SubmittedIntoTurn: submitted, PromptSince: func(taskID, generation string, since time.Time) (bool, error) {
		return NativePromptSince(stateDir, taskID, generation, since)
	}, Took: NativeTook}
	return sender.SendNative(ctx, meta, text)
}

// submittedKey names, in a delivery's context, what the delivery tells once
// its submit key went into a turn under way.
type submittedKey struct{}

// tellingSubmitted is ctx for a delivery into a goblin's terminal that calls
// told once its submit key went into a turn under way, before it waits to see
// the text taken.
func tellingSubmitted(ctx context.Context, told func()) context.Context {
	return context.WithValue(ctx, submittedKey{}, told)
}

// answerGoblin returns the Overlord's board answer to the goblin that asked.
// The goblin's blocked notify then reads answered, so neither the monitor
// nor the CEO asks it again; retiring it is still the CEO's ordinary ack.
func (s *Service) answerGoblin(ctx context.Context, a Action) (Evaluation, error) {
	if s.Options.CEO == nil {
		return Evaluation{}, fmt.Errorf("%w: message transport is unavailable", ErrRejected)
	}
	i := slices.IndexFunc(s.Store.Snapshot().Questions, func(q Question) bool {
		return q.ID == a.QuestionID && q.Identity == a.Generation && q.AnswerID == a.ID && q.Task != ""
	})
	if i < 0 {
		return Evaluation{}, fmt.Errorf("%w: user question context changed", ErrRejected)
	}
	q := s.Store.Snapshot().Questions[i]
	unlock, err := answerLock(s.Store.Home.State, q.Seq)
	if err != nil {
		return Evaluation{}, fmt.Errorf("%w: the CEO is answering this question with goblins answer (%v); nothing was sent", ErrRejected, err)
	}
	defer unlock()
	pending, err := wake.Pending(s.Store.Home.State)
	if err != nil {
		return Evaluation{}, fmt.Errorf("%w: read the wake queue: %v; nothing was sent", ErrRejected, err)
	}
	if !slices.ContainsFunc(pending, func(r wake.Record) bool { return r.Seq == q.Seq && r.Answered == "" }) {
		return Evaluation{}, fmt.Errorf("%w: the CEO already handled this question; nothing was sent", ErrRejected)
	}
	text := fmt.Sprintf("The Overlord answered your question on the board. Question: %s %s: %s", q.Text, answerLabel(a), a.Text)
	result, err := s.deliverAnswer(ctx, q, text)
	if err != nil {
		return result, err
	}
	if err := wake.MarkAnswered(s.Store.Home.State, q.Seq, wake.AnsweredByOverlord, a.Text); err != nil {
		result.Reason += " The CEO's notify still reads unanswered: " + err.Error()
	}
	return result, nil
}

// changeAnswer delivers his change of an answer to whoever acts on it: the
// goblin that asked, or the CEO for its own question and for a goblin that
// restarted, ended or cannot be reached. It runs only once every earlier
// answer to the question has been handed over (nextQueued), so whoever acts
// on it has them in the order he gave them.
func (s *Service) changeAnswer(ctx context.Context, a Action) (Evaluation, error) {
	if s.Options.CEO == nil {
		return Evaluation{}, fmt.Errorf("%w: message transport is unavailable", ErrRejected)
	}
	i := slices.IndexFunc(s.Store.Snapshot().Questions, func(q Question) bool { return q.ID == a.QuestionID })
	if i < 0 {
		return Evaluation{}, fmt.Errorf("%w: the question is no longer on the board", ErrRejected)
	}
	q := s.Store.Snapshot().Questions[i]
	change := fmt.Sprintf("Question: %s Was: %s. Now: %s. Act on the new answer: undo or redo what the first answer started.", q.Text, a.Replaces, a.Text)
	if a.AnswerKind == "other" {
		change = fmt.Sprintf("Question: %s Was: %s. Now, in his own words: %s. Act on the new answer: undo or redo what the first answer started.", q.Text, a.Replaces, a.Text)
	}
	if q.Task == "" {
		return s.sendToCEO(ctx, fmt.Sprintf("The Overlord changed the answer to your question %s on the board. %s", q.ID, change), true)
	}
	unlock, err := answerLock(s.Store.Home.State, q.Seq)
	if err != nil {
		return Evaluation{}, fmt.Errorf("%w: the CEO is answering this question with goblins answer (%v); nothing was sent", ErrDeferred, err)
	}
	defer unlock()
	if isAsker(s.Store.Home.State, q) {
		result, err := s.deliverAnswer(ctx, q, "The Overlord changed the answer to your question on the board. "+change)
		if !errors.Is(err, ErrRejected) {
			return result, err
		}
	}
	return s.sendToCEO(ctx, fmt.Sprintf("The Overlord changed the answer to %s's question %s on the board. %s restarted, ended or cannot be reached, so act on it yourself. %s", q.Task, q.ID, q.Task, change), true)
}

// isAsker reports whether goblin question q's task still runs the session
// that asked it.
func isAsker(stateDir string, q Question) bool {
	meta, err := state.ReadTaskMeta(stateDir, q.Task)
	return err == nil && goblinIdentity(meta) == q.Identity
}

// answerToCEO is the Overlord's answer a to the CEO's own question q, as the
// CEO reads it.
func answerToCEO(q Question, a Action) string {
	text := fmt.Sprintf("User answer to CEO question %s. Question: %s Answer: %s", q.ID, q.Text, a.Text)
	if a.AnswerKind == "other" {
		text = fmt.Sprintf("User answer to CEO question %s. Question: %s Answer (Other): %s", q.ID, q.Text, a.Text)
	}
	return text
}

// answerLabel names the Overlord's answer as his choice or his own words.
func answerLabel(a Action) string {
	if a.AnswerKind == "other" {
		return "Answer (Other)"
	}
	return "Answer"
}

// deliverAnswer gives the goblin that asked q the Overlord's answer: saved
// for its Resume while it is paused, otherwise typed into its terminal, which
// takes it at its next tool call when a turn is in progress. One its terminal
// refused with nothing typed reached nobody, so it waits and is tried again,
// as a board message is, rather than reading uncertain (#2104).
func (s *Service) deliverAnswer(ctx context.Context, q Question, text string) (Evaluation, error) {
	sent := time.Now().UTC()
	isSaved, err := savePausedAnswer(s.Store.Home.State, q.Task, q.Identity, text)
	if err != nil {
		return Evaluation{}, err
	}
	result := Evaluation{Reason: "Answer saved for the goblin's Resume."}
	if !isSaved {
		result, err = s.Options.CEO.SendGoblinHis(ctx, q.Task, q.Identity, text)
	}
	switch {
	case errors.Is(err, fleet.ErrQueuedForToolCall):
		result, err = s.behindGoblinsTurn(q.Task, sent, text, "Submitted to the goblin while it was working; it takes the answer at its next tool call, or as its current turn ends."), nil
	case errors.Is(err, spawn.ErrUnsentWords):
		result, err = Evaluation{Reason: "Queued until " + q.Task + "'s prompt line is empty. It holds words that were never sent, and nothing is typed onto them."}, ErrDeferred
	case errors.Is(err, fleet.ErrNotTyped):
		result, err = Evaluation{Reason: "Queued until its terminal can take the answer. Nothing was typed."}, ErrDeferred
	case errors.Is(err, spawn.ErrTakenBack):
		result, err = Evaluation{}, fmt.Errorf("%w. It was typed for %s and never submitted. It was taken back off its prompt line, so nothing of it is left typed there.", ErrNotSent, q.Task)
	}
	return result, err
}

// answersInbox is where goblins answer once spooled its answers. They now reach
// the supervisor only over its pipe, so ingest refuses any file found here.
const answersInbox = "answers-inbox"

// questionArrival is how long a goblin's question may take to reach the board
// after its notify is recorded, which comes first; one still absent after it
// never reached the board.
var questionArrival = 30 * time.Second

// ceoAnswer is one answer the CEO gave with goblins answer.
type ceoAnswer struct {
	QuestionID string `json:"question_id"`
	// Option is the choice that answers the question, and empty for the
	// CEO's own words to a goblin's page that declared no choices.
	Option string `json:"option"`
	Answer string `json:"answer"`
	// In names where the Overlord gave the answer the CEO records, such as
	// chat; it is empty for the CEO's own answer.
	In string `json:"in,omitempty"`
	// Away is set by the supervisor when it receives the CEO's own answer
	// while AFK mode is on; whatever a sender puts here is replaced.
	Away bool `json:"away,omitempty"`
	// ByDefault is the supervisor's own answer with the goblin's
	// recommendation. It is kept with an answer that waits for its question,
	// and cleared from every one the CEO's pipe carries.
	ByDefault bool `json:"by_default,omitempty"`
	// Ruling is the ruling the supervisor applied as the answer, which the
	// question named. Like ByDefault, the CEO's pipe never carries it.
	Ruling string    `json:"ruling,omitempty"`
	At     time.Time `json:"at"`
	// Awaiting is set when the answer was typed into the goblin's terminal
	// while it was in a turn and its harness has not yet been seen taking it:
	// the question stays on its way until the goblin's own record of the
	// conversation shows it, or the delivery is reported stuck. It is nil for
	// an answer that reached the goblin's terminal outright, or that was only
	// recorded on the board.
	Awaiting *Awaiting `json:"awaiting,omitempty"`
}

// AnswerGoblin answers a goblin's blocked question as the CEO, the structured
// counterpart of goblins send: ref is the question's ID or its notify's wake
// sequence, and option names one of its choices in full or by its first word
// (the a | b labels goblins give their options). The goblin receives the
// choice the way goblins send types, its notify reads answered so goblins drain
// retires it without --ack-blocking, and the supervisor records which choice
// closed the question, that the CEO gave it, and when. Only the registered
// primary CEO may answer. It returns the accepted choice and whether it waits
// for the goblin's resume or its harness's next tool call. A paused answer
// uses the board's resume-note owner; only a submission to a working terminal
// needs a delivery record, so neither path sends a second decision.
func (c *CEOConnection) AnswerGoblin(ctx context.Context, ref, option, note string) (chosen string, queued bool, err error) {
	_, release, err := c.CallerIdentity()
	if err != nil {
		return "", false, err
	}
	defer release()
	return c.answerGoblin(ctx, ref, option, note, wake.AnsweredByCEO, "", func(q Question, id, chosen, answer string, awaiting *Awaiting) error {
		return c.recordAnswer(q, id, chosen, answer, "", awaiting)
	})
}

// answerGoblin answers the goblin question ref names with option, as by: the
// CEO with goblins answer, or the supervisor with the goblin's own
// recommendation once the question waited for the CEO as long as
// config/fleet.json allows (#3172), which adds explain to what the goblin
// reads. keep records the answer on the board. The CEO's answer also replaces
// one taken by default, even once the drain retired its notify, and reaches
// the goblin as any answer does.
func (c *CEOConnection) answerGoblin(ctx context.Context, ref, option, note, by, explain string, keep func(q Question, id, chosen, answer string, awaiting *Awaiting) error) (chosen string, queued bool, err error) {
	seq, err := QuestionSeq(ref)
	if err != nil {
		return "", false, err
	}
	unlock, err := answerLock(c.State, seq)
	if err != nil {
		return "", false, err
	}
	defer unlock()
	pending, err := wake.Pending(c.State)
	if err != nil {
		return "", false, fmt.Errorf("read the wake queue: %w", err)
	}
	i := slices.IndexFunc(pending, func(r wake.Record) bool { return r.Seq == seq })
	isQueued := i >= 0
	isChange := false
	var asked string
	var choices []string
	var record wake.Record
	id := ref
	if isQueued {
		record = pending[i]
		isChange = by == wake.AnsweredByCEO && wake.IsTakenForCEO(record.AnsweredBy)
		if record.Answered != "" && !isChange {
			return "", false, fmt.Errorf("notify %d was already answered: %s", seq, record.Answered)
		}
		var options []string
		var ok bool
		asked, options, ok = wake.Question(record)
		if !ok || len(options) == 0 && wake.Page(asked) == "" {
			return "", false, fmt.Errorf("notify %d asks no multiple-choice question; answer it with goblins send", seq)
		}
		choices, _ = questionChoices(options)
		id = fmt.Sprintf("notify-%s-%d", record.Key, seq)
		if ref != strconv.Itoa(seq) && ref != id {
			return "", false, fmt.Errorf("%s is not the question of notify %d, which is %s", ref, seq, id)
		}
	}
	q, err := readQuestion(c.State, id)
	onBoard := err == nil
	switch {
	case !isQueued:
		// The drain retired the notify. Only an answer taken by default or
		// by a ruling is still the CEO's to change, named by its question's ID.
		if by != wake.AnsweredByCEO || !onBoard || !q.isTakenForCEO() || q.Seq != seq {
			return "", false, fmt.Errorf("notify %d is not waiting: it was never raised or the CEO already handled it", seq)
		}
		asked, choices, isChange = q.Text, q.Options, true
	case errors.Is(err, fs.ErrNotExist) && time.Since(record.Time) >= questionArrival:
		// Its notify could not show it on the board, such as one the board's
		// proof refused, so it never will: the choice goes straight to the
		// goblin that asked.
		if q, err = askerOf(c.State, record); err != nil {
			return "", false, err
		}
	case err != nil:
		return "", false, fmt.Errorf("question %s has not reached the board yet (%v); try again in a moment", id, err)
	case isChange && !q.isTakenForCEO():
		return "", false, fmt.Errorf("the Overlord changed the answer to %s on the board; nothing was sent", id)
	case isChange && q.Status == "running":
		how := "by default"
		if q.AnsweredRuling != "" {
			how = "by ruling " + q.AnsweredRuling
		}
		return "", false, fmt.Errorf("the answer to %s taken %s is still on its way to the goblin; change it once the board shows it landed. Nothing was sent", id, how)
	}
	if chosen, err = pickAnswer(asked, choices, option); err != nil {
		return "", false, err
	}
	if q.AnswerID != "" && q.Status != "failed" && !q.isTakenForCEO() {
		return "", false, fmt.Errorf("the Overlord is answering %s on the board (its answer is %s); nothing was sent", id, q.Status)
	}
	answer := withNote(chosen, note)
	text := fmt.Sprintf("decision %d: %s", seq, answer)
	if isChange {
		taken := "the one taken by default"
		if q.AnsweredRuling != "" {
			taken = "the one taken by ruling " + q.AnsweredRuling
		}
		explain = "This is the CEO's own answer and replaces " + taken + ": act on it, undoing or redoing what that one started."
	}
	if explain != "" {
		text += " " + explain
	}
	// The recipient is read and verified once, before anything is typed, and
	// that same metadata is what the delivery is tracked against. An answer
	// whose evidence is not there yet is refused with nothing sent, so it can
	// never be typed without a record behind it: a record that disappears or
	// is replaced meanwhile must neither leave the question answered with
	// nothing behind it, nor bind the text to a generation that never took it.
	meta, err := readAnswerRecipient(c.State, q.Task)
	if err != nil {
		return "", false, fmt.Errorf("the goblin's task record cannot be read, so nothing was sent: %w", err)
	}
	if goblinIdentity(meta) != q.Identity {
		return "", false, errors.New("the goblin's task restarted or ended; nothing was sent")
	}
	isSaved := false
	if meta.Backend == "native" {
		isSaved, err = savePausedAnswer(c.State, q.Task, q.Identity, text)
		if err != nil {
			return "", false, err
		}
	}
	sent := time.Now().UTC()
	if !isSaved {
		_, err = c.SendGoblin(ctx, q.Task, q.Identity, text)
	}
	isWaitingForToolCall := errors.Is(err, fleet.ErrQueuedForToolCall)
	queued = isSaved || isWaitingForToolCall
	if err != nil && !queued {
		return "", false, err
	}
	// A delivery its harness queued is sent, not delivered: the board keeps
	// the question on its way until the goblin's own record of the
	// conversation shows it took the answer, so the decision never vanishes
	// from supervision before the goblin has it.
	var awaiting *Awaiting
	if isWaitingForToolCall {
		awaiting = awaitingGoblinDelivery(meta, sent, text)
	}
	var unrecorded []error
	if isQueued {
		if err := wake.MarkAnswered(c.State, seq, by, answer); err != nil {
			unrecorded = append(unrecorded, fmt.Errorf("notify %d still reads unanswered: %w", seq, err))
		}
	}
	if onBoard {
		if err := keep(q, id, chosen, answer, awaiting); err != nil {
			unrecorded = append(unrecorded, err)
		}
	}
	if by == wake.AnsweredByCEO {
		if err := logAFKAnswer(c.State, Question{ID: id, Task: q.Task, Text: asked}, answer); err != nil {
			unrecorded = append(unrecorded, err)
		}
	}
	if err := errors.Join(unrecorded...); err != nil {
		return chosen, queued, fmt.Errorf("accepted for %s; do not send it again, but %w", q.Task, err)
	}
	return chosen, queued, nil
}

// askerOf is the goblin that raised notify record, for a question that never
// reached the board: its task's current generation, when that generation
// started before the notify was recorded. A goblin that restarted since does
// not get an answer to a question it never asked.
func askerOf(stateDir string, record wake.Record) (Question, error) {
	meta, err := state.ReadTaskMeta(stateDir, record.Key)
	if err != nil {
		return Question{}, fmt.Errorf("%s has no live record, so notify %d reaches nobody: %w", record.Key, record.Seq, err)
	}
	started, err := strconv.ParseInt(strings.TrimPrefix(meta.SpawnGen, "s"), 10, 64)
	if err != nil || !strings.HasPrefix(meta.SpawnGen, "s") || time.Unix(0, started).After(record.Time) {
		return Question{}, fmt.Errorf("%s restarted or ended since it asked notify %d; nothing was sent", record.Key, record.Seq)
	}
	return Question{Task: meta.ID, Identity: goblinIdentity(meta)}, nil
}

// answerPlace is where the Overlord gave an answer the CEO records, in a few
// plain words, such as chat.
var answerPlace = regexp.MustCompile(`^[A-Za-z][A-Za-z ]{0,39}$`)

// RecordAnswer closes a question on the board with a choice already given
// some other way, and sends nobody anything. Only the registered primary CEO
// may do it. in names where the Overlord gave the choice, such as chat, and
// the card then reads as his answer there, recorded by the CEO; without it,
// the choice is the CEO's own, which only a goblin's question takes, such as
// a goblins answer whose delivery was left unconfirmed. The CEO's own question
// only the Overlord answers, so recording its answer names where.
// A goblin's question is recorded only once the CEO has handled its notify:
// it was acknowledged, or it reads answered. A notify still waiting
// unanswered is refused, since goblins answer is how that one is answered, and so
// is a question the Overlord is answering on the board. id is the question's
// ID, notify-<task>-<sequence> for a goblin's. It returns the choice it
// recorded.
func (c *CEOConnection) RecordAnswer(id, option, note, in string) (string, error) {
	_, release, err := c.CallerIdentity()
	if err != nil {
		return "", err
	}
	defer release()
	if in != "" && !answerPlace.MatchString(in) {
		return "", errors.New("--in names where the Overlord answered in a few plain words, such as chat")
	}
	if in != "" {
		if err := overlordAway(c.State); err != nil {
			return "", err
		}
	}
	if _, err := strconv.Atoi(id); err == nil {
		return "", fmt.Errorf("--record-only takes the question's ID, such as notify-<task>-<sequence>, not the wake sequence %s", id)
	}
	if strings.HasPrefix(id, "notify-") {
		seq, err := QuestionSeq(id)
		if err != nil {
			return "", err
		}
		unlock, err := answerLock(c.State, seq)
		if err != nil {
			return "", err
		}
		defer unlock()
		pending, err := wake.Pending(c.State)
		if err != nil {
			return "", fmt.Errorf("read the wake queue: %w", err)
		}
		if i := slices.IndexFunc(pending, func(r wake.Record) bool { return r.Seq == seq }); i >= 0 && pending[i].Answered == "" {
			return "", fmt.Errorf("notify %d is still waiting unanswered; answer it with goblins answer, which delivers it, or acknowledge it first if it was answered another way", seq)
		} else if i < 0 {
			acked, err := wake.Acked(c.State, seq)
			if err != nil {
				return "", fmt.Errorf("read the wake queue's ack floor: %w", err)
			}
			if !acked {
				return "", fmt.Errorf("notify %d was never raised", seq)
			}
		}
	} else if in == "" {
		return "", fmt.Errorf("%s is the CEO's own question, which only the Overlord answers: name where he answered it with --in, such as --in chat", id)
	}
	q, err := readQuestion(c.State, id)
	if err != nil {
		return "", fmt.Errorf("question %s is not on the board: %w", id, err)
	}
	if q.AnswerID != "" && q.Status != "failed" {
		return "", fmt.Errorf("the Overlord is answering %s on the board (its answer is %s); nothing was recorded", q.ID, q.Status)
	}
	if q.Status == "succeeded" && !answeredByAck(q) {
		return "", fmt.Errorf("%s is already answered: %s", q.ID, q.Answer)
	}
	choices, _ := questionChoices(q.Options)
	chosen, err := pickAnswer(q.Text, choices, option)
	if err != nil {
		return "", err
	}
	if err := c.recordAnswer(q, q.ID, chosen, withNote(chosen, note), in, nil); err != nil {
		return "", err
	}
	if in == "" {
		if err := logAFKAnswer(c.State, q, withNote(chosen, note)); err != nil {
			return chosen, fmt.Errorf("recorded on the board; do not record it again, but %w", err)
		}
	}
	return chosen, nil
}

// errOverlordAway refuses an answer recorded as the Overlord's while AFK mode
// is on: he is away, so nothing he is said to have answered is taken as his.
var errOverlordAway = errors.New("AFK mode is on: the Overlord is away, so no answer is recorded as his. The question stays held for him; record his answer once he is back and has turned AFK mode off")

// overlordAway is errOverlordAway while AFK mode is on, and the reason its
// switch cannot be read when it cannot.
func overlordAway(stateDir string) error {
	switched, err := afk.Read(stateDir)
	if err != nil {
		return err
	}
	if switched.On {
		return errOverlordAway
	}
	return nil
}

// logAFKAnswer logs the CEO's choice chosen, given a goblin's question q as
// answer, while AFK mode is on, as a decision made under its authority, with
// the question and the answer as its evidence, and the page an answer to a
// goblin's page answered as its link. It logs nothing while AFK mode is off.
func logAFKAnswer(stateDir string, q Question, answer string) error {
	switched, err := afk.Read(stateDir)
	if err != nil || !switched.On {
		return err
	}
	entry := afk.Entry{Kind: afk.KindAnswer, What: q.ID, Task: q.Task, Link: wake.Page(q.Text), Evidence: bounded("asked: "+q.Text+" answered: "+answer, 6000)}
	if err := sendPipeRequest(stateDir, runPipeRequest{Kind: "afk-log", AFK: &entry}); err != nil {
		return fmt.Errorf("AFK mode's log did not take the decision: %w", err)
	}
	return nil
}

// recordAnswer tells the board which choice closed a goblin's question. It
// closes that question and only the waits the goblin declared to follow it
// (goblins notify --follows): its other waits on the Overlord, such as a sign-in
// only he can clear, stay his.
func (c *CEOConnection) recordAnswer(q Question, id, chosen, answer, in string, awaiting *Awaiting) error {
	if err := sendPipeRequest(c.State, runPipeRequest{Kind: "answer", Answer: &ceoAnswer{QuestionID: id, Option: answeredOption(q, chosen), Answer: answer, In: in, Awaiting: awaiting, At: time.Now().UTC()}}); err != nil {
		return fmt.Errorf("the board could not record it: %w", err)
	}
	return nil
}

// answeredOption is the choice of q that chosen names, or empty for the CEO's
// own words to a goblin's page that declares no choices.
func answeredOption(q Question, chosen string) string {
	if !slices.Contains(q.Options, chosen) {
		return ""
	}
	return chosen
}

// QuestionSeq reads the wake sequence a goblin question reference names: the
// sequence itself, or the question's ID, notify-<task>-<sequence>.
func QuestionSeq(ref string) (int, error) {
	seq, err := strconv.Atoi(ref)
	if i := strings.LastIndexByte(ref, '-'); err != nil && strings.HasPrefix(ref, "notify-") && i > 0 {
		seq, err = strconv.Atoi(ref[i+1:])
	}
	if err != nil || seq <= 0 {
		return 0, fmt.Errorf("%s names neither a goblin question nor its notify's wake sequence", ref)
	}
	return seq, nil
}

// withNote is the answer a goblin receives: the choice, then the note.
func withNote(chosen, note string) string {
	if note = strings.TrimSpace(note); note != "" {
		return chosen + ". " + note
	}
	return chosen
}

// answerLock serializes the two ways one goblin question is answered, goblins
// answer and the board, so whichever comes second sees the other's answer;
// it waits briefly for the other one. The lock is the question's own, named
// by its notify's wake sequence, so answers to different goblins never wait
// on each other.
func answerLock(stateDir string, seq int) (func(), error) {
	name := fmt.Sprintf(".answer-%d.lock", seq)
	_, err := lock.AcquireExclusiveNamed(stateDir, name)
	for deadline := time.Now().Add(5 * time.Second); err != nil && time.Now().Before(deadline); {
		time.Sleep(25 * time.Millisecond)
		_, err = lock.AcquireExclusiveNamed(stateDir, name)
	}
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.ReleaseExclusiveNamed(stateDir, name) }, nil
}

// pickChoice matches an answer to one choice: exactly, or by its first word
// when that names a single choice.
func pickChoice(choices []string, option string) (string, error) {
	option = strings.TrimSpace(option)
	if slices.Contains(choices, option) {
		return option, nil
	}
	chosen := ""
	for _, choice := range choices {
		if first, _, _ := strings.Cut(choice, " "); strings.EqualFold(first, option) {
			if chosen != "" {
				return "", fmt.Errorf("%q names more than one choice; give the choice in full: %s", option, strings.Join(choices, " | "))
			}
			chosen = choice
		}
	}
	if chosen == "" {
		return "", fmt.Errorf("%q is not one of the choices: %s", option, strings.Join(choices, " | "))
	}
	return chosen, nil
}

// pickAnswer is the CEO's answer to question: one of its choices, matched as
// pickChoice matches it, or, for a goblin's Scrawl page that declares no
// choices, the CEO's own words.
func pickAnswer(question string, choices []string, option string) (string, error) {
	if len(choices) > 0 || wake.Page(question) == "" {
		return pickChoice(choices, option)
	}
	written := strings.TrimSpace(option)
	if len(written) > 500 {
		return "", errors.New("the page declares no choices, so answer it in your own words, in at most 500 characters")
	}
	return written, nil
}

// readQuestion finds a question the supervisor holds or has yet to ingest,
// reading its files without opening a Store, as publish does.
func readQuestion(stateDir, id string) (Question, error) {
	if info, err := os.Stat(filepath.Join(stateDir, ".supervisor.json")); err == nil {
		if info.Size() > maxStateBytes {
			return Question{}, errors.New("supervisor state exceeds its bound")
		}
		data, err := fsx.ReadFile(filepath.Join(stateDir, ".supervisor.json"))
		if err != nil {
			return Question{}, err
		}
		var db Database
		if err := json.Unmarshal(data, &db); err != nil {
			return Question{}, errors.New("supervisor question history is unreadable")
		}
		if i := slices.IndexFunc(db.Questions, func(q Question) bool { return q.ID == id }); i >= 0 {
			return db.Questions[i], nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Question{}, err
	}
	sum := sha256.Sum256([]byte(id))
	data, err := fsx.ReadFile(filepath.Join(stateDir, "questions-inbox", hex.EncodeToString(sum[:])+".json"))
	if err != nil {
		return Question{}, err
	}
	var q Question
	if err := json.Unmarshal(data, &q); err != nil {
		return Question{}, errors.New("the question waiting in the inbox is unreadable")
	}
	return q, nil
}

// DecisionAnswer is the answer on record for the question meta's goblin asked
// in its current generation with its notify at seq: a report that rests on a
// decision quotes what was decided, not the goblin's account of it. A question
// it never asked, one from an earlier generation and one with no answer that
// reached it are errors. An answer on its way to the goblin counts, since the
// goblin names the decision only once it has it.
func DecisionAnswer(stateDir string, meta state.TaskMeta, seq int) (string, error) {
	q, err := readQuestion(stateDir, fmt.Sprintf("notify-%s-%d", meta.ID, seq))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("decision %d is no question of %s", seq, meta.ID)
	case err != nil:
		return "", fmt.Errorf("decision %d cannot be read: %w", seq, err)
	case q.Generation != meta.SpawnGen:
		return "", fmt.Errorf("decision %d was asked by an earlier run of %s", seq, meta.ID)
	case q.Answer == "" || q.Status == "failed":
		return "", fmt.Errorf("decision %d has no answer on record", seq)
	}
	return q.Answer, nil
}

// OpenDecisions lists the decisions open for goblin task: its own pending
// question with choices and the CEO's pending questions for it (goblins question
// --for), on the board's record or waiting in the inbox for the board to take
// them. It only reads, as readQuestion does. The inbox is read first, as
// reportedReview reads it, since the board records a question before it
// removes the inbox copy, so one of the two reads always sees it.
func OpenDecisions(stateDir, task string) ([]Question, error) {
	dir := filepath.Join(stateDir, "questions-inbox")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var questions []Question
	for _, entry := range entries[:min(len(entries), maxQuestions)] {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := fsx.ReadFile(filepath.Join(dir, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			// The board took it meanwhile, and its record has it from now.
			continue
		}
		if err != nil {
			return nil, err
		}
		var q Question
		if json.Unmarshal(data, &q) == nil {
			questions = append(questions, q)
		}
	}
	if info, err := os.Stat(filepath.Join(stateDir, ".supervisor.json")); err == nil {
		if info.Size() > maxStateBytes {
			return nil, errors.New("supervisor state exceeds its bound")
		}
		data, err := fsx.ReadFile(filepath.Join(stateDir, ".supervisor.json"))
		if err != nil {
			return nil, err
		}
		var db Database
		if err := json.Unmarshal(data, &db); err != nil {
			return nil, errors.New("supervisor question history is unreadable")
		}
		for _, q := range db.Questions {
			if i := slices.IndexFunc(questions, func(spooled Question) bool { return spooled.ID == q.ID }); i >= 0 {
				questions[i] = q
			} else {
				questions = append(questions, q)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return slices.DeleteFunc(questions, func(q Question) bool {
		return q.Status != "pending" || !(q.Task == task && len(q.Options) > 0 || q.ForTask == task)
	}), nil
}

// ingestAnswers refuses every answer file in the old answer inbox, since the
// CEO's answers reach the board only over the supervisor's pipe and a file
// there was written by some other process of this user, and records each
// answer the pipe took whose question can take it now.
func (s *Store) ingestAnswers() error {
	dir := filepath.Join(s.Home.State, answersInbox)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries[:min(len(entries), maxQuestions)] {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		s.mu.Lock()
		s.issue("CEO answer rejected: " + errFromInbox.Error())
		err := s.save()
		s.mu.Unlock()
		if err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.db.CEOAnswers) == 0 {
		return nil
	}
	var waiting []ceoAnswer
	for _, a := range s.db.CEOAnswers {
		switch err := s.applyCEOAnswer(a); {
		case errors.Is(err, errAnswerWaits):
			waiting = append(waiting, a)
		case err != nil:
			s.issue("CEO answer rejected: " + err.Error())
		}
	}
	if len(waiting) == len(s.db.CEOAnswers) {
		return nil
	}
	s.db.CEOAnswers = waiting
	return s.save()
}

// recordCEOAnswer records an answer the CEO gave with goblins answer, or keeps it
// for a later pass when its question cannot take it yet.
func (s *Store) recordCEOAnswer(a ceoAnswer) error {
	switched, err := afk.Read(s.Home.State)
	if err != nil {
		return err
	}
	// An answer that reads as the Overlord's is refused while he is away,
	// whatever command or process sent it, and the CEO's own answer then is
	// marked as given while he was away, whatever its sender said.
	if a.In != "" && switched.On {
		return errOverlordAway
	}
	// An answer taken by default is the supervisor's, never the CEO's while
	// the Overlord is away.
	a.Away = switched.On && !a.ByDefault
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.applyCEOAnswer(a); errors.Is(err, errAnswerWaits) {
		if len(s.db.CEOAnswers) >= maxQuestions {
			return errors.New("the board already holds the most CEO answers it keeps waiting")
		}
		s.db.CEOAnswers = append(s.db.CEOAnswers, a)
	} else if err != nil {
		return err
	}
	return s.save()
}

// errAnswerWaits is an answer whose question cannot take it yet: the question
// still waits in its inbox, or the Overlord's board answer is on its way.
var errAnswerWaits = errors.New("its question cannot take an answer yet")

// answeredByAck reports whether q closed because the CEO acked its notify,
// which the CEO does once it answered the goblin, such as with goblins send: the
// board knows the CEO answered it but not which choice, which the CEO may
// still record.
func answeredByAck(q Question) bool {
	return q.Status == "succeeded" && q.AnsweredBy == "ceo" && q.Answer == ""
}

// applyCEOAnswer closes a question with the CEO's answer: which choice closed
// it, that the CEO gave it, and when. A question still pending takes it, and
// so does one closed by the CEO's ack before its choice was recorded, one
// superseded, or one whose board answer was refused because the CEO had just
// answered.
func (s *Store) applyCEOAnswer(a ceoAnswer) error {
	i := slices.IndexFunc(s.db.Questions, func(q Question) bool { return q.ID == a.QuestionID })
	if i < 0 {
		sum := sha256.Sum256([]byte(a.QuestionID))
		if _, err := os.Stat(filepath.Join(s.Home.State, "questions-inbox", hex.EncodeToString(sum[:])+".json")); err == nil {
			return errAnswerWaits
		}
		return errors.New("its question is gone")
	}
	switch q := s.db.Questions[i]; {
	case q.Status == "queued":
		return errAnswerWaits
	case !slices.Contains([]string{"pending", "superseded", "failed"}, q.Status) && !answeredByAck(q) && !q.isTakenForCEO():
		return errors.New("its question already closed as " + q.Status)
	}
	q, at := &s.db.Questions[i], a.At
	// A queued delivery is only accountable through the delivery record that
	// watches it, so room for that record is made before the question changes
	// at all. An answer that cannot be tracked yet waits untouched, kept by
	// the caller, and is recorded once room frees: it is never left looking
	// answered with no delivery behind it. Room is never made by evicting a
	// delivery still being watched, nor by raising the bound.
	var awaiting *Awaiting
	delivery := ""
	if a.Awaiting != nil {
		if len(s.db.Actions) >= maxActions {
			remove := slices.IndexFunc(s.db.Actions, isClosedHistory)
			if remove < 0 {
				return errAnswerWaits
			}
			delete(s.deferredUntil, s.db.Actions[remove].ID)
			s.db.Actions = slices.Delete(s.db.Actions, remove, remove+1)
		}
		waiting := *a.Awaiting
		if waiting.QuietSince.IsZero() {
			waiting.QuietSince = waiting.Since
		}
		awaiting, delivery = &waiting, "ceo-answer-"+q.ID
	}
	q.Answer, q.AnswerKind = a.Answer, "option"
	if a.Option == "" {
		q.AnswerKind = "other"
	}
	q.AnsweredOption, q.AnsweredBy, q.AnsweredAt, q.AnsweredAway, q.AnsweredByDefault, q.AnsweredRuling = a.Option, "ceo", &at, a.Away, a.ByDefault, a.Ruling
	if awaiting != nil {
		// Typed and submitted into the goblin's terminal while it was in a
		// turn: the question stays open on its way, watched by the same
		// delivery record the board's own answer keeps, until the goblin's
		// record of the conversation shows it took the answer, or until the
		// delivery is reported stuck.
		q.AnswerID, q.Status, q.Message = delivery, "running", sentToGoblin
		s.db.Actions = append(s.db.Actions, Action{
			ID: delivery, Kind: "goblin_answer", QuestionID: q.ID, Generation: q.Identity,
			Text: a.Answer, AnswerKind: q.AnswerKind, Status: "running",
			Message: sentToGoblin, Awaiting: awaiting, CreatedAt: at, UpdatedAt: at,
		})
	} else {
		q.Status, q.Message, q.AnswerID = "succeeded", "Answered by the CEO.", ""
		if a.ByDefault {
			q.Message = "Taken by default: the goblin's own recommendation, once the CEO left it unanswered."
		}
		if a.Ruling != "" {
			q.Message = "By ruling " + a.Ruling + ", the earlier answer to the same case that the goblin named."
		}
	}
	if a.In != "" {
		q.Message, q.AnsweredBy, q.AnsweredIn = "You answered in "+a.In+"; the CEO recorded it.", "overlord", a.In
		s.closePageQuestionAsks(*q, "overlord", "You answered its question in "+a.In+": "+a.Answer)
	} else if a.ByDefault {
		s.closePageQuestionAsks(*q, "ceo", "Taken by default, the goblin's own recommendation: "+a.Answer)
	} else if a.Ruling != "" {
		s.closePageQuestionAsks(*q, "ceo", "Taken by ruling "+a.Ruling+": "+a.Answer)
	} else {
		s.closePageQuestionAsks(*q, "ceo", "The CEO answered its question: "+a.Answer)
	}
	s.closeFollowUps(*q, q.AnsweredBy, at)
	switch {
	case a.Ruling != "":
		// An answer that applied a ruling is that ruling, not another one.
	case a.ByDefault:
		s.recordRuling(*q, wake.AnsweredByDefault, at)
	case a.In != "":
		s.recordRuling(*q, wake.AnsweredByOverlord, at)
	default:
		s.recordRuling(*q, wake.AnsweredByCEO, at)
	}
	return nil
}

// isTakenForCEO reports whether the supervisor answered q in the CEO's
// place, by default or by a ruling, which the CEO may still change.
func (q Question) isTakenForCEO() bool { return q.AnsweredByDefault || q.AnsweredRuling != "" }

// recordRuling keeps the answer that closed goblin question q, given by by
// at at, as a ruling the next goblin with the same case may name (#3173).
// The ruling holds the question's first line, before its detail lines,
// and its kind is read from the whole question. A ruling that cannot be kept
// is told on the board, and the answer stands. The caller holds the store
// lock.
func (s *Store) recordRuling(q Question, by string, at time.Time) {
	if !strings.HasPrefix(q.ID, "notify-") || q.Answer == "" {
		return
	}
	choice, reason := q.AnsweredOption, ""
	if choice == "" {
		choice = q.Answer
	} else {
		reason = strings.TrimPrefix(strings.TrimPrefix(q.Answer, choice), ". ")
	}
	if by == wake.AnsweredByDefault {
		reason = "Taken by default: the goblin's own recommendation, once the CEO left it unanswered."
	}
	project := ""
	if meta, err := state.ReadTaskMeta(s.Home.State, q.Task); err == nil {
		project = filepath.Base(meta.Project)
	}
	asked, _, _ := strings.Cut(q.Text, "\n")
	ruling := memory.Ruling{Kind: QuestionKind(q.Text, q.Options), Question: strings.TrimSpace(asked), Options: q.Options, Choice: choice, Reason: reason, By: by, QuestionID: q.ID, Task: q.Task, Project: project, AnsweredAt: at}
	if err := memory.RecordRuling(s.Home.State, ruling); err != nil {
		s.issue("The answer to " + q.ID + " stands, but it could not be kept as a ruling: " + err.Error())
	}
}

// issue records a bounded diagnostic for the board, keeping the last 20.
func (s *Store) issue(text string) {
	s.db.Issues = append(s.db.Issues, text)
	if len(s.db.Issues) > 20 {
		s.db.Issues = s.db.Issues[len(s.db.Issues)-20:]
	}
}

// CallerIdentity proves this process descends from the registered primary
// CEO, including its creation time, and that its native identity is live, and
// returns that identity. The registration stays open, so it cannot change,
// until release is called.
func (c *CEOConnection) CallerIdentity() (string, func(), error) {
	return c.identityOf(os.Getpid(), time.Now())
}

// identityOf is CallerIdentity for any process that was running at connected,
// such as a client of the supervisor's run request pipe: a process that
// started later took the PID of the one that connected, and proves nothing.
func (c *CEOConnection) identityOf(pid int, connected time.Time) (string, func(), error) {
	file, err := openPrimary(filepath.Join(c.State, "primary.json"))
	if err != nil {
		return "", nil, errNotRegistered
	}
	release := func() { _ = file.Close() }
	p, identity, err := decodePrimary(file)
	if err != nil {
		release()
		return "", nil, err
	}
	entries, err := proc.Ancestry(pid, 32)
	if err != nil {
		release()
		return "", nil, err
	}
	proven := descendsFrom(entries, p.Process)
	if !proven && p.Host != "" && len(entries) > 0 {
		// A chain of parents that stops short, as a Cygwin or MSYS exec leaves
		// it, is proven by the proof value of the CEO's native terminal.
		if record, err := host.ReadRecord(c.State, p.Host); err == nil {
			if env, err := proc.Environment(pid); err == nil {
				program, err := terminalProgram(record, env)
				proven = err == nil && program.PID == p.Process.PID && program.Start.Equal(p.Process.Start)
			}
		}
	}
	if !proven || entries[0].Start.After(connected) {
		release()
		return "", nil, errors.New("this process does not run under the registered CEO")
	}
	if err := c.verify(p); err != nil {
		release()
		return "", nil, err
	}
	return identity, release, nil
}

// descendsFrom reports whether an ancestry, the process itself first, reaches
// the registered CEO process, each ancestor created no later than its child:
// Windows reuses PIDs, so a parent created after its child is another process
// that took a dead parent's PID, and the chain ends there.
func descendsFrom(entries []proc.Entry, ceo lock.Info) bool {
	for i, entry := range entries {
		if i > 0 && entry.Start.After(entries[i-1].Start) {
			return false
		}
		if entry.PID == ceo.PID && entry.Start.Equal(ceo.Start) {
			return true
		}
	}
	return false
}

// PublishQuestion is deliberately a local CEO operation, not a browser or
// worker-alert endpoint. The caller must descend from the registered primary
// process, including its creation time, and its native identity must be live.
// forTask, when set, is the goblin task whose decision the question puts to
// the Overlord, which the fleet must know. mail is a message the question
// gives him to send, or nil.
func (c *CEOConnection) PublishQuestion(id, text string, options []string, recommended, forTask string, mail *Mail) error {
	identity, release, err := c.CallerIdentity()
	if err != nil {
		return err
	}
	defer release()
	q := Question{ID: id, Identity: identity, Text: text, Options: options, Recommended: recommended, CreatedAt: time.Now().UTC(), Status: "pending", ForTask: forTask, Mail: mail}
	if err := validQuestion(q); err != nil {
		return err
	}
	if forTask != "" {
		if _, err := state.ReadTaskMeta(c.State, forTask); err != nil {
			return fmt.Errorf("the question decides for %s, which the fleet does not know: %w", forTask, err)
		}
	}
	return sendPipeRequest(c.State, runPipeRequest{Kind: "question", Question: &q})
}

// publish writes a validated question into the inbox the supervisor
// ingests. A retry with the same ID and content changes nothing and the same
// ID with other content is refused, whether the question still waits in the
// inbox or was already ingested.
func publish(stateDir string, q Question) error {
	if _, err := lock.AcquireExclusiveNamed(stateDir, ".question-publish.lock"); err != nil {
		return err
	}
	defer lock.ReleaseExclusiveNamed(stateDir, ".question-publish.lock")
	id := q.ID
	// Read only. Opening a Store here would perform crash recovery while the
	// supervisor is live and overwrite its single-writer transaction state.
	if info, err := os.Stat(filepath.Join(stateDir, ".supervisor.json")); err == nil {
		if info.Size() > maxStateBytes {
			return errors.New("supervisor state exceeds its bound")
		}
		data, err := fsx.ReadFile(filepath.Join(stateDir, ".supervisor.json"))
		if err != nil {
			return err
		}
		var db Database
		if err := json.Unmarshal(data, &db); err != nil {
			return errors.New("supervisor question history is unreadable")
		}
		for _, prior := range db.Questions {
			if prior.ID == id {
				if !sameQuestion(prior, q) {
					return errors.New("question ID already used")
				}
				return nil
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Join(stateDir, "questions-inbox")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	entriesOnDisk, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(id))
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	if data, err := fsx.ReadFile(path); err == nil {
		var prior Question
		if json.Unmarshal(data, &prior) != nil || !sameQuestion(prior, q) {
			return errors.New("question ID already used")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(entriesOnDisk) >= maxQuestions {
		return errors.New("user question inbox is full")
	}
	data, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteFile(path, data)
}

func (s *Store) acceptQuestion(q Question) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validQuestion(q); err != nil {
		return err
	}
	if isKnown, err := s.knownQuestion(q); isKnown || err != nil {
		return err
	}
	if !s.db.QuestionFloor.IsZero() && !q.CreatedAt.After(s.db.QuestionFloor) {
		return nil
	}
	q.Status, q.AnswerID, q.Message = "pending", "", ""
	q.Answer, q.AnswerKind = "", ""
	return s.admitQuestion(q)
}

// settleQuestion admits q with its answer, straight into History: a decision
// the CEO answered itself while AFK mode was on, settled once it turned off.
// The supervisor admits it once, itself, so the floor that keeps a replayed
// publication out does not apply to it.
func (s *Store) settleQuestion(q Question) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validQuestion(q); err != nil {
		return err
	}
	if isKnown, err := s.knownQuestion(q); isKnown || err != nil {
		return err
	}
	return s.admitQuestion(q)
}

// knownQuestion reports whether the board holds q already, and refuses other
// content under its ID. The caller holds the store lock.
func (s *Store) knownQuestion(q Question) (bool, error) {
	for _, prior := range s.db.Questions {
		if prior.ID == q.ID {
			if !sameQuestion(prior, q) {
				return true, errors.New("question ID already used")
			}
			return true, nil
		}
	}
	return false, nil
}

// admitQuestion adds q to the board, making room for it, and saves. The caller
// holds the store lock and has checked q.
func (s *Store) admitQuestion(q Question) error {
	if len(s.db.Questions) >= maxQuestions {
		// A question that closed without an answer stays listed until the
		// Overlord clears it, or until it is the oldest superseded one while
		// 128 are held: a new question is never refused because closed ones
		// were not cleared. An answer nobody confirmed (uncertain) is closed
		// history like a failed one, which he cannot clear, so it goes in
		// turn. A pending question is never dropped, nor one whose page is
		// still watched, as an item's is not, nor one whose answer he changed
		// while that change is queued or running: until it is handed over the
		// question keeps the status of the answer before it, and the change
		// needs the question to reach whoever acts on it.
		isWatched := func(old Question) bool {
			return old.AsksPageFile != "" && old.PageSettled == nil && s.taskStands(old.Task)
		}
		isChanging := func(old Question) bool {
			return slices.ContainsFunc(s.db.Actions, func(a Action) bool {
				return a.Kind == "answer_change" && a.QuestionID == old.ID && (a.Status == "queued" || a.Status == "running")
			})
		}
		index := slices.IndexFunc(s.db.Questions, func(old Question) bool {
			return (old.Status == "cleared" || old.Status == "succeeded" || old.Status == "failed" || old.Status == "uncertain") && !isWatched(old) && !isChanging(old)
		})
		if index < 0 {
			index = slices.IndexFunc(s.db.Questions, func(old Question) bool { return old.Status == "superseded" && !isWatched(old) })
		}
		if index < 0 {
			return ErrDeferred
		}
		if old := s.db.Questions[index]; old.CreatedAt.After(s.db.QuestionFloor) {
			// An older pending publication may outlive a newer answer. Never
			// move the replay cutoff past this admission or its timestamp peers.
			floor := old.CreatedAt
			if !floor.Before(q.CreatedAt) {
				floor = q.CreatedAt.Add(-time.Nanosecond)
			}
			if floor.After(s.db.QuestionFloor) {
				s.db.QuestionFloor = floor
			}
		}
		s.db.Questions = slices.Delete(s.db.Questions, index, index+1)
	}
	q.Options = slices.Clone(q.Options)
	// A goblin that asks again has moved past its earlier question, so the
	// newer one replaces it and the Command Center shows one card.
	for i := range s.db.Questions {
		if old := &s.db.Questions[i]; q.Task != "" && old.Task == q.Task && old.Identity == q.Identity && old.Status == "pending" && old.AnswerID == "" && old.Seq < q.Seq {
			old.Status, old.Message = "superseded", "The goblin asked again, so its newer question replaces this one."
		}
	}
	s.db.Questions = append(s.db.Questions, q)
	return s.save()
}

func (s *Store) ingestQuestions() error {
	dir := filepath.Join(s.Home.State, "questions-inbox")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	type record struct {
		path     string
		question Question
		invalid  error
	}
	var records []record
	for _, entry := range entries[:min(len(entries), maxQuestions)] {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var q Question
		var invalid error
		if info.Size() > 12<<10 {
			invalid = errors.New("question exceeds its size limit")
		} else {
			data, err := fsx.ReadFile(path)
			if err != nil {
				return err
			}
			if json.Unmarshal(data, &q) != nil {
				invalid = errors.New("invalid question JSON")
			}
		}
		if invalid == nil && q.Task == "" {
			invalid = errFromInbox
		}
		records = append(records, record{path, q, invalid})
	}
	// Publication caps the inbox at maxQuestions. Hash filenames carry no
	// chronology: admit its oldest records first so capacity deferral cannot
	// strand unseen questions behind a newer retired timestamp.
	slices.SortStableFunc(records, func(a, b record) int {
		return a.question.CreatedAt.Compare(b.question.CreatedAt)
	})
	for _, record := range records {
		q, invalid, path := record.question, record.invalid, record.path
		if invalid == nil {
			invalid = s.acceptQuestion(q)
		}
		if errors.Is(invalid, ErrStorage) {
			return invalid
		}
		if errors.Is(invalid, ErrDeferred) {
			continue
		}
		if invalid != nil {
			// Keep a bounded diagnostic, never raw question data or a poison
			// file that can stop subsequent records from being accepted.
			s.mu.Lock()
			s.db.Issues = append(s.db.Issues, "User question rejected: "+bounded(invalid.Error(), 300))
			if len(s.db.Issues) > 20 {
				s.db.Issues = s.db.Issues[len(s.db.Issues)-20:]
			}
			err := s.save()
			s.mu.Unlock()
			if err != nil {
				return err
			}
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

// supersedeQuestions closes the goblins' questions that no longer apply. The
// CEO's own questions are never superseded: they follow the home's CEO across
// a restart (followCEO).
func (s *Store) supersedeQuestions() error {
	// Missing evidence cannot establish replacement: an unreadable queue
	// leaves the goblins' questions alone, and an unreadable AFK state leaves
	// an acked one open until it can say whether he was away.
	pending, pendingErr := wake.Pending(s.Home.State)
	switched, afkErr := afk.Read(s.Home.State)
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for i := range s.db.Questions {
		q := &s.db.Questions[i]
		if q.Status != "pending" {
			continue
		}
		if q.Task == "" {
			continue
		}
		meta, err := state.ReadTaskMeta(s.Home.State, q.Task)
		switch {
		case errors.Is(err, os.ErrNotExist) || err == nil && goblinIdentity(meta) != q.Identity:
			q.Status, q.Message = "superseded", "The goblin's task restarted or ended, so its question no longer applies."
			changed = true
		case pendingErr == nil && afkErr == nil && !slices.ContainsFunc(pending, func(r wake.Record) bool { return r.Seq == q.Seq }) && !slices.ContainsFunc(s.db.CEOAnswers, func(a ceoAnswer) bool { return a.QuestionID == q.ID && a.Awaiting != nil }):
			// An answer whose queued delivery has no record of its own yet is
			// not closed by the ack: it is recorded and watched once room
			// frees, and only then may it read answered.
			// The CEO acks a goblin's question once it answered it, so it
			// closes as answered by the CEO, with the check of any answer.
			at := time.Now().UTC()
			q.Status, q.Message, q.AnsweredBy, q.AnsweredAt, q.AnsweredAway = "succeeded", "Answered by the CEO.", "ceo", &at, switched.On
			s.closePageQuestionAsks(*q, "ceo", "The CEO answered its question.")
			s.closeFollowUps(*q, "ceo", at)
			changed = true
		}
	}
	if changed {
		return s.save()
	}
	return nil
}

func (s *Store) questionAnswer(a Action) error {
	for _, q := range s.db.Questions {
		if q.ID != a.QuestionID {
			continue
		}
		if (a.Kind == "goblin_answer") != (q.Task != "") {
			return errors.New("answer this question through the recipient it names")
		}
		if q.Task != "" {
			if meta, err := state.ReadTaskMeta(s.Home.State, q.Task); err != nil || goblinIdentity(meta) != q.Identity {
				return errors.New("the goblin's task restarted or ended, so this answer has no recipient")
			}
		}
		if q.Identity != a.Generation {
			return errors.New("this question belongs to a previous CEO session")
		}
		if q.AnswerID != "" || q.Status != "pending" {
			return errors.New("an answer is already recorded for this question; inspect its outcome")
		}
		if a.AnswerKind != "" && a.AnswerKind != "option" && a.AnswerKind != "other" {
			return errors.New("answer kind must be option or other")
		}
		if a.AnswerKind != "other" && (len(q.Options) > 0 || a.AnswerKind == "option") && !slices.Contains(q.Options, a.Text) {
			return errors.New("select one of the CEO's supplied choices")
		}
		return nil
	}
	return errors.New("this user question is unavailable")
}

// questionChange admits his change of an answered question's answer, at any
// time and whoever gave it, to another of its choices or a written answer. It
// returns the answer the change replaces, as the board shows it now, and
// whether the change is that answer already, which sends nothing.
func (s *Store) questionChange(a Action) (string, bool, error) {
	i := slices.IndexFunc(s.db.Questions, func(q Question) bool { return q.ID == a.QuestionID && q.Identity == a.Generation })
	if i < 0 {
		return "", false, errors.New("this question is no longer on the board; refresh the board")
	}
	q := s.db.Questions[i]
	switch {
	case !isAnswered(q):
		return "", false, errors.New("this question has no answer yet; answer it instead")
	case a.AnswerKind != "option" && a.AnswerKind != "other":
		return "", false, errors.New("answer kind must be option or other")
	case a.AnswerKind == "option" && !slices.Contains(q.Options, a.Text):
		return "", false, errors.New("select one of its choices")
	}
	standing := cmp.Or(q.AnsweredOption, q.Answer)
	if q.AnswerKind == "other" {
		standing = q.Answer
	}
	if (a.AnswerKind == "other") == (q.AnswerKind == "other") && a.Text == standing {
		return "", true, nil
	}
	// The CEO's ack closes a goblin's question without the board learning
	// which choice it gave.
	return cmp.Or(standing, "the CEO's answer"), false, nil
}

// isAnswered reports whether q has an answer: one the CEO gave or recorded,
// or one he gave on the board, on its way or delivered. An answer that failed
// to arrive is none.
func isAnswered(q Question) bool {
	switch q.Status {
	case "succeeded":
		return q.AnsweredBy != "" || q.AnswerID != ""
	case "queued", "running", "uncertain":
		return q.AnswerID != ""
	}
	return false
}

// clearQuestion closes question i, which the Overlord cleared from the
// Command Center: one that closed without an answer, or one still waiting on
// him that he answered elsewhere or no longer needs, which he dismissed. It
// returns the dismissed question's ID, which the CEO must hear of, and nothing
// otherwise. The caller holds the store lock and has checked that the
// question may be cleared.
func (s *Store) clearQuestion(i int) []string {
	q := &s.db.Questions[i]
	dismissed := q.Status == "pending"
	q.Status = "cleared"
	if !dismissed {
		return nil
	}
	q.Message = "You dismissed it: answered elsewhere or no longer needed."
	return []string{q.ID}
}

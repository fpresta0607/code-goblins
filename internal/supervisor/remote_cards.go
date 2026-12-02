package supervisor

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// cardReply is the Overlord's press on a card that a task on another machine
// raised there, as this board sends it to that machine: the fields of his
// action that name the card and what he chose.
type cardReply struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Generation string `json:"generation"`
	Text       string `json:"text,omitempty"`
	QuestionID string `json:"question_id,omitempty"`
	ReviewID   string `json:"review_id,omitempty"`
	AnswerKind string `json:"answer_kind,omitempty"`
}

// questionPresses and reviewPresses are his presses on a card that go back
// to the machine whose task raised it. questionStates and reviewStates are
// how a card from another machine may stand.
var (
	questionPresses = []string{"goblin_answer", "answer_change", "question_clear"}
	reviewPresses   = []string{"review_answer", "review_clear"}
	questionStates  = []string{"pending", "queued", "running", "succeeded", "uncertain", "failed", "superseded", "cleared"}
	reviewStates    = []string{"open", "answered", "cleared", "withdrawn", "expired"}
)

// mostCards is the most questions, and the most reviews, of one task that a
// machine sends the board it works for.
const mostCards = 8

// tasksCards are task id's own cards among items, open first and newest
// first, as the board this home works for shows them: with nothing that
// names this machine's files, their words redacted, and a page linked
// through this machine's own route on the tailnet, or not at all.
func (s *Service) tasksCards(id string, items Items) ([]Question, []Review) {
	var questions []Question
	for _, q := range items.Questions {
		if q.Task == id && q.Machine == "" {
			q.Generation, q.Seq, q.ImageCount, q.AsksPageFile, q.PageSettled = "", 0, 0, "", nil
			q.Text, q.Message = redact(q.Text), redact(q.Message)
			q.Answer, q.ReplacedAnswer = redact(bounded(q.Answer, 2000)), redact(bounded(q.ReplacedAnswer, 2000))
			if q.Mail != nil {
				q.Mail = &Mail{To: redact(bounded(q.Mail.To, 254)), Subject: redact(bounded(q.Mail.Subject, maxMailSubject)), Body: redact(bounded(q.Mail.Body, maxMailBody))}
			}
			q.AsksPage = s.tailnetLink(q.AsksPage)
			questions = append(questions, q)
		}
	}
	var reviews []Review
	for _, r := range items.Reviews {
		if r.Task == id && r.Machine == "" {
			r.Made, r.ImageCount, r.LavishPage, r.PageSettled = "", 0, "", nil
			r.Title, r.Reason, r.Answer = redact(r.Title), redact(r.Reason), redact(bounded(r.Answer, 2000))
			r.Lavish, r.Link = s.tailnetLink(r.Lavish), s.tailnetLink(r.Link)
			reviews = append(reviews, r)
		}
	}
	slices.SortStableFunc(questions, func(one, other Question) int {
		return cmp.Or(compareOpen(one.isOpen(), other.isOpen()), other.CreatedAt.Compare(one.CreatedAt))
	})
	slices.SortStableFunc(reviews, func(one, other Review) int {
		return cmp.Or(compareOpen(one.isOpen(), other.isOpen()), other.CreatedAt.Compare(one.CreatedAt))
	})
	return questions[:min(len(questions), mostCards)], reviews[:min(len(reviews), mostCards)]
}

// compareOpen orders an open card before a closed one.
func compareOpen(isOneOpen, isOtherOpen bool) int {
	switch {
	case isOneOpen == isOtherOpen:
		return 0
	case isOneOpen:
		return -1
	}
	return 1
}

// tailnetLink is link as the board this home works for opens it: a Scrawl
// page of this machine through its owner-gated route on the tailnet, any
// other page that is not this machine's own as it is, and nothing for one
// only this machine opens. The board takes only an https page.
func (s *Service) tailnetLink(link string) string {
	if link == "" {
		return ""
	}
	if s.Options.RemoteAccess != nil {
		if shared, err := s.Options.RemoteAccess.ScrawlLink(context.Background(), link); err == nil {
			return shared
		}
	}
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() == "localhost" || ip != nil && ip.IsLoopback() {
		return ""
	}
	return link
}

// TakeReply takes the Overlord's reply, given on the board this home works
// for, to a card that task raised here, as this home's own board takes his
// press on that card. A reply this home cannot save for a moment is
// fleetlink.ErrNotYet, so the board sends it again.
func (s *Service) TakeReply(task string, data json.RawMessage) error {
	var reply cardReply
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&reply); err != nil {
		return fmt.Errorf("the reply cannot be read: %w", err)
	}
	d := s.Store.Snapshot()
	isTasks := false
	switch {
	case slices.Contains(questionPresses, reply.Kind) && reply.ReviewID == "":
		isTasks = slices.ContainsFunc(d.Questions, func(q Question) bool { return q.ID == reply.QuestionID && q.Task == task })
	case slices.Contains(reviewPresses, reply.Kind) && reply.QuestionID == "":
		isTasks = slices.ContainsFunc(d.Reviews, func(r Review) bool { return r.ID == reply.ReviewID && r.Task == task })
	}
	if !isTasks {
		return fmt.Errorf("it answers no card of %s on this machine", task)
	}
	_, err := s.Store.Queue(Action{ID: reply.ID, Kind: reply.Kind, Generation: reply.Generation, Text: reply.Text, QuestionID: reply.QuestionID, ReviewID: reply.ReviewID, AnswerKind: reply.AnswerKind})
	if errors.Is(err, ErrStorage) || errors.Is(err, ErrDeferred) {
		return fmt.Errorf("%w: %w", fleetlink.ErrNotYet, err)
	}
	if err != nil {
		return err
	}
	s.publish(nil)
	return nil
}

// ingestRemoteCards lays the cards that tasks on the machines working for
// this board raised there beside the board's own, as their machines last
// said, each as the Overlord's newest reply to it on this board leaves it.
// A task that finished there keeps its closed cards in History until the
// board puts it away. A card whose ID another card holds already is left
// out, so a press always names one card.
func (s *Service) ingestRemoteCards() error {
	s.remoteCards.Lock()
	defer s.remoteCards.Unlock()
	link := s.Options.Link
	if link == nil {
		return s.Store.setRemoteCards(nil, nil)
	}
	placements, err := link.Placements()
	if err != nil {
		return err
	}
	replies, err := link.Replies()
	if err != nil {
		return err
	}
	local := s.Store.Snapshot()
	questionIDs, reviewIDs := map[string]bool{}, map[string]bool{}
	for _, q := range local.Questions {
		questionIDs[q.ID] = true
	}
	for _, r := range local.Reviews {
		reviewIDs[r.ID] = true
	}
	var questions []Question
	var reviews []Review
	for _, placement := range placements {
		isStarted := placement.State == fleetlink.Started
		if !isStarted && placement.State != fleetlink.Finished {
			continue
		}
		data, err := link.Reported(placement.ID)
		if err != nil {
			return err
		}
		var remote remoteTask
		if data == nil || json.Unmarshal(data, &remote) != nil {
			continue
		}
		for _, q := range remote.Questions[:min(len(remote.Questions), mostCards)] {
			if q, isValid := remoteQuestion(q, placement); isValid && !questionIDs[q.ID] && (isStarted || !q.isOpen()) {
				questionIDs[q.ID] = true
				questions = append(questions, questionReplied(q, replies))
			}
		}
		for _, r := range remote.Reviews[:min(len(remote.Reviews), mostCards)] {
			if r, isValid := remoteReview(r, placement); isValid && !reviewIDs[r.ID] && (isStarted || !r.isOpen()) {
				reviewIDs[r.ID] = true
				reviews = append(reviews, reviewReplied(r, replies))
			}
		}
	}
	return s.Store.setRemoteCards(questions, reviews)
}

// remoteQuestion is q, which the machine of placement sent, as this board
// shows it, and whether it holds what a question may: another machine
// wrote it. A page link reaches this board only as an https page.
func remoteQuestion(q Question, placement fleetlink.Placement) (Question, bool) {
	q.Task, q.Machine = placement.ID, placement.Machine
	q.Generation, q.Seq, q.Images, q.ImageCount, q.AsksPageFile, q.PageSettled, q.ForTask = "", 0, nil, 0, "", nil, ""
	if !strings.HasPrefix(q.AsksPage, "https://") {
		q.AsksPage = ""
	}
	check := q
	check.Task = ""
	return q, validQuestion(check) == nil && slices.Contains(questionStates, q.Status) && (q.AsksPage == "" || PresentationURLProblem(q.AsksPage) == "")
}

// remoteReview is r, which the machine of placement sent, as this board
// shows it, and whether it holds what a review may.
func remoteReview(r Review, placement fleetlink.Placement) (Review, bool) {
	r.Task, r.Machine = placement.ID, placement.Machine
	r.Made, r.ImageSums, r.ImageCount, r.LavishPage, r.PageSettled = "", nil, 0, "", nil
	if !strings.HasPrefix(r.Lavish, "https://") {
		r.Lavish = ""
	}
	if !strings.HasPrefix(r.Link, "https://") {
		r.Link = ""
	}
	check := r
	if r.Document != nil {
		// The board never sees a delivered file's digest, which its own
		// machine checks.
		document := *r.Document
		document.Sum = strings.Repeat("0", 64)
		check.Document = &document
	}
	return r, validReview(check) == nil && slices.Contains(reviewStates, r.State)
}

// newestReply is the Overlord's newest reply on this board to the card of
// task that isCard names, with his press, if he gave one.
func newestReply(replies []fleetlink.Reply, task string, isCard func(cardReply) bool) (fleetlink.Reply, cardReply, bool) {
	for _, reply := range slices.Backward(replies) {
		var press cardReply
		if reply.Task == task && json.Unmarshal(reply.Action, &press) == nil && isCard(press) {
			return reply, press, true
		}
	}
	return fleetlink.Reply{}, cardReply{}, false
}

// questionReplied is q as his newest reply to it leaves it while it waits on
// him: on its way to its machine, or refused there with why, which closes
// it as an answer that never arrived does. His change of its answer goes
// as the answer, as on his own board, and one its machine refused leaves
// the answer that machine keeps, with why.
func questionReplied(q Question, replies []fleetlink.Reply) Question {
	reply, press, isReplied := newestReply(replies, q.Task, func(press cardReply) bool {
		return press.QuestionID == q.ID && press.Generation == q.Identity
	})
	switch {
	case !isReplied:
	case !q.isOpen():
		if reply.Error != "" && press.Kind == "answer_change" {
			q.ChangeID, q.ChangeRefused = reply.ID, q.Machine+" did not take your change: "+reply.Error
		}
	case reply.Error != "":
		q.Status, q.Message = "failed", q.Machine+" did not take your answer: "+reply.Error
	case press.Kind == "goblin_answer":
		q.Status, q.AnswerID, q.Answer, q.AnswerKind, q.Message = "queued", reply.ID, press.Text, press.AnswerKind, "Sent to "+q.Machine+"."
	case press.Kind == "answer_change":
		q.Status, q.AnswerID, q.ChangeID, q.Answer, q.AnswerKind, q.Message = "queued", reply.ID, reply.ID, press.Text, press.AnswerKind, "Sent to "+q.Machine+"."
	case press.Kind == "question_clear":
		q.Status, q.Message = "cleared", "You dismissed it: answered elsewhere or no longer needed."
	}
	return q
}

// reviewReplied is r as his newest reply to it leaves it while it waits on
// him: on its way to its machine, or refused there with why, which closes
// it.
func reviewReplied(r Review, replies []fleetlink.Reply) Review {
	reply, press, isReplied := newestReply(replies, r.Task, func(press cardReply) bool {
		return press.ReviewID == r.ID && press.Generation == r.Identity
	})
	if !isReplied || !r.isOpen() {
		return r
	}
	switch {
	case reply.Error != "":
		r.State, r.Reason = "cleared", r.Machine+" did not take your answer: "+reply.Error
	case press.Kind == "review_answer":
		r.State, r.Answer, r.AnswerID, r.Reason = "answered", press.Text, reply.ID, "Sent to "+r.Machine+"."
	case press.Kind == "review_clear":
		r.State, r.Reason = "cleared", press.Text
	}
	return r
}

// replyElsewhere sends a, his press on a card that a task on another
// machine raised there, to that machine, and says whether a presses such a
// card. A card of this board's own is never another machine's. Once the
// reply is kept, a refresh of the cards that fails is the board's error to
// show, not the press's.
func (s *Service) replyElsewhere(a Action) (bool, error) {
	if s.Options.Link == nil {
		return false, nil
	}
	d := s.Store.Snapshot()
	task, identity := "", ""
	switch {
	case slices.Contains(questionPresses, a.Kind) && !slices.ContainsFunc(d.Questions, func(q Question) bool { return q.ID == a.QuestionID }):
		if at := slices.IndexFunc(d.RemoteQuestions, func(q Question) bool { return q.ID == a.QuestionID }); at >= 0 {
			task, identity = d.RemoteQuestions[at].Task, d.RemoteQuestions[at].Identity
		}
	case slices.Contains(reviewPresses, a.Kind) && !slices.ContainsFunc(d.Reviews, func(r Review) bool { return r.ID == a.ReviewID }):
		if at := slices.IndexFunc(d.RemoteReviews, func(r Review) bool { return r.ID == a.ReviewID }); at >= 0 {
			task, identity = d.RemoteReviews[at].Task, d.RemoteReviews[at].Identity
		}
	}
	if task == "" {
		return false, nil
	}
	if identity != a.Generation {
		return true, errors.New("this card is from an earlier session of its goblin; refresh the board")
	}
	// His words travel as he wrote them, not with <, > and & spelled out,
	// so a reply's bound is his words' own.
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(cardReply{ID: a.ID, Kind: a.Kind, Generation: a.Generation, Text: a.Text, QuestionID: a.QuestionID, ReviewID: a.ReviewID, AnswerKind: a.AnswerKind}); err != nil {
		return true, err
	}
	if err := s.Options.Link.Reply(task, a.ID, bytes.TrimSpace(data.Bytes())); err != nil {
		return true, err
	}
	s.publish(s.ingestRemoteCards())
	return true, nil
}

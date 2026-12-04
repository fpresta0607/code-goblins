// Package supervisor owns the persistent native control plane. Browsers only
// observe its state and enqueue bounded actions; they never drive progression.
package supervisor

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/nativehook"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const maxSessions = 512
const maxActions = 256
const maxSeen = 2048
const maxStateBytes = 8 << 20

var ErrStorage = errors.New("supervisor persistence failed")
var ErrDeferred = errors.New("event awaits retryable evidence")
var ErrRejected = errors.New("invalid native event")

type Session struct {
	ID           string          `json:"id"`
	NativeID     string          `json:"native_id"`
	Harness      string          `json:"harness"`
	Role         string          `json:"role"`
	TaskID       string          `json:"task_id,omitempty"`
	Generation   string          `json:"generation,omitempty"`
	Parent       string          `json:"parent,omitempty"`
	ReportedRoot string          `json:"reported_root,omitempty"`
	Relation     string          `json:"relation,omitempty"`
	Model        string          `json:"model,omitempty"`
	AgentType    string          `json:"agent_type,omitempty"`
	Phase        string          `json:"phase"`
	Source       string          `json:"source,omitempty"` // what started it (startup, resume, clear or compact), while its start is the last it reported
	TurnID       string          `json:"turn_id,omitempty"`
	LastEventID  string          `json:"last_event_id"`
	UpdatedAt    time.Time       `json:"updated_at"`
	PromptAt     time.Time       `json:"prompt_at,omitzero"` // when this generation last took a prompt for a turn
	HostID       string          `json:"host_id,omitempty"`  // the native terminal the session runs in
	Runtime      RuntimeEvidence `json:"runtime"`
	// IsCompacting says the session's own hooks report it compacts its
	// conversation now. Whatever it reports next ends that, so a compaction
	// whose end was never heard does not outlast the session's next word, and
	// Snapshot says it of a goblin only while its terminal is up.
	IsCompacting bool `json:"is_compacting,omitempty"`
}

type Evaluation struct {
	Phase      string    `json:"phase"`
	Reason     string    `json:"reason"`
	Head       string    `json:"head,omitempty"`
	Base       string    `json:"base,omitempty"`
	Generation string    `json:"generation,omitempty"`
	PR         string    `json:"pr,omitempty"`
	Verified   bool      `json:"verified"`
	At         time.Time `json:"at"`
	// GateStep is the no-mistakes step the task's gate is on, such as test.
	GateStep string `json:"gate_step,omitempty"`
	// Decision is the gate run on the task's own branch that waits on a
	// decision, which holds the card at Blocked only while it parked no
	// earlier than the goblin's newest report.
	Decision *ParkedRun `json:"decision,omitempty"`
	// ParkedRuns are the gate runs waiting on a decision that hold no card:
	// those on the branches of the task's extra worktrees and, in a snapshot,
	// one on its own branch that parked before the goblin's newest report.
	ParkedRuns []ParkedRun `json:"parked_runs,omitempty"`
	// WaitingOn is what a waiting task waits on: another task's ID,
	// overlord, ci or deploy.
	WaitingOn string `json:"waiting_on,omitempty"`
	// Awaiting is set by a delivery that was typed and submitted and now
	// waits for its harness to report taking it; its action keeps it. A
	// delivery that failed after its submit key may have gone sets it too,
	// which only a message left uncertain keeps (#2541).
	Awaiting *Awaiting `json:"-"`
	// LeftTyped is set by a delivery that ended with its words typed into a
	// terminal whose harness took no submit key for them, and never saw them
	// leave the prompt line; its action keeps it.
	LeftTyped *Awaiting `json:"-"`
	// CanSendNow is whether a queued message could be typed into its session
	// on a retry, and SendNowWhy says why not when it could not.
	CanSendNow bool   `json:"-"`
	SendNowWhy string `json:"-"`
	// CommandSendsNow says a command held for its session's turn can be run
	// at once there, by the send-now key of that session's harness.
	CommandSendsNow bool `json:"-"`
}

// ParkedRun is a gate run that waits on a decision at one of its steps, on
// one branch of a task, with that run's own pull request.
type ParkedRun struct {
	Branch   string    `json:"branch"`
	RunID    string    `json:"run_id"`
	Step     string    `json:"step"`
	ParkedAt time.Time `json:"parked_at"`
	PR       string    `json:"pr,omitempty"`
}

type Action struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	TaskID     string `json:"task_id"`
	Generation string `json:"generation,omitempty"`
	Session    string `json:"session,omitempty"`
	EventID    string `json:"event_id,omitempty"`
	Text       string `json:"text,omitempty"`
	File       string `json:"file,omitempty"`
	Line       int    `json:"line,omitempty"`
	EndLine    int    `json:"end_line,omitempty"`
	Side       string `json:"side,omitempty"`
	Head       string `json:"head,omitempty"`
	Revision   string `json:"revision,omitempty"`
	DiffID     string `json:"diff_id,omitempty"`
	QuestionID string `json:"question_id,omitempty"`
	ReviewID   string `json:"review_id,omitempty"`
	RunID      string `json:"run_id,omitempty"`
	ShippedID  string `json:"shipped_id,omitempty"`
	AnswerKind string `json:"answer_kind,omitempty"`
	// Target is, on a delete of a queued message, that message's own action id,
	// so two messages with the same words are told apart.
	Target      string    `json:"target,omitempty"`
	CEOIdentity string    `json:"ceo_identity,omitempty"`
	Status      string    `json:"status"`
	Message     string    `json:"message,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// Awaiting is set while the action's delivery, typed and submitted, waits
	// for its harness to report taking it.
	Awaiting *Awaiting `json:"awaiting,omitempty"`
	// LeftTyped is the action's delivery that ended with its words typed
	// into a terminal and never submitted, without seeing them leave the
	// prompt line: a harness that had not read them yet shows them there
	// later, where takeBackLeftTyped takes them back (#2306).
	LeftTyped *Awaiting `json:"left_typed,omitempty"`
	// CanSendNow is whether he may ask for a queued message to be typed now,
	// and SendNowWhy says why not, in plain words.
	CanSendNow bool   `json:"can_send_now,omitempty"`
	SendNowWhy string `json:"send_now_why,omitempty"`
	// IsSentNow says he asked for a queued message now: one to the CEO skips
	// its undo window, and one to a goblin is typed even into a turn, for the
	// harness to take at once where it has a send-now key, and otherwise at
	// its next tool call.
	IsSentNow bool `json:"sent_now,omitempty"`
	// IsSendNowSpent says a Send now he asked for of this command was tried
	// and could not run it at once, so it says so whenever it waits with Send
	// now on. A new Send now ends it, and so does the command leaving the
	// queue (#1915).
	IsSendNowSpent bool `json:"send_now_spent,omitempty"`
	// Advice is what the Overlord should do about a delivery that never
	// arrived, in his words; the board shows it as written.
	Advice string `json:"advice,omitempty"`
	// Dismissed names the questions a clear dismissed while they still waited
	// on the Overlord, which the CEO hears of when the action runs.
	Dismissed []string `json:"dismissed,omitempty"`
	// Replaces is, on his change of an answer, the answer it replaces, as it
	// stood when he made the change; the supervisor sets it.
	Replaces string `json:"replaces,omitempty"`
	// With is, only on an answer to the CEO as it is handed to its run, the
	// answers that go to the CEO in the same message after it, in the order
	// he gave them. It is never stored.
	With []Action `json:"-"`
}

type Database struct {
	Schema        int                   `json:"schema"`
	Revision      uint64                `json:"revision"`
	Sessions      map[string]Session    `json:"sessions"`
	Retired       []string              `json:"retired"`
	TaskSessions  map[string]string     `json:"task_sessions"`
	Tasks         map[string]Evaluation `json:"tasks"`
	Actions       []Action              `json:"actions"`
	Seen          []string              `json:"seen"`
	Issues        []string              `json:"issues"`
	Questions     []Question            `json:"questions"`
	QuestionFloor time.Time             `json:"question_floor,omitempty"`
	// RemoteQuestions and RemoteReviews are the cards that tasks on the
	// machines working for this board raised there, as their machines last
	// said: the board shows them beside its own, and sends his presses on
	// them back.
	RemoteQuestions []Question      `json:"remote_questions,omitempty"`
	RemoteReviews   []Review        `json:"remote_reviews,omitempty"`
	Activity        []BoardActivity `json:"activity"`
	Reviews         []Review        `json:"reviews,omitempty"`
	Runs            []Run           `json:"runs,omitempty"`
	// CEOAnswers are answers the CEO gave over the pipe whose question could
	// not take them yet: still arriving, or held by the Overlord's own board
	// answer on its way. Only the pipe adds to them, so each is proven.
	CEOAnswers []ceoAnswer `json:"ceo_answers,omitempty"`
	// Credentials are requests for credential values, by name only.
	Credentials    []CredentialRequest `json:"credentials,omitempty"`
	BrowserSignIns []BrowserSignIn     `json:"browser_signins,omitempty"`
	// Shipped are the cards that tell the Overlord a landing is live.
	Shipped []Shipped `json:"shipped,omitempty"`
	// Announced is every Command Center key the board has announced, so no
	// item is announced twice.
	Announced []Announcement `json:"announced,omitempty"`
	// QueuedSends are the receipts of messages typed into a goblin in a
	// turn, held until its record shows the goblin took each; the board
	// shows a receipt only then.
	QueuedSends []BoardActivity `json:"queued_sends,omitempty"`
	// HeldNotices are the notices the supervisor told the CEO in a turn under
	// way, which its harness holds in its own queue with no action recording
	// them, until they can wait there no longer (#2759).
	HeldNotices []Awaiting `json:"held_notices,omitempty"`
}

type Store struct {
	Home home.Home
	mu   sync.Mutex
	// readers protects the committed view without waiting for file writes.
	readers       sync.RWMutex
	db            Database
	committed     Database
	pageReceipts  pageReceiptState
	changed       chan struct{}
	inboxCursor   string
	deferredUntil map[string]time.Time
	// trying is each action whose delivery the worker runs now, from the
	// moment it is picked until its outcome is recorded.
	trying []string
	// inboxRead is each inbox event as the last intake read it, by file
	// name, so an unchanged event deferred again is not read and parsed
	// again; inboxFillingWake is the identity of the wake for an inbox near
	// its bound, fixed as it passes inboxFilling, and isInboxFilling says
	// the CEO was woken with it; both hold until the inbox drains to half.
	inboxRead        map[string]inboxEvent
	inboxFillingWake string
	isInboxFilling   bool
	// failingSince is when saves started failing, in Unix nanoseconds; zero
	// while they succeed.
	failingSince atomic.Int64
}

func Open(h home.Home) (*Store, error) {
	if err := os.MkdirAll(nativehook.SpoolDir(h.State), 0700); err != nil {
		return nil, err
	}
	s := &Store{Home: h, changed: make(chan struct{}, 1), db: Database{Schema: 1, Sessions: map[string]Session{}, TaskSessions: map[string]string{}, Tasks: map[string]Evaluation{}, Actions: []Action{}, Seen: []string{}, Issues: []string{}}}
	if info, err := os.Stat(s.path()); err == nil && info.Size() > maxStateBytes {
		return nil, errors.New("supervisor state exceeds its bound")
	}
	data, err := fsx.ReadFile(s.path())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(data) > 0 {
		if len(data) > maxStateBytes {
			return nil, errors.New("supervisor state exceeds its bound")
		}
		if err := json.Unmarshal(data, &s.db); err != nil {
			return nil, fmt.Errorf("supervisor state is corrupt: %w", err)
		}
		if s.db.Schema != 1 || s.db.Sessions == nil || s.db.Tasks == nil || s.db.TaskSessions == nil || len(s.db.Sessions) > maxSessions || len(s.db.Actions) > maxActions {
			return nil, errors.New("invalid supervisor state")
		}
		s.committed = cloneDatabase(s.db)
		for i := range s.db.Actions {
			a := &s.db.Actions[i]
			// A delivery already typed and submitted still awaits its reader.
			if a.Status == "running" && a.Awaiting == nil {
				if a.Kind == "evaluate" {
					a.Status = "queued"
					a.Message = "Recovered evaluation"
				} else {
					a.Status, a.IsSendNowSpent = "uncertain", false
					a.Message = "Supervisor stopped during delivery. Inspect the task before sending again."
				}
			}
		}
		s.updateQuestionOutcomes()
		for i := range s.db.BrowserSignIns {
			card := &s.db.BrowserSignIns[i]
			if card.VerifiedAt == nil && (card.State == "opening" || card.State == "open") {
				card.State, card.Reason = "ready", "The board restarted. Open the sign-in window again."
			}
		}
		// A card filed before the board kept what its scope held at filing
		// takes what it last found stored, so each such key still asks to be
		// replaced.
		for i := range s.db.Credentials {
			if card := &s.db.Credentials[i]; card.Held == nil {
				card.Held = append([]string{}, card.Existing...)
			}
		}
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	s.committed = cloneDatabase(s.db)
	if err := s.readPageReceipts(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) path() string { return filepath.Join(s.Home.State, ".supervisor.json") }

func (s *Store) save() error {
	for len(s.db.Tasks) > maxSessions {
		oldest := ""
		for id, value := range s.db.Tasks {
			if s.db.TaskSessions[id] == "" && (oldest == "" || value.At.Before(s.db.Tasks[oldest].At)) {
				oldest = id
			}
		}
		if oldest == "" {
			s.db = cloneDatabase(s.committed)
			return fmt.Errorf("%w: task history is at capacity", ErrDeferred)
		}
		delete(s.db.Tasks, oldest)
	}
	s.db.Revision++
	data, err := json.Marshal(s.db)
	if err == nil && len(data)+1 > maxStateBytes {
		err = errors.New("supervisor state exceeds its bound")
	}
	if err == nil {
		err = fsx.AtomicWriteFile(s.path(), append(data, '\n'))
	}
	if err != nil {
		s.db = cloneDatabase(s.committed)
		s.failingSince.CompareAndSwap(0, time.Now().UnixNano())
		return fmt.Errorf("%w: %v", ErrStorage, err)
	}
	s.failingSince.Store(0)
	committed := cloneDatabase(s.db)
	s.readers.Lock()
	s.committed = committed
	s.readers.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return nil
}

// setRemoteCards keeps the cards that tasks on other machines raised there,
// once they changed.
func (s *Store) setRemoteCards(questions []Question, reviews []Review) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	was, err := json.Marshal([]any{s.db.RemoteQuestions, s.db.RemoteReviews})
	if err != nil {
		return err
	}
	is, err := json.Marshal([]any{questions, reviews})
	if err != nil || bytes.Equal(was, is) {
		return err
	}
	s.db.RemoteQuestions, s.db.RemoteReviews = questions, reviews
	return s.save()
}

func (s *Store) Snapshot() Database {
	s.readers.RLock()
	defer s.readers.RUnlock()
	return cloneDatabase(s.committed)
}

// revision is the revision of what the store last saved.
func (s *Store) revision() uint64 {
	s.readers.RLock()
	defer s.readers.RUnlock()
	return s.committed.Revision
}

// taskActions are the newest 20 actions of task id, oldest first, which its
// Details lists when it opens.
func (s *Store) taskActions(id string) []Action {
	s.readers.RLock()
	defer s.readers.RUnlock()
	actions := []Action{}
	for _, action := range s.committed.Actions {
		if action.TaskID == id {
			actions = append(actions, action)
		}
	}
	return actions[max(0, len(actions)-20):]
}

// nativeSession is the session the store last committed for a harness
// conversation, and whether it holds one at all.
func (s *Store) nativeSession(harness, session string) (Session, bool) {
	s.readers.RLock()
	defer s.readers.RUnlock()
	node, ok := s.committed.Sessions[harness+"/"+session]
	return node, ok
}

func cloneDatabase(d Database) Database {
	d.Sessions = maps.Clone(d.Sessions)
	d.Retired = slices.Clone(d.Retired)
	d.TaskSessions = maps.Clone(d.TaskSessions)
	d.Tasks = maps.Clone(d.Tasks)
	d.Actions = slices.Clone(d.Actions)
	d.Seen = slices.Clone(d.Seen)
	d.Issues = slices.Clone(d.Issues)
	d.Questions = slices.Clone(d.Questions)
	d.RemoteQuestions = slices.Clone(d.RemoteQuestions)
	d.RemoteReviews = slices.Clone(d.RemoteReviews)
	d.Activity = slices.Clone(d.Activity)
	d.QueuedSends = slices.Clone(d.QueuedSends)
	d.HeldNotices = slices.Clone(d.HeldNotices)
	d.Reviews = slices.Clone(d.Reviews)
	d.Runs = slices.Clone(d.Runs)
	d.CEOAnswers = slices.Clone(d.CEOAnswers)
	d.Credentials = slices.Clone(d.Credentials)
	d.BrowserSignIns = slices.Clone(d.BrowserSignIns)
	for i := range d.BrowserSignIns {
		if d.BrowserSignIns[i].ClosedAt != nil {
			closed := *d.BrowserSignIns[i].ClosedAt
			d.BrowserSignIns[i].ClosedAt = &closed
		}
		if d.BrowserSignIns[i].VerifiedAt != nil {
			verified := *d.BrowserSignIns[i].VerifiedAt
			d.BrowserSignIns[i].VerifiedAt = &verified
		}
	}
	for i := range d.Credentials {
		d.Credentials[i] = d.Credentials[i].clone()
	}
	d.Shipped = slices.Clone(d.Shipped)
	for i := range d.Shipped {
		d.Shipped[i] = d.Shipped[i].clone()
	}
	d.Announced = slices.Clone(d.Announced)
	for i := range d.Questions {
		d.Questions[i].Options = slices.Clone(d.Questions[i].Options)
	}
	for i := range d.Reviews {
		d.Reviews[i].ImageSums = slices.Clone(d.Reviews[i].ImageSums)
	}
	for i := range d.Runs {
		d.Runs[i].CredentialNames = slices.Clone(d.Runs[i].CredentialNames)
	}
	return d
}

func (s *Store) Accept(e nativehook.Event) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A refusal puts back what the event changed, a copy of every session,
	// task and action, so only one that came after a change does: on
	// 2026-10-27 the inbox held 4,096 events it refused before any change,
	// and copying the database for each took 11 seconds of every cycle.
	isChanging := false
	defer func() {
		if err != nil && isChanging {
			s.db = cloneDatabase(s.committed)
		}
		if err != nil && !errors.Is(err, ErrStorage) && !errors.Is(err, ErrDeferred) {
			err = fmt.Errorf("%w: %v", ErrRejected, err)
		}
	}()
	if err := e.Validate(); err != nil {
		return err
	}
	if slices.Contains(s.db.Seen, e.ID) {
		return nil
	}
	if e.OccurredAt.After(time.Now().Add(time.Minute)) || e.OccurredAt.Before(time.Now().Add(-7*24*time.Hour)) {
		return errors.New("event timestamp is outside retention window")
	}
	if e.TaskID != "" {
		meta, err := state.ReadTaskMeta(s.Home.State, e.TaskID)
		if err != nil {
			_, isTracked := s.db.TaskSessions[e.TaskID]
			_, isEvaluated := s.db.Tasks[e.TaskID]
			if errors.Is(err, os.ErrNotExist) && !isTracked && !isEvaluated && time.Since(e.OccurredAt) > unknownTaskGrace {
				return fmt.Errorf("%w: %w: task %s has no record", errAwaitsEvidence, errUnknownTask, bounded(e.TaskID, 80))
			}
			return fmt.Errorf("%w: task metadata unavailable: %v", errAwaitsEvidence, err)
		}
		if e.Generation != meta.SpawnGen {
			return errors.New("event belongs to another spawn generation")
		}
		if e.Role == "goblin" && e.Harness != meta.Harness {
			return errors.New("event harness does not match task")
		}
		cwd, err := fsx.Canonical(e.CWD)
		if err != nil {
			return fmt.Errorf("%w: cwd unavailable: %v", errAwaitsEvidence, err)
		}
		wt, err := fsx.Canonical(meta.Worktree)
		if err != nil {
			return fmt.Errorf("%w: worktree unavailable: %v", errAwaitsEvidence, err)
		}
		rel, err := filepath.Rel(wt, cwd)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return errors.New("event cwd does not belong to task worktree")
		}
	}
	key := e.Harness + "/" + e.SessionID
	prior, known := s.db.Sessions[key]
	if known {
		if prior.TaskID != e.TaskID || prior.Role != e.Role || (prior.Generation != e.Generation && e.Kind != "started") {
			return errors.New("session attribution changed")
		}
		if e.OccurredAt.Before(prior.UpdatedAt) {
			return errors.New("stale session event")
		}
		if prior.Phase == "ended" && e.Kind != "ended" && e.Kind != "started" {
			return errors.New("session is already ended")
		}
	} else if e.Kind != "started" {
		return fmt.Errorf("%w: session has no start evidence", errAwaitsEvidence)
	}
	parent := prior.Parent
	if e.ParentSessionID != "" {
		incoming := e.ParentHarness + "/" + e.ParentSessionID
		if parent != "" && parent != incoming {
			return errors.New("conflicting parent evidence; reparenting refused")
		}
		parent = incoming
		for at, depth := parent, 0; at != ""; depth++ {
			if at == key || depth >= maxSessions {
				return errors.New("cyclic session lineage")
			}
			at = s.db.Sessions[at].Parent
		}
	}
	isChanging = true
	if e.Role == "goblin" {
		current := s.db.TaskSessions[e.TaskID]
		if current == "" && len(s.db.TaskSessions) >= maxSessions {
			oldest := ""
			for task, evaluation := range s.db.Tasks {
				if s.db.TaskSessions[task] != "" && evaluation.Phase == "done" && (oldest == "" || evaluation.At.Before(s.db.Tasks[oldest].At)) {
					oldest = task
				}
			}
			if oldest == "" {
				return fmt.Errorf("%w: unresolved task tracking is at capacity", ErrDeferred)
			}
			delete(s.db.TaskSessions, oldest)
			delete(s.db.Tasks, oldest)
		}
		if current != "" && current != key {
			if e.Kind != "started" || !e.OccurredAt.After(s.db.Sessions[current].UpdatedAt) {
				return errors.New("event is from an obsolete task session")
			}
		}
	}
	if !known && len(s.db.Sessions) >= maxSessions {
		oldest := ""
		for id, node := range s.db.Sessions {
			if node.Phase != "ended" && time.Since(node.UpdatedAt) < 7*24*time.Hour {
				continue
			}
			if slices.ContainsFunc(s.db.Actions, func(a Action) bool { return a.Session == id && (a.Status == "queued" || a.Status == "running") }) {
				continue
			}
			if oldest == "" || node.UpdatedAt.Before(s.db.Sessions[oldest].UpdatedAt) {
				oldest = id
			}
		}
		if oldest == "" {
			return fmt.Errorf("%w: all retained sessions have recent activity or pending actions", ErrDeferred)
		}
		retired := s.db.Sessions[oldest]
		delete(s.db.Sessions, oldest)
		for task, id := range s.db.TaskSessions {
			if id == oldest {
				if _, exists := s.db.Tasks[task]; !exists {
					s.db.Tasks[task] = Evaluation{Phase: "unknown", Reason: "Native session retired; independent task evidence is pending", Generation: retired.Generation, At: retired.UpdatedAt}
				}
			}
		}
		s.db.Retired = append(s.db.Retired, oldest)
		if len(s.db.Retired) > maxSessions {
			s.db.Retired = s.db.Retired[len(s.db.Retired)-maxSessions:]
		}
	}
	// Reserve the action slot before mutating session state.
	if e.Role == "goblin" && (e.Kind == "settled" || e.Kind == "ended" || e.Kind == "interrupted") {
		a := Action{ID: "eval-" + e.ID, Kind: "evaluate", TaskID: e.TaskID, Generation: e.Generation, Session: key, EventID: e.ID}
		if _, err := s.queue(a); err != nil {
			return fmt.Errorf("%w: %v", ErrDeferred, err)
		}
	}
	node := Session{ID: key, NativeID: e.SessionID, Harness: e.Harness, Role: e.Role, TaskID: e.TaskID, Generation: e.Generation, Parent: parent, ReportedRoot: e.RootSessionID, Relation: e.Relation, Model: e.Model, AgentType: e.AgentType, Phase: e.Kind, Source: e.Source, TurnID: e.TurnID, HostID: e.HostID, LastEventID: e.ID, UpdatedAt: e.OccurredAt}
	if node.Model == "" {
		node.Model = prior.Model
	}
	if node.Relation == "" {
		node.Relation = prior.Relation
	}
	if node.ReportedRoot == "" {
		node.ReportedRoot = prior.ReportedRoot
	}
	if known && prior.Generation == e.Generation {
		node.PromptAt = prior.PromptAt
	}
	if e.Prompt {
		node.PromptAt = e.OccurredAt
	}
	// A compaction starts and ends no turn, so the session's record stays as
	// its last turn left it, but for saying it compacts.
	if e.Kind == "compacting" || e.Kind == "compacted" {
		prior.IsCompacting = e.Kind == "compacting"
		s.db.Sessions[key] = prior
	} else {
		s.db.Sessions[key] = node
	}
	if e.Role == "goblin" {
		s.db.TaskSessions[e.TaskID] = key
	}
	if !known || prior.Generation != e.Generation {
		source := parent
		if s.db.Sessions[source].ID == "" {
			source = ""
		}
		if err := s.retainActivity(BoardActivity{ID: "start-" + e.ID, Kind: "created", TaskID: e.TaskID, Generation: e.Generation, Source: source, Target: key, State: "accepted", At: e.OccurredAt}); err != nil {
			return err
		}
	}
	s.db.Seen = append(s.db.Seen, e.ID)
	if len(s.db.Seen) > maxSeen {
		s.db.Seen = s.db.Seen[len(s.db.Seen)-maxSeen:]
	}
	return s.save()
}

func (s *Store) Queue(a Action) (Action, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	queued, err := s.queue(a)
	if err != nil {
		return Action{}, err
	}
	return queued, s.save()
}

// queuedMessage is the queued message action id names for task.
func (s *Store) queuedMessage(id, task string) (*Action, error) {
	if id == "" {
		return nil, errors.New("that message was not named")
	}
	at := slices.IndexFunc(s.db.Actions, func(a Action) bool { return a.ID == id && a.TaskID == task && a.Kind == "message" })
	if at < 0 || s.db.Actions[at].Status != "queued" {
		return nil, s.noLongerHeld(id, task)
	}
	return &s.db.Actions[at], nil
}

// noLongerHeld says in plain words where message id to task went once the
// board no longer holds it, for a Send now, Edit or Cancel that came after it
// left, so he reads at once what became of it rather than that nothing was
// done (the Overlord, 2026-11-02, of a Cancel on a message the CEO had taken:
// "this question mark is stuck and lost"). One running with nothing awaited
// is being tried: typed into its session, or put back to wait a moment later
// when its session cannot take it, as a goblin in a turn has it every second.
// The caller holds s.mu.
func (s *Store) noLongerHeld(id, task string) error {
	who, subject := "the CEO", "The CEO"
	if task != "" {
		who, subject = task, task
	}
	at := slices.IndexFunc(s.db.Actions, func(a Action) bool { return a.ID == id && a.TaskID == task && a.Kind == "message" })
	switch {
	case at < 0:
		return errors.New("That message is no longer on the board.")
	case s.db.Actions[at].Status == "running" && s.db.Actions[at].Awaiting == nil:
		return errors.New("The board is trying it with " + who + " right now. Press again in a moment.")
	case s.db.Actions[at].Status == "running":
		return errors.New("It was already typed into " + who + "'s turn.")
	case s.db.Actions[at].Status == "succeeded":
		return errors.New(subject + " already took it.")
	}
	return errors.New("It already left the board.")
}

// tryWait bounds how long a Send now, an Edit or a Cancel waits for a try of
// the message it names to end.
var tryWait = 10 * time.Second

// awaitTry waits out a try under way of message id to task, for at most
// tryWait. The board tries a queued message again and again, each try typing
// it or finding within a moment that its session cannot take it yet, so a
// press that lands inside a try acts on how the try ended rather than being
// turned away for it (#1915: "Send now, Edit and Cancel on a queued message
// do not work while a Claude turn runs"). A try that typed the message into
// a goblin's turn still runs while it waits to see the message taken.
func (s *Store) awaitTry(ctx context.Context, id, task string) {
	s.awaitTries(ctx, func(a Action) bool { return a.ID == id && a.TaskID == task && a.Kind == "message" })
}

// awaitTries waits out every try under way of an action isNamed names, for at
// most tryWait, and reports whether none still runs. isNamed is called with
// s.mu held.
func (s *Store) awaitTries(ctx context.Context, isNamed func(Action) bool) bool {
	for deadline := time.Now().Add(tryWait); ; {
		s.mu.Lock()
		isTried := slices.ContainsFunc(s.db.Actions, func(a Action) bool {
			return isNamed(a) && (a.Status == "running" && a.Awaiting == nil || slices.Contains(s.trying, a.ID))
		})
		s.mu.Unlock()
		if !isTried {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// SendQueuedMessageNow clears a queued message's wait so the worker types it
// at its next safe moment, and refuses when its own reason says typing now
// would break a gate or has nowhere to go. with names the messages the board
// holds beside it that go with it as one (#3339): each still waiting on the
// board for the same session, and no command, which its harness runs alone,
// gives it its words, all in the order they were queued, a blank line between
// them, as Claude Code takes the prompts its own queue holds, and leaves the
// queue. They join only while the board holds the first of them, so one that
// has left since, or was sent now and has gone, joins none. A refusal joins
// none.
func (s *Store) SendQueuedMessageNow(id, task string, with ...string) (Action, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A message that reads Not sent reached nobody, so its Send now puts it
	// back in the queue to go at once, the same message and never a copy.
	if at := slices.IndexFunc(s.db.Actions, func(unsent Action) bool {
		return unsent.ID == id && unsent.TaskID == task && isNotSent(unsent)
	}); at >= 0 {
		if len(with) > 0 {
			return Action{}, errors.New("It reached nobody and reads Not sent, so none was sent now.")
		}
		a := &s.db.Actions[at]
		a.Status, a.Message, a.IsSentNow, a.Awaiting, a.LeftTyped, a.UpdatedAt = "queued", "", true, nil, nil, time.Now().UTC()
		if err := s.save(); err != nil {
			return Action{}, err
		}
		return *a, nil
	}
	// A second Send now of a message he already sent now is the same ask,
	// whether it still waits or has gone on its way since, never an error (the
	// Overlord, 2026-10-28: "lack of indmepotent click on teh queue").
	if at := slices.IndexFunc(s.db.Actions, func(sent Action) bool {
		return sent.ID == id && sent.TaskID == task && sent.Kind == "message" && sent.IsSentNow
	}); at >= 0 && len(with) == 0 {
		return s.db.Actions[at], nil
	}
	a, err := s.queuedMessage(id, task)
	if err != nil {
		return Action{}, err
	}
	if !a.CanSendNow {
		why := a.SendNowWhy
		if why == "" {
			why = "It cannot be typed into its session now."
		}
		return Action{}, errors.New(why)
	}
	if len(with) > 0 && isHarnessCommand(a.Text) {
		return Action{}, errors.New("A command goes on its own, so it was not sent now with the messages beside it.")
	}
	isJoined := func(each Action) bool {
		return each.ID != id && slices.Contains(with, each.ID) && each.Kind == "message" && each.TaskID == task && each.Status == "queued" && !isHarnessCommand(each.Text)
	}
	var words, joined []string
	for _, each := range s.db.Actions {
		if each.ID == id || isJoined(each) {
			words = append(words, strings.TrimSpace(each.Text))
		}
		if isJoined(each) {
			joined = append(joined, each.ID)
		}
	}
	if len(joined) > 0 {
		text := strings.Join(words, "\n\n")
		if len(text) > messageTextLimit {
			return Action{}, errors.New("Together they are longer than the 16,000 bytes the board takes in one go, so none was sent now.")
		}
		a.Text = text
	}
	delete(s.deferredUntil, a.ID)
	a.IsSentNow = true
	if a.IsSendNowSpent {
		a.IsSendNowSpent, a.Message = false, "Queued. "+commandWaits+" "+commandSendsNow
	}
	a.UpdatedAt = time.Now().UTC()
	sent := *a
	for _, id := range joined {
		delete(s.deferredUntil, id)
	}
	s.db.Actions = slices.DeleteFunc(s.db.Actions, isJoined)
	if err := s.save(); err != nil {
		return Action{}, err
	}
	return sent, nil
}

// markTyped records, the moment its submit key went, that message id to task
// was typed into its session's turn, while its delivery still waits to see
// the harness take it: from then its harness holds it in its own queue, so
// it reads Queued there, with the controls that act on that queue, rather
// than Queued on the board with controls that could only fail for the
// seconds that wait lasts (#1915, #2332).
func (s *Store) markTyped(id, task string, awaiting *Awaiting) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := slices.IndexFunc(s.db.Actions, func(a Action) bool { return a.ID == id && a.TaskID == task && a.Kind == "message" })
	if at < 0 || s.db.Actions[at].Status != "running" || s.db.Actions[at].Awaiting != nil {
		return nil
	}
	waiting := *awaiting
	if waiting.QuietSince.IsZero() {
		waiting.QuietSince = waiting.Since
	}
	a := &s.db.Actions[at]
	waiting.IsHeld = true
	a.Awaiting, a.Message, a.CanSendNow, a.SendNowWhy, a.UpdatedAt = &waiting, heldByGoblin, false, "", time.Now().UTC()
	return s.save()
}

// holdCommand gives a queued message that is a command, which waits for its
// turn to end, words of its own in place of what it was given: that Send now
// runs it at once, where its session's harness can or his press is the try
// that finds whether it can (sendsNow), and otherwise no Send now. One whose
// Send now was spent says, with its Send now, that it could not run it at
// once, whenever it is given one (#1915).
func (a *Action) holdCommand(sendsNow bool) {
	if !a.CanSendNow || !isHarnessCommand(a.Text) {
		return
	}
	switch {
	case a.IsSendNowSpent:
		a.SendNowWhy, a.Message = "", "Queued. "+commandNotSentNow
	case !sendsNow:
		a.CanSendNow, a.SendNowWhy, a.Message = false, commandWaits, "Queued. "+commandWaits
	default:
		a.SendNowWhy, a.Message = "", "Queued. "+commandWaits+" "+commandSendsNow
	}
}

// queueUnlessEvaluating queues a reconcile's evaluation only while no
// evaluation of its task is queued or running. It is the second of two
// checks: the reconcile's snapshot catches an evaluation that finishes while
// the reconcile reads, and this one, under the store lock, catches one queued
// since the snapshot. Its request ID names the minute and everything the
// evaluation carries: two reconciles can fall in one minute, after a restart
// or a slow cycle, and the second asks for the same evaluation only when it
// saw the same session event and generation, and otherwise for a new one,
// never for another under the first one's ID.
func (s *Store) queueUnlessEvaluating(a Action, now time.Time) error {
	sum := sha256.Sum256([]byte(a.Session + "\n" + a.EventID + "\n" + a.Generation))
	a.ID = fmt.Sprintf("reconcile-%s-%d-%x", a.TaskID, now.Unix()/60, sum[:8])
	s.mu.Lock()
	defer s.mu.Unlock()
	if evaluationPending(s.db.Actions, a.TaskID) {
		return nil
	}
	if _, err := s.queue(a); err != nil {
		return err
	}
	return s.save()
}

// QueueReview admits a review only for a CEO the verifier proves live, and
// pins that registration as its recipient. An identical retry answers from
// its durable record before any probe, so a replacement registration can
// never adopt it. The registration stays open, which denies its replacement,
// until the pinned review is durable. The probe runs outside the store lock
// and never sends.
func (s *Store) QueueReview(a Action, ceo *CEOConnection) (Action, error) {
	s.mu.Lock()
	existing, found, err := s.lookup(a)
	s.mu.Unlock()
	if err != nil || found {
		return existing, err
	}
	if ceo == nil {
		return Action{}, errors.New("CEO transport is unavailable. No review was queued.")
	}
	file, err := openPrimary(filepath.Join(s.Home.State, "primary.json"))
	if err != nil {
		return Action{}, fmt.Errorf("%v. No review was queued.", errNotRegistered)
	}
	defer file.Close()
	primary, identity, err := decodePrimary(file)
	if err != nil {
		return Action{}, err
	}
	if err := ceo.verify(primary); err != nil {
		return Action{}, fmt.Errorf("%v. No review was queued.", err)
	}
	a.CEOIdentity = identity
	return s.Queue(a)
}

// lookup returns the durable action an identical retry names. A changed
// payload under the same ID is refused rather than treated as a new request.
func (s *Store) lookup(a Action) (Action, bool, error) {
	if a.ID == "" || len(a.ID) > 128 || strings.ContainsAny(a.ID, "\x00\r\n") {
		return Action{}, false, errors.New("action requires a bounded request ID")
	}
	for _, existing := range s.db.Actions {
		if existing.ID != a.ID {
			continue
		}
		generation := a.Generation
		if generation == "" && (existing.Kind == "evaluate" || existing.Kind == "feedback" || existing.Kind == "message") {
			generation = existing.Generation
		}
		if existing.Kind != a.Kind || existing.TaskID != a.TaskID || existing.Generation != generation || existing.Session != a.Session || existing.EventID != a.EventID || existing.Text != a.Text || existing.File != a.File || existing.Head != a.Head || existing.Line != a.Line || existing.EndLine != a.EndLine || existing.Side != a.Side || existing.Revision != a.Revision || existing.DiffID != a.DiffID || existing.QuestionID != a.QuestionID || existing.ReviewID != a.ReviewID || existing.RunID != a.RunID || existing.ShippedID != a.ShippedID || existing.AnswerKind != a.AnswerKind {
			return Action{}, false, errors.New("request ID was already used for another action")
		}
		return existing, true, nil
	}
	return Action{}, false, nil
}

// isClosedHistory reports whether a can roll out of a full action bound to
// make room for a new action: it succeeded, failed, or was never confirmed
// (uncertain) and is no longer watched for a late take. Nothing resolves an
// unconfirmed delivery, so held for good it would fill the bound and refuse
// every new action. Queued and running work stays, and so does a delivery
// still watched, which a late take may yet confirm.
func isClosedHistory(a Action) bool {
	return a.Status == "succeeded" || a.Status == "failed" || a.Status == "uncertain" && a.Awaiting == nil
}

// messageTextLimit is the most text, in bytes, the board takes in one message.
const messageTextLimit = 16000

func (s *Store) queue(a Action) (Action, error) {
	if existing, found, err := s.lookup(a); err != nil || found {
		return existing, err
	}
	answer := a.Kind == "ceo_answer" || a.Kind == "goblin_answer"
	change := a.Kind == "answer_change"
	item := a.Kind == "review_answer" || a.Kind == "review_clear" || a.Kind == "question_clear" || a.Kind == "run" || a.Kind == "run_stop" || a.Kind == "run_skip" || a.Kind == "run_answer" || a.Kind == "shipped_clear"
	message := a.Kind == "message"
	if !item && a.RunID != "" {
		return Action{}, errors.New("only a run action names a run item")
	}
	if !item && a.ShippedID != "" || a.Kind != "shipped_clear" && a.ShippedID != "" {
		return Action{}, errors.New("only a shipped card's clear names a shipped card")
	}
	if a.Kind == "message_withdraw" {
		return s.withdrawMessage(a)
	}
	if !answer && !change && a.AnswerKind != "" {
		return Action{}, errors.New("answer kind is only valid for a question")
	}
	if a.Kind != "evaluate" && a.Kind != "review" && !answer && !change && !item && !message {
		return Action{}, errors.New("unsupported action; task lifecycle cannot be dragged or assigned")
	}
	// The board shows each refusal to him as it is, so each names its limit
	// (#2404).
	if len(a.Text) > messageTextLimit {
		return Action{}, errors.New("Its text is longer than the 16,000 bytes the board takes in one go.")
	}
	if len(a.File) > 4096 {
		return Action{}, errors.New("Its file path is longer than the 4,096 bytes the board takes.")
	}
	if item {
		return s.queueItemAction(a)
	}
	if a.Kind != "evaluate" && strings.TrimSpace(a.Text) == "" {
		return Action{}, errors.New("comment is empty")
	}
	if a.Kind == "review" && a.Generation == "" {
		return Action{}, errors.New("task generation is required; refresh the board")
	}
	if answer || change {
		if a.Generation == "" || a.TaskID != "" || a.File != "" || a.Head != "" || a.Revision != "" || a.DiffID != "" || a.Line != 0 || a.EndLine != 0 || a.Side != "" || a.Session != "" || a.EventID != "" {
			return Action{}, errors.New("an answer requires only its recipient identity and text")
		}
		if a.QuestionID == "" {
			return Action{}, errors.New("invalid user question context")
		}
	} else if message && a.TaskID == "" {
		// A message to the CEO goes to whichever CEO runs when it is
		// delivered, so it names none.
		if a.Generation != "" || a.File != "" || a.Head != "" || a.Revision != "" || a.DiffID != "" || a.Line != 0 || a.EndLine != 0 || a.Side != "" || a.Session != "" || a.EventID != "" || a.QuestionID != "" || a.ReviewID != "" {
			return Action{}, errors.New("a message to the CEO carries only its text")
		}
	} else if message {
		// A message goes to its task's goblin whichever session runs when it
		// is delivered, and to a queued task's once its Start brings one up.
		if a.File != "" || a.Head != "" || a.Revision != "" || a.DiffID != "" || a.Line != 0 || a.EndLine != 0 || a.Side != "" || a.Session != "" || a.EventID != "" || a.QuestionID != "" || a.ReviewID != "" {
			return Action{}, errors.New("a message to a goblin carries only its task and text")
		}
		meta, err := state.ReadTaskMeta(s.Home.State, a.TaskID)
		if errors.Is(err, os.ErrNotExist) {
			if _, queuedErr := fleet.ReadQueuedTask(s.Home, a.TaskID); queuedErr != nil {
				return Action{}, errors.Join(err, queuedErr)
			}
		} else if err != nil {
			return Action{}, err
		}
		a.Generation = meta.SpawnGen
	} else {
		meta, err := state.ReadTaskMeta(s.Home.State, a.TaskID)
		if err != nil {
			return Action{}, err
		}
		if a.Generation != "" && a.Generation != meta.SpawnGen {
			return Action{}, errors.New("task restarted or was replaced; refresh the board")
		}
		a.Generation = meta.SpawnGen
	}
	if answer {
		if err := s.questionAnswer(a); err != nil {
			return Action{}, err
		}
	}
	isSame := false
	if change {
		replaces, isChosen, err := s.questionChange(a)
		if err != nil {
			return Action{}, err
		}
		a.Replaces, isSame = replaces, isChosen
	}
	if a.Kind == "review" && a.CEOIdentity == "" {
		return Action{}, errors.New("A review needs a verified CEO recipient. No review was queued.")
	}
	if a.Kind == "ceo_answer" {
		file, err := openPrimary(filepath.Join(s.Home.State, "primary.json"))
		if err != nil {
			return Action{}, errNotRegistered
		}
		_, identity, err := decodePrimary(file)
		_ = file.Close()
		if err != nil || identity != a.Generation {
			return Action{}, errors.New("the primary CEO changed; refresh before sending")
		}
	}
	if len(s.db.Actions) >= maxActions {
		remove := slices.IndexFunc(s.db.Actions, isClosedHistory)
		if remove < 0 {
			return Action{}, errors.New("action queue is full; resolve pending actions")
		}
		delete(s.deferredUntil, s.db.Actions[remove].ID)
		s.db.Actions = slices.Delete(s.db.Actions, remove, remove+1)
	}
	a.Status = "queued"
	a.CreatedAt = time.Now().UTC()
	a.UpdatedAt = a.CreatedAt
	// His words to the CEO wait out their undo window on the board, which
	// Send now skips. His words to a goblin wait only for the board to try
	// them, and Send now pressed before it has is kept for that try rather
	// than refused as words that "cannot be typed into its session now"
	// (#1915).
	a.CanSendNow = message && !isHarnessCommand(a.Text)
	// The answer already chosen sends nothing, but is kept, so a retry of the
	// same request finds it done.
	if isSame {
		a.Status, a.Message = "succeeded", "That is already the answer, so nothing was sent."
	}
	s.db.Actions = append(s.db.Actions, a)
	if message {
		// The message reads at once what the first one queued for its session
		// waits on, as a try gives those behind it. A command alone has no
		// Send now until a try finds whether its harness can run it at once,
		// and one behind a message he may send now with no reason against it
		// has Send now too, as his words to the CEO in their undo window do,
		// its press being the try that finds it (#2759). Those queued before
		// it keep what their last try gave them, a held command's Send now
		// with it (#1915).
		held := s.db.Actions[slices.IndexFunc(s.db.Actions, func(queued Action) bool {
			return queued.Kind == "message" && queued.TaskID == a.TaskID && queued.Status == "queued"
		})]
		added := &s.db.Actions[len(s.db.Actions)-1]
		added.Message, added.CanSendNow, added.SendNowWhy = held.Message, held.CanSendNow, held.SendNowWhy
		added.holdCommand(held.SendNowWhy == "")
	}
	if answer {
		for i := range s.db.Questions {
			if s.db.Questions[i].ID == a.QuestionID {
				s.db.Questions[i].AnswerID, s.db.Questions[i].Status = a.ID, "queued"
				s.db.Questions[i].Answer, s.db.Questions[i].AnswerKind = a.Text, a.AnswerKind
				s.closeFollowUps(s.db.Questions[i], "overlord", a.CreatedAt)
			}
		}
	}
	// His change is the answer from the moment he makes it, on every board,
	// while it goes on its way.
	if change && !isSame {
		if i := slices.IndexFunc(s.db.Questions, func(q Question) bool { return q.ID == a.QuestionID }); i >= 0 {
			q, at := &s.db.Questions[i], a.CreatedAt
			q.ChangeID, q.ReplacedAnswer = a.ID, a.Replaces
			q.Answer, q.AnswerKind, q.AnsweredOption = a.Text, a.AnswerKind, ""
			if a.AnswerKind == "option" {
				q.AnsweredOption = a.Text
			}
			q.AnsweredBy, q.AnsweredAt, q.AnsweredAway, q.AnsweredByDefault, q.AnsweredRuling, q.AnsweredIn, q.Message = "overlord", &at, false, false, "", "", "You changed the answer."
			s.recordRuling(*q, wake.AnsweredByOverlord, at)
		}
	}
	return a, nil
}

// queueItemAction admits the Overlord answering or clearing one Command
// Center item: an open shipped card, which Got it closes, an open review, or a question that closed without an answer
// or still waits on him, which the clear dismisses. A pending question whose
// answer is on its way cannot be cleared, and a clear carries no text. An
// answer and a clear close their item here, under the
// store lock, so every board shows it closed at once; the action that runs
// later only delivers the answer or tells the asker of the clear.
func (s *Store) queueItemAction(a Action) (Action, error) {
	answer := a.Kind == "review_answer" || a.Kind == "run_answer"
	runAction := a.Kind == "run" || a.Kind == "run_stop" || a.Kind == "run_skip" || a.Kind == "run_answer"
	if a.Generation == "" || answer && strings.TrimSpace(a.Text) == "" || !answer && a.Text != "" || a.TaskID != "" || a.File != "" || a.Head != "" || a.Revision != "" || a.DiffID != "" || a.Line != 0 || a.EndLine != 0 || a.Side != "" || a.Session != "" || a.EventID != "" || (a.Kind == "question_clear") != (a.QuestionID != "") || (a.Kind == "review_answer" || a.Kind == "review_clear") != (a.ReviewID != "") || runAction != (a.RunID != "") || (a.Kind == "shipped_clear") != (a.ShippedID != "") {
		return Action{}, errors.New("an item action names only its item, that item's identity and, for an answer, its text")
	}
	review := -1
	if a.ReviewID != "" {
		review = slices.IndexFunc(s.db.Reviews, func(r Review) bool { return r.ID == a.ReviewID && r.Identity == a.Generation && r.State == "open" })
		if review < 0 {
			return Action{}, errors.New("that review is not open; refresh the board")
		}
	}
	card := -1
	if a.Kind == "shipped_clear" {
		card = slices.IndexFunc(s.db.Shipped, func(c Shipped) bool { return c.ID == a.ShippedID && c.Identity == a.Generation && c.State == "open" })
		if card < 0 {
			return Action{}, errors.New("that shipped card is not open; refresh the board")
		}
	}
	question := -1
	if a.Kind == "question_clear" {
		question = slices.IndexFunc(s.db.Questions, func(q Question) bool {
			return q.ID == a.QuestionID && q.Identity == a.Generation && (q.Status == "superseded" || q.Status == "failed" || q.Status == "pending" && q.AnswerID == "")
		})
		if question < 0 {
			return Action{}, errors.New("only a question waiting on you or closed without an answer can be cleared; refresh the board")
		}
	}
	// Stop names a command running in its terminal; the action that runs
	// later ends it.
	if a.Kind == "run_stop" && !slices.ContainsFunc(s.db.Runs, func(r Run) bool {
		return r.ID == a.RunID && r.Identity == a.Generation && r.State == "running" && r.Terminal
	}) {
		return Action{}, errors.New("that command is not running on its card; refresh the board")
	}
	// A run item runs once: the action claims it here, under the store lock.
	run := -1
	if a.Kind == "run" {
		run = slices.IndexFunc(s.db.Runs, func(r Run) bool { return r.ID == a.RunID && r.Identity == a.Generation })
		switch {
		case run < 0:
			return Action{}, errors.New("that run item is not on the board; refresh the board")
		case s.db.Runs[run].State == "expired" || s.db.Runs[run].State == "ready" && s.db.Runs[run].Update == nil && !time.Now().Before(s.db.Runs[run].ExpiresAt):
			return Action{}, errors.New("that run item expired; running it again needs a new item from the CEO")
		case s.db.Runs[run].CEOUnwoken != 0:
			return Action{}, errors.New("that item restarts the CEO with Restart the CEO; it runs no command")
		case s.db.Runs[run].CEOStopped:
			return Action{}, errors.New("that item reopens the CEO with Reopen the CEO; it runs no command")
		case s.db.Runs[run].State == "withdrawn":
			return Action{}, errors.New("the CEO withdrew that run item: " + s.db.Runs[run].Reason)
		case s.db.Runs[run].State != "ready":
			return Action{}, errors.New("that run item already ran; running it again needs a new item from the CEO")
		}
	}
	// Skip and Other close a ready command nobody ran, here under the store
	// lock, in place of running it; the action that runs later tells its
	// asker.
	declined := -1
	if a.Kind == "run_skip" || a.Kind == "run_answer" {
		declined = slices.IndexFunc(s.db.Runs, func(r Run) bool { return r.ID == a.RunID && r.Identity == a.Generation })
		switch {
		case declined < 0:
			return Action{}, errors.New("that run item is not on the board; refresh the board")
		case s.db.Runs[declined].Update != nil || s.db.Runs[declined].CEOUnwoken != 0 || s.db.Runs[declined].CEOStopped || s.db.Runs[declined].CredentialRequest != "" || s.db.Runs[declined].ConnectionProject != "" || s.db.Runs[declined].RemoteFix != "" || s.db.Runs[declined].ForMachine != "" || s.db.Runs[declined].Billing != nil:
			return Action{}, errors.New("that item is the board's own, not a command someone asked you to run")
		case s.db.Runs[declined].State != "ready" || !time.Now().Before(s.db.Runs[declined].ExpiresAt):
			return Action{}, errors.New("that run item is no longer waiting on you; refresh the board")
		}
	}
	if len(s.db.Actions) >= maxActions {
		remove := slices.IndexFunc(s.db.Actions, isClosedHistory)
		if remove < 0 {
			return Action{}, errors.New("action queue is full; resolve pending actions")
		}
		s.db.Actions = slices.Delete(s.db.Actions, remove, remove+1)
	}
	a.Status = "queued"
	a.CreatedAt = time.Now().UTC()
	a.UpdatedAt = a.CreatedAt
	switch {
	case question >= 0:
		a.Dismissed = s.clearQuestion(question)
	case a.Kind == "review_clear":
		s.clearReview(review, clearedFromTheCommandCenter, a.CreatedAt)
	case card >= 0:
		seen := a.CreatedAt
		s.db.Shipped[card].State, s.db.Shipped[card].SeenAt, s.db.Shipped[card].UpdatedAt = "seen", &seen, seen
	}
	s.db.Actions = append(s.db.Actions, a)
	if a.Kind == "review_answer" {
		r := &s.db.Reviews[review]
		r.State, r.Answer, r.AnswerID, r.Delivered, r.UpdatedAt = "answered", a.Text, a.ID, false, a.CreatedAt
	}
	if declined >= 0 {
		closed := a.CreatedAt
		r := &s.db.Runs[declined]
		r.State, r.Reason, r.RunAction, r.FinishedAt = "withdrawn", "The Overlord skipped it from the Command Center.", a.ID, &closed
		if a.Kind == "run_answer" {
			r.Reason = "The Overlord answered instead: " + bounded(a.Text, 1800)
		}
	}
	if run >= 0 {
		ran := a.CreatedAt
		r := &s.db.Runs[run]
		r.State, r.RunAction, r.RanAt = "running", a.ID, &ran
	}
	return a, nil
}

// ProcessOne commits intent before executing it. Only read-only evaluation is
// safe to replay after a crash; external deliveries have uncertain outcomes.
func (s *Store) ProcessOne(ctx context.Context, execute func(context.Context, Action) (Evaluation, error)) error {
	// The follow and the pick share one read of the CEO, so a delivery that
	// waited for it is never sent addressed to the registration before.
	identity, live := s.liveCEO()
	s.mu.Lock()
	if live {
		if err := s.follow(identity); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	i := s.nextQueued(live)
	if i < 0 {
		s.mu.Unlock()
		return nil
	}
	a := s.db.Actions[i]
	if a.EventID != "" && s.db.Sessions[a.Session].LastEventID != a.EventID {
		s.db.Actions[i].Status, s.db.Actions[i].UpdatedAt = "succeeded", time.Now().UTC()
		s.db.Actions[i].Message = "Superseded by newer session activity"
		err := s.save()
		s.mu.Unlock()
		return err
	}
	// The answers to the CEO's questions that wait with this one go with it,
	// as one message in the order he gave them, whatever kept each queued.
	// They are typed once, so they share one outcome.
	together := []int{i}
	if answers, _ := s.answersTogether(); slices.Contains(answers, i) {
		together = answers
		a = s.db.Actions[together[0]]
		for _, j := range together[1:] {
			a.With = append(a.With, s.db.Actions[j])
		}
	}
	started := time.Now().UTC()
	ran := make([]string, len(together))
	for n, j := range together {
		s.db.Actions[j].Status, s.db.Actions[j].UpdatedAt = "running", started
		ran[n] = s.db.Actions[j].ID
	}
	if err := s.save(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.trying = append(s.trying, ran...)
	s.mu.Unlock()
	result, runErr := execute(ctx, a)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trying = slices.DeleteFunc(s.trying, func(id string) bool { return slices.Contains(ran, id) })
	for _, id := range ran {
		// Queue append/retention can move indices while the action is running.
		i = slices.IndexFunc(s.db.Actions, func(current Action) bool { return current.ID == id })
		if i < 0 {
			return errors.New("running action disappeared")
		}
		completed := &s.db.Actions[i]
		a := *completed
		// One markTyped recorded as typed was settled while its delivery
		// still waited to see it taken, and that outcome stands.
		if a.Status != "running" {
			continue
		}
		completed.UpdatedAt = time.Now().UTC()
		if errors.Is(runErr, ErrDeferred) {
			completed.Status = "queued"
			completed.Message = bounded(runErr.Error(), 1200)
			if result.Reason != "" {
				completed.Message = bounded(result.Reason, 1200)
			}
			completed.CanSendNow, completed.SendNowWhy = result.CanSendNow, result.SendNowWhy
			// His messages behind a line goblins send typed that the board
			// types again wait on it as they wait on one of his (#3337).
			if a.Kind == "message" || a.Kind == "send" {
				s.waitBehind(i, result.CommandSendsNow)
				// A Send now of a command is one try, spent by the try it
				// reaches: one that could not run it says so, and no later turn
				// is interrupted for it (#1915).
				if a.IsSentNow && isHarnessCommand(a.Text) {
					completed.IsSentNow, completed.IsSendNowSpent = false, true
				}
				completed.holdCommand(result.CommandSendsNow)
			}
			if s.deferredUntil == nil {
				s.deferredUntil = make(map[string]time.Time)
			}
			s.deferredUntil[a.ID] = completed.UpdatedAt.Add(time.Second)
			continue
		}
		delete(s.deferredUntil, a.ID)
		// A try that is not held takes the command out of the queue, which ends
		// what a spent Send now said of it (#1915).
		completed.CanSendNow, completed.SendNowWhy, completed.IsSendNowSpent = false, "", false
		// What markTyped recorded as the submit key went gives way to how the
		// delivery ended.
		completed.Awaiting = nil
		if runErr != nil {
			completed.Status = "failed"
			// A delivery whose words were taken back unsent reached nobody;
			// any other that ended in doubt may have arrived.
			if a.Kind != "evaluate" && !errors.Is(runErr, ErrRejected) && !errors.Is(runErr, ErrNotSent) {
				completed.Status = "uncertain"
			}
			completed.Message = bounded(runErr.Error(), 1200)
			completed.LeftTyped = result.LeftTyped
			// A message whose submit key went before its delivery failed may
			// have been taken after all, as one whose screen could no longer be
			// read on a loaded machine was, so it is watched for that as one
			// typed and submitted is (#2541).
			if result.Awaiting != nil && a.Kind == "message" && completed.Status == "uncertain" {
				awaiting := *result.Awaiting
				if awaiting.QuietSince.IsZero() {
					awaiting.QuietSince = awaiting.Since
				}
				completed.Awaiting = &awaiting
			}
			if a.Kind == "evaluate" && (a.EventID == "" || s.db.Sessions[a.Session].LastEventID == a.EventID) {
				prior := s.db.Tasks[a.TaskID]
				base := ""
				if prior.Generation == a.Generation {
					base = prior.Base
				}
				s.db.Tasks[a.TaskID] = Evaluation{Phase: "unavailable", Reason: completed.Message, Base: base, Generation: a.Generation, At: completed.UpdatedAt}
			}
		} else if result.Awaiting != nil {
			// Typed and submitted, and its harness has yet to report taking it:
			// it stays on its way until settleDeliveries hears.
			awaiting := *result.Awaiting
			if awaiting.QuietSince.IsZero() {
				awaiting.QuietSince = awaiting.Since
			}
			completed.Awaiting, completed.Message = &awaiting, result.Reason
		} else {
			completed.Status = "succeeded"
			completed.Message = result.Reason
			if a.Kind == "evaluate" && (a.EventID == "" || s.db.Sessions[a.Session].LastEventID == a.EventID) {
				result.At = time.Now().UTC()
				result.Generation = a.Generation
				s.db.Tasks[a.TaskID] = result
			}
		}
	}
	s.updateQuestionOutcomes()
	if err := s.save(); err != nil {
		return err
	}
	if errors.Is(runErr, ErrDeferred) {
		return runErr
	}
	return nil
}

func (s *Store) updateQuestionOutcomes() {
	for i := range s.db.Questions {
		if s.db.Questions[i].Status == "cleared" {
			continue
		}
		q := &s.db.Questions[i]
		for _, a := range s.db.Actions {
			if (a.Kind == "ceo_answer" || a.Kind == "goblin_answer") && a.ID == q.AnswerID {
				q.Status = a.Status
				// A change he made since is the answer, whenever the first one
				// arrives.
				if q.ChangeID != "" {
					continue
				}
				q.Message = a.Message
				if a.Status == "succeeded" {
					// A board answer is the Overlord's; an answer the CEO gave over
					// the pipe records its own attribution, which stays.
					if q.AnsweredBy == "" {
						at := a.UpdatedAt
						q.AnsweredBy, q.AnsweredAt = "overlord", &at
					}
					if a.AnswerKind != "other" && slices.Contains(q.Options, a.Text) {
						q.AnsweredOption = a.Text
					}
				}
			}
		}
		// Once his change has reached whoever acts on it, the question reads
		// answered, whatever became of the answer before it.
		if change := slices.IndexFunc(s.db.Actions, func(a Action) bool { return a.Kind == "answer_change" && a.ID == q.ChangeID }); change >= 0 && (s.db.Actions[change].Status == "succeeded" || s.db.Actions[change].Awaiting != nil) {
			q.Status = "succeeded"
		}
	}
}

// deferralLimit is how long an event waits in the native inbox for the
// evidence it was deferred for. One that waits longer waits for what does
// not come, such as the record of a task that was retired or never existed,
// or the start of a session whose start was lost, and leaves the inbox: on
// 2026-10-27 such events had filled it to its 4,096 bound, so the hooks of
// every goblin found it full and their events were lost.
const deferralLimit = time.Hour

// unknownTaskGrace is how long an event of a task with no record, which the
// store never tracked, waits for that record before it leaves the inbox: a
// task's record is written before its terminal starts, so only a process
// that carries a goblin's variables without being one, as a gate daemon's
// review sessions did, spools such events, 3,510 of them on 2026-10-27.
const unknownTaskGrace = 2 * time.Minute

// errAwaitsEvidence is ErrDeferred for evidence of the event itself, its
// task's record, its worktree or its session's start, which may never come
// and so is waited for only until deferralLimit; an event deferred for room
// the store's bounds have not got waits however long that takes.
var errAwaitsEvidence = fmt.Errorf("%w", ErrDeferred)

// errUnknownTask marks a deferral that waits for a task the fleet never
// knew, which leaves the inbox once unknownTaskGrace has passed.
var errUnknownTask = errors.New("the fleet never knew its task")

// setAsideIssue is the part of the one issue line that counts the native
// events set aside for evidence that does not come, by which each intake
// pass finds that line to update rather than add another.
const setAsideIssue = " native events that waited for evidence that does not come, the latest because "

// inboxFilling is how many events in the native inbox wake the CEO, a
// quarter short of the bound at which every goblin's hook fails.
const inboxFilling = nativehook.MaxQueuedEvents * 3 / 4

// inboxEvent is an inbox event as an intake read it, with the size and
// write time its file had then.
type inboxEvent struct {
	size    int64
	written time.Time
	event   nativehook.Event
	err     error
}

// Ingest accepts the events waiting in the native inbox and returns each it
// accepted for the first time, in the order it accepted them, also when it
// stops short with an error: they have left the inbox. Events that waited
// for evidence past deferralLimit, or for a task the fleet never knew, leave
// it too, and one issue line counts them.
func (s *Store) Ingest() ([]nativehook.Event, error) {
	entries, err := os.ReadDir(nativehook.SpoolDir(s.Home.State))
	if err != nil {
		return nil, recoverNativeInbox(s.Home.State, err)
	}
	type record struct {
		path  string
		event nativehook.Event
		err   error
	}
	records := []record{}
	read := map[string]inboxEvent{}
	// Concurrent hook writers can briefly exceed the admission bound. Rotate
	// a bounded read window rather than wedging or discarding deferred events.
	start := sort.Search(len(entries), func(i int) bool { return entries[i].Name() > s.inboxCursor })
	for offset := 0; offset < len(entries); offset++ {
		entry := entries[(start+offset)%len(entries)]
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".event.json") {
			continue
		}
		if len(records) >= nativehook.MaxQueuedEvents {
			break
		}
		s.inboxCursor = entry.Name()
		r := record{path: filepath.Join(nativehook.SpoolDir(s.Home.State), entry.Name())}
		info, statErr := entry.Info()
		if statErr != nil {
			return nil, statErr
		}
		if known, ok := s.inboxRead[entry.Name()]; ok && known.size == info.Size() && known.written.Equal(info.ModTime()) {
			r.event, r.err = known.event, known.err
		} else if info.Size() > nativehook.MaxEventBytes {
			r.err = errors.New("oversized event")
		} else {
			data, readErr := fsx.ReadFile(r.path)
			if errors.Is(readErr, os.ErrNotExist) {
				// It left the inbox after the listing, as the CEO moved the
				// inbox's events to a quarantine folder while an intake read
				// them (#1625): it is no longer the intake's to take.
				continue
			}
			if readErr != nil {
				return nil, readErr
			}
			r.err = json.Unmarshal(data, &r.event)
		}
		read[entry.Name()] = inboxEvent{size: info.Size(), written: info.ModTime(), event: r.event, err: r.err}
		records = append(records, r)
	}
	// Only events still in the inbox are kept, so the record of what was
	// read never outgrows the inbox.
	s.inboxRead = read
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].event.OccurredAt.Equal(records[j].event.OccurredAt) {
			return records[i].event.Kind == "started" && records[j].event.Kind != "started"
		}
		return records[i].event.OccurredAt.Before(records[j].event.OccurredAt)
	})
	consumed, dropped, dropReason := 0, 0, ""
	var accepted []nativehook.Event
	var stopErr error
	for _, r := range records {
		if consumed >= 256 {
			break
		}
		err := r.err
		isReplay := false
		if err == nil {
			s.mu.Lock()
			isReplay = slices.Contains(s.db.Seen, r.event.ID)
			s.mu.Unlock()
			err = s.Accept(r.event)
		}
		if errors.Is(err, ErrStorage) {
			stopErr = err
			break
		}
		if errors.Is(err, ErrDeferred) {
			if !errors.Is(err, errAwaitsEvidence) || !errors.Is(err, errUnknownTask) && time.Since(r.event.OccurredAt) < deferralLimit {
				continue
			}
			if err := os.Remove(r.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				stopErr = err
				break
			}
			dropped, dropReason = dropped+1, err.Error()
			consumed++
			continue
		}
		if err == nil && !isReplay {
			accepted = append(accepted, r.event)
		}
		if err != nil {
			// Quarantine stores bounded diagnostics only, not raw potentially
			// secret input. A malformed event cannot wedge the entire fleet.
			s.mu.Lock()
			s.db.Issues = append(s.db.Issues, time.Now().UTC().Format(time.RFC3339)+" "+bounded(err.Error(), 300))
			if len(s.db.Issues) > 20 {
				s.db.Issues = s.db.Issues[len(s.db.Issues)-20:]
			}
			saveErr := s.save()
			s.mu.Unlock()
			if saveErr != nil {
				stopErr = saveErr
				break
			}
		}
		if err := os.Remove(r.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			stopErr = err
			break
		}
		consumed++
	}
	if dropped > 0 && !errors.Is(stopErr, ErrStorage) {
		s.mu.Lock()
		at := slices.IndexFunc(s.db.Issues, func(issue string) bool { return strings.Contains(issue, setAsideIssue) })
		if at < 0 {
			at = len(s.db.Issues)
			s.db.Issues = append(s.db.Issues, "")
		} else {
			earlier := 0
			if _, err := fmt.Sscanf(s.db.Issues[at], "%s set aside %d", new(string), &earlier); err == nil {
				dropped += earlier
			}
		}
		s.db.Issues[at] = fmt.Sprintf("%s set aside %d%s%s", time.Now().UTC().Format(time.RFC3339), dropped, setAsideIssue, bounded(dropReason, 200))
		if len(s.db.Issues) > 20 {
			s.db.Issues = s.db.Issues[len(s.db.Issues)-20:]
		}
		stopErr = errors.Join(stopErr, s.save())
		s.mu.Unlock()
	}
	return accepted, stopErr
}

// wakeForAFillingInbox wakes the CEO once as the native inbox the last
// intake read passes inboxFilling, naming the tasks whose events fill it
// most, before every goblin's hook finds it full; it wakes again only after
// the inbox has drained to half.
func (s *Store) wakeForAFillingInbox() error {
	count := len(s.inboxRead)
	if count < inboxFilling {
		if count <= nativehook.MaxQueuedEvents/2 {
			s.inboxFillingWake, s.isInboxFilling = "", false
		}
		return nil
	}
	if s.isInboxFilling {
		return nil
	}
	if s.inboxFillingWake == "" {
		s.inboxFillingWake = "native-inbox/filling/" + time.Now().UTC().Format(time.RFC3339Nano)
	}
	byTask := map[string]int{}
	for _, read := range s.inboxRead {
		if read.err != nil {
			byTask["unreadable events"]++
		} else {
			byTask[cmp.Or(read.event.TaskID, "the CEO's sessions")]++
		}
	}
	tasks := slices.SortedFunc(maps.Keys(byTask), func(a, b string) int { return cmp.Or(byTask[b]-byTask[a], strings.Compare(a, b)) })
	var most []string
	for _, task := range tasks[:min(3, len(tasks))] {
		most = append(most, fmt.Sprintf("%s (%d)", bounded(task, 80), byTask[task]))
	}
	detail := fmt.Sprintf("native_inbox_filling: the native event inbox holds %d events, and at %d every goblin's hook fails and its events are lost. Most come from %s. Find what spools them and stop it; they wait in %s.", count, nativehook.MaxQueuedEvents, strings.Join(most, ", "), nativehook.SpoolDir(s.Home.State))
	if err := wake.AppendFirstAndPublish(s.Home.State, s.inboxFillingWake, "check", "native-inbox", detail); err != nil {
		return err
	}
	s.isInboxFilling = true
	return nil
}

// bounded is s cut to n bytes and marked "...", never inside a character.
func bounded(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "..."
}

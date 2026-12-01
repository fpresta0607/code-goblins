package supervisor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const (
	// repeatedCallsWakeAt is the failing call, made again unchanged with the
	// same error, that wakes the CEO: a goblin can rerun one failing command
	// until the stall timer fires, spending allowance meanwhile (#3045).
	repeatedCallsWakeAt = 3
	// repeatedCallsKept bounds the different calls a goblin's count keeps,
	// and repeatedCallsCounted the calls it remembers having counted, so a
	// goblin that runs for days costs a bounded count.
	repeatedCallsKept    = 64
	repeatedCallsCounted = 1024
	// repeatedCallWidth is how much of a call and of its error a wake quotes.
	repeatedCallWidth = 300
	// repeatedCallsPass bounds one reading of every goblin's calls.
	repeatedCallsPass = 10 * time.Second
)

// callStreak is how many times in a row one call failed with one error, and
// when the goblin last made it, by the order of its calls.
type callStreak struct {
	result string
	count  int
	last   int
}

// callWatch is one goblin generation's count of its failing calls, read on
// from where the last reading of its conversation stopped.
type callWatch struct {
	generation string
	path       string
	cursor     fleettree.MessageCursor
	isRead     bool
	counted    map[string]bool
	order      []string
	streaks    map[string]*callStreak
	calls      int
}

// repeatedCall is a call a goblin made repeatedCallsWakeAt times in a row
// with the same error, and the id of the last of them.
type repeatedCall struct {
	id, tool, call, result string
}

// count adds the settled calls of messages it has not counted yet, in the
// order the goblin made them, and returns each that has now failed the same
// way repeatedCallsWakeAt times in a row. A call is keyed by its tool and
// its arguments as the conversation reader reads them, and its error is
// compared with every run of digits taken as one, since a failing test run
// reports how long it took. A call that succeeded, was denied or was
// interrupted, or that failed with another error, starts its count again.
func (w *callWatch) count(messages []fleettree.Message) []repeatedCall {
	var repeated []repeatedCall
	for _, message := range messages {
		for _, block := range message.Blocks {
			if block.Kind != fleettree.BlockCall || block.CallID == "" || block.State == "" || block.State == fleettree.CallRunning || w.counted[block.CallID] {
				continue
			}
			w.remember(block.CallID)
			key := block.Tool + "\x00" + oneSpaced(block.Subject) + "\x00" + oneSpaced(block.Input)
			if block.State != fleettree.CallFailed {
				delete(w.streaks, key)
				continue
			}
			w.calls++
			result := digitRuns.ReplaceAllString(oneSpaced(block.Result), "0")
			streak := w.streaks[key]
			if streak == nil || streak.result != result {
				streak = &callStreak{result: result}
				w.streaks[key] = streak
			}
			streak.count++
			streak.last = w.calls
			if streak.count == repeatedCallsWakeAt {
				repeated = append(repeated, repeatedCall{id: block.CallID, tool: block.Tool, call: cmp.Or(block.Subject, block.Input), result: block.Result})
			}
			w.bound()
		}
	}
	return repeated
}

// remember notes a call counted, forgetting the oldest past
// repeatedCallsCounted: a call that old settled long before the newest page
// of its conversation.
func (w *callWatch) remember(id string) {
	w.counted[id] = true
	w.order = append(w.order, id)
	if len(w.order) > repeatedCallsCounted {
		delete(w.counted, w.order[0])
		w.order = w.order[1:]
	}
}

// bound drops the call the goblin made longest ago once more than
// repeatedCallsKept different calls are counted.
func (w *callWatch) bound() {
	for len(w.streaks) > repeatedCallsKept {
		oldest := ""
		for key, streak := range w.streaks {
			if oldest == "" || streak.last < w.streaks[oldest].last {
				oldest = key
			}
		}
		delete(w.streaks, oldest)
	}
}

// digitRuns are the numbers in an error, which a run of the same failing
// command changes each time: its time, a process id, a port.
var digitRuns = regexp.MustCompile(`[0-9]+`)

// oneSpaced is text with each run of whitespace one space.
func oneSpaced(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// checkRepeatedCalls reads the calls each live goblin made since the last
// reading, through the conversation reader the board reads through, and
// wakes the CEO once when a goblin made one call repeatedCallsWakeAt times in
// a row with the same error. The wake is the queue's notice of the goblin's
// generation and the last of those calls, so neither a reading again nor a
// restarted supervisor, which counts the newest page of the conversation
// anew, wakes the CEO twice for it. A paused goblin is not read, and a goblin
// whose conversation could not be read failingPasses readings in a row is
// an error.
func (s *Service) checkRepeatedCalls(ctx context.Context, watched *fleetWakes) error {
	tree := s.Options.Tree
	if tree == nil {
		return nil
	}
	pass, cancel := context.WithTimeout(ctx, repeatedCallsPass)
	defer cancel()
	stateDir := s.Store.Home.State
	if s.repeatedCalls == nil {
		s.repeatedCalls = map[string]*callWatch{}
	}
	var problems error
	live := map[string]bool{}
	failed := map[string]bool{}
	for _, meta := range liveTasks(stateDir) {
		if pass.Err() != nil {
			break
		}
		live[meta.ID] = true
		if record, err := state.ReadLifecycle(stateDir, meta.ID); err == nil && record.Generation == meta.SpawnGen && record.SuppressesMonitoring(stateDir) {
			continue
		}
		goblin := fleettree.Goblin{Meta: meta}
		if meta.Backend == "native" {
			if record, err := host.ReadRecord(stateDir, meta.ID); err == nil {
				goblin.HarnessPID, goblin.HarnessStarted = record.ChildPID, record.ChildStart
			}
		}
		path := tree.Conversation(pass, goblin)
		if path == "" {
			continue
		}
		watch := s.repeatedCalls[meta.ID]
		if watch == nil || watch.generation != meta.SpawnGen || watch.path != path {
			watch = &callWatch{generation: meta.SpawnGen, path: path, counted: map[string]bool{}, streaks: map[string]*callStreak{}}
			s.repeatedCalls[meta.ID] = watch
		}
		messages, err := readCallsSince(tree, watch)
		if err != nil {
			failed[meta.ID] = true
			problems = errors.Join(problems, watched.failing("repeated calls:"+meta.ID, fmt.Errorf("read the calls of %s: %w", meta.ID, err)))
			continue
		}
		for _, call := range watch.count(messages) {
			who := meta.ID
			if meta.GoblinName != "" {
				who = meta.GoblinName + " (" + meta.ID + ")"
			}
			detail := fmt.Sprintf("repeated_call: %s ran the same failing call %d times in a row: %s %s. Its error: %s", who, repeatedCallsWakeAt, call.tool, bounded(oneSpaced(call.call), repeatedCallWidth), bounded(oneSpaced(call.result), repeatedCallWidth))
			identity := "repeated-call:" + meta.ID + "@" + meta.SpawnGen + ":" + call.id
			problems = errors.Join(problems, wake.AppendFirstAndPublish(stateDir, identity, "check", meta.ID, detail))
		}
	}
	watched.stillFailing("repeated calls:", failed)
	maps.DeleteFunc(s.repeatedCalls, func(id string, _ *callWatch) bool { return !live[id] })
	return problems
}

// readCallsSince is the messages of watch's conversation that began or
// changed since its last reading: the newest page at its first, and again
// whenever the reader read the conversation anew, which the count's own
// memory of the calls it counted keeps from counting twice.
func readCallsSince(tree *fleettree.Reader, watch *callWatch) ([]fleettree.Message, error) {
	if watch.isRead {
		messages, _, cursor, isAnew, err := tree.MessagesSince(watch.path, watch.cursor)
		if err != nil {
			return nil, err
		}
		if !isAnew {
			watch.cursor = cursor
			return messages, nil
		}
	}
	page, cursor, err := tree.MessagePage(watch.path, -1)
	if err != nil {
		return nil, err
	}
	watch.cursor, watch.isRead = cursor, true
	return page.Messages, nil
}

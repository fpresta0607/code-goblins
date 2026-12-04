package supervisor

import (
	"errors"
	"slices"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
)

// A session's phase is what its harness last reported, and Claude Code runs no
// hook for a turn a usage limit or a failed request ends, nor for one the
// Overlord interrupts: on 2026-11-10 the CEO's phase stayed active for hours
// after two usage-limit replies (#2298). Its conversation says where such a
// turn ended, so the supervisor reads the end there and records it as the
// phase the harness would have reported, which the session's stream, the
// snapshot and every check of whether a session is in a turn then read alike.

// turnEnding is where a session's conversation says its newest turn ended
// where its harness reported no end: an interrupt, or a reply the harness
// wrote itself, after the turn's prompt and newer than the session's last
// report. Work the session reported after either went on past it, so that
// report stands.
func turnEnding(node Session, messages []fleettree.Message) (fleettree.Message, bool) {
	prompt := fleettree.TurnPrompt(messages)
	at := slices.IndexFunc(messages, func(message fleettree.Message) bool {
		return (message.Kind == fleettree.MessageInterrupt || message.IsHarnessReply()) && message.Seq > prompt.Seq && node.UpdatedAt.Before(message.At)
	})
	if at < 0 {
		return fleettree.Message{}, false
	}
	return messages[at], true
}

// endTurn records the end of session key's turn that its conversation's
// messages show and no hook reported (turnEnding), as the phase its harness
// reports for such an end, interrupted or settled, at the time the end was
// written. Only a session in a turn, active or started, has one to end.
func (s *Store) endTurn(key string, messages []fleettree.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	node, ok := s.db.Sessions[key]
	if !ok || node.Phase != "active" && node.Phase != "started" {
		return nil
	}
	ending, isEnded := turnEnding(node, messages)
	if !isEnded {
		return nil
	}
	node.Phase, node.Source, node.UpdatedAt = "settled", "", ending.At
	if ending.Kind == fleettree.MessageInterrupt {
		node.Phase = "interrupted"
	}
	s.db.Sessions[key] = node
	return s.save()
}

// endUnreportedTurns ends each turn a session's conversation shows ended where
// its harness reported no end (Store.endTurn), for each goblin and CEO session
// in a turn whose conversation the board reads, so a session no view streams
// is corrected as well, once a recovery cycle.
func (s *Service) endUnreportedTurns() error {
	if s.Options.Tree == nil {
		return nil
	}
	d := s.Store.Snapshot()
	var errs error
	for key, node := range d.Sessions {
		if node.Phase != "active" && node.Phase != "started" || !messagesHarness(node.Harness) {
			continue
		}
		// A conversation written nothing since the session's last report holds
		// no end after it, so only those written since are read as messages.
		path := s.conversationOf(d, node)
		if path == "" || !fleettree.WrittenAt(path).After(node.UpdatedAt) {
			continue
		}
		page, _, err := s.Options.Tree.MessagePage(path, -1)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		errs = errors.Join(errs, s.Store.endTurn(key, page.Messages))
	}
	return errs
}

// conversationOf is where the harness keeps node's conversation, as the board's
// message view locates it: a goblin's in its task's worktree while it is the
// task's session of its current generation, the CEO's in the fleet's home, and
// none for a session the board reads no conversation of.
func (s *Service) conversationOf(d Database, node Session) string {
	home := s.Options.Tree.Home
	switch node.Role {
	case "goblin":
		meta, err := s.taskMeta(node.TaskID)
		if err != nil || d.TaskSessions[node.TaskID] != node.ID || meta.SpawnGen != node.Generation || meta.Backend != "native" {
			return ""
		}
		return fleettree.HeldTranscript(home, node.Harness, meta.Worktree, node.NativeID)
	case "ceo":
		if fleettree.HoldsTranscript(home, node.Harness, s.Store.Home.Root, node.NativeID) {
			return fleettree.HeldTranscript(home, node.Harness, s.Store.Home.Root, node.NativeID)
		}
	}
	return ""
}

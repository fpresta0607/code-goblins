package supervisor

import (
	"errors"
	"slices"

	"github.com/fpresta0607/code-goblins/internal/wake"
)

// askedChange is a Start or a Resume the Overlord clicked. One goblin starts
// or resumes at a time, and only with memory and disk to spare, so a click
// that comes while another runs, or while either is short, waits its turn
// rather than being refused: one click starts or resumes a goblin. resume is
// what a Resume's click named, and bringBack what a Bring back's named,
// which resumes the goblin with the cloud's work; a Start's are nil.
type askedChange struct {
	task      string
	resume    *lifecycleRequest
	bringBack *cloudWorkRequest
}

// isResume says the change resumes its goblin rather than starting it.
func (change askedChange) isResume() bool {
	return change.resume != nil || change.bringBack != nil
}

// launching names the goblin that starts or resumes now, or is empty. The
// caller holds s.starts.
func (s *Service) launching() string {
	if s.starting != "" {
		return s.starting
	}
	for task, action := range s.changing {
		if action == "resume" {
			return task
		}
	}
	return ""
}

// markChanging says action of task is under way. It makes s.changing and
// s.changeErrors together, since whatever ends a change writes its failure to
// s.changeErrors. The caller holds s.starts.
func (s *Service) markChanging(task, action string) {
	if s.changing == nil {
		s.changing = map[string]string{}
	}
	if s.changeErrors == nil {
		s.changeErrors = map[string]taskChangeError{}
	}
	s.changing[task] = action
}

// isAsked says a Start or Resume the Overlord clicked on task waits its turn.
// The caller holds s.starts.
func (s *Service) isAsked(task string) bool {
	return slices.ContainsFunc(s.asked, func(change askedChange) bool { return change.task == task })
}

// ask files a Start or a Resume to run in its turn, then runs whatever's turn
// has come. A click on a task that starts, resumes or waits its turn already
// changes nothing.
func (s *Service) ask(change askedChange) {
	s.starts.Lock()
	if s.starting != change.task && s.changing[change.task] != "resume" && !s.isAsked(change.task) {
		s.asked = append(s.asked, change)
	}
	s.starts.Unlock()
	s.notify()
	s.runAsked()
}

// withdraw takes back a Start or Resume of task that still waits its turn,
// as a Pause, Stop or Remove clicked after it does.
func (s *Service) withdraw(task string) {
	s.starts.Lock()
	s.asked = slices.DeleteFunc(s.asked, func(change askedChange) bool { return change.task == task })
	s.starts.Unlock()
}

// runAsked runs, oldest first, each Start and Resume the Overlord clicked
// whose turn has come: nothing else starts or resumes, the fleet is not
// stopping for the PC's restart, and memory and disk allow. It stops at the
// first that must wait. One that no longer applies, such as a goblin the CEO
// resumed meanwhile, is dropped, and one that fails goes to the CEO, as every
// failure does. One loop runs them at a time, and a call while it runs has it
// look once more, so the loop that ran a change takes it off the queue before
// any other loop sees it: a resume that ended at once called this while its
// own click still waited, and goblins resumed the goblin twice (CI run
// 37884316186).
func (s *Service) runAsked() {
	s.starts.Lock()
	if s.isAskedRunning {
		s.isAskedAgain = true
		s.starts.Unlock()
		return
	}
	s.isAskedRunning = true
	s.starts.Unlock()
	for {
		s.starts.Lock()
		s.isAskedAgain = false
		if len(s.asked) == 0 || s.launching() != "" || s.isStoppingFleet() {
			s.isAskedRunning = false
			s.starts.Unlock()
			return
		}
		next := s.asked[0]
		s.starts.Unlock()
		var err error
		switch {
		case next.bringBack != nil:
			err = s.bringBack(*next.bringBack)
		case next.resume != nil:
			err = s.changeTask(*next.resume)
		default:
			err = s.startQueued(next.task, true, "")
		}
		var started StartRefusal
		var changed taskRefusal
		isStartRefusal, isChangeRefusal := errors.As(err, &started), errors.As(err, &changed)
		if isStartRefusal && started.Passing || isChangeRefusal && changed.isPassing {
			s.starts.Lock()
			isAgain := s.isAskedAgain
			s.isAskedRunning = isAgain
			s.starts.Unlock()
			if isAgain {
				continue
			}
			return
		}
		s.starts.Lock()
		s.asked = slices.DeleteFunc(s.asked, func(change askedChange) bool { return change.task == next.task })
		if err != nil && !started.Held && !isChangeRefusal && !next.isResume() {
			if s.startErrors == nil {
				s.startErrors = map[string]string{}
			}
			s.startErrors[next.task] = err.Error()
			delete(s.startRetries, next.task)
		}
		s.starts.Unlock()
		if err != nil && !started.Held && !isChangeRefusal {
			verb := "start failed: "
			if next.bringBack != nil {
				verb = "Bring back failed: "
			} else if next.resume != nil {
				verb = "resume failed: "
			}
			s.tellCEOOfFailure(next.task, verb+err.Error())
		}
		s.notify()
	}
}

// tellCEOOfFailure gives the CEO a start or change that failed on the board,
// as a notify keyed by its task, which is no question.
func (s *Service) tellCEOOfFailure(task, detail string) {
	if _, err := wake.Append(s.Store.Home.State, "notify", task, bounded(detail, 1500)); err != nil {
		s.publish(err)
	} else if _, err := wake.PublishEpisode(s.Store.Home.State); err != nil {
		s.publish(err)
	}
}

package supervisor

import (
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// heldResumeWakeAfter is how long a paused goblin whose pause condition
// cleared may stay paused before the CEO is told why. A hold such as another
// goblin's resume in flight clears long before. On 2026-11-27 three goblins
// paused until their pull requests merged stayed paused after a merge train
// landed them, and nothing said so (#2926).
const heldResumeWakeAfter = 5 * time.Minute

// heldResume is a paused goblin whose pause condition cleared at a reading
// that did not resume it, and why it did not.
type heldResume struct {
	id, operation, waited, why string
}

// heldResumeSince is when a held resume was first found held, and whether the
// CEO was told of it.
type heldResumeSince struct {
	Since  time.Time `json:"since"`
	IsTold bool      `json:"is_told,omitempty"`
}

func newHeldResume(paused state.Lifecycle, why string) heldResume {
	waited := "its " + paused.Pause.Reason + " pause"
	if paused.Pause.Until != "" {
		waited = "its pause until " + paused.Pause.Until
	}
	return heldResume{id: paused.ID, operation: paused.Operation, waited: waited, why: why}
}

// wakeWhenResumeHeld remembers when each held resume was first found held,
// forgets each one this reading does not hold, and tells the CEO once, as
// idle, of each that stayed held heldResumeWakeAfter. The wake is published
// once per pause operation, so a hold that clears and comes back says nothing
// again.
func (s *Service) wakeWhenResumeHeld(w *fleetWakes, held []heldResume, now time.Time) error {
	keys := map[string]bool{}
	var failure error
	for _, resume := range held {
		key := resume.id + "/" + resume.operation
		keys[key] = true
		since, isKnown := w.HeldResumes[key]
		if !isKnown {
			since = heldResumeSince{Since: now}
		}
		if !since.IsTold && now.Sub(since.Since) >= heldResumeWakeAfter {
			detail := fmt.Sprintf("%s is still paused though %s has cleared. The scheduler has held its resume back for %d minutes because %s. Next: if the hold should not apply, resume it with goblins resume %s. Otherwise it resumes by itself once the hold ends.",
				resume.id, resume.waited, int(now.Sub(since.Since)/time.Minute), resume.why, resume.id)
			if err := wake.AppendFirstAndPublish(s.Store.Home.State, "resume-held/"+key, "idle", resume.id, detail); err != nil {
				failure = errors.Join(failure, err)
			} else {
				since.IsTold = true
			}
		}
		if w.HeldResumes == nil {
			w.HeldResumes = map[string]heldResumeSince{}
		}
		w.HeldResumes[key] = since
	}
	maps.DeleteFunc(w.HeldResumes, func(key string, _ heldResumeSince) bool { return !keys[key] })
	return failure
}

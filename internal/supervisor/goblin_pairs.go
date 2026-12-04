package supervisor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/decide"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/overlap"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/tickets"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

const (
	// maxPairFiles is how many files a wake or a note names, then how many more.
	maxPairFiles = 10
	// maxNoteLength is the most characters a note to a goblin holds.
	maxNoteLength = 600
	// pairNoteWithin bounds one send of a note.
	pairNoteWithin = 30 * time.Second
)

// Footprint is what one live goblin's branch changes now, rebuilt only when
// its head moves.
type Footprint struct {
	Task     string `json:"task"`
	SpawnGen string `json:"spawn_gen"`
	Branch   string `json:"branch"`
	Head     string `json:"head"`
	// OwnPaths are the files the branch changes against the default
	// branch's merge base, as branchPaths reads them.
	OwnPaths []string `json:"own_paths,omitempty"`
	// Issues are the numbers of the issues the goblin works on.
	Issues    []int     `json:"issues,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Pair is the last measure of two live goblins' branches, from their own
// merge base, made again only when either head moves.
type Pair struct {
	A         string `json:"a"`
	B         string `json:"b"`
	GenA      string `json:"gen_a"`
	GenB      string `json:"gen_b"`
	BranchA   string `json:"branch_a"`
	BranchB   string `json:"branch_b"`
	HeadA     string `json:"head_a"`
	HeadB     string `json:"head_b"`
	MergeBase string `json:"merge_base"`
	// SharedPaths are the files both branches changed since MergeBase, and
	// Conflicted those git says a merge of them conflicts in.
	SharedPaths []string `json:"shared_paths,omitempty"`
	Conflicted  []string `json:"conflicted,omitempty"`
	// Verdict is the model's reading of two branches that merge clean and
	// share files, and Confidence its certainty; IsJudged says the model
	// answered or abstained about these heads, so it is asked once.
	Verdict    string  `json:"verdict,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	IsJudged   bool    `json:"judged,omitempty"`
	// Reported says the CEO's wake and the tasks' status lines were queued.
	Reported bool `json:"reported,omitempty"`
	// Noted holds the tasks whose goblin was sent its note.
	Noted []string `json:"noted,omitempty"`
}

func pairKey(first, second string) string { return first + ":" + second }

func (p Pair) key() string { return pairKey(p.A, p.B) }

// isOf says the pair measured these two footprints.
func (p Pair) isOf(first, second Footprint) bool {
	return p.GenA == first.SpawnGen && p.GenB == second.SpawnGen && p.HeadA == first.Head && p.HeadB == second.Head
}

// identity is what the pair's notice is once-only by: the pair and both heads.
func (p Pair) identity() string {
	return fmt.Sprintf("goblin-overlap:%s:%s:%s:%s:%s:%s", p.A, p.GenA, p.HeadA, p.B, p.GenB, p.HeadB)
}

func (p Pair) side(task string) (other, branch, head string) {
	if task == p.A {
		return p.B, p.BranchB, p.HeadB
	}
	return p.A, p.BranchA, p.HeadA
}

func shortHead(head string) string { return head[:min(len(head), 7)] }

// watchGoblinPairs compares the live goblins of each repository with each
// other, from local git alone: every pass it reads each live goblin's head,
// rebuilds the footprint of one whose head moved, and measures each pair
// whose footprints meet from their own merge base, so what a pair shares is
// what neither inherited from the default branch. A pair whose branches
// conflict is told to the CEO and to both goblins; one that merges clean and
// shares files is told only when the model, while decide and its overlap use
// are on, reads the two tasks as overlapping. Nothing here starts, pauses or
// stops a goblin.
func (s *Service) watchGoblinPairs(ctx context.Context, runner execx.Runner, w *fleetWakes, goblins []ciGoblin, currentTime func() time.Time) error {
	byRepository := map[string][]ciGoblin{}
	live := map[string]string{}
	for _, goblin := range goblins {
		if goblin.meta.Worktree != "" && s.isOverlapLive(goblin.meta, currentTime()) {
			byRepository[goblin.repo] = append(byRepository[goblin.repo], goblin)
			live[goblin.id] = goblin.meta.SpawnGen
		}
	}
	maps.DeleteFunc(w.Footprints, func(task string, footprint Footprint) bool { return live[task] != footprint.SpawnGen })
	maps.DeleteFunc(w.GoblinPairs, func(_ string, pair Pair) bool { return live[pair.A] != pair.GenA || live[pair.B] != pair.GenB })
	var errs error
	for _, repo := range slices.Sorted(maps.Keys(byRepository)) {
		if ctx.Err() != nil {
			return nil
		}
		errs = errors.Join(errs, w.failing("pairs:"+repo, s.watchRepositoryPairs(ctx, runner, w, repo, byRepository[repo])))
	}
	return errs
}

func (s *Service) watchRepositoryPairs(ctx context.Context, runner execx.Runner, w *fleetWakes, repo string, group []ciGoblin) error {
	if len(group) < 2 {
		return nil
	}
	// A project that is not a checkout of its own is reported by the CI poll
	// itself, which reads it next; nothing is measured in it.
	if root, refusal, err := checkoutRoot(ctx, runner, repo); err != nil || refusal != nil || !fsx.SamePath(root, repo) {
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, ghCallTimeout)
	repository, err := tickets.GitHub{Commands: runner}.RepositoryOf(probe, repo)
	cancel()
	if errors.Is(err, tickets.ErrNotGitHub) {
		return nil
	}
	if err != nil {
		return err
	}
	var unread error
	footprints := map[string]Footprint{}
	for _, goblin := range group {
		footprint, err := s.refreshFootprint(ctx, runner, w, repository, goblin)
		switch {
		case errors.Is(err, errGoblinMoving):
		case err != nil:
			unread = errors.Join(unread, fmt.Errorf("%s footprint: %w", goblin.id, err))
		case footprint.Head != "":
			footprints[goblin.id] = footprint
		}
	}
	tasks := slices.Sorted(maps.Keys(footprints))
	for i, first := range tasks {
		for _, second := range tasks[i+1:] {
			a, b := footprints[first], footprints[second]
			key := pairKey(first, second)
			if a.Head == b.Head || !meets(a, b) {
				delete(w.GoblinPairs, key)
				continue
			}
			if kept, isKept := w.GoblinPairs[key]; isKept && kept.isOf(a, b) {
				continue
			}
			pair, err := measurePair(ctx, runner, repo, a, b)
			if err != nil {
				unread = errors.Join(unread, err)
				continue
			}
			if w.GoblinPairs == nil {
				w.GoblinPairs = map[string]Pair{}
			}
			w.GoblinPairs[key] = pair
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return errors.Join(unread, s.reportPairs(ctx, w, repo, repository, group, footprints))
}

// meets says two footprints change a file in common, measured against the
// default branch, or name an issue in common: the candidates worth a measure
// from their own merge base.
func meets(first, second Footprint) bool {
	return len(sharedFiles(first.OwnPaths, second.OwnPaths)) > 0 || slices.ContainsFunc(first.Issues, func(number int) bool { return slices.Contains(second.Issues, number) })
}

func sharedFiles(first, second []string) []string {
	var shared []string
	for _, path := range first {
		if slices.Contains(second, path) {
			shared = append(shared, path)
		}
	}
	return shared
}

// refreshFootprint is the footprint of a live goblin, kept while its head,
// branch and generation stand and read again once its head moves. A goblin
// with no commit has none.
func (s *Service) refreshFootprint(ctx context.Context, runner execx.Runner, w *fleetWakes, repository string, goblin ciGoblin) (Footprint, error) {
	head, err := runQuery(ctx, runner, goblin.meta.Worktree, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil || head == "" {
		return Footprint{}, err
	}
	kept, isKept := w.Footprints[goblin.id]
	if isKept && kept.SpawnGen == goblin.meta.SpawnGen && kept.Head == head && kept.Branch == goblin.branch {
		return kept, nil
	}
	paths, branch, err := branchPaths(ctx, runner, goblin)
	if err != nil {
		return Footprint{}, err
	}
	paths, err = cleanBranchPaths(paths)
	if err != nil {
		return Footprint{}, err
	}
	brief, err := s.goblinBrief(goblin)
	if err != nil {
		return Footprint{}, err
	}
	own, _, err := s.ownIssues(goblin.id, repository, brief)
	if err != nil {
		return Footprint{}, err
	}
	footprint := Footprint{Task: goblin.id, SpawnGen: goblin.meta.SpawnGen, Branch: branch, Head: head, OwnPaths: paths, Issues: slices.Sorted(maps.Keys(own)), UpdatedAt: time.Now().UTC()}
	if w.Footprints == nil {
		w.Footprints = map[string]Footprint{}
	}
	w.Footprints[goblin.id] = footprint
	return footprint, nil
}

// measurePair reads what two heads share since their merge base and where a
// trial merge of them conflicts. Against the default branch two branches cut
// from each other share all they inherited; from their own merge base they
// share only what both changed.
func measurePair(ctx context.Context, runner execx.Runner, repo string, a, b Footprint) (Pair, error) {
	pair := Pair{A: a.Task, B: b.Task, GenA: a.SpawnGen, GenB: b.SpawnGen, BranchA: a.Branch, BranchB: b.Branch, HeadA: a.Head, HeadB: b.Head}
	var err error
	if pair.MergeBase, err = runOutput(ctx, runner, repo, "git", "merge-base", a.Head, b.Head); err != nil {
		return Pair{}, fmt.Errorf("%s and %s merge base: %w", a.Task, b.Task, err)
	}
	var changed [2][]string
	for i, head := range []string{a.Head, b.Head} {
		changed[i], err = changedSince(ctx, runner, repo, pair.MergeBase, head)
		if err != nil {
			return Pair{}, fmt.Errorf("%s and %s changes: %w", a.Task, b.Task, err)
		}
	}
	pair.SharedPaths = sharedFiles(changed[0], changed[1])
	slices.Sort(pair.SharedPaths)
	pair.Conflicted, err = mergeConflicts(ctx, runner, repo, a.Head, b.Head)
	if err != nil {
		return Pair{}, fmt.Errorf("%s and %s: %w", a.Task, b.Task, err)
	}
	return pair, nil
}

func changedSince(ctx context.Context, runner execx.Runner, repo, base, head string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	result, err := runner.Run(ctx, execx.Request{Dir: repo, Name: "git", Args: []string{"diff", "--name-only", "--no-renames", "-z", base, head}})
	if err != nil {
		return nil, redactedError(err)
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("git diff exited %d: %s", result.ExitCode, bounded(redact(strings.TrimSpace(string(result.Stderr))), 300))
	}
	return nulNames(result.Stdout), nil
}

// mergeConflicts is the files git says a merge of two heads conflicts in,
// none when it merges clean; any other exit is unread.
func mergeConflicts(ctx context.Context, runner execx.Runner, repo, first, second string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	result, err := runner.Run(ctx, execx.Request{Dir: repo, Name: "git", Args: []string{"merge-tree", "--write-tree", "--name-only", "--no-messages", first, second}})
	if err != nil {
		return nil, redactedError(err)
	}
	switch result.ExitCode {
	case 0:
		return nil, nil
	case 1:
		var conflicted []string
		for _, line := range strings.Split(string(result.Stdout), "\n")[1:] {
			if line = strings.TrimSpace(line); line != "" {
				conflicted = append(conflicted, line)
			}
		}
		if len(conflicted) == 0 {
			return nil, errors.New("git merge-tree found conflicts but named no file")
		}
		return conflicted, nil
	}
	return nil, fmt.Errorf("git merge-tree exited %d: %s", result.ExitCode, bounded(redact(strings.TrimSpace(string(result.Stderr))), 300))
}

// reportPairs tells the CEO and both goblins of each measured pair of repo
// that conflicts, or that merges clean while the model reads their tasks as
// overlapping, once for the pair and its heads.
func (s *Service) reportPairs(ctx context.Context, w *fleetWakes, repo, repository string, group []ciGoblin, footprints map[string]Footprint) error {
	keys := slices.Sorted(maps.Keys(w.GoblinPairs))
	keys = slices.DeleteFunc(keys, func(key string) bool {
		pair := w.GoblinPairs[key]
		_, hasA := footprints[pair.A]
		_, hasB := footprints[pair.B]
		return !hasA || !hasB
	})
	if err := s.judgePairs(ctx, w, repo, repository, keys, footprints); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	var errs error
	for _, key := range keys {
		pair := w.GoblinPairs[key]
		notice, isNoticed := w.OverlapNotices[pair.identity()]
		if !pair.Reported {
			switch {
			case isNoticed:
			case len(pair.Conflicted) > 0:
				notice = conflictNotice(pair)
			default:
				continue
			}
			if err := s.reportPair(ctx, w, &pair, notice); err != nil {
				return err
			}
		}
		if pair.Reported {
			errs = errors.Join(errs, s.notePair(ctx, w, &pair, group))
		}
		w.GoblinPairs[key] = pair
	}
	return errs
}

// reportPair queues the pair's notice, kept before it is delivered so a
// retry delivers the same notice, and marks the pair reported once the CEO's
// wake and the tasks' status lines are queued.
func (s *Service) reportPair(ctx context.Context, w *fleetWakes, pair *Pair, notice overlapNotice) error {
	identity := pair.identity()
	if _, isNoticed := w.OverlapNotices[identity]; !isNoticed {
		if w.OverlapNotices == nil {
			w.OverlapNotices = map[string]overlapNotice{}
		}
		w.OverlapNotices[identity] = notice
		if err := writeFleetWakes(s.Store.Home.State, *w); err != nil {
			return err
		}
	}
	if !w.OverlapNotices[identity].Reported {
		if err := s.deliverOverlap(ctx, w, identity, w.OverlapNotices[identity]); err != nil {
			return err
		}
	}
	pair.Reported = true
	return nil
}

// deliverGoblinOverlap queues a pair's wake once, and puts its status line
// on each of the two tasks the first time it is queued.
func (s *Service) deliverGoblinOverlap(identity string, notice overlapNotice) error {
	_, isNew, err := wake.AppendFirst(s.Store.Home.State, identity, "pr", notice.Task, notice.Detail)
	if err != nil || !isNew {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(notice.Statuses)) {
		if err := state.AppendStatus(s.Store.Home.State, id, notice.Statuses[id]); err != nil {
			return err
		}
	}
	return nil
}

func namedFiles(files []string) string {
	if len(files) <= maxPairFiles {
		return strings.Join(files, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(files[:maxPairFiles], ", "), len(files)-maxPairFiles)
}

// pairNotice is the notice of a pair: the wake the CEO reads, naming both
// tasks, branches and heads, and the status line each task keeps.
func pairNotice(pair Pair, what string) overlapNotice {
	later := pair.B
	if spawnTime(pair.GenA).After(spawnTime(pair.GenB)) {
		later = pair.A
	}
	detail := fmt.Sprintf("goblin_overlap: %s (%s at %s) and %s (%s at %s) %s; next: CEO decide whether to continue, fold or narrow one",
		pair.A, pair.BranchA, shortHead(pair.HeadA), pair.B, pair.BranchB, shortHead(pair.HeadB), what)
	line := func(task string) string {
		other, branch, head := pair.side(task)
		return state.NormalizeStatusDetail(fmt.Sprintf("goblin-overlap: %s (%s at %s) %s", other, branch, shortHead(head), what))
	}
	generation := pair.GenB
	if later == pair.A {
		generation = pair.GenA
	}
	return overlapNotice{Task: later, Generation: generation, Detail: detail, Statuses: map[string]string{pair.A: line(pair.A), pair.B: line(pair.B)}}
}

func conflictNotice(pair Pair) overlapNotice {
	return pairNotice(pair, "conflict: git merge-tree finds conflicts in "+namedFiles(pair.Conflicted))
}

// notePair sends each goblin of a reported pair, once, a note of the fact: the
// files it shares with the other and how they meet. A note never says stop,
// wait or merge; a goblin in a turn has it held for its next tool call.
func (s *Service) notePair(ctx context.Context, w *fleetWakes, pair *Pair, group []ciGoblin) error {
	if s.Options.CEO == nil {
		return nil
	}
	var errs error
	for _, goblin := range group {
		if (goblin.id != pair.A && goblin.id != pair.B) || slices.Contains(pair.Noted, goblin.id) {
			continue
		}
		sending, cancel := context.WithTimeout(ctx, pairNoteWithin)
		_, err := s.Options.CEO.SendGoblin(sending, goblin.id, goblinIdentity(goblin.meta), pairNote(*pair, goblin.id))
		cancel()
		read := "pair-note:" + pair.identity() + ":" + goblin.id
		if err == nil || errors.Is(err, fleet.ErrQueuedForToolCall) {
			pair.Noted = append(pair.Noted, goblin.id)
			delete(w.Failing, read)
			continue
		}
		errs = errors.Join(errs, w.failing(read, fmt.Errorf("goblin overlap: tell %s of %s: %w", goblin.id, pair.key(), err)))
	}
	return errs
}

// pairNote is what one goblin of a pair is told: a fact, and who to tell if it
// changes its plan.
func pairNote(pair Pair, task string) string {
	other, branch, head := pair.side(task)
	files, how := pair.SharedPaths, "their branches merge clean, but a reading of both tasks says "+pair.Verdict
	if len(pair.Conflicted) > 0 {
		files, how = pair.Conflicted, "git merge-tree finds conflicts"
	}
	return bounded(fmt.Sprintf("%s: %s (%s at %s) changes them too; %s. Tell the CEO if this changes your plan.", namedFiles(files), other, branch, shortHead(head), how), maxNoteLength-len("..."))
}

// judgePairs asks the model, in parallel, about each measured pair of keys
// that merges clean and shares files and was not asked about these heads, while
// decide and its overlap use are on, and queues the notice of each that it
// reads as overlapping. A failure, an abstention or none says nothing, and is
// not asked again until a head moves.
func (s *Service) judgePairs(ctx context.Context, w *fleetWakes, repo, repository string, keys []string, footprints map[string]Footprint) error {
	var asking []string
	for _, key := range keys {
		pair := w.GoblinPairs[key]
		if len(pair.Conflicted) == 0 && len(pair.SharedPaths) > 0 && !pair.IsJudged {
			asking = append(asking, key)
		}
	}
	if len(asking) == 0 {
		return nil
	}
	inputs, err := LoadRouteInputs(s.Store.Home.Data, repo)
	settings := inputs.Decide
	if err != nil || !settings.IsOn() || !settings.Uses.Overlap {
		return nil
	}
	question := overlap.Question()
	client := decide.Client{Settings: settings, Key: auth.KeyReader(settings.KeyProject)}
	states := make([]string, len(asking))
	answers := make([]decide.Answer, len(asking))
	var group sync.WaitGroup
	for i, key := range asking {
		states[i] = s.pairCase(repository, w.GoblinPairs[key], footprints).State()
		group.Go(func() {
			asked, cancel := context.WithTimeout(ctx, ghCallTimeout)
			defer cancel()
			answers[i] = client.Ask(asked, question, states[i])
		})
	}
	group.Wait()
	if ctx.Err() != nil {
		return nil
	}
	for i, key := range asking {
		pair, answer := w.GoblinPairs[key], answers[i]
		// A record that cannot be written costs the fleet only its history.
		_ = decide.Append(filepath.Join(s.Store.Home.State, "decide", "calls.jsonl"), decide.Record{At: time.Now().UTC(), Use: question.Use, Input: decide.InputHash(question, states[i]), Item: pair.A + "+" + pair.B, Asked: settings.Model, Answer: answer})
		pair.IsJudged, pair.Verdict, pair.Confidence = true, answer.Value, answer.Certainty
		w.GoblinPairs[key] = pair
		if answer.Outcome == decide.Answered && answer.Value != overlap.None {
			what := fmt.Sprintf("overlap: %s (%s at %.2f): both change %s; their branches merge clean", answer.Value, answer.Model, answer.Certainty, namedFiles(pair.SharedPaths))
			if w.OverlapNotices == nil {
				w.OverlapNotices = map[string]overlapNotice{}
			}
			w.OverlapNotices[pair.identity()] = pairNotice(pair, what)
		}
	}
	return nil
}

// pairCase is the case the model reads: the later-spawned goblin as new, each
// task's own words and issues, and its files, those both changed since their
// merge base first.
func (s *Service) pairCase(repository string, pair Pair, footprints map[string]Footprint) overlap.Case {
	task := func(id string) overlap.Task {
		footprint := footprints[id]
		title, _ := s.taskNaming(id)
		_, titles, _ := s.ownIssues(id, repository, "")
		var issues []overlap.Issue
		for _, number := range footprint.Issues {
			issues = append(issues, overlap.Issue{Number: number, Title: titles[number]})
		}
		files := slices.Clone(pair.SharedPaths)
		for _, path := range footprint.OwnPaths {
			if !slices.Contains(files, path) {
				files = append(files, path)
			}
		}
		return overlap.Task{Task: id, Summary: title, Files: files, Issues: issues}
	}
	newer, running := pair.B, pair.A
	if spawnTime(pair.GenA).After(spawnTime(pair.GenB)) {
		newer, running = pair.A, pair.B
	}
	return overlap.Case{Repository: repository, New: task(newer), Running: task(running)}
}

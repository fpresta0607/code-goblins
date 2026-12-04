package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/train"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// trainsShownFor is how long the board keeps showing a finished train.
const trainsShownFor = 6 * time.Hour

// minimumRiders is how many green goblin pull requests waiting on one base
// start a train by themselves, and loneRiderWait how long after its goblin
// reported it done one alone waits for a second before it rides alone,
// unless its project's manifest says otherwise (ridesAlone).
const (
	minimumRiders = 2
	loneRiderWait = 10 * time.Minute
)

// TrainRepository reads the GitHub repository a checkout's origin is and its
// default branch, as the CI poll reads them, for a merge train, and from the
// project's manifest under dataDir whether a train of one pull request may
// land it on its own CI run and how long one waits alone for a second. A
// project with no manifest does not, and waits loneRiderWait.
func TrainRepository(ctx context.Context, runner execx.Runner, dataDir, checkout string) (train.Repository, error) {
	manifest, _, err := project.LoadForCheckout(dataDir, checkout)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return train.Repository{}, fmt.Errorf("merge train: read the project manifest of %s: %w", checkout, err)
	}
	origin, err := runOutput(ctx, runner, checkout, "git", "config", "--get", "remote.origin.url")
	if err != nil {
		return train.Repository{}, fmt.Errorf("merge train: read the origin of %s: %w", checkout, err)
	}
	slug, isGitHub := githubapi.RemoteRepository(origin)
	if !isGitHub {
		return train.Repository{}, fmt.Errorf("merge train: the origin of %s is not on GitHub", checkout)
	}
	base, err := defaultBranch(ctx, runner, checkout)
	if err != nil {
		return train.Repository{}, err
	}
	wait := loneRiderWait
	if minutes := manifest.Trains.LoneRiderWaitMinutes; minutes > 0 {
		wait = time.Duration(minutes) * time.Minute
	}
	return train.Repository{Slug: slug, Checkout: checkout, Base: base, LandsLoneRider: manifest.Trains.LandLoneRiderOnItsRun, LoneRiderWait: wait, LandsHeld: manifest.Delivery.PullRequestsLandHeld}, nil
}

// TrainGoblins reads the live goblins working in checkout and, for each, the
// pull requests it reported done since its task was spawned, whatever it
// reported after: a goblin that goes on to its next pull request, or is
// blocked on it, has still finished this one, and whether it rides is the
// pull request's own state, open, green and not in conflict, which
// train.Riders reads. A report outlasts the goblin's relaunch, a pause's
// resume, a switch or a comeback: on 2026-10-10 a train left off two pull
// requests their goblin had reported done before its pause, since reports
// were read only from its latest generation. Riders holds such a report to
// the head it was made of. What the log holds from before the task was
// spawned is an earlier task's of the same id and is never read. The whole
// log is read, since a long run's done report can lie further back than any
// tail of it.
func TrainGoblins(stateDir, checkout string) []train.Goblin {
	var goblins []train.Goblin
	for _, meta := range liveTasks(stateDir) {
		if meta.Project == "" || !fsx.SamePath(meta.Project, checkout) {
			continue
		}
		lines, _ := state.TailStatus(stateDir, meta.ID, math.MaxInt)
		if done, reported := doneReports(lines, lifeStart(meta)); len(done) > 0 {
			goblins = append(goblins, train.Goblin{Task: meta.ID, Name: meta.GoblinName, Title: meta.GoblinTitle, Done: done, Reported: reported, Relaunched: spawnTime(meta.SpawnGen)})
		}
	}
	return goblins
}

// TaskCheckouts is the checkout of every task the fleet records in
// stateDir, the checkouts the trains read, each once and only while it is
// there.
func TaskCheckouts(stateDir string) []string {
	var checkouts []string
	for _, meta := range liveTasks(stateDir) {
		if meta.Project == "" || slices.ContainsFunc(checkouts, func(known string) bool { return fsx.SamePath(known, meta.Project) }) {
			continue
		}
		if info, err := os.Stat(meta.Project); err == nil && info.IsDir() {
			checkouts = append(checkouts, meta.Project)
		}
	}
	return checkouts
}

// doneReports returns each pull request a goblin's status log reports done
// since it was spawned, with when it was first reported done, so reporting it
// again keeps its place in the queue and nothing reported after takes it
// away, and with when it was last reported done.
func doneReports(lines []string, spawned time.Time) (done, reported map[string]time.Time) {
	done, reported = map[string]time.Time{}, map[string]time.Time{}
	for _, line := range lines {
		stamp, event := state.SplitStatus(line)
		if !spawned.IsZero() && stamp.Before(spawned.Truncate(time.Second)) {
			continue
		}
		rest, isDone := strings.CutPrefix(strings.TrimSpace(event), "done: PR ")
		if !isDone {
			continue
		}
		if fields := strings.Fields(rest); len(fields) > 0 && githubPullRequest.MatchString(fields[0]) {
			if _, seen := done[fields[0]]; !seen {
				done[fields[0]] = stamp
			}
			reported[fields[0]] = stamp
		}
	}
	return done, reported
}

// runTrain takes the merge train running on repo a step, or starts one when
// at least minimumRiders goblins' finished pull requests wait green on its
// default branch, or one waited alone as long as ridesAlone asks. open is
// the pull request list the poll read, nil when it could not be read: a
// running train still takes its step, and none starts. A train that ends on
// its step starts the next one on the same poll, from the open pull requests
// read again.
// A step, a start cut short, a read of the repository or a read of the
// account gh works as that fails is tried again on the next poll, and
// returned only once it failed failingPasses polls in a row. On 2026-10-10
// the read of a checkout's origin ran out of time once while its drive was
// stalled, and woke the CEO, though the CI poll had read the same origin
// moments before and the next poll read it again.
func (s *Service) runTrain(ctx context.Context, runner execx.Runner, github *githubapi.Client, w *fleetWakes, repo string, open []train.PullRequest) error {
	stateDir := s.Store.Home.State
	repository, err := TrainRepository(ctx, runner, s.Store.Home.Data, repo)
	if err != nil {
		return w.failing("train repository:"+repo, err)
	}
	delete(w.Failing, "train repository:"+repo)
	trains, listErr := train.List(stateDir)
	engine := s.trainEngine(runner, github, repository.Slug)
	if running, isRunning := train.Running(trains, repository.Slug); isRunning {
		if err := advanceTrain(ctx, engine, running.ID); err != nil {
			return errors.Join(listErr, err)
		}
		// open was read before this step, so a train that just landed leaves
		// the riders it merged listed open, and on 2026-10-14 the pull requests
		// reported done while it ran waited for a later poll (#852). A list
		// that cannot be read starts nothing, and the next poll's own list
		// reports why.
		if ended, err := train.Read(stateDir, running.ID); err != nil || !ended.IsFinished() {
			return listErr
		}
		if open, err = openPullRequests(ctx, github, repository.Slug); err != nil {
			return listErr
		}
		trains, listErr = train.List(stateDir)
	}
	// Whether the repository's pull requests land held is read here, from
	// the project record the train itself reads, so a record that cannot be
	// read starts no train rather than one that takes a pull request its
	// owner never let land (issue 2724).
	for i := range open {
		open[i].LandsHeld = repository.LandsHeld
	}
	goblins := TrainGoblins(stateDir, repo)
	if done := doneAndOpen(goblins, open); len(done) == 0 || len(done) < minimumRiders && !hasWaitedAlone(goblins, done[0], min(loneRiderWait, repository.LoneRiderWait)) {
		return listErr
	}
	viewer, err := GitHubAccount(ctx, github)
	if err != nil {
		return errors.Join(listErr, w.failing("train viewer:"+repo, fmt.Errorf("merge train: read the account gh works as in %s: %w", repo, err)))
	}
	delete(w.Failing, "train viewer:"+repo)
	riders, _ := train.Riders(open, repository.Base, viewer, goblins, trains)
	if len(riders) == 0 || len(riders) < minimumRiders && !ridesAlone(goblins, riders[0], repository.LoneRiderWait, func() bool { return engine.StandsOnOwnRun(ctx, repository, riders[0]) }) {
		return listErr
	}
	started, err := engine.Start(ctx, repository, riders)
	if errors.Is(err, train.ErrBusy) || errors.Is(err, train.ErrRunning) {
		err = nil
	}
	// A start cut short is kept as a train whose first step failed, and the
	// next poll takes its step again, so it is told as any step is.
	if kept, readErr := train.Read(stateDir, started.ID); err != nil && readErr == nil && !kept.IsFinished() && kept.Errors > 0 && kept.Errors < failingPasses {
		err = nil
	}
	return errors.Join(listErr, err)
}

// advanceUnwatchedTrains takes a step for each running train in a checkout
// the poll no longer watches, since no live goblin works there any more: a
// train outlives the goblins whose pull requests ride it.
func (s *Service) advanceUnwatchedTrains(ctx context.Context, runner execx.Runner, w *fleetWakes, watched []string, currentTime func() time.Time) error {
	trains, err := train.List(s.Store.Home.State)
	for _, t := range trains {
		if t.IsFinished() || currentTime().Before(w.BackOff[t.Checkout]) || slices.ContainsFunc(watched, func(repo string) bool { return fsx.SamePath(repo, t.Checkout) }) {
			continue
		}
		hold := githubHold{state: w, repo: t.Checkout, now: currentTime}
		err = errors.Join(err, advanceTrain(ctx, s.trainEngine(githubPollRunner{commands: runner, hold: hold}, s.Options.GitHub.Guarded(hold), t.Repository), t.ID))
	}
	return err
}

// advanceTrain takes train id's next step and returns what went wrong, but
// not a step another poll is taking, nor one that failed on fewer than
// failingPasses polls in a row: the train counts its own failed steps and
// takes the step again on the next poll, and on 2026-10-08 a read that timed
// out under the fleet's load took about 600 ms minutes later.
func advanceTrain(ctx context.Context, engine train.Engine, id string) error {
	advanced, err := engine.Advance(ctx, id)
	if errors.Is(err, train.ErrBusy) || err != nil && !advanced.IsFinished() && advanced.Errors > 0 && advanced.Errors < failingPasses {
		return nil
	}
	return err
}

// openPullRequests lists repository's open pull requests as the CI poll
// lists them.
func openPullRequests(ctx context.Context, github *githubapi.Client, repository string) ([]train.PullRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	listed, err := train.ListPullRequests(ctx, github, repository, "", "")
	if err != nil {
		return nil, err
	}
	open := make([]train.PullRequest, 0, len(listed))
	for _, pr := range listed {
		open = append(open, pr.PullRequest())
	}
	return open, nil
}

// ridesAlone says whether car, the one finished pull request that would
// ride, rides alone now: once it waited its repository's wait for a second
// to share a train run with, and before that once it waited loneRiderWait
// when it would land on its own CI run, which costs no run, so a second
// would save nothing. standsOnOwnRun asks GitHub, so only then.
func ridesAlone(goblins []train.Goblin, car train.Car, wait time.Duration, standsOnOwnRun func() bool) bool {
	switch {
	case hasWaitedAlone(goblins, car.URL, wait):
		return true
	case hasWaitedAlone(goblins, car.URL, loneRiderWait):
		return standsOnOwnRun()
	}
	return false
}

// hasWaitedAlone says whether url, the one pull request that would ride, was
// first reported done wait ago: a second may never come, and on 2026-10-14
// #842 waited 22 minutes for one after the train before it (#852).
func hasWaitedAlone(goblins []train.Goblin, url string, wait time.Duration) bool {
	return slices.ContainsFunc(goblins, func(goblin train.Goblin) bool {
		done, isDone := goblin.Done[url]
		return isDone && time.Since(done) >= wait
	})
}

// doneAndOpen names the open pull requests a goblin reported done, so the
// account gh works as is asked for only when enough of them wait to ride.
func doneAndOpen(goblins []train.Goblin, open []train.PullRequest) []string {
	var urls []string
	for _, pr := range open {
		if slices.ContainsFunc(goblins, func(goblin train.Goblin) bool { _, isDone := goblin.Done[pr.URL]; return isDone }) {
			urls = append(urls, pr.URL)
		}
	}
	return urls
}

// trainEngine is the merge train engine as the supervisor runs it: it tells
// a goblin through its own native terminal and the CEO with a pr wake.
func (s *Service) trainEngine(runner execx.Runner, github *githubapi.Client, repository string) train.Engine {
	stateDir := s.Store.Home.State
	return train.Engine{
		Commands: runner,
		GitHub:   github,
		StateDir: stateDir,
		Now:      time.Now,
		Wait:     time.Sleep,
		TellGoblin: func(ctx context.Context, task, text string) error {
			if s.Options.CEO == nil {
				return errors.New("this supervisor has no way to reach a goblin")
			}
			meta, err := state.ReadTaskMeta(stateDir, task)
			if err != nil {
				return err
			}
			_, err = s.Options.CEO.SendGoblin(ctx, task, goblinIdentity(meta), text)
			if errors.Is(err, fleet.ErrQueuedForToolCall) {
				return nil
			}
			return err
		},
		TellCEO: func(_ context.Context, identity, text string) error {
			if identity != "" {
				return wake.AppendFirstAndPublish(stateDir, identity, "pr", "train:"+repository, text)
			}
			return raiseFleetWake(stateDir, "pr", "train:"+repository, text)
		},
		Landed: func(_ context.Context, t train.Train, car train.Car) {
			s.recordShippedLanding(t, car)
			if !s.afkOn() {
				return
			}
			entry := afk.Entry{Kind: afk.KindMerge, What: car.URL, Link: car.URL, Evidence: t.LandingEvidence(car), Outcome: afk.OutcomeMerged}
			if err := s.logAFKDecision(entry); err != nil {
				_ = raiseFleetWake(stateDir, "pr", "train:"+repository, fmt.Sprintf("merge_train: AFK mode's log did not take the merge of %s by train %s (%v); log it with goblins afk log --kind merge", car.URL, t.ID, err))
			}
		},
	}
}

// carriedByTrains names the pull requests a running merge train carries.
func carriedByTrains(stateDir string) map[string]bool {
	carried := map[string]bool{}
	trains, _ := train.List(stateDir)
	for _, t := range trains {
		for _, car := range t.Cars {
			if !t.IsFinished() && (car.State == train.CarRiding || car.State == train.CarWaiting) {
				carried[car.URL] = true
			}
		}
	}
	return carried
}

// MergeTrainView is a merge train as the board shows it: one card for each
// batch of pull requests, so it carries the trains before it that landed
// nothing and whose pull requests it took on, oldest first.
type MergeTrainView struct {
	train.Train
	Earlier []train.Train `json:"earlier,omitempty"`
}

// trainBatches folds each finished train that landed nothing into the next
// train of its repository that took one of its pull requests on, and keeps
// every other train as it is. trains come newest first, as train.List reads
// them, and so do the batches.
func trainBatches(trains []train.Train) []MergeTrainView {
	var batches []MergeTrainView
	for _, t := range slices.Backward(trains) {
		batch := MergeTrainView{Train: t}
		batches = slices.DeleteFunc(batches, func(before MergeTrainView) bool {
			if !strings.EqualFold(before.Repository, t.Repository) || landedAny(before.Train) || !takesOn(t, before.Train) {
				return false
			}
			batch.Earlier = append(batch.Earlier, append(before.Earlier, before.Train)...)
			return true
		})
		batches = append(batches, batch)
	}
	slices.Reverse(batches)
	return batches
}

// landedAny says whether any of t's pull requests landed.
func landedAny(t train.Train) bool {
	return slices.ContainsFunc(t.Cars, func(car train.Car) bool { return car.State == train.CarLanded })
}

// takesOn says whether later carries any of earlier's pull requests.
func takesOn(later, earlier train.Train) bool {
	return slices.ContainsFunc(later.Cars, func(car train.Car) bool {
		return slices.ContainsFunc(earlier.Cars, func(before train.Car) bool { return before.URL == car.URL })
	})
}

// keepTrains keeps the trains the board shows, one for each batch: every
// running one, and each finished one for trainsShownFor. It forgets trains
// kept past their time.
func (s *Service) keepTrains(now time.Time) error {
	stateDir := s.Store.Home.State
	pruneErr := train.Prune(stateDir, now)
	trains, err := train.List(stateDir)
	shown := []MergeTrainView{}
	for _, batch := range trainBatches(trains) {
		if !batch.IsFinished() || now.Sub(batch.Finished) < trainsShownFor {
			shown = append(shown, batch)
		}
	}
	s.mu.Lock()
	s.trains = shown
	s.mu.Unlock()
	return errors.Join(pruneErr, err)
}

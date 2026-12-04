package supervisor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/fpresta0607/code-goblins/internal/shipped"
	"github.com/fpresta0607/code-goblins/internal/train"
)

// shippedPendingFor is how long a card whose reads of GitHub keep failing
// waits to be filled before it opens as a merge the fleet cannot see go live.
const shippedPendingFor = time.Hour

// watchShipped takes in the landings goblins filed, then takes the shipped
// cards a step, once for each fleet poll. A landing that cannot be read is
// told at once, since its file is gone after this poll. A failure to read
// GitHub is told only once it has held for failingPasses polls, as the other
// reads of GitHub are, since the next poll reads again.
func (s *Service) watchShipped(ctx context.Context, w *fleetWakes, now time.Time) error {
	installed := ""
	if s.Options.Releases != nil {
		installed = s.Options.Releases.Version
	}
	return errors.Join(s.takeShippedInbox(now), w.failing("shipped", s.watchShippedWith(ctx, s.Options.GitHub, installed, now)))
}

// watchShippedWith forgets the cards he closed long ago, fills each pending
// card from github, and reads each card that waits on its change going live.
// installed is the version of the running build of Code Goblins, which an
// install card waits on.
func (s *Service) watchShippedWith(ctx context.Context, github shipped.Getter, installed string, now time.Time) error {
	isChanged, errs := s.Store.dropOldShipped(now)
	cards := s.Store.Snapshot().Shipped
	for _, card := range cards {
		if ctx.Err() != nil {
			break
		}
		var isShown bool
		var err error
		switch {
		case card.State == "pending":
			isShown, err = s.fillShipped(ctx, github, card, now)
		case isWatchedShipped(card, cards, now):
			isShown, err = s.readShipped(ctx, github, card, installed, now)
		default:
			continue
		}
		isChanged = isChanged || isShown
		errs = errors.Join(errs, err)
	}
	if isChanged {
		s.notify()
	}
	return errs
}

// takeShippedInbox makes a pending card of each landing goblins pr merge
// filed, adds each car goblins pr train filed to its train's card, and takes
// the file out. A file that cannot be read is told once.
func (s *Service) takeShippedInbox(now time.Time) error {
	filed, errs := shipped.ReadInbox(s.Store.Home.State)
	for _, file := range filed {
		var err error
		switch {
		case file.Err != nil:
			errs = errors.Join(errs, file.Err)
		case file.Train != "":
			landed := train.Train{ID: file.Train, Repository: file.Repository, PR: file.TrainPR}
			_, err = s.Store.recordTrainLanding(landed, train.Car{Number: file.Number, URL: file.URL, Title: file.Title}, now)
		default:
			_, err = s.Store.recordLanding(file.Landing, now)
		}
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if err := os.Remove(file.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

// isWatchedShipped says whether card is read now: it waits on its change going
// live, was made less than shipped.WatchFor ago, was last read
// shipped.ReadAfter its state ago, and has no card that follows it, which is
// the answer it waited for. An install card is looked at on every poll, since
// it asks GitHub only when the running build changed.
func isWatchedShipped(card Shipped, all []Shipped, now time.Time) bool {
	isDue := card.Kind == shipped.KindInstall || now.Sub(card.Checked) >= shipped.ReadAfter(card.Live)
	return shipped.IsWaiting(card.Live) && now.Sub(card.CreatedAt) < shipped.WatchFor && isDue &&
		!slices.ContainsFunc(all, func(other Shipped) bool { return other.Follows == card.ID })
}

// fillShipped reads what GitHub holds of a pending card, writes its words and
// opens it. A read that fails leaves it pending for the next poll, and after
// shippedPendingFor of failures it opens as a merge the fleet cannot see go
// live, with its titles cleaned.
func (s *Service) fillShipped(ctx context.Context, github shipped.Getter, card Shipped, now time.Time) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	filled, readErr := readLanding(ctx, github, card)
	if readErr != nil {
		if now.Sub(card.CreatedAt) < shippedPendingFor {
			return false, readErr
		}
		filled = card.clone()
		for i, change := range filled.Changes {
			filled.Changes[i].Line, filled.Changes[i].Behind = shipped.PlainLine(change.Line, "")
		}
		filled.Kind, filled.Live = shipped.KindUnseen, shipped.LiveMerged
		filled.words("", "")
	}
	filled.State, filled.Checked, filled.UpdatedAt = "open", now, now
	isShown, err := s.Store.updateShipped(card.ID, func(current *Shipped) bool {
		// A car a train landed while the card was read is for the next poll.
		if current.State != "pending" || len(current.Changes) != len(card.Changes) {
			return false
		}
		*current = filled
		return true
	})
	return isShown, errors.Join(readErr, err)
}

// readLanding fills card from GitHub: each pull request's plain line, the
// merge commit and how it goes live.
func readLanding(ctx context.Context, github shipped.Getter, card Shipped) (Shipped, error) {
	filled := card.clone()
	for i, change := range filled.Changes {
		pull, err := shipped.ReadPullRequest(ctx, github, card.Repository, change.Number)
		if err != nil {
			return Shipped{}, err
		}
		filled.Changes[i].Line, filled.Changes[i].Behind = shipped.PlainLine(cmp.Or(pull.Title, change.Line), pull.Body)
	}
	merged, err := shipped.NewLanding(card.MergePR, "")
	if err != nil {
		return Shipped{}, err
	}
	pull, err := shipped.ReadPullRequest(ctx, github, card.Repository, merged.Number)
	if err != nil {
		return Shipped{}, err
	}
	if pull.MergeCommit == "" {
		return Shipped{}, fmt.Errorf("read the merge commit of %s: %w", card.MergePR, errNoMergeCommit)
	}
	filled.Commit = pull.MergeCommit
	reading, err := shipped.Classify(ctx, github, card.Repository, filled.Commit)
	if err != nil {
		return Shipped{}, err
	}
	filled.Kind, filled.Live, filled.Address = reading.Kind, reading.Live, reading.Address
	filled.words(reading.Environment, reading.Page)
	return filled, nil
}

// readShipped reads a card that waits on its change going live. Whatever the
// read found, the card was read now, so it is read again after
// shipped.ReadAfter its state. It says whether the board has something new to show.
func (s *Service) readShipped(ctx context.Context, github shipped.Getter, card Shipped, installed string, now time.Time) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	if card.Kind == shipped.KindInstall {
		return s.readInstall(ctx, github, card, installed, now)
	}
	step, readErr := shipped.Watch(ctx, github, shipped.Watching{Repository: card.Repository, Commit: card.Commit, Kind: card.Kind, Live: card.Live, Made: card.CreatedAt}, now)
	isShown := false
	_, err := s.Store.updateShipped(card.ID, func(current *Shipped) bool {
		current.Checked = now
		if readErr == nil && (step.Kind != current.Kind || step.Live != current.Live) {
			current.Kind, current.Live, current.UpdatedAt = step.Kind, step.Live, now
			if step.Live == shipped.LiveLive {
				current.Address = step.Reading.Address
			}
			current.words(step.Reading.Environment, step.Reading.Page)
			isShown = true
		}
		return true
	})
	if readErr != nil || step.Follow == nil {
		return isShown, errors.Join(readErr, err)
	}
	follow := card.clone()
	follow.ID, follow.Identity, follow.Follows = "live:"+card.ID, shippedIdentity(now), card.ID
	follow.Kind, follow.Live, follow.Address = shipped.KindLater, shipped.LiveLive, step.Follow.Address
	follow.State, follow.Checked, follow.Version, follow.MergePR, follow.SeenAt, follow.CreatedAt, follow.UpdatedAt = "open", time.Time{}, "", "", nil, now, now
	follow.words(step.Follow.Environment, step.Follow.Page)
	isAdded, addErr := s.Store.addFollow(follow)
	return isShown || isAdded, errors.Join(err, addErr)
}

// readInstall compares the running build of Code Goblins with an install
// card's merge commit, once for each build it sees, and makes the card that
// follows it when the build holds the commit.
func (s *Service) readInstall(ctx context.Context, github shipped.Getter, card Shipped, installed string, now time.Time) (bool, error) {
	if installed == "" || installed == card.Version {
		return false, nil
	}
	holds, err := shipped.InstalledHolds(ctx, github, card.Commit, installed)
	if err != nil {
		return false, err
	}
	_, err = s.Store.updateShipped(card.ID, func(current *Shipped) bool {
		current.Version, current.Checked = installed, now
		return true
	})
	if !holds {
		return false, err
	}
	follow := card.clone()
	follow.ID, follow.Identity, follow.Follows = "live:"+card.ID, shippedIdentity(now), card.ID
	follow.Kind, follow.Live, follow.Address, follow.Version = shipped.KindInstall, shipped.LiveLive, "", installed
	follow.State, follow.Checked, follow.MergePR, follow.SeenAt, follow.CreatedAt, follow.UpdatedAt = "open", time.Time{}, "", nil, now, now
	follow.words("", "")
	isAdded, addErr := s.Store.addFollow(follow)
	return isAdded, errors.Join(err, addErr)
}

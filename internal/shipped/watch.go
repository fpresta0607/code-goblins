package shipped

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

// How a card that is not live is watched.
const (
	// ReadEvery is the least time between two reads of a card going live,
	// whose deploy runs as it merged, and NotLiveEvery of one not live yet,
	// which waits on a step that can come days later.
	ReadEvery    = 2 * time.Minute
	NotLiveEvery = 10 * time.Minute
	// GoingLiveFor is how long a card whose project goes live on merge is
	// given to show its deploy before it reads as not live yet.
	GoingLiveFor = 2 * time.Hour
	// WatchFor is how long after a card was made it is read.
	WatchFor = 14 * 24 * time.Hour
	// deploySlack is how far before a card was made a deploy may have been
	// created and still be read: a deploy made before the change merged
	// cannot hold it, and the card is made as it lands. deploysRead is how many
	// of the newest deploys are read, since each costs two reads.
	deploySlack = 10 * time.Minute
	deploysRead = 5
)

// IsWaiting says a card in this live state may still turn live.
func IsWaiting(live string) bool { return live == LiveGoing || live == LiveNot }

// ReadAfter is how long after its last read a waiting card is read again.
func ReadAfter(live string) time.Duration {
	if live == LiveNot {
		return NotLiveEvery
	}
	return ReadEvery
}

// Watching is a card that waits on its change going live.
type Watching struct {
	Repository, Commit string
	Kind, Live         string
	Made               time.Time
}

// Step is what a read of a waiting card found. Kind and Live are the card's
// now, Reading what to take its address and deploy from when it turned live
// or failed, and Follow, when set, a deploy of a newer commit that holds the
// change, which a card that is not live leaves as it is and follows with a
// card of its own.
type Step struct {
	Kind, Live string
	Reading    Reading
	Follow     *Reading
}

// Watch reads whether a waiting card's change went live. A card going live
// turns live in place on a successful deploy of its own commit or of a newer
// one that holds it. A card that is not live yet said a card follows, and he
// may have closed it, so either deploy is followed by a card of its own. A
// card going live that saw no deploy in GoingLiveFor reads as not live yet.
func Watch(ctx context.Context, github Getter, card Watching, now time.Time) (Step, error) {
	step := Step{Kind: card.Kind, Live: card.Live}
	own, err := deploysOf(ctx, github, card.Repository, "deployments?sha="+url.QueryEscape(card.Commit))
	if err != nil {
		return Step{}, err
	}
	if len(own) > 0 {
		read, err := reading(ctx, github, card.Repository, card.Kind, own[0])
		if err != nil {
			return Step{}, err
		}
		switch {
		case read.Live == LiveLive && card.Live == LiveNot:
			step.Follow = &read
			return step, nil
		case read.Live == LiveLive || read.Live == LiveFailed && card.Live == LiveGoing:
			step.Live, step.Reading = read.Live, read
			return step, nil
		}
	}
	newer, err := newerDeploy(ctx, github, card)
	if err != nil {
		return Step{}, err
	}
	switch {
	case newer != nil && card.Live == LiveGoing:
		step.Live, step.Reading = LiveLive, *newer
	case newer != nil:
		step.Follow = newer
	case card.Live == LiveGoing && now.Sub(card.Made) >= GoingLiveFor:
		step.Kind, step.Live = KindLater, LiveNot
	}
	return step, nil
}

// newerDeploy finds a recent successful deploy of another commit that holds
// card's commit.
func newerDeploy(ctx context.Context, github Getter, card Watching) (*Reading, error) {
	recent, err := deploysOf(ctx, github, card.Repository, "deployments?per_page=30")
	if err != nil {
		return nil, err
	}
	read := 0
	for _, deploy := range recent {
		if deploy.SHA == card.Commit {
			continue
		}
		if deploy.CreatedAt.Before(card.Made.Add(-deploySlack)) || read == deploysRead {
			break
		}
		read++
		deploy, err := statusOf(ctx, github, card.Repository, deploy)
		if err != nil {
			return nil, err
		}
		if !deploy.isLive() {
			continue
		}
		holds, err := holds(ctx, github, card.Repository, card.Commit, deploy.SHA)
		if err != nil {
			return nil, err
		}
		if !holds {
			continue
		}
		found, err := reading(ctx, github, card.Repository, KindLater, deploy)
		if err != nil {
			return nil, err
		}
		return &found, nil
	}
	return nil, nil
}

// holds says whether ref is the commit or after it, which is to say it holds
// the commit's change.
func holds(ctx context.Context, github Getter, repository, commit, ref string) (bool, error) {
	var compared struct {
		Status string `json:"status"`
	}
	if err := github.Get(ctx, fmt.Sprintf("repos/%s/compare/%s...%s", repository, commit, ref), &compared); err != nil {
		return false, fmt.Errorf("compare %s with %s in %s: %w", commit, ref, repository, err)
	}
	return compared.Status == "ahead" || compared.Status == "identical", nil
}
